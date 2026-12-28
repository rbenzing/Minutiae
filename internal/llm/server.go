package llm

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbenzing/minutiae/internal/childproc"
	"github.com/rbenzing/minutiae/internal/safetext"
)

// Server is a running model.
type Server struct {
	child *childproc.Child
	said  *tail
	base  string // http://127.0.0.1:<port>
	key   string
	http  *http.Client
}

// arguments are all the server is told. Its own tools, its tunnel and its web page stay off, and the cache in main memory
// (8 GiB unless told otherwise) too.
func arguments(o Options, port string) []string {
	a := []string{
		"--host", "127.0.0.1", "--port", port, "--offline", "--no-ui", "--parallel", "1", "--ctx-size", strconv.Itoa(ContextTokens),
		"--cache-ram", "0", "--log-verbosity", "1", "--jinja", "--seed", "1", "--model", o.Model,
	}
	if o.Device != "" {
		a = append(a, "--device", o.Device)
	}
	return a
}

// environment is all the server sees of ours: a variable LLAMA_ARG_* would change what the arguments do not name, and a
// proxy would send its requests elsewhere.
func environment(more ...string) []string {
	var env []string
	for _, n := range []string{"SystemRoot", "SystemDrive", "TEMP", "TMP", "TMPDIR", "LD_LIBRARY_PATH"} {
		if v, ok := os.LookupEnv(n); ok {
			env = append(env, n+"="+v)
		}
	}
	return append(env, more...)
}

func command(server string, said *tail, env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(server, args...) //nolint:gosec,noctx // the program the examiner named; childproc ends it
	cmd.Dir = filepath.Dir(server)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = said, said
	cmd.WaitDelay = time.Second // a process that keeps the output open does not hold the end
	return cmd
}

func version(ctx context.Context, server string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	said := &tail{}
	if err := childproc.Run(ctx, command(server, said, environment(), "--version")); err != nil {
		return "", fmt.Errorf("its version: %w%s", err, said)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(said.text()), "\n")
	return safetext.Line(strings.TrimSpace(first[:min(len(first), 200)])), nil
}

// Start starts the server and waits until it can answer.
func (c *Checked) Start(ctx context.Context) (_ *Server, err error) {
	if err := c.unchanged(); err != nil {
		return nil, err
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("a port for the model server: %w", err)
	}
	address := l.Addr().String()
	if err := l.Close(); err != nil {
		return nil, fmt.Errorf("a port for the model server: %w", err)
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	s := &Server{
		said: &tail{}, base: "http://" + address, key: rand.Text() + rand.Text(),
		http: &http.Client{
			Transport:     &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if s.child, err = childproc.Start(command(c.o.Server, s.said, environment("LLAMA_API_KEY="+s.key), arguments(c.o, port)...)); err != nil {
		return nil, fmt.Errorf("model server: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.Close())
		}
	}()
	if err := s.wait(ctx, c.o.Ready); err != nil {
		return nil, err
	}
	return s, c.unchanged()
}

// wait returns when the server is ready and is ours: it refuses who does not know the key, and takes who does.
func (s *Server) wait(ctx context.Context, limit time.Duration) error {
	if limit <= 0 {
		limit = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, ErrNotReady)
	defer cancel()
	for {
		if s.status(ctx, "/health", "") == http.StatusOK && s.status(ctx, "/props", "") == http.StatusUnauthorized && s.status(ctx, "/props", s.key) == http.StatusOK {
			return nil
		}
		select {
		case <-s.child.Done():
			return fmt.Errorf("%w: %w%s", ErrServerEnded, s.why(), s.said)
		case <-ctx.Done():
			return fmt.Errorf("%w%s", context.Cause(ctx), s.said)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// status is the status of a GET, 0 when there was none.
func (s *Server) status(ctx context.Context, path, key string) int {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path, http.NoBody)
	if err != nil {
		return 0
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := s.http.Do(req)
	if err != nil {
		return 0
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// why is how the server ended.
func (s *Server) why() error {
	if err := s.child.Err(); err != nil {
		return err
	}
	return errors.New("without an error")
}

// Close ends the server and every process it started.
func (s *Server) Close() error {
	s.child.End()
	s.http.CloseIdleConnections()
	return nil
}

// tail keeps the last of what the server says, for the message of an error only.
type tail struct {
	mu sync.Mutex
	b  []byte
}

const tailBytes = 2048

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p[max(0, len(p)-tailBytes):]...)
	t.b = bytes.Clone(t.b[max(0, len(t.b)-tailBytes):])
	return len(p), nil
}

func (t *tail) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// String is what the server said, made safe and led by a colon, or nothing.
func (t *tail) String() string {
	if s := strings.TrimSpace(t.text()); s != "" {
		return ": it said: " + safetext.Line(s)
	}
	return ""
}
