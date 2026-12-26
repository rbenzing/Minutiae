// Package flatbuf reads FlatBuffers without their schema, along fixed field numbers. It works on a byte slice, returns
// sub-slices and never allocates from a stored length. Every offset is checked before it is followed.
package flatbuf

import "encoding/binary"

// Reader reads one buffer. A field that a table does not have is absent; one that leads out of the buffer sets Damaged.
type Reader struct {
	b       []byte
	Damaged bool
}

// Table is a table of a buffer. The zero Table has no field.
type Table struct {
	pos, vt, fields int // where it and its list of fields begin, and how many the list has
	size            int // bytes of the table itself
}

// New reads b.
func New(b []byte) *Reader { return &Reader{b: b} }

func (r *Reader) u16(at int) int { return int(binary.LittleEndian.Uint16(r.b[at:])) }

// has says that n bytes lie at at.
func (r *Reader) has(at, n int) bool { return at >= 0 && n >= 0 && at <= len(r.b) && n <= len(r.b)-at }

// follow is the place the offset at at leads to.
func (r *Reader) follow(at int) (int, bool) {
	if !r.has(at, 4) {
		return 0, false
	}
	off := int64(binary.LittleEndian.Uint32(r.b[at:]))
	if off == 0 || off > int64(len(r.b)-at) {
		return 0, false
	}
	return at + int(off), true
}

// table reads the head of the table at pos.
func (r *Reader) table(pos int) (Table, bool) {
	if !r.has(pos, 4) {
		return Table{}, false
	}
	vt := int64(pos) - int64(int32(binary.LittleEndian.Uint32(r.b[pos:]))) //nolint:gosec // the offset is signed
	if vt < 0 || vt > int64(len(r.b)) || !r.has(int(vt), 4) {
		return Table{}, false
	}
	n, size := r.u16(int(vt)), r.u16(int(vt)+2)
	if n < 4 || n%2 != 0 || size < 4 || !r.has(int(vt), n) || !r.has(pos, size) {
		return Table{}, false
	}
	return Table{pos: pos, vt: int(vt), fields: n/2 - 2, size: size}, true
}

// Root is the table the buffer begins with; ok is false when b is no FlatBuffer.
func (r *Reader) Root() (t Table, ok bool) {
	pos, ok := r.follow(0)
	if ok {
		t, ok = r.table(pos)
	}
	r.Damaged = r.Damaged || !ok
	return t, ok
}

// field is the place of field i with n bytes; ok is false when the table does not have it.
func (r *Reader) field(t Table, i, n int) (at int, ok bool) {
	if i < 0 || i >= t.fields {
		return 0, false
	}
	off := r.u16(t.vt + 4 + 2*i)
	if off == 0 {
		return 0, false
	}
	if off < 4 || off+n > t.size {
		r.Damaged = true
		return 0, false
	}
	return t.pos + off, true
}

// Int is a number of n bytes, 1, 4 or 8, as a signed one. A table leaves out a number that has its default value.
func (r *Reader) Int(t Table, i, n int) (v int64, ok bool) {
	at, ok := r.field(t, i, n)
	if !ok {
		return 0, false
	}
	switch n {
	case 1:
		return int64(int8(r.b[at])), true //nolint:gosec // two's complement
	case 4:
		return int64(int32(binary.LittleEndian.Uint32(r.b[at:]))), true //nolint:gosec // two's complement
	case 8:
		return int64(binary.LittleEndian.Uint64(r.b[at:])), true //nolint:gosec // two's complement
	}
	return 0, false
}

// vector is the place and length of a vector with elements of size bytes.
func (r *Reader) vector(t Table, i, size int) (at, n int, ok bool) {
	f, ok := r.field(t, i, 4)
	if !ok {
		return 0, 0, false
	}
	at, ok = r.follow(f)
	if !ok || !r.has(at, 4) {
		r.Damaged = true
		return 0, 0, false
	}
	count := int64(binary.LittleEndian.Uint32(r.b[at:]))
	at += 4
	if count > int64((len(r.b)-at)/size) {
		r.Damaged = true
		return 0, 0, false
	}
	return at, int(count), true
}

// Bytes are the bytes of a text or a vector of bytes; ok is false when the table does not have it.
func (r *Reader) Bytes(t Table, i int) ([]byte, bool) {
	at, n, ok := r.vector(t, i, 1)
	if !ok {
		return nil, false
	}
	return r.b[at : at+n : at+n], true
}

// Tables gives the tables of a vector.
func (r *Reader) Tables(t Table, i int) func(yield func(Table) bool) {
	return func(yield func(Table) bool) {
		at, n, ok := r.vector(t, i, 4)
		if !ok {
			return
		}
		for k := range n {
			pos, ok := r.follow(at + 4*k)
			var sub Table
			if ok {
				sub, ok = r.table(pos)
			}
			if !ok {
				r.Damaged = true
				continue
			}
			if !yield(sub) {
				return
			}
		}
	}
}
