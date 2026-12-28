// Package llm runs a language model on this computer: it checks the files of the model and of its server, starts the
// server so that only this process can use it, and speaks to it. It knows nothing of a case.
//
// The server is a program of others (llama-server of llama.cpp). It is told to use no network and to offer nothing but
// answers; that it obeys cannot be proven from here.
package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	// ErrModelHash refuses a model file that is not the one the caller named.
	ErrModelHash = errors.New("the model file is not the one its SHA-256 names")
	// ErrNotAModel refuses a file that does not begin as a GGUF model does.
	ErrNotAModel = errors.New("not a GGUF model file")
	// ErrNotReady says that the server did not get ready in time.
	ErrNotReady = errors.New("the model server did not get ready")
	// ErrServerEnded says that the server is no longer running.
	ErrServerEnded = errors.New("the model server ended")
	// ErrBadReply says that the server answered something that is no answer.
	ErrBadReply = errors.New("the model server gave no valid answer")
	// ErrContextFull says that the messages are longer than the model can take.
	ErrContextFull = errors.New("the question and its results are longer than the model can take")
)

// ContextTokens is how much the model can take, its answer included.
const ContextTokens = 8192

// maxRuntimeFiles bounds the files hashed beside the server.
const maxRuntimeFiles = 1000

// Options name the files to run.
type Options struct {
	Server      string // the program llama-server
	Model       string // a GGUF file
	ModelSHA256 string // what the model file must be
	Device      string // where to compute, as --list-devices of the server names it; "" leaves it to the server
	Ready       time.Duration
}

// Identity says which model and which program answered.
type Identity struct {
	ModelFile     string `json:"model_file"` // the name without its folder
	ModelSHA256   string `json:"model_sha256"`
	ModelBytes    int64  `json:"model_bytes"`
	ServerVersion string `json:"server_version"`
	ServerSHA256  string `json:"server_sha256"`
	// RuntimeSHA256 is the hash of the sorted lines "<sha-256>  <name>\n" of the server and the libraries in its folder.
	RuntimeSHA256 string `json:"runtime_sha256"`
	RuntimeFiles  int    `json:"runtime_files"`
}

// Checked is a model and a server whose files were hashed. The model file stays open until Close.
type Checked struct {
	o     Options
	id    Identity
	model *os.File
	was   fs.FileInfo
}

// Check hashes the files and refuses a model that is not the named one. It starts the server only to ask its version.
func Check(ctx context.Context, o Options) (_ *Checked, err error) {
	for _, p := range []*string{&o.Server, &o.Model} {
		if *p, err = filepath.Abs(*p); err != nil {
			return nil, err
		}
	}
	f, err := openHeld(o.Model)
	if err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, f.Close())
		}
	}()
	c := &Checked{o: o, model: f}
	if c.was, err = f.Stat(); err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	if !c.was.Mode().IsRegular() {
		return nil, fmt.Errorf("model: %w", ErrNotAModel)
	}
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != "GGUF" {
		return nil, fmt.Errorf("model: %w", ErrNotAModel)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	c.id.ModelFile = filepath.Base(o.Model)
	if c.id.ModelSHA256, c.id.ModelBytes, err = hashOf(ctx, f); err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	if !strings.EqualFold(c.id.ModelSHA256, o.ModelSHA256) {
		return nil, fmt.Errorf("%w: it is %s", ErrModelHash, c.id.ModelSHA256)
	}
	if c.id.ServerSHA256, _, err = HashFile(ctx, o.Server); err != nil {
		return nil, fmt.Errorf("model server: %w", err)
	}
	if c.id.RuntimeSHA256, c.id.RuntimeFiles, err = hashRuntime(ctx, o.Server); err != nil {
		return nil, fmt.Errorf("model server: %w", err)
	}
	if c.id.ServerVersion, err = version(ctx, o.Server); err != nil {
		return nil, fmt.Errorf("model server: %w", err)
	}
	return c, nil
}

// Identity is what was checked.
func (c *Checked) Identity() Identity { return c.id }

// Close lets go of the model file.
func (c *Checked) Close() error { return c.model.Close() }

// unchanged refuses a model that was written or replaced since it was hashed.
func (c *Checked) unchanged() error {
	now, err := os.Stat(c.o.Model)
	if err != nil {
		return fmt.Errorf("model: %w", err)
	}
	if !os.SameFile(c.was, now) || now.Size() != c.was.Size() || !now.ModTime().Equal(c.was.ModTime()) {
		return fmt.Errorf("%w: it changed after it was checked", ErrModelHash)
	}
	return nil
}

// HashFile returns the SHA-256 and the size of a file.
func HashFile(ctx context.Context, path string) (sum string, size int64, err error) {
	f, err := os.Open(path) //nolint:gosec // a file the examiner named; read only
	if err != nil {
		return "", 0, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return hashOf(ctx, f)
}

func hashOf(ctx context.Context, r io.Reader) (string, int64, error) {
	h := sha256.New()
	n, err := io.CopyBuffer(struct{ io.Writer }{h}, untilDone{ctx, r}, make([]byte, 1<<20))
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

type untilDone struct {
	ctx context.Context
	r   io.Reader
}

func (u untilDone) Read(b []byte) (int, error) {
	if err := context.Cause(u.ctx); err != nil {
		return 0, err
	}
	return u.r.Read(b)
}

// hashRuntime hashes the server and the libraries in its folder, in the order of their names.
func hashRuntime(ctx context.Context, server string) (sum string, files int, err error) {
	entries, err := os.ReadDir(filepath.Dir(server))
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	for _, e := range entries {
		name := e.Name()
		low := strings.ToLower(name)
		library := strings.HasSuffix(low, ".dll") || strings.HasSuffix(low, ".dylib") || strings.HasSuffix(low, ".so") || strings.Contains(low, ".so.")
		if name != filepath.Base(server) && !library {
			continue
		}
		if files++; files > maxRuntimeFiles {
			return "", 0, fmt.Errorf("more than %d libraries in the folder of the server", maxRuntimeFiles)
		}
		one, _, err := HashFile(ctx, filepath.Join(filepath.Dir(server), name))
		if err != nil {
			return "", 0, err
		}
		_, _ = fmt.Fprintf(h, "%s  %s\n", one, name)
	}
	return hex.EncodeToString(h.Sum(nil)), files, nil
}
