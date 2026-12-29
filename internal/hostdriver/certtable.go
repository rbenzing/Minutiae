package hostdriver

import (
	"encoding/binary"
	"io"
)

// uncovered looks into the table of a Windows program that holds its signatures, which no signature covers. table says
// whether there is one; extra whether it holds anything but signatures and the zeros that fill them up. A table that
// cannot be followed is extra. Data hidden inside the signature structure itself is not found.
func uncovered(r io.ReaderAt, size int64) (table, extra bool) {
	at := func(off int64, n int) []byte {
		b := make([]byte, n)
		if off < 0 || off > size-int64(n) {
			return nil
		}
		if _, err := r.ReadAt(b, off); err != nil && err != io.EOF {
			return nil
		}
		return b
	}
	dos := at(0, 64)
	if dos == nil || string(dos[:2]) != "MZ" {
		return false, false
	}
	pe := int64(binary.LittleEndian.Uint32(dos[0x3c:]))
	head := at(pe, 26)
	if head == nil || string(head[:4]) != "PE\x00\x00" {
		return false, false
	}
	dirs := pe + 24 + 96 // the list of tables of a 32-bit program
	if binary.LittleEndian.Uint16(head[24:]) == 0x20b {
		dirs += 16
	}
	count, entry := at(dirs-4, 4), at(dirs+4*8, 8)
	if count == nil || entry == nil || binary.LittleEndian.Uint32(count) < 5 {
		return false, false
	}
	off, left := int64(binary.LittleEndian.Uint32(entry)), int64(binary.LittleEndian.Uint32(entry[4:]))
	if off == 0 || left == 0 {
		return false, false
	}
	if off+left > size {
		return true, true
	}
	for left > 0 {
		h := at(off, 8)
		if left < 8 || h == nil {
			return true, true
		}
		n := int64(binary.LittleEndian.Uint32(h))
		if n < 8 || n > left {
			return true, true
		}
		sig := derSize(at(off+8, int(min(n-8, 6))))
		if sig <= 0 || sig > n-8 || !zeros(r, off+8+sig, n-8-sig) {
			return true, true
		}
		next := min((n+7)&^7, left)
		if !zeros(r, off+n, next-n) {
			return true, true
		}
		off, left = off+next, left-next
	}
	return true, false
}

// derSize is the size of the DER sequence that starts with b, or -1.
func derSize(b []byte) int64 {
	if len(b) < 2 || b[0] != 0x30 {
		return -1
	}
	if b[1] < 0x80 {
		return 2 + int64(b[1])
	}
	k := int(b[1] & 0x7f)
	if k == 0 || k > 4 || len(b) < 2+k {
		return -1
	}
	var n int64
	for _, c := range b[2 : 2+k] {
		n = n<<8 | int64(c)
	}
	return int64(2+k) + n
}

func zeros(r io.ReaderAt, off, n int64) bool {
	buf := make([]byte, 4096)
	for n > 0 {
		b := buf[:min(n, int64(len(buf)))]
		if _, err := io.ReadFull(io.NewSectionReader(r, off, int64(len(b))), b); err != nil {
			return false
		}
		for _, c := range b {
			if c != 0 {
				return false
			}
		}
		off, n = off+int64(len(b)), n-int64(len(b))
	}
	return true
}
