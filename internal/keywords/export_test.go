package keywords

import (
	"context"
	"testing"

	"github.com/rbenzing/minutiae/internal/records"
)

// EachFull is the walk of a record selection.
type EachFull = func(*records.Reader, context.Context, records.Filter, func(records.Full) error) error

// SetEachFull replaces the walk Run reads the listed hits with, for one test; f gets the real one.
func SetEachFull(t *testing.T, f func(walk EachFull) EachFull) {
	old := eachFull
	eachFull = f(old)
	t.Cleanup(func() { eachFull = old })
}
