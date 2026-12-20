package report

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	sumsName = "SHA256SUMS"
	// markName is the first file written and the last thing removed: while it exists the report is not whole, also
	// after a crash or a power cut.
	markName = "INCOMPLETE.txt"
	markText = "This report was not finished. Do not rely on it: create it again.\n"
)

// file is one finished file of the report.
type file struct {
	Path   string // slash-separated, relative to the report folder
	Size   int64
	SHA256 string
	// cuts are where the entries of a page start, then where its foot starts; none for a page that is not a list.
	cuts []int64
}

// folder writes the report's files: each once, never over an existing one, hashed as it is written.
type folder struct {
	dir   string
	files []file
	// open creates a file (a variable so that a test can make writing fail).
	open func(name string) (io.WriteCloser, error)
}

// diskFile is on the disk when it is closed, so the mark cannot be gone while a power cut still loses a file.
type diskFile struct{ *os.File }

func (f diskFile) Close() error { return errors.Join(f.Sync(), f.File.Close()) }

func createExclusive(name string) (io.WriteCloser, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the examiner's output folder
	if err != nil {
		return nil, err
	}
	return diskFile{f}, nil
}

// newFolder makes dir, which must not exist (its parent must), and marks it incomplete.
func newFolder(dir string, open func(string) (io.WriteCloser, error)) (*folder, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("report folder: %w", err)
	}
	f := &folder{dir: dir, open: open}
	w, err := open(filepath.Join(dir, markName))
	if err != nil {
		return nil, fmt.Errorf("report folder: %w", err)
	}
	_, err = io.WriteString(w, markText)
	return f, errors.Join(err, w.Close())
}

// outFile is one file being written.
type outFile struct {
	*bufio.Writer
	f    *folder
	w    io.WriteCloser
	rel  string
	size int64
	cuts []int64
	hash interface {
		io.Writer
		Sum([]byte) []byte
	}
}

func (f *folder) create(rel string) (*outFile, error) {
	if rel != path.Clean(rel) || !filepath.IsLocal(filepath.FromSlash(rel)) || strings.Contains(rel, `\`) {
		return nil, fmt.Errorf("report file name %q leaves the folder", rel)
	}
	name := filepath.Join(f.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	w, err := f.open(name)
	if err != nil {
		return nil, fmt.Errorf("report: %w", err)
	}
	o := &outFile{f: f, w: w, rel: rel, hash: sha256.New()}
	o.Writer = bufio.NewWriterSize(writerFunc(o.put), 64<<10)
	return o, nil
}

type writerFunc func([]byte) (int, error)

func (fn writerFunc) Write(b []byte) (int, error) { return fn(b) }

func (o *outFile) put(b []byte) (int, error) {
	n, err := o.w.Write(b)
	_, _ = o.hash.Write(b[:n]) // a hash never fails
	o.size += int64(n)
	return n, err
}

// Close ends the file; only a file closed without an error is listed.
func (o *outFile) Close() error {
	if err := errors.Join(o.Flush(), o.w.Close()); err != nil {
		return fmt.Errorf("report: %s: %w", o.rel, err)
	}
	o.f.files = append(o.f.files, file{o.rel, o.size, hex.EncodeToString(o.hash.Sum(nil)), o.cuts})
	return nil
}

// cut notes that an entry, or the foot of the page, starts here.
func (o *outFile) cut() { o.cuts = append(o.cuts, o.size+int64(o.Buffered())) }

// sums writes the hash list of every file. It returns the hash of the list, which covers every other file.
func (f *folder) sums() (string, error) {
	list := slices.SortedFunc(slices.Values(f.files), func(a, b file) int { return strings.Compare(a.Path, b.Path) })
	o, err := f.create(sumsName)
	if err != nil {
		return "", err
	}
	for _, x := range list {
		if _, err := fmt.Fprintf(o, "%s  %s\n", x.SHA256, x.Path); err != nil {
			return "", errors.Join(err, o.Close())
		}
	}
	if err := o.Close(); err != nil {
		return "", err
	}
	return f.files[len(f.files)-1].SHA256, nil
}

// unmark says that the report is whole. It comes last, after the audit log took the closing entry.
func (f *folder) unmark() error {
	if err := os.Remove(filepath.Join(f.dir, markName)); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	return nil
}
