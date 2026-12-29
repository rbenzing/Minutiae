package hostdriver

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// peWith builds the least of a 64-bit program that has this certificate table at its end.
func peWith(table []byte) []byte {
	b := make([]byte, 512)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 64)
	copy(b[64:], "PE\x00\x00")
	opt := b[64+24:]
	binary.LittleEndian.PutUint16(opt, 0x20b)
	binary.LittleEndian.PutUint32(opt[108:], 16)
	if table != nil {
		binary.LittleEndian.PutUint32(opt[144:], 512)
		binary.LittleEndian.PutUint32(opt[148:], uint32(len(table)))
	}
	return append(b, table...)
}

func cert(declared int, blob ...byte) []byte {
	b := make([]byte, 8, 8+len(blob))
	binary.LittleEndian.PutUint32(b, uint32(declared))
	return append(b, blob...)
}

func TestUncovered(t *testing.T) {
	der := []byte{0x30, 0x06, 1, 2, 3, 4, 5, 6}
	for _, tc := range []struct {
		name  string
		b     []byte
		table bool
		extra bool
	}{
		{"not a program", []byte("text"), false, false},
		{"empty", nil, false, false},
		{"no table", peWith(nil), false, false},
		{"signature only", peWith(cert(16, der...)), true, false},
		{"zeros after it", peWith(cert(24, append(bytes.Clone(der), make([]byte, 8)...)...)), true, false},
		{"data after it", peWith(cert(24, append(bytes.Clone(der), []byte("PAYLOAD!")...)...)), true, true},
		{"one byte after it", peWith(cert(24, append(bytes.Clone(der), 0, 0, 0, 0, 0, 0, 0, 1)...)), true, true},
		{"two signatures", peWith(append(cert(16, der...), cert(16, der...)...)), true, false},
		{"not a signature", peWith(cert(16, []byte("PAYLOAD!")...)), true, true},
		{"length of an entry too large", peWith(cert(1<<31, der...)), true, true},
		{"length of an entry zero", peWith(cert(0, der...)), true, true},
		{"length of the signature too large", peWith(cert(16, 0x30, 0x7f, 1, 2, 3, 4, 5, 6)), true, true},
		{"cut table", peWith(cert(16, der...))[:520], true, true},
	} {
		table, extra := uncovered(bytes.NewReader(tc.b), int64(len(tc.b)))
		if table != tc.table || extra != tc.extra {
			t.Errorf("%s: table %v extra %v, want %v %v", tc.name, table, extra, tc.table, tc.extra)
		}
	}
}

func FuzzUncovered(f *testing.F) {
	f.Add(peWith(cert(16, 0x30, 0x06, 1, 2, 3, 4, 5, 6)))
	f.Fuzz(func(_ *testing.T, b []byte) { uncovered(bytes.NewReader(b), int64(len(b))) })
}

func TestTextOfADeviceIsAlwaysText(t *testing.T) {
	d := Driver{Name: "Phone\xed\xa0\x80", Instance: "I", Problems: []string{"p"}}
	d.clean()
	if d.Name != "Phone\uFFFD\uFFFD\uFFFD" && d.Name != "Phone\uFFFD" || len(d.Problems) != 2 {
		t.Errorf("driver = %+v", d)
	}
	ok := Driver{Name: "Telefon ü", Instance: "I"}
	ok.clean()
	if ok.Name != "Telefon ü" || len(ok.Problems) != 0 {
		t.Errorf("driver = %+v", ok)
	}
}
