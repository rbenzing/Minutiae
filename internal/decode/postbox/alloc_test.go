package postbox

import (
	"errors"
	"runtime"
	"testing"
)

// Design section 7 and section 14: a declared length or count never drives an allocation, and
// the check materialises nothing (plan P5). A 64-byte value declaring a 2^30-byte string, a
// 64-byte value declaring a 100,000-element array and a value of 4,096 fields: ReadRoot
// allocates less than 4 KiB for each.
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
}
