package hostdriver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

var (
	errNotARegularFile     = errors.New("not a regular file")
	errChangedWhileReading = errors.New("the file changed while it was read")
)

// hashFile hashes the open file f.
func hashFile(f *os.File, path string, sig Signature) (File, error) {
	st, err := f.Stat()
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() {
		return File{}, fmt.Errorf("open %s: %w", path, errNotARegularFile)
	}
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	if err != nil {
		return File{}, fmt.Errorf("read %s: %w", path, err)
	}
	if n != st.Size() {
		return File{}, fmt.Errorf("read %s: %w", path, errChangedWhileReading)
	}
	return File{Path: path, Size: n, SHA256: hex.EncodeToString(sum.Sum(nil)), Signature: sig}, nil
}
