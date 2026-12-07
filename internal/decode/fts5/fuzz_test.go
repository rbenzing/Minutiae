package fts5

import (
	"context"
	"errors"
	"reflect"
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

// Design 6.7: any three one-page segments (two in level 0, one in level 1) resolve to an error and
// the zero Result, or to a residue every entry of which has positions, is an entry of its own
// segment and is superseded by an entry of the same (term, rowid) in a newer segment; every
// charge is the result's and Release frees it.
func FuzzFTS5Resolve(f *testing.F) {
	f.Add(one, markers, twoA)
	f.Add(markers, one, one)
	f.Add(one, one, one)
	f.Add(splitA, bareA, splitC)
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		// age order, newest first: segment 2, segment 1 (level 0), segment 3 (level 1)
		st := Structure{Levels: []Level{{Segments: []Segment{{1, 1, 1}, {2, 1, 1}}}, {Segments: []Segment{{3, 1, 1}}}}}
		age := map[uint32]int{2: 0, 1: 1, 3: 2}
		rank := map[uint32]int{2: 0, 1: 1, 3: 0}
		rows := map[int64][]byte{leaf(1, 1): a, leaf(2, 1): b, leaf(3, 1): c}
		bud := &testBudget{}
		o := Opts{Columns: 4, Budget: bud, StepLimit: 1 << 16}
		res, err := Resolve(context.Background(), st, pagesOf(rows), o)
		if err != nil {
			if !typed(err) {
				t.Fatalf("untyped error %v", err)
			}
			if !reflect.DeepEqual(res, Result{}) || bud.used != 0 {
				t.Fatalf("error %v with result %+v, %d bytes charged", err, res, bud.used)
			}
			return
		}
		type key struct {
			term  string
			rowid int64
		}
		entries := map[uint32]map[key]got{}
		for _, l := range st.Levels {
			for _, s := range l.Segments {
				g, _, err := readAll(t, s, pagesOf(rows), Opts{StepLimit: 1 << 16})
				if err != nil {
					t.Fatalf("segment %d reads alone with %v, yet resolved", s.ID, err)
				}
				entries[s.ID] = map[key]got{}
				for _, e := range g {
					entries[s.ID][key{e.Term, e.Rowid}] = e
				}
			}
		}
		for _, v := range res.Residue {
			if v.AgeRank != rank[v.Segment] || v.Level != map[bool]int{true: 1, false: 0}[v.Segment == 3] {
				t.Fatalf("version %+v: level or age rank", v)
			}
			for _, e := range v.Entries {
				k := key{string(e.Term), e.Rowid}
				if own, ok := entries[v.Segment][k]; !ok || len(e.Pos) == 0 || e.Rowid != v.Rowid || !reflect.DeepEqual(own, copyEntry(e)) {
					t.Fatalf("version %+v entry %+v is not a positioned entry of its segment", v, copyEntry(e))
				}
				newer := false
				for id, es := range entries {
					if _, ok := es[k]; ok && age[id] < age[v.Segment] {
						newer = true
					}
				}
				if !newer {
					t.Fatalf("version %+v entry %+v has no newer entry of its key", v, copyEntry(e))
				}
			}
		}
		if bud.used != res.Charged() {
			t.Fatalf("the budget holds %d, the result %d", bud.used, res.Charged())
		}
		res.Release(bud)
		if bud.used != 0 {
			t.Fatalf("%d bytes charged after Release", bud.used)
		}
	})
}
