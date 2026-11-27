package postbox

import (
	"runtime"
	"testing"
)

// liveFactor is the documented gap between the budget charge and the live heap of what Find
// and Elem return (as decode/tl's liveFactor, docs/limitations/parsers.md, Decoders): the charge
// covers each Field at FieldOverhead and its path, while the Field's size above FieldOverhead
// (152 bytes on 64-bit) and the allocator's size classes for the paths stay uncharged. Measured
// 1.22 times (50,402,464 live bytes for a 41,367,063-byte charge, 300,003 fields).
const liveFactor = 1.25

// Ruling B10 (plan P5): each returned Field charges FieldOverhead and its path's length, the
// live heap of 300,003 materialised fields is at most liveFactor times the charge, Release frees
// exactly what was charged, and a refusing budget is ErrNoBudget from Find and Elem.
func TestPostboxBudgetCoversLiveHeap(t *testing.T) {
	ints := make([]int32, MaxElements)
	objs := make([]*enc, MaxElements)
	strs := make([]string, MaxElements)
	for i := range objs {
		objs[i] = fields()
		strs[i] = "s"
	}
	v := fields().i32s("a", ints...).objs("b", 7, objs...).strs("c", strs...).root(1)
	bud := open()
	val, root := read(t, v, Opts{Budget: bud})
	if bud.held != 0 || val.Charged() != 0 {
		t.Fatalf("ReadRoot charged %d (%d)", bud.held, val.Charged())
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	out := make([]Field, 0, 3+3*MaxElements)
	var want int64
	for _, k := range []string{"a", "b", "c"} {
		f := find(t, root, k)
		out = append(out, f)
		want += FieldOverhead + int64(len(f.Path))
		for i := range f.Count {
			e, err := f.Elem(i)
			if err != nil {
				t.Fatalf("%s Elem(%d): %v", k, i, err)
			}
			out = append(out, e)
			want += FieldOverhead + int64(len(e.Path))
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	live := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	if len(out) != 3+3*MaxElements {
		t.Fatalf("%d fields", len(out))
	}
	if val.Charged() != want || bud.held != want {
		t.Errorf("Charged %d, budget holds %d; want %d", val.Charged(), bud.held, want)
	}
	if float64(live) > liveFactor*float64(want) {
		t.Errorf("live heap %d bytes > %.2f x charge %d (%.2fx)", live, liveFactor, want, float64(live)/float64(want))
	}
	t.Logf("live %d bytes, charged %d (%.2fx)", live, want, float64(live)/float64(want))
	runtime.KeepAlive(out)

	val.Release()
	if bud.held != 0 || val.Charged() != 0 {
		t.Errorf("after Release the budget holds %d, Charged %d", bud.held, val.Charged())
	}

	// A refusing budget: Find and Elem fail with ErrNoBudget at the field and charge nothing.
	refuse := &testBudget{}
	val, root = read(t, fields().i32s("a", 1).root(1), Opts{Budget: refuse})
	refuse.refuse = true
	_, st, err := root.Find("a")
	wantErr(t, "refused Find", err, ErrNoBudget, rootHdr, "_.a")
	if st != Undecided {
		t.Errorf("refused Find: %v, want Undecided", st)
	}
	refuse.refuse = false
	f := find(t, root, "a")
	refuse.refuse = true
	_, err = f.Elem(0)
	wantErr(t, "refused Elem", err, ErrNoBudget, rootHdr+7, "_.a[0]")
	if val.Charged() != FieldOverhead+int64(len("_.a")) || refuse.held != val.Charged() {
		t.Errorf("refusals charged: %d held %d", val.Charged(), refuse.held)
	}
}
