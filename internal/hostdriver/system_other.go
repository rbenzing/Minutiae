//go:build !windows

package hostdriver

import "os"

// Ports is not supported here.
func (System) Ports(string) ([]Driver, error) { return nil, ErrUnsupported }

// WithoutDriver is not supported here.
func (System) WithoutDriver() ([]Driver, error) { return nil, ErrUnsupported }

// File hashes the file. Its signature is for Windows and stays unknown here.
func (System) File(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	return hashFile(f, path, Signature{Status: Unknown, Detail: "signatures of Windows drivers can be judged on Windows only"})
}
