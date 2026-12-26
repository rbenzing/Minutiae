package protomsg_test

import (
	"bytes"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/protomsg"
)

// all has a field of each wire type: 1 = 300, 2 = "h\xff", which is no message, 3 = fixed64 1, 4 = fixed32 2, 5 = {1: 7}, 5 = {1: 8}, 1 = -1.
func all() []byte {
	return []byte("\x08\xac\x02\x12\x02h\xff\x19\x01\x00\x00\x00\x00\x00\x00\x00\x25\x02\x00\x00\x00\x2a\x02\x08\x07\x2a\x02\x08\x08\x08\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01")
}

func TestFieldsOfEveryWireType(t *testing.T) {
	m, ok := protomsg.Read(all())
	if !ok {
		t.Fatal("refused")
	}
	var nums []uint64
	var wires []byte
	for f := range m.Fields {
		nums, wires = append(nums, f.Num), append(wires, f.Wire)
	}
	if len(nums) != 7 || !bytes.Equal(wires, []byte{0, 2, 1, 5, 2, 2, 0}) {
		t.Errorf("fields %v, wire types %v", nums, wires)
	}
	var r protomsg.Reader
	if v, ok := r.Int(m, 1); v != -1 || !ok {
		t.Errorf("the last number counts: %d %v", v, ok)
	}
	if b, ok := r.Bytes(m, 2); string(b) != "h\xff" || !ok {
		t.Errorf("%q %v", b, ok)
	}
	if v, ok := r.Int(r.Sub(m, 5), 1); v != 8 || !ok {
		t.Errorf("sub message: %d %v", v, ok)
	}
	var got []int64
	for s := range r.Subs(m, 5) {
		v, _ := r.Int(s, 1)
		got = append(got, v)
	}
	if len(got) != 2 || got[0] != 7 || r.Damaged {
		t.Errorf("%v, damaged %v", got, r.Damaged)
	}
}

func TestReadRefusesWhatIsNoMessage(t *testing.T) {
	for name, s := range map[string]string{
		"field 0": "\x00\x01", "no value": "\x08", "endless number": "\x08\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01", "longer than there is": "\x12\x05hi",
		"a group": "\x0b\x0c", "short fixed64": "\x09\x01", "short fixed32": "\x0d\x01", "damage after a field": "\x08\x01\x12\x7f",
		"huge length": "\x12\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01",
	} {
		if m, ok := protomsg.Read([]byte(s)); ok || !m.Empty() {
			t.Errorf("%s: read", name)
		}
	}
}

// Absent is not damaged, and damaged is not absent.
func TestReaderTellsAbsentFromDamaged(t *testing.T) {
	m, _ := protomsg.Read(all())
	var r protomsg.Reader
	if _, ok := r.Bytes(m, 9); ok || !r.Sub(m, 9, 1).Empty() || r.Damaged {
		t.Error("an absent field is damage")
	}
	for name, f := range map[string]func(r *protomsg.Reader){
		"a number where bytes are expected": func(r *protomsg.Reader) { r.Bytes(m, 1) },
		"bytes where a number is expected":  func(r *protomsg.Reader) { r.Int(m, 2) },
		"no message":                        func(r *protomsg.Reader) { r.Sub(m, 2) },
		"one of several":                    func(r *protomsg.Reader) { r.Subs(m, 2)(func(protomsg.Message) bool { return true }) },
		"a list of numbers":                 func(r *protomsg.Reader) { r.Subs(m, 1)(func(protomsg.Message) bool { return true }) },
	} {
		var r protomsg.Reader
		if f(&r); !r.Damaged {
			t.Errorf("%s: not damaged", name)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add(all())
	f.Add([]byte("\x12\x7f"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, ok := protomsg.Read(b)
		n := 0
		var r protomsg.Reader
		for x := range m.Fields {
			n++
			if x.Num == 0 || len(x.Data) > len(b) {
				t.Fatalf("field %+v", x)
			}
			r.Sub(m, x.Num, 1)
		}
		if ok != (n > 0) && len(b) > 0 {
			t.Fatalf("read %v with %d fields", ok, n)
		}
	})
}
