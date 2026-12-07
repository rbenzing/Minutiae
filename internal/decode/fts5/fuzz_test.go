package fts5

import (
	"context"
	"errors"
	"testing"
)

var sentinels = []error{
	ErrTruncated, ErrVarint, ErrCount, ErrTooLarge, ErrOrder, ErrColumn, ErrPrefix, ErrFooter,
	ErrPage, ErrStructureV2, ErrSteps, ErrLimit, ErrNoBudget, ErrInternal,
}

// typed reports whether err is an *Error wrapping a sentinel other than ErrInternal (which no
// input may produce).
func typed(err error) bool {
	var fe *Error
	if !errors.As(err, &fe) || errors.Is(err, ErrInternal) {
		return false
	}
	for _, s := range sentinels {
		if errors.Is(err, s) {
			return true
		}
	}
	return false
}

// Design 6.7: any structure record decodes inside the bounds or is a typed error; never a panic.
func FuzzFTS5Structure(f *testing.F) {
	f.Add(hx("00000007 02 03 822c 00 02 010101 030102 00 01 020104"))
	f.Add(hx("00000007 01 01 00 00 01 010000"))
	f.Add(hx("00000007 ff000001 00 00 00"))
	f.Add(hx("00000007 02 01 00 01 01 010101 00 00"))
	f.Add(structureOf(7, 2000, 0, 0))
	f.Fuzz(func(t *testing.T, b []byte) {
		st, err := ParseStructure(b)
		if err != nil {
			if !typed(err) {
				t.Fatalf("untyped error %v", err)
			}
			return
		}
		if len(st.Levels) > MaxLevels {
			t.Fatalf("%d levels", len(st.Levels))
		}
		n := 0
		seen := map[uint32]bool{}
		for li, l := range st.Levels {
			if l.Merge < 0 || l.Merge > len(l.Segments) || li == len(st.Levels)-1 && l.Merge > 0 {
				t.Fatalf("level %d: merge %d of %d", li, l.Merge, len(l.Segments))
			}
			for _, s := range l.Segments {
				n++
				if s.ID < 1 || s.ID > 65535 || seen[s.ID] || s.Last < s.First || s.First == 0 && s.Last != 0 || s.Last > 1<<31-1 {
					t.Fatalf("segment %+v", s)
				}
				seen[s.ID] = true
			}
		}
		if n > MaxSegments {
			t.Fatalf("%d segments", n)
		}
	})
}

// Design 6.7: any one-page segment reads inside the bounds or is a typed error; never a panic,
// and every charge is freed.
func FuzzFTS5Leaf(f *testing.F) {
	for _, b := range [][]byte{one, twoA, twoB, splitA, splitC, bareA, bareB, hx("0000 0004")} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		bud := &testBudget{}
		id := LeafRowid(1, 1)
		var prev *got
		_, err := ReadSegment(context.Background(), Segment{1, 1, 1}, pagesOf(map[int64][]byte{id: b}), Opts{Columns: 4, Budget: bud, StepLimit: 1 << 16}, func(e Entry) error {
			g := copyEntry(e)
			if len(g.Term)+1 > MaxTerm || e.Leaf != id || e.Offset < 4 || e.Offset >= len(b) {
				t.Fatalf("entry %+v", g)
			}
			for _, p := range e.Pos {
				if p.Col < 0 || p.Col >= 4 || p.Off < 0 || p.Off > 1<<31-1 {
					t.Fatalf("position %+v", p)
				}
			}
			if prev != nil && (g.Term < prev.Term || g.Term == prev.Term && g.Rowid <= prev.Rowid) {
				t.Fatalf("entry %+v after %+v", g, *prev)
			}
			prev = &g
			return nil
		})
		if err != nil && !typed(err) {
			t.Fatalf("untyped error %v", err)
		}
		if bud.used != 0 {
			t.Fatalf("%d bytes still charged", bud.used)
		}
	})
}
