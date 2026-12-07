package postbox

import (
	"errors"
	"runtime"
	"testing"
)

// Design section 7 and section 14: a declared length or count never drives an allocation, and
// the check materialises nothing (plan P5). A 64-byte value declaring a 2^30-byte string, a
// 64-byte value declaring a 100,000-element array and a value of 4,096 fields: ReadRoot
// allocates less than 4 KiB for each. A 64-byte t14 value declaring 2^31-1 read states and a
// 64-byte t6 value declaring a 2^30-byte object allocate less than 4 KiB too (plan 4I6b Task 3).
func TestPostboxNeverAllocatesFromDeclaredSize(t *testing.T) {
	pad := make([]byte, 64)
	strBomb := fields().raw("s", TString, le32(1<<30)).root(1)
	strBomb = append(strBomb, pad[:64-len(strBomb)]...)
	arrBomb := fields().raw("a", TObjectArray, le32(MaxElements)).root(1)
	arrBomb = append(arrBomb, pad[:64-len(arrBomb)]...)
	many := fields()
	for range MaxFields {
		many.i32("k", 1)
	}
	wide := many.root(1)
	o := opts()
	cases := []struct {
		name string
		v    []byte
		want error
	}{
		{"string 2^30", strBomb, ErrTruncated},
		{"array 100,000", arrBomb, ErrCount},
		{"4,096 fields", wide, nil},
	}
	for _, c := range cases {
		if len(c.v) != 64 && c.want != nil {
			t.Fatalf("%s: %d bytes, want 64", c.name, len(c.v))
		}
		run := func() {
			_, _, err := ReadRoot(c.v, o)
			if !errors.Is(err, c.want) {
				t.Fatalf("%s: %v, want %v", c.name, err, c.want)
			}
		}
		const n = 100
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for range n {
			run()
		}
		runtime.ReadMemStats(&after)
		if per := (after.TotalAlloc - before.TotalAlloc) / n; per >= 4<<10 {
			t.Errorf("%s: ReadRoot allocated %d bytes per run, want < 4 KiB", c.name, per)
		}
		if allocs := testing.AllocsPerRun(n, run); allocs > 8 {
			t.Errorf("%s: ReadRoot allocated %v times per run, want <= 8", c.name, allocs)
		}
	}
	t14 := cat(le32(0x7fffffff), make([]byte, 60))
	t6 := cat([]byte{0}, le32(1<<30), make([]byte, 59))
	if len(t14) != 64 || len(t6) != 64 {
		t.Fatalf("t14 %d bytes, t6 %d bytes, want 64", len(t14), len(t6))
	}
	others := []struct {
		name string
		run  func() error
		want error
	}{
		{"t14 2^31-1 states", func() error { _, err := ReadPeerReadStates(t14, o); return err }, ErrCount},
		{"t6 2^30 object", func() error { _, err := ReadMediaEntry(t6); return err }, ErrTruncated},
	}
	for _, c := range others {
		run := func() {
			if err := c.run(); !errors.Is(err, c.want) {
				t.Fatalf("%s: %v, want %v", c.name, err, c.want)
			}
		}
		const n = 100
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for range n {
			run()
		}
		runtime.ReadMemStats(&after)
		if per := (after.TotalAlloc - before.TotalAlloc) / n; per >= 4<<10 {
			t.Errorf("%s: allocated %d bytes per run, want < 4 KiB", c.name, per)
		}
	}
}

// TestPostboxIndexReadersNeverAllocate (plan 4I6c Task 7): both t4 readers allocate nothing.
func TestPostboxIndexReadersNeverAllocate(t *testing.T) {
	k, v := indexKeyBytes(1, 0, 42), []byte{2, 0x10, 0x27, 0, 0, 1, 2}
	if n := testing.AllocsPerRun(100, func() { _, _ = ParseIndexKey(k) }); n != 0 {
		t.Errorf("ParseIndexKey allocs = %v", n)
	}
	if n := testing.AllocsPerRun(100, func() { _, _ = ReadIndexEntry(v) }); n != 0 {
		t.Errorf("ReadIndexEntry allocs = %v", n)
	}
}
