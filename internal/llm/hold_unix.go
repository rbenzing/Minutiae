//go:build unix

package llm

import "os"

// openHeld opens a file to read. Others can still write it: unchanged finds that by its size and time.
func openHeld(path string) (*os.File, error) { return os.Open(path) } //nolint:gosec // a file the examiner named
