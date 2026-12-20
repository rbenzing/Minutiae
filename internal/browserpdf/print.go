package browserpdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// PageLimit is how long the browser may take for one page.
const PageLimit = 5 * time.Minute

// ErrPageLimit ends a page that took longer.
var ErrPageLimit = errors.New("the browser did not finish the page in time")

// maxOutput is how much of what the browser printed an error repeats.
const maxOutput = 4 << 10

// Print writes the local HTML file page as a PDF to out, which must not exist; both paths are absolute. The browser runs
// without a window, with a new profile beside out, without extensions and without a network. When Print returns, its
// processes and its profile are gone, and out exists only if it is a whole PDF.
func (b Browser) Print(ctx context.Context, page, out string) error {
	return b.print(ctx, page, out, PageLimit)
}

func (b Browser) print(ctx context.Context, page, out string, limit time.Duration) (err error) {
	if !filepath.IsAbs(page) || !filepath.IsAbs(out) {
		return fmt.Errorf("print %q to %q: both paths must be absolute", page, out)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(fmt.Errorf("print to %q: it must not exist", out), err)
	}
	profile, err := os.MkdirTemp(filepath.Dir(out), "browser-")
	if err != nil {
		return fmt.Errorf("browser profile: %w", err)
	}
	defer func() {
		err = errors.Join(err, removeAll(profile))
		if err != nil {
			if rerr := os.Remove(out); !errors.Is(rerr, fs.ErrNotExist) {
				err = errors.Join(err, rerr)
			}
		}
	}()

	ctx, cancel := context.WithTimeoutCause(ctx, limit, ErrPageLimit)
	defer cancel()
	var said tail
	cmd := exec.Command(b.Path, arguments(profile, page, out)...) //nolint:gosec,noctx // the browser of Find; run ends it with its children
	cmd.Dir = profile
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := run(ctx, cmd); err != nil {
		return fmt.Errorf("print %q: %w%s", page, err, said.text())
	}
	if err := whole(out); err != nil {
		return fmt.Errorf("print %q: %w%s", page, err, said.text())
	}
	return nil
}

// arguments start the browser for one page. The dead proxy takes every request, those to this computer included: a page
// of a report asks for nothing, and the browser shall not either.
func arguments(profile, page, out string) []string {
	return []string{
		"--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-sync",
		"--disable-background-networking", "--disable-component-update", "--disable-breakpad",
		"--proxy-server=http://127.0.0.1:9", "--proxy-bypass-list=<-loopback>",
		"--user-data-dir=" + profile, "--no-pdf-header-footer", "--print-to-pdf=" + out, fileURL(page),
	}
}

func fileURL(path string) string {
	p := filepath.ToSlash(path)
	u := url.URL{Scheme: "file", Path: p}
	if rest, ok := strings.CutPrefix(p, "//"); ok { // a share: \\host\share\...
		host, share, _ := strings.Cut(rest, "/")
		u.Host, u.Path = host, "/"+share
	} else if !strings.HasPrefix(p, "/") {
		u.Path = "/" + p
	}
	return u.String()
}

// run starts cmd and waits for it. When ctx ends first, or cmd ends, every process it started is ended too.
func run(ctx context.Context, cmd *exec.Cmd) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	prepare(cmd)
	cmd.WaitDelay = 10 * time.Second // a child that keeps the output open does not hold Wait for ever
	if err := cmd.Start(); err != nil {
		return err
	}
	t, err := hold(cmd)
	if err != nil {
		return errors.Join(err, cmd.Process.Kill(), cmd.Wait())
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
		t.end()
		return err
	case <-ctx.Done():
		t.end()
		<-done
		return context.Cause(ctx)
	}
}

// removeAll removes dir. Windows keeps a file of an ended process open for a moment, so it tries for a while.
func removeAll(dir string) error {
	var err error
	for wait := 10 * time.Millisecond; wait < 4*time.Second; wait *= 2 {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(wait)
	}
	return fmt.Errorf("browser profile left behind: %w", err)
}

// ErrNotWhole says that the browser wrote no PDF, or a part of one.
var ErrNotWhole = errors.New("the browser wrote no whole PDF")

// aPage matches the dictionary of a page, not that of the page tree.
var aPage = regexp.MustCompile(`/Type\s*/Page[^s]`)

// whole checks the two ends of the file and that it holds a page.
func whole(name string) error {
	f, err := os.Open(name) //nolint:gosec // the file the browser was told to write
	if err != nil {
		return errors.Join(ErrNotWhole, err)
	}
	defer func() { _ = f.Close() }()
	const block, over = 64 << 10, 64 // a match is shorter than over
	buf, n, first, pages := make([]byte, over+block), 0, true, false
	for {
		m, err := io.ReadFull(f, buf[n:])
		n += m
		if first && !bytes.HasPrefix(buf[:n], []byte("%PDF-")) {
			return fmt.Errorf("%w: it does not start as one", ErrNotWhole)
		}
		first = false
		pages = pages || aPage.Match(buf[:n])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
		n = copy(buf, buf[n-over:n])
	}
	if !bytes.HasSuffix(bytes.TrimRight(buf[:n], "\r\n"), []byte("%%EOF")) {
		return fmt.Errorf("%w: its end is missing", ErrNotWhole)
	}
	if !pages {
		return fmt.Errorf("%w: it holds no page", ErrNotWhole)
	}
	return nil
}

// tail keeps the last maxOutput bytes written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p[max(0, len(p)-maxOutput):]...)
	t.b = t.b[max(0, len(t.b)-maxOutput):]
	return len(p), nil
}

func (t *tail) text() string {
	if len(t.b) == 0 {
		return ""
	}
	return "; the browser said: " + safetext.Line(strings.TrimSpace(string(t.b)))
}
