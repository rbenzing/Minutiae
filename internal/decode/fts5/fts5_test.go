package fts5

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

// ---- builders (the writer's forms, used only to lay vectors out) ----------------------------

// pv is SQLite's varint (sqlite3.c:274228-274232): 7-bit groups high first, a ninth byte of 8 bits.
func pv(v uint64) []byte {
	if v > 0x00FFFFFFFFFFFFFF {
		out := []byte{byte(v)}
		v >>= 8
		for range 8 {
			out = append(out, byte(v&0x7f)|0x80)
			v >>= 7
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		return out
	}
	out := []byte{byte(v & 0x7f)}
	v >>= 7
	for v != 0 {
		out = append(out, byte(v&0x7f)|0x80)
		v >>= 7
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func hx(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// page lays out a leaf: the 4-byte header (first rowid offset, footer offset), the data and the
// footer of term offsets (the first absolute, then deltas).
func page(firstRowid int, data []byte, terms ...int) []byte {
	sz := 4 + len(data)
	out := binary.BigEndian.AppendUint16(nil, uint16(firstRowid))
	out = binary.BigEndian.AppendUint16(out, uint16(sz))
	out = append(out, data...)
	prev := 0
	for _, t := range terms {
		out = append(out, pv(uint64(t-prev))...)
		prev = t
	}
	return out
}

func mutate(b []byte, at int, v []byte) []byte {
	out := append([]byte(nil), b...)
	copy(out[at:], v)
	return out
}

// ---- page source and budget -----------------------------------------------------------------

type mapPages struct {
	m     map[int64][]byte
	calls []int64
}

func pagesOf(m map[int64][]byte) *mapPages { return &mapPages{m: m} }

func (p *mapPages) Leaf(_ context.Context, rowid int64) ([]byte, bool, error) {
	p.calls = append(p.calls, rowid)
	b, ok := p.m[rowid]
	return b, ok, nil
}

type testBudget struct{ used, limit int64 }

var errRefused = errors.New("test budget refused")

func (b *testBudget) Alloc(n int64) error {
	if b.limit > 0 && b.used+n > b.limit {
		return errRefused
	}
	b.used += n
	return nil
}

func (b *testBudget) Free(n int64) { b.used -= n }

// got is an Entry copied out of the callback (Term and Pos are valid only during it).
type got struct {
	Term   string
	Rowid  int64
	Delete bool
	Pos    []Pos
	Leaf   int64
	Offset int
}

func copyEntry(e Entry) got {
	return got{string(e.Term), e.Rowid, e.Delete, append([]Pos{}, e.Pos...), e.Leaf, e.Offset}
}

// readAll reads a segment with a fresh budget and checks that every charge is freed.
func readAll(t testing.TB, s Segment, p Pages, o Opts) ([]got, int64, error) {
	t.Helper()
	b := &testBudget{}
	if o.Budget == nil {
		o.Budget = b
	}
	if o.Columns == 0 {
		o.Columns = 4
	}
	var out []got
	steps, err := ReadSegment(context.Background(), s, p, o, func(e Entry) error {
		out = append(out, copyEntry(e))
		return nil
	})
	if b.used != 0 {
		t.Errorf("segment %v: %d budget bytes still charged after ReadSegment", s, b.used)
	}
	return out, steps, err
}

// ---- hand vectors (the same layouts as tools/fixtures/fts5_oracle.py's vectors) -------------

// one leaf: term "0ab" (rowid 3: col 0 off 0, col 2 offs 1 and 4; rowid 5 a delete marker), then
// "0ac" (prefix 2, new "c"; rowid 2: col 1 off 0).
var (
	d1  = cat(hx("03"), []byte("0ab"), hx("03 0a 02 01 02 03 05"), hx("02 01"), hx("02 01"), []byte("c"), hx("02 06 01 01 02"))
	one = page(0, d1, 4, 4+1+3+7+2)

	// a doclist continued on a rowid-first page, then a term stored whole
	twoA = page(0, cat(hx("02"), []byte("0x"), hx("04 04 02 03")), 4)
	twoB = page(4, cat(hx("09 02 04"), hx("02"), []byte("0y"), hx("01 02 02")), 7)

	// a poslist split across three leaves, then rowid 8 as the third page's literal rowid
	splitA = page(0, cat(hx("02"), []byte("0z"), hx("06 0e 01 02 02")), 4)
	splitB = page(0, hx("03 03"))
	splitC = page(6, hx("03 03 08 02 02"))

	// a term that ends its leaf with no rowid; its doclist starts at the next leaf's first rowid
	bareA = page(0, cat(hx("02"), []byte("0q")), 4)
	bareB = page(4, hx("07 02 02"))

	// rowid 1 with a 4-byte poslist whose second varint is cut at the leaf's end
	splitVarintA = page(0, cat(hx("02"), []byte("0x"), hx("01 08 02 82")), 4)
)

func leaf(seg, pg uint32) int64 { return LeafRowid(seg, pg) }

// Design 6.1 and P13 (facts fts5.rowid.*): the rowid layout segid<<37 | dlidx<<36 | height<<31
// | pgno, and the six kinds.
func TestFTS5RowidLayout(t *testing.T) {
	if got, want := LeafRowid(1, 1), int64(1<<37|1); got != want {
		t.Fatalf("LeafRowid(1, 1) = %d, want %d", got, want)
	}
	type cls struct {
		k            Kind
		seg, h, pgno uint32
	}
	cases := []struct {
		name string
		id   int64
		want cls
	}{
		{"averages", 1, cls{KindAverages, 0, 0, 0}},
		{"structure", 10, cls{KindStructure, 0, 0, 0}},
		{"leaf", 7<<37 | 3, cls{KindLeaf, 7, 0, 3}},
		{"dlidx", 7<<37 | 1<<36 | 2<<31 | 5, cls{KindDlidx, 7, 2, 5}},
		{"height without the dlidx flag", 7<<37 | 1<<31 | 5, cls{KindOther, 0, 0, 0}},
		{"tombstone", (65536+1)<<37 | 1, cls{KindTombstone, 1, 0, 1}},
		{"leaf page 0", 7 << 37, cls{KindOther, 0, 0, 0}},
		{"segment 65536", 65536<<37 | 1, cls{KindOther, 0, 0, 0}},
		{"negative", -1, cls{KindOther, 0, 0, 0}},
		{"a small rowid", 5, cls{KindOther, 0, 0, 0}},
	}
	for _, c := range cases {
		k, s, h, p := ClassifyRowid(c.id)
		if g := (cls{k, s, h, p}); g != c.want {
			t.Errorf("%s: ClassifyRowid(%d) = %+v, want %+v", c.name, c.id, g, c.want)
		}
	}
	id := LeafRowid(65535, 1<<31-1)
	if k, s, h, p := ClassifyRowid(id); k != KindLeaf || s != 65535 || h != 0 || p != 1<<31-1 {
		t.Errorf("round trip of (65535, 2^31-1): %v %d %d %d", k, s, h, p)
	}
}

// structureOf builds a structure record: the cookie, then the varints.
func structureOf(cookie uint32, varints ...uint64) []byte {
	out := binary.BigEndian.AppendUint32(nil, cookie)
	for _, v := range varints {
		out = append(out, pv(v)...)
	}
	return out
}

// Design 6.7 row 1, facts fts5.structure.*: the structure record decodes to its levels, every
// bound is a typed error with the offset, and an empty segment is accepted.
func TestFTS5StructureLayout(t *testing.T) {
	// cookie 7, 2 levels, 3 segments, write counter 300; level 0 holds segments 1 (pages 1-1) and
	// 3 (pages 1-2); level 1 holds segment 2 (pages 1-4) (the oracle's vector)
	good := hx("00000007 02 03 822c 00 02 010101 030102 00 01 020104")
	st, err := ParseStructure(good)
	if err != nil {
		t.Fatal(err)
	}
	want := Structure{Cookie: 7, WriteCounter: 300, Levels: []Level{
		{Merge: 0, Segments: []Segment{{1, 1, 1}, {3, 1, 2}}},
		{Merge: 0, Segments: []Segment{{2, 1, 4}}},
	}}
	if !reflect.DeepEqual(st, want) {
		t.Fatalf("got %+v, want %+v", st, want)
	}

	empty, err := ParseStructure(hx("00000007 01 01 00 00 01 010000"))
	if err != nil {
		t.Fatalf("an empty segment (first == last == 0): %v", err)
	}
	if s := empty.Levels[0].Segments[0]; !s.Empty() || s.ID != 1 {
		t.Fatalf("empty segment: %+v, Empty() %v", s, s.Empty())
	}
	if (Segment{ID: 1, First: 1, Last: 1}).Empty() {
		t.Fatal("a one-page segment reports Empty")
	}

	bad := []struct {
		name string
		b    []byte
		err  error
		off  int
	}{
		{"larger than 1 MiB", make([]byte, MaxBlob+1), ErrTooLarge, 0},
		{"truncated cookie", hx("000000"), ErrTruncated, 0},
		{"truncated level", hx("00000007 02 03 00 00 02 010101"), ErrTruncated, 12},
		{"truncated header varint", hx("00000007 82"), ErrTruncated, 4},
		{"V2 marker", hx("00000007 ff000001 00 00 00"), ErrStructureV2, 4},
		{"2001 levels", structureOf(7, 2001, 0, 0), ErrCount, 4},
		{"2001 segments", structureOf(7, 0, 2001, 0), ErrCount, 5},
		{"a 10-byte varint for the level count", cat(hx("00000007"), hx("ffffffffffffffffffff")), ErrVarint, 4},
		{"totals not summing", hx("00000007 01 02 00 00 01 010101"), ErrCount, 12},
		{"segment id 0", hx("00000007 01 01 00 00 01 000101"), ErrCount, 9},
		{"segment id 65536", cat(hx("00000007 01 01 00 00 01"), pv(65536), hx("0101")), ErrCount, 9},
		{"last before first", hx("00000007 01 01 00 00 01 010201"), ErrOrder, 9},
		{"merge past the level", hx("00000007 02 02 00 02 01 010101 00 01 020101"), ErrCount, 7},
		{"last level merging", hx("00000007 01 01 00 01 01 010101"), ErrCount, 7},
		{"empty level below a merge", hx("00000007 02 01 00 01 01 010101 00 00"), ErrCount, 12},
		{"segment listed twice", hx("00000007 01 02 00 00 02 010101 010202"), ErrOrder, 12},
		{"page 0 then a last page", hx("00000007 01 01 00 00 01 010002"), ErrOrder, 9},
		{"a write counter cut", hx("00000007 01 01"), ErrTruncated, 6},
		{"a merge count cut", hx("00000007 01 01 00 82"), ErrTruncated, 7},
		{"a segment count cut", hx("00000007 01 01 00 00 82"), ErrTruncated, 8},
		{"a segment id cut", hx("00000007 01 01 00 00 01 82"), ErrTruncated, 9},
		{"a first page cut", hx("00000007 01 01 00 00 01 01 82"), ErrTruncated, 10},
		{"a last page cut", hx("00000007 01 01 00 00 01 01 01 82"), ErrTruncated, 11},
	}
	for _, c := range bad {
		_, err := ParseStructure(c.b)
		var fe *Error
		if !errors.As(err, &fe) || !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want an *Error wrapping %v", c.name, err, c.err)
			continue
		}
		if fe.Rowid != RowidStructure || fe.Offset != c.off {
			t.Errorf("%s: rowid %d offset %d, want rowid %d offset %d (%v)", c.name, fe.Rowid, fe.Offset, RowidStructure, c.off, err)
		}
	}
}

// Design 6.1 and the oracle's leaf vectors: terms, poslists, a delete marker, a rowid-first
// page, a whole first term, a poslist split across leaves, a term whose doclist starts on the
// next leaf.
func TestFTS5LeafVectors(t *testing.T) {
	cases := []struct {
		name string
		seg  Segment
		m    map[int64][]byte
		want []got
	}{
		{"terms, poslists, a delete marker", Segment{1, 1, 1}, map[int64][]byte{leaf(1, 1): one}, []got{
			{"ab", 3, false, []Pos{{0, 0}, {2, 1}, {2, 4}}, leaf(1, 1), 8},
			{"ab", 5, true, []Pos{}, leaf(1, 1), 15},
			{"ac", 2, false, []Pos{{1, 0}}, leaf(1, 1), 20},
		}},
		{"a rowid-first page and a whole first term", Segment{2, 1, 2}, map[int64][]byte{leaf(2, 1): twoA, leaf(2, 2): twoB}, []got{
			{"x", 4, false, []Pos{{0, 0}, {0, 1}}, leaf(2, 1), 7},
			{"x", 9, false, []Pos{{0, 2}}, leaf(2, 2), 4},
			{"y", 1, false, []Pos{{0, 0}}, leaf(2, 2), 10},
		}},
		{"a poslist split across leaves", Segment{3, 1, 3}, map[int64][]byte{leaf(3, 1): splitA, leaf(3, 2): splitB, leaf(3, 3): splitC}, []got{
			{"z", 6, false, []Pos{{2, 0}, {2, 1}, {2, 2}, {2, 3}, {2, 4}}, leaf(3, 1), 7},
			{"z", 8, false, []Pos{{0, 0}}, leaf(3, 3), 6},
		}},
		{"a term whose doclist starts on the next leaf", Segment{4, 1, 2}, map[int64][]byte{leaf(4, 1): bareA, leaf(4, 2): bareB}, []got{
			{"q", 7, false, []Pos{{0, 0}}, leaf(4, 2), 4},
		}},
		// the body 02 82|00 03 is cut inside the varint 82 00 (254 + 2): the oracle joins the
		// bytes before decoding, and so does the reader
		// a position is bounded by its 31 bits, not by the 32-bit field rule: the varint 2^31 is
		// the offset 2^31-2 (the oracle's MAX_OFFSET rule)
		{"a position varint of 2^31", Segment{1, 1, 1}, map[int64][]byte{leaf(1, 1): page(0, cat(hx("02"), []byte("0x"), hx("01"), pv(10), pv(1<<31)), 4)}, []got{
			{"x", 1, false, []Pos{{0, 1<<31 - 2}}, leaf(1, 1), 7},
		}},
		{"a poslist varint split between leaves", Segment{1, 1, 2}, map[int64][]byte{leaf(1, 1): splitVarintA, leaf(1, 2): page(0, hx("00 03"))}, []got{
			{"x", 1, false, []Pos{{0, 0}, {0, 254}, {0, 255}}, leaf(1, 1), 7},
		}},
	}
	for _, c := range cases {
		p := pagesOf(c.m)
		g, steps, err := readAll(t, c.seg, p, Opts{})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(g, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, g, c.want)
		}
		if steps <= 0 {
			t.Errorf("%s: %d steps", c.name, steps)
		}
	}

	// P13 (facts fts5.segment.empty): an empty segment reads nothing and looks up no leaf
	p := pagesOf(nil)
	g, _, err := readAll(t, Segment{5, 0, 0}, p, Opts{})
	if err != nil || len(g) != 0 || len(p.calls) != 0 {
		t.Fatalf("empty segment: %v entries, %v, %d lookups", g, err, len(p.calls))
	}

	// a doclist-index row and another segment's row beside the leaf are never read
	p = pagesOf(map[int64][]byte{leaf(1, 1): one, 1<<37 | 1<<36 | 1: hx("ffffff"), leaf(3, 1): []byte("x")})
	if g, _, err := readAll(t, Segment{1, 1, 1}, p, Opts{}); err != nil || len(g) != 3 || !reflect.DeepEqual(p.calls, []int64{leaf(1, 1)}) {
		t.Fatalf("dlidx beside the leaf: %d entries, %v, lookups %v", len(g), err, p.calls)
	}
}

type leafCase struct {
	name string
	seg  Segment
	m    map[int64][]byte
	err  error
	at   int64 // the rowid the error names
	off  int
}

func checkLeafCases(t *testing.T, cases []leafCase) {
	t.Helper()
	for _, c := range cases {
		_, _, err := readAll(t, c.seg, pagesOf(c.m), Opts{})
		var fe *Error
		if !errors.As(err, &fe) || !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want an *Error wrapping %v", c.name, err, c.err)
			continue
		}
		if fe.Rowid != c.at || fe.Offset != c.off {
			t.Errorf("%s: rowid %d offset %d, want rowid %d offset %d (%v)", c.name, fe.Rowid, fe.Offset, c.at, c.off, err)
		}
		if msg := err.Error(); !strings.Contains(msg, fmt.Sprintf("rowid %d offset %d", c.at, c.off)) {
			t.Errorf("%s: the message %q does not name the rowid and offset", c.name, msg)
		}
	}
}

// Design 6.7 row 2 and ruling T4a(2): every malformed leaf the oracle refuses is a typed error
// naming the leaf rowid and the offset where the failed read began.
func TestFTS5BoundsAreTypedErrors(t *testing.T) {
	l1 := leaf(1, 1)
	one1 := func(b []byte) map[int64][]byte { return map[int64][]byte{l1: b} }
	seg := Segment{1, 1, 1}
	sz := 4 + len(d1) // the footer offset of one
	x := func(doclist string) []byte { return page(0, cat(hx("02"), []byte("0x"), hx(doclist)), 4) }
	cases := []leafCase{
		{"larger than 1 MiB", seg, one1(make([]byte, MaxBlob+1)), ErrTooLarge, l1, 0},
		{"no header", seg, one1(hx("0000")), ErrTruncated, l1, 0},
		{"footer offset past the blob", seg, one1(mutate(one, 2, binary.BigEndian.AppendUint16(nil, uint16(len(one)+1)))), ErrFooter, l1, 2},
		{"footer offset 3", seg, one1(mutate(one, 2, hx("0003"))), ErrFooter, l1, 2},
		{"first rowid offset past the first term", seg, one1(mutate(one, 0, hx("0005"))), ErrFooter, l1, 0},
		{"a term offset outside the page data", seg, one1(cat(one[:len(one)-2], hx("7f 0b"))), ErrFooter, l1, sz},
		{"footer not increasing (two equal term offsets)", seg, one1(cat(one[:len(one)-2], hx("04 00"))), ErrFooter, l1, sz + 1},
		{"a footer varint cut at the blob's end", seg, one1(cat(one[:len(one)-2], hx("04 84"))), ErrTruncated, l1, sz + 1},
		{"prefix length past the previous term", seg, one1(mutate(one, 17, hx("05"))), ErrCount, l1, 17},
		{"a term of MaxTerm+1 bytes", seg, one1(page(0, cat(pv(MaxTerm+1), []byte("00000000")), 4)), ErrCount, l1, 4},
		{"a prefixed term of MaxTerm+1 bytes", seg, one1(mutate(one, 17, cat(hx("02"), pv(MaxTerm)))), ErrCount, l1, 17},
		{"a term without the '0' byte", seg, one1(mutate(one, 5, []byte("1"))), ErrPrefix, l1, 4},
		{"terms out of order", seg, one1(mutate(one, 19, []byte("a"))), ErrOrder, l1, 17},
		{"rowid delta 0", seg, one1(mutate(one, 15, hx("00"))), ErrOrder, l1, 15},
		{"rowid delta past the largest rowid", seg, one1(x(hex.EncodeToString(cat(pv(math.MaxInt64), hx("00 01 00"))))), ErrOrder, l1, 17},
		{"column 4 with Columns 4", seg, one1(mutate(one, 12, hx("04"))), ErrColumn, l1, 12},
		{"an empty column before the next column", seg, one1(x("01 0a 01 02 01 03 02")), ErrColumn, l1, 11},
		{"a column going backwards after an empty one", seg, one1(x("01 0a 01 02 01 01 02")), ErrColumn, l1, 11},
		{"a column not increasing after positions", seg, one1(x("01 0a 01 02 02 01 02")), ErrColumn, l1, 13},
		{"a column 0 marker before any position", seg, one1(x("01 06 01 00 02")), ErrColumn, l1, 10},
		{"a column marker with no position at the end", seg, one1(x("01 06 02 01 02")), ErrColumn, l1, 7},
		{"a column marker with no column at the end", seg, one1(x("01 04 02 01")), ErrTruncated, l1, 7},
		{"a zero position varint", seg, one1(x("01 02 00")), ErrVarint, l1, 9},
		{"a position past 2^31-1", seg, one1(x(hex.EncodeToString(cat(hx("01"), pv(20), pv(math.MaxInt32), pv(math.MaxInt32))))), ErrCount, l1, 14},
		{"a 10-byte varint (the poslist size)", seg, one1(x("01 ffffffffffffffffff ff")), ErrVarint, l1, 8},
		// the stated oracle difference at its real boundary: a poslist size field of 2^31 (a 1 GiB
		// poslist) is ErrVarint, where 2^31-1 is read and cut (TestFTS5NeverAllocatesFromDeclaredSize)
		{"a poslist size field of 2^31", seg, one1(x(hex.EncodeToString(cat(hx("01"), pv(1<<31), hx("02"))))), ErrVarint, l1, 8},
		{"poslist size past the next term", seg, one1(mutate(one, 9, hx("10"))), ErrTruncated, l1, 8},
		{"a varint past the end", seg, one1(x("84")), ErrTruncated, l1, 7},
		{"bytes before any term", seg, one1(page(0, cat(hx("0202 02"), []byte("0x"), hx("0100")), 6)), ErrFooter, l1, 4},
		{"a term with no doclist before the next term", seg, one1(page(0, cat(hx("02"), []byte("0x"), hx("0101"), []byte("y"), hx("0102 02")), 4, 7)), ErrTruncated, l1, 4},
		{"a rowid before any term", seg, one1(page(4, hx("01 00"))), ErrOrder, l1, 4},
		{"a term with no doclist at the segment's end", Segment{4, 1, 1}, map[int64][]byte{leaf(4, 1): bareA}, ErrTruncated, leaf(4, 1), 4},
		{"a term with no doclist before the next leaf's term", Segment{4, 1, 2}, map[int64][]byte{leaf(4, 1): bareA, leaf(4, 2): page(0, cat(hx("02"), []byte("0r"), hx("01 02 02")), 4)}, ErrTruncated, leaf(4, 2), 4},
		{"a poslist cut at the segment's last leaf", Segment{3, 1, 2}, map[int64][]byte{leaf(3, 1): splitA, leaf(3, 2): splitB}, ErrTruncated, leaf(3, 1), 7},
		{"a cut poslist that ends at a term", Segment{3, 1, 2}, map[int64][]byte{leaf(3, 1): splitA, leaf(3, 2): page(0, cat(hx("03"), hx("02"), []byte("0zz"), hx("01 02 02")), 5)}, ErrTruncated, leaf(3, 2), 5},
		{"a listed page missing", Segment{1, 1, 2}, map[int64][]byte{l1: one}, ErrPage, leaf(1, 2), 0},
		{"a 9-byte position varint", seg, one1(x("01 12 ffffffffffffffffff")), ErrCount, l1, 9},
		{"a 9-byte column varint", seg, one1(x("01 16 02 01 ffffffffffffffffff")), ErrColumn, l1, 11},
		{"a rowid varint cut after eight bytes", seg, one1(x("ffffffffffffffff")), ErrTruncated, l1, 7},
		{"a term size varint cut", seg, one1(page(0, hx("84"), 4)), ErrTruncated, l1, 4},
		{"a term running past the next term", seg, one1(page(0, cat(hx("05"), []byte("0x"), hx("01 00 01 01"), []byte("y"), hx("01 00")), 4, 9)), ErrTruncated, l1, 4},
		{"a term running past the page data", seg, one1(page(0, cat(hx("05"), []byte("0x")), 4)), ErrTruncated, l1, 4},
		{"a prefix length varint cut", seg, one1(page(0, cat(hx("02"), []byte("0x"), hx("01 00 84")), 4, 9)), ErrTruncated, l1, 9},
		{"a zero varint on the continuing leaf", Segment{1, 1, 2}, map[int64][]byte{l1: splitVarintA, leaf(1, 2): page(0, hx("00 00"))}, ErrVarint, leaf(1, 2), 5},
		{"bytes after a continued poslist before the leaf's first rowid", Segment{1, 1, 2}, map[int64][]byte{l1: splitVarintA, leaf(1, 2): page(7, hx("00 03 ff 05 00"))}, ErrFooter, leaf(1, 2), 6},
		{"a zero varint before a poslist's cut", Segment{1, 1, 2}, map[int64][]byte{l1: x("01 0a 00")}, ErrVarint, l1, 9},
		{"a missing leaf in a continued poslist", Segment{1, 1, 2}, map[int64][]byte{l1: splitVarintA}, ErrPage, leaf(1, 2), 0},
	}
	checkLeafCases(t, cases)

	// a blob above MaxBlob is refused before any byte is read: its header is garbage
	big := make([]byte, MaxBlob+1)
	big[0], big[1], big[2], big[3] = 0xff, 0xff, 0xff, 0xff
	checkLeafCases(t, []leafCase{{"MaxBlob+1 with a garbage header", seg, one1(big), ErrTooLarge, l1, 0}})

	// the caller's misuse and the budget
	b := &testBudget{}
	misuse := []struct {
		name string
		s    Segment
		o    Opts
		err  error
	}{
		{"no budget", seg, Opts{Columns: 4}, ErrNoBudget},
		{"no columns", seg, Opts{Budget: b}, ErrInternal},
		{"a step limit above MaxSteps", seg, Opts{Columns: 4, Budget: b, StepLimit: MaxSteps + 1}, ErrInternal},
		{"a negative step limit", seg, Opts{Columns: 4, Budget: b, StepLimit: -1}, ErrInternal},
		{"an entry limit above MaxResidueEntries", seg, Opts{Columns: 4, Budget: b, EntryLimit: MaxResidueEntries + 1}, ErrInternal},
		{"segment id 0", Segment{0, 1, 1}, Opts{Columns: 4, Budget: b}, ErrInternal},
		{"segment id 65536", Segment{65536, 1, 1}, Opts{Columns: 4, Budget: b}, ErrInternal},
		{"last before first", Segment{1, 2, 1}, Opts{Columns: 4, Budget: b}, ErrInternal},
		{"first 0, last 1", Segment{1, 0, 1}, Opts{Columns: 4, Budget: b}, ErrInternal},
		{"a page past 2^31-1", Segment{1, 1, 1 << 31}, Opts{Columns: 4, Budget: b}, ErrInternal},
		{"a refused budget", seg, Opts{Columns: 4, Budget: &testBudget{limit: 1}}, ErrNoBudget},
		{"a budget refusing the positions", seg, Opts{Columns: 4, Budget: &testBudget{limit: 100}}, ErrNoBudget},
	}
	for _, c := range misuse {
		_, err := ReadSegment(context.Background(), c.s, pagesOf(one1(one)), c.o, func(Entry) error { return nil })
		var fe *Error
		if !errors.As(err, &fe) || !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want an *Error wrapping %v", c.name, err, c.err)
		}
	}
	if b.used != 0 {
		t.Errorf("misuse cases left %d bytes charged", b.used)
	}

	// the callback's error and the page source's error come back as they are
	stop := errors.New("stop")
	if _, err := ReadSegment(context.Background(), seg, pagesOf(one1(one)), Opts{Columns: 4, Budget: b}, func(Entry) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("callback error: %v", err)
	}
	if _, err := ReadSegment(context.Background(), seg, failPages{stop}, Opts{Columns: 4, Budget: b}, func(Entry) error { return nil }); !errors.Is(err, stop) || !strings.Contains(err.Error(), "137438953473") {
		t.Errorf("page source error: %v, want it wrapped with the leaf rowid", err)
	}
	if _, err := ReadSegment(context.Background(), seg, panicPages{}, Opts{Columns: 4, Budget: b}, func(Entry) error { return nil }); !errors.Is(err, ErrInternal) {
		t.Errorf("a panicking page source: %v, want ErrInternal", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadSegment(ctx, seg, pagesOf(one1(one)), Opts{Columns: 4, Budget: b}, func(Entry) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if b.used != 0 {
		t.Errorf("%d bytes charged after the error cases", b.used)
	}
}

type panicPages struct{}

func (panicPages) Leaf(context.Context, int64) ([]byte, bool, error) { panic("page source") }

type failPages struct{ err error }

func (f failPages) Leaf(context.Context, int64) ([]byte, bool, error) { return nil, false, f.err }

// Design 6.1 ("No loops"): a page whose continuation does not advance is ErrOrder; a step
// limit ends any read, a segment of 2^31-1 empty pages included.
func TestFTS5Terminates(t *testing.T) {
	l1, l2 := leaf(1, 1), leaf(1, 2)
	stall := map[int64][]byte{
		l1: page(0, cat(hx("02"), []byte("0x"), hx("05 02 02")), 4),
		l2: page(4, hx("05 02 02")),
	}
	checkLeafCases(t, []leafCase{{"a continuation that does not advance", Segment{1, 1, 2}, stall, ErrOrder, l2, 4}})

	// 200 positions of one term, step limit 100
	body := hx("02")
	for range 199 {
		body = append(body, 3)
	}
	long := map[int64][]byte{l1: page(0, cat(hx("02"), []byte("0x"), hx("01"), pv(uint64(len(body))*2), body), 4)}
	_, steps, err := readAll(t, Segment{1, 1, 1}, pagesOf(long), Opts{StepLimit: 100})
	if !errors.Is(err, ErrSteps) || steps != 101 {
		t.Fatalf("step limit 100: %v after %d steps, want ErrSteps after 101", err, steps)
	}
	// the limit holds at every kind of step: the page, the term, the rowid
	for limit := int64(1); limit <= 3; limit++ {
		if _, steps, err := readAll(t, Segment{1, 1, 1}, pagesOf(long), Opts{StepLimit: limit}); !errors.Is(err, ErrSteps) || steps != limit+1 {
			t.Fatalf("step limit %d: %v after %d steps", limit, err, steps)
		}
	}
	if _, steps, err := readAll(t, Segment{1, 1, 1}, pagesOf(long), Opts{}); err != nil || steps != 1+1+1+200 {
		t.Fatalf("no step limit: %v after %d steps, want 203 (page, term, rowid, 200 positions)", err, steps)
	}

	// every page of a segment listing 2^31-1 pages is empty: the step limit ends the walk
	_, steps, err = readAll(t, Segment{1, 1, 1<<31 - 1}, emptyPages{}, Opts{StepLimit: 1000})
	if !errors.Is(err, ErrSteps) || steps != 1001 {
		t.Fatalf("2^31-1 empty pages: %v after %d steps", err, steps)
	}
}

type emptyPages struct{}

func (emptyPages) Leaf(context.Context, int64) ([]byte, bool, error) {
	return hx("0000 0004"), true, nil
}

// Task 5 review M1 (ruling T5b): Entry.Term and Entry.Pos carry no spare capacity, so a
// caller's append copies them and never writes into the reader's buffers: the appended slices
// keep their bytes and the entries read after them are unchanged.
func TestFTS5EntrySlicesHaveNoSpareCapacity(t *testing.T) {
	m := map[int64][]byte{leaf(1, 1): one}
	want, _, err := readAll(t, Segment{1, 1, 1}, pagesOf(m), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	type kept struct {
		term []byte
		pos  []Pos
		want got
	}
	var ks []kept
	var after []got
	b := &testBudget{}
	_, err = ReadSegment(context.Background(), Segment{1, 1, 1}, pagesOf(m), Opts{Columns: 4, Budget: b}, func(e Entry) error {
		if cap(e.Term) != len(e.Term) || cap(e.Pos) != len(e.Pos) {
			t.Errorf("entry %+v: Term %d/%d, Pos %d/%d (len/cap)", copyEntry(e), len(e.Term), cap(e.Term), len(e.Pos), cap(e.Pos))
		}
		g := copyEntry(e)
		after = append(after, g)
		ks = append(ks, kept{append(e.Term, '!'), append(e.Pos, Pos{9, 9}), g})
		return nil
	})
	if err != nil || b.used != 0 {
		t.Fatalf("%v, %d bytes charged", err, b.used)
	}
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("entries read after the appends:\n got %+v\nwant %+v", after, want)
	}
	for _, k := range ks {
		if string(k.term) != k.want.Term+"!" || !reflect.DeepEqual(k.pos, append(append([]Pos{}, k.want.Pos...), Pos{9, 9})) {
			t.Errorf("the appended slices of %+v were overwritten by the reader: %q %+v", k.want, k.term, k.pos)
		}
	}
}

// Task 5 review M3 (ruling T5b): a panic of the caller's callback is the caller's: it is not
// recovered as the decoder's ErrInternal, and the read's charges are still freed.
func TestFTS5CallbackPanicIsTheCallers(t *testing.T) {
	b := &testBudget{}
	defer func() {
		if r := recover(); r != "callback" {
			t.Fatalf("recovered %v, want the callback's panic", r)
		}
		if b.used != 0 {
			t.Fatalf("%d bytes charged after the panic", b.used)
		}
	}()
	_, err := ReadSegment(context.Background(), Segment{1, 1, 1}, pagesOf(map[int64][]byte{leaf(1, 1): one}), Opts{Columns: 4, Budget: b}, func(Entry) error { panic("callback") })
	t.Fatalf("ReadSegment returned %v", err)
}

// Task 5 review M4 (ruling T5b): an error of the cursor is terminal: next returns it again
// without reading, stepping or looking up anything more.
func TestFTS5CursorErrorIsTerminal(t *testing.T) {
	r, err := Opts{Columns: 4, Budget: &testBudget{}}.check()
	if err != nil {
		t.Fatal(err)
	}
	p := pagesOf(map[int64][]byte{leaf(1, 1): mutate(one, 15, hx("00"))}) // rowid delta 0 at offset 15
	c, err := newCursor(Segment{1, 1, 1}, p, r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if ok, err := c.next(context.Background()); !ok || err != nil {
		t.Fatalf("first entry: %v %v", ok, err)
	}
	_, err1 := c.next(context.Background())
	if !errors.Is(err1, ErrOrder) {
		t.Fatalf("second entry: %v, want ErrOrder", err1)
	}
	steps, calls := r.steps, len(p.calls)
	for range 3 {
		if ok, err := c.next(context.Background()); ok || err != err1 { //nolint:errorlint // the same error value
			t.Fatalf("after the error: %v %v, want false and the same error", ok, err)
		}
	}
	if r.steps != steps || len(p.calls) != calls {
		t.Fatalf("after the error: %d steps (was %d), %d lookups (was %d)", r.steps, steps, len(p.calls), calls)
	}
}
