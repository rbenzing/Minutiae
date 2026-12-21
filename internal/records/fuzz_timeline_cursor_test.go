package records

import (
	"errors"
	"testing"
)

// Any string is either a canonical timeline cursor or ErrBadCursor; nothing panics.
func FuzzTimelineCursor(f *testing.F) {
	f.Add(eventCursor{TS: 1, ID: 2, N: 1, K: "sent", F: "0123456789abcdef0123456789abcdef"}.encode())
	f.Add(eventCursor{D: 1, TS: -5, ID: 9, F: "0123456789abcdef0123456789abcdef"}.encode())
	f.Add("e1.")
	f.Add("v1.eyJkIjowfQ")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := decodeEventCursor(s)
		if err != nil {
			if !errors.Is(err, ErrBadCursor) {
				t.Fatalf("%q: %v is not ErrBadCursor", s, err)
			}
			return
		}
		if c.encode() != s {
			t.Fatalf("%q decodes but re-encodes as %q", s, c.encode())
		}
	})
}
