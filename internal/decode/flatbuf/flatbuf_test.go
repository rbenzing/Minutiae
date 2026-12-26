package flatbuf_test

import (
	"encoding/binary"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/flatbuf"
)

// sample is a buffer whose root has 0 = "hi", 1 absent, 2 = int32 -5, 3 = two tables that each have 0 = "x".
func sample() []byte {
	b := make([]byte, 68)
	u16 := func(at int, vs ...uint16) {
		for i, v := range vs {
			binary.LittleEndian.PutUint16(b[at+2*i:], v)
		}
	}
	u32 := func(at int, v uint32) { binary.LittleEndian.PutUint32(b[at:], v) }
	u32(0, 16)                  // the root is at 16
	u16(4, 12, 16, 4, 0, 8, 12) // its fields: size of this list, size of the table, then the places of the fields
	u32(16, 12)                 // the list of fields is 12 before
	u32(20, 12)                 // field 0: at 32
	u32(24, 0xFFFFFFFB)         // field 2
	u32(28, 12)                 // field 3: at 40
	u32(32, 2)                  // the text
	copy(b[36:], "hi")          //
	u32(40, 2)                  // two tables
	u32(44, 16)                 // at 60
	u32(48, 12)                 // the same one
	u16(52, 6, 8, 4)            //
	u32(60, 8)                  //
	u32(64, 0xFFFFFFFF)         // leads out of the buffer
	b = append(b, 1, 0, 0, 0)   // at 68: a text
	b = append(b, 'x', 0, 0, 0) //
	binary.LittleEndian.PutUint32(b[64:], 4)
	return b
}

func TestFieldsOfATable(t *testing.T) {
	r := flatbuf.New(sample())
	root, ok := r.Root()
	if !ok {
		t.Fatal("refused")
	}
	if s, ok := r.Bytes(root, 0); string(s) != "hi" || !ok {
		t.Errorf("text %q %v", s, ok)
	}
	if _, ok := r.Bytes(root, 1); ok {
		t.Error("an absent field is there")
	}
	if _, ok := r.Bytes(root, 40); ok {
		t.Error("a field past the list is there")
	}
	if v, ok := r.Int(root, 2, 4); v != -5 || !ok {
		t.Errorf("number %d %v", v, ok)
	}
	n := 0
	for sub := range r.Tables(root, 3) {
		if s, _ := r.Bytes(sub, 0); string(s) == "x" {
			n++
		}
	}
	if n != 2 || r.Damaged {
		t.Errorf("%d tables, damaged %v", n, r.Damaged)
	}
}

// An offset or a length that leads out of the buffer is damage, never absence, and never a panic.
func TestEveryOffsetIsChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		at    int
		v     uint32
		field func(r *flatbuf.Reader, t flatbuf.Table)
	}{
		"text offset": {20, 1 << 30, func(r *flatbuf.Reader, t flatbuf.Table) { r.Bytes(t, 0) }},
		"text length": {32, 1 << 31, func(r *flatbuf.Reader, t flatbuf.Table) { r.Bytes(t, 0) }},
		"list length": {40, 1 << 20, func(r *flatbuf.Reader, t flatbuf.Table) { r.Tables(t, 3)(func(flatbuf.Table) bool { return true }) }},
		"table":       {44, 1 << 20, func(r *flatbuf.Reader, t flatbuf.Table) { r.Tables(t, 3)(func(flatbuf.Table) bool { return true }) }},
	} {
		b := sample()
		binary.LittleEndian.PutUint32(b[tc.at:], tc.v)
		r := flatbuf.New(b)
		root, ok := r.Root()
		if !ok {
			t.Fatalf("%s: no root", name)
		}
		if tc.field(r, root); !r.Damaged {
			t.Errorf("%s: not damaged", name)
		}
	}
	for _, b := range [][]byte{nil, {1, 2}, make([]byte, 64), []byte("\xff\xff\xff\xff\xff\xff\xff\xff"), sample()[:20]} {
		r := flatbuf.New(b)
		if _, ok := r.Root(); ok || !r.Damaged {
			t.Errorf("%x: a root", b)
		}
	}
}

func FuzzReader(f *testing.F) {
	f.Add(sample())
	f.Fuzz(func(t *testing.T, b []byte) {
		r := flatbuf.New(b)
		root, _ := r.Root()
		seen := 0
		for i := range 20 {
			for _, n := range []int{1, 4, 8} {
				r.Int(root, i, n)
			}
			if s, _ := r.Bytes(root, i); len(s) > len(b) {
				t.Fatal("more bytes than the buffer")
			}
			for sub := range r.Tables(root, i) {
				seen++
				r.Bytes(sub, 0)
			}
		}
		if seen > 20*len(b) {
			t.Fatalf("%d tables", seen)
		}
	})
}
