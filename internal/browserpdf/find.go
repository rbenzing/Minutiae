// Package browserpdf prints a local HTML file as a PDF with a Chromium-based browser that is installed on the computer.
// It starts another program, so it is the only package of the report that may; it knows nothing of a case.
package browserpdf

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ErrNoBrowser says that no browser stands in a place Find looks at.
var ErrNoBrowser = errors.New("no Chromium-based browser found (Chrome, Edge or Chromium)")

// Browser is the program that prints, as Find saw it.
type Browser struct {
	Path    string
	Version string // "" when it does not tell
	SHA256  string // of the program file alone, not of the libraries beside it
}

func (b Browser) String() string {
	v := b.Version
	if v == "" {
		v = "unknown"
	}
	return fmt.Sprintf("%s (version %s, SHA-256 of the program file %s)", b.Path, v, b.SHA256)
}

// Find returns the browser at path, or the first one in the places where the installers put it when path is "". It never
// looks at PATH or at the current directory, where a file could wait to be started.
func Find(path string) (Browser, error) {
	if path != "" {
		if !filepath.IsAbs(path) {
			return Browser{}, fmt.Errorf("browser %q: the path must be absolute", path)
		}
		return describe(path)
	}
	for _, p := range places() {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return describe(p)
		}
	}
	return Browser{}, ErrNoBrowser
}

func describe(path string) (Browser, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Browser{}, fmt.Errorf("browser: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return Browser{}, fmt.Errorf("browser %q is no file", path)
	}
	sum, err := hashFile(path)
	if err != nil {
		return Browser{}, err
	}
	return Browser{Path: path, Version: fileVersion(path), SHA256: sum}, nil
}

// Unchanged reports an error when the program file is no longer the one Find saw, as after an update.
func (b Browser) Unchanged() error {
	sum, err := hashFile(b.Path)
	if err != nil {
		return err
	}
	if v := fileVersion(b.Path); sum != b.SHA256 || v != b.Version {
		return fmt.Errorf("browser %q changed while it was in use: version %q, then %q", b.Path, b.Version, v)
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // the program the examiner named or an installer put there; read only
	if err != nil {
		return "", fmt.Errorf("browser: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("browser: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
