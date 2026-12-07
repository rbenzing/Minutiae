package fts5

import (
	"context"
	"errors"
	"testing"
)

// Design 6.1 ("No allocation from a declared size"): a leaf declaring a 2^30-byte poslist and a
// structure declaring 2000 levels in 8 bytes are typed errors, read with a small fixed number of
// allocations.
func TestFTS5NeverAllocatesFromDeclaredSize(t *testing.T) {
	// poslist size field 2^31-1: 2^30-1 bytes and the delete flag, on the segment's only leaf
	bomb := page(0, cat(hx("02"), []byte("0x"), hx("01"), pv(1<<31-1), hx("02 03")), 4)
	pages := pagesOf(map[int64][]byte{LeafRowid(1, 1): bomb})
	b := &testBudget{}
	o := Opts{Columns: 4, Budget: b}
	leafRun := func() {
		_, err := ReadSegment(context.Background(), Segment{1, 1, 1}, pages, o, func(Entry) error { return nil })
		if !errors.Is(err, ErrTruncated) {
			t.Fatalf("2^30-byte poslist: %v, want ErrTruncated", err)
		}
	}
	levels := structureOf(7, 2000, 0, 0)
	if len(levels) != 8 {
		t.Fatalf("the level bomb is %d bytes, want 8", len(levels))
	}
	structRun := func() {
		if _, err := ParseStructure(levels); !errors.Is(err, ErrTruncated) {
			t.Fatalf("2000 levels in 8 bytes: %v, want ErrTruncated", err)
		}
	}
	const bound = 12
	for name, run := range map[string]func(){"leaf": leafRun, "structure": structRun} {
		pages.calls = pages.calls[:0]
		if n := testing.AllocsPerRun(100, run); n > bound {
			t.Errorf("%s: %v allocations per run, want at most %d", name, n, bound)
		}
	}
	if b.used != 0 {
		t.Errorf("%d budget bytes still charged", b.used)
	}
	// the budget charged for the bomb is the bytes read, never the declared size
	peak := &peakBudget{}
	_, _ = ReadSegment(context.Background(), Segment{1, 1, 1}, pages, Opts{Columns: 4, Budget: peak}, func(Entry) error { return nil })
	if peak.peak > 1<<10 {
		t.Errorf("the 2^30-byte poslist charged %d bytes at its peak", peak.peak)
	}
}

type peakBudget struct{ used, peak int64 }

func (b *peakBudget) Alloc(n int64) error {
	b.used += n
	b.peak = max(b.peak, b.used)
	return nil
}

func (b *peakBudget) Free(n int64) { b.used -= n }

// Task 5 review M6 (ruling T5b): a valid structure record builds no error path string: its
// allocations are its level slice and one segment slice per level.
func TestFTS5StructureBuildsNoPathWhenValid(t *testing.T) {
	const levels = 100
	v := []uint64{levels, levels, 0}
	for k := range levels {
		v = append(v, 0, 1, uint64(k+1), 1, 1)
	}
	b := structureOf(7, v...)
	n := testing.AllocsPerRun(20, func() {
		if _, err := ParseStructure(b); err != nil {
			t.Fatal(err)
		}
	})
	if n > levels+1 {
		t.Errorf("%v allocations for %d levels, want at most %d", n, levels, levels+1)
	}
}
