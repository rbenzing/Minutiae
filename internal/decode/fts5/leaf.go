package fts5

import (
	"encoding/binary"
	"math"
)

// maxField is the largest value of a field the engine reads as a 32-bit varint
// (sqlite3Fts5GetVarint32, a copy of the core routine, sqlite3.c:274228-274232): structure
// counts, segment ids and pages, term and prefix sizes, poslist sizes and footer deltas. A
// larger value is ErrVarint. Poslist columns and positions are bounded by their own rules
// (Opts.Columns, maxOffset), as the oracle bounds them.
const maxField = math.MaxInt32

// maxOffset is the largest token offset: a position keeps the offset in its low 31 bits
// (sqlite3.c:257075-257091; the oracle's MAX_OFFSET).
const maxOffset = 1<<31 - 1

// posSize is what one Pos charges to the budget: two ints on a 64-bit host.
const posSize = 16

// varint reads SQLite's varint at b[i:end] (sqlite3.c:274228-274232, :274494-274502): up to eight
// bytes of 7 bits with the high bit set to continue, then a ninth byte of 8 bits. ok is false
// when the varint does not end before end.
func varint(b []byte, i, end int) (v uint64, next int, ok bool) {
	for k := range 8 {
		if i+k >= end {
			return 0, i, false
		}
		c := b[i+k]
		v = v<<7 | uint64(c&0x7f)
		if c < 0x80 {
			return v, i + k + 1, true
		}
	}
	if i+8 >= end {
		return 0, i, false
	}
	return v<<8 | uint64(b[i+8]), i + 9, true
}

// reader reads varints of one record, every failure an *Error naming the record and the offset
// where the varint began.
type reader struct {
	b     []byte
	rowid int64
}

func (r reader) u64(i, end int, path string) (uint64, int, error) {
	v, next, ok := varint(r.b, i, end)
	if !ok {
		return 0, i, fail(ErrTruncated, r.rowid, i, path)
	}
	return v, next, nil
}

// u32 reads a varint of a 32-bit field: a value above maxField is ErrVarint.
func (r reader) u32(i, end int, path string) (int, int, error) {
	v, next, err := r.u64(i, end, path)
	if err != nil {
		return 0, i, err
	}
	if v > maxField {
		return 0, i, fail(ErrVarint, r.rowid, i, path)
	}
	return int(v), next, nil
}

// count reads a 32-bit field bounded by limit: a larger value is ErrCount.
func (r reader) count(i, end, limit int, path string) (int, int, error) {
	v, next, err := r.u32(i, end, path)
	if err != nil {
		return 0, i, err
	}
	if v > limit {
		return 0, i, fail(ErrCount, r.rowid, i, path)
	}
	return v, next, nil
}

// layout is the checked header and footer of one leaf (sqlite3.c:257093-257110).
type layout struct {
	firstRowid int // offset of the page's first rowid when it precedes the first term, else 0
	sz         int // offset of the footer: the page data is b[4:sz]
	firstTerm  int // offset of the first term on the page, sz when none
}

// checkLayout checks a leaf's header and footer before any entry is read: two big-endian u16
// (the first-rowid offset, the footer offset szLeaf), then from szLeaf to the end of the blob
// one varint per term on the page, the first the term's offset and each next one the delta from
// the previous (fts5.leaf.header, fts5.leaf.footer). Every term offset must lie in [4, szLeaf)
// and increase; a first-rowid offset must lie in [4, szLeaf) before the first term. The bound is
// the blob's own length: a merged leaf may pass pgsz (sqlite3.c:261511-261539).
func checkLayout(b []byte, rowid int64) (layout, error) {
	if len(b) < 4 {
		return layout{}, fail(ErrTruncated, rowid, 0, "page header")
	}
	l := layout{firstRowid: int(binary.BigEndian.Uint16(b)), sz: int(binary.BigEndian.Uint16(b[2:]))}
	if l.sz < 4 || l.sz > len(b) {
		return layout{}, fail(ErrFooter, rowid, 2, "page header: the footer offset")
	}
	l.firstTerm = l.sz
	r := reader{b: b, rowid: rowid}
	off := 0
	for i, n := l.sz, 0; i < len(b); n++ {
		at := i
		d, next, err := r.u32(i, len(b), "page footer")
		if err != nil {
			return layout{}, err
		}
		off += d
		if n > 0 && d == 0 || off < 4 || off >= l.sz {
			return layout{}, fail(ErrFooter, rowid, at, "page footer: a term offset")
		}
		if n == 0 {
			l.firstTerm = off
		}
		i = next
	}
	if l.firstRowid != 0 && (l.firstRowid < 4 || l.firstRowid >= l.firstTerm) {
		return layout{}, fail(ErrFooter, rowid, 0, "page header: the first rowid offset")
	}
	return l, nil
}

// posDec decodes a detail=full poslist body fed in chunks, so that a poslist cut across leaves
// is decoded where it lies, a varint split between two leaves included (fts5.poslist.layout,
// sqlite3.c:257075-257091): a position is stored as its delta from the previous one in the
// column plus 2; 1 is a column marker followed by the column's varint; column 0 has no marker.
// Columns must increase (the first marker may not name column 0, which needs none), each marker
// must be followed by a position, and no varint is 0.
type posDec struct {
	acc     uint64 // the varint being read
	vn      int    // its bytes so far
	vat     int    // the offset where it began
	vleaf   int64  // and its leaf
	col     int
	prev    int64
	need    bool // a column marker with no position yet
	wantCol bool // a marker read, its column varint not yet
}

func (d *posDec) reset() { *d = posDec{} }
