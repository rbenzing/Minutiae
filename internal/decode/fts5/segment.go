package fts5

import (
	"bytes"
	"context"
	"fmt"
	"math"
)

// Budget is charged for the memory a read holds: each segment cursor's term buffer and position
// buffer, charged before they grow and freed when the read ends.
type Budget interface {
	Alloc(n int64) error
	Free(n int64)
}

// Opts are the caller's settings of one read. Columns is the table's column count (ft41: 4) and
// must be positive; Budget must be given. StepLimit and EntryLimit 0 mean MaxSteps and
// MaxResidueEntries; a negative value or one above its constant is ErrInternal: limits narrow,
// never widen.
type Opts struct {
	Columns    int
	Budget     Budget
	StepLimit  int64
	EntryLimit int64
}

// Pages is the caller's source of %_data leaf records, by rowid. found false is a leaf the table
// does not hold; err is the source's own failure. The returned b must stay valid and unmodified
// until the read that asked for it (ReadSegment, Resolve, CurrentEntries) returns: entries are
// decoded from it in place.
type Pages interface {
	Leaf(ctx context.Context, rowid int64) (b []byte, found bool, err error)
}

// Pos is one position: a column and a token offset in it.
type Pos struct{ Col, Off int }

// Entry is one (term, rowid) entry of a segment: the term without its '0' byte, the rowid, the
// delete flag and the positions (none for a delete marker); Leaf is the %_data rowid of the leaf
// where the entry starts and Offset the byte offset of its rowid varint in that leaf. Term and
// Pos are the reader's buffers, valid only until the next entry is read: copy them to keep them.
type Entry struct {
	Term   []byte
	Rowid  int64
	Delete bool
	Pos    []Pos
	Leaf   int64
	Offset int
}

// run is the checked form of Opts, shared by every cursor of one read: the steps count across
// them.
type run struct {
	columns    int
	budget     Budget
	stepLimit  int64
	entryLimit int64
	steps      int64
}

func (o Opts) check() (*run, error) {
	r := &run{columns: o.Columns, budget: o.Budget, stepLimit: o.StepLimit, entryLimit: o.EntryLimit}
	switch {
	case o.Budget == nil:
		return nil, fail(ErrNoBudget, 0, 0, "opts: no budget")
	case o.Columns <= 0:
		return nil, fail(ErrInternal, 0, 0, "opts: columns")
	case o.StepLimit < 0 || o.StepLimit > MaxSteps:
		return nil, fail(ErrInternal, 0, 0, "opts: step limit")
	case o.EntryLimit < 0 || o.EntryLimit > MaxResidueEntries:
		return nil, fail(ErrInternal, 0, 0, "opts: entry limit")
	}
	if r.stepLimit == 0 {
		r.stepLimit = MaxSteps
	}
	if r.entryLimit == 0 {
		r.entryLimit = MaxResidueEntries
	}
	return r, nil
}

// step counts one unit of work at (rowid, off).
func (r *run) step(rowid int64, off int, path string) error {
	r.steps++
	if r.steps > r.stepLimit {
		return fail(ErrSteps, rowid, off, path)
	}
	return nil
}

// ReadSegment calls fn for every entry of segment s in term then rowid order and returns the
// steps taken (MaxSteps or o.StepLimit bounds them). An empty segment reads nothing and looks up
// no leaf. Leaves First..Last are read in order, each once; a doclist that goes on past a leaf
// continues at the next leaf's first rowid and a poslist cut at a page end continues at offset
// 4 of the next leaf (fts5.doclist.continuation, fts5.poslist.split). Every format error is an
// *Error (errors.go); fn's error, the page source's error (wrapped with the leaf rowid) and the
// context's error come back unchanged in errors.Is terms. A panic of the decoder is recovered as
// ErrInternal; a panic of fn is fn's and is not recovered.
func ReadSegment(ctx context.Context, s Segment, pages Pages, o Opts, fn func(Entry) error) (steps int64, err error) {
	r, err := o.check()
	if err != nil {
		return 0, err
	}
	c, err := newCursor(s, pages, r)
	if err != nil {
		return 0, err
	}
	defer c.close()
	for {
		ok, err := c.safeNext(ctx)
		if err != nil || !ok {
			return r.steps, err
		}
		if err := fn(c.e); err != nil {
			return r.steps, err
		}
	}
}

// cursor reads one segment entry by entry (next); the resolver merges one per segment. next has
// no recover of its own: its caller supplies one (safeNext). An error of next is terminal: every
// later call returns it again and reads nothing.
type cursor struct {
	seg   Segment
	pages Pages
	r     *run

	// the leaf being read
	pg       uint32 // its page number; 0 before the first
	leaf     int64  // its rowid
	b        []byte
	lay      layout
	foot     int // the next footer byte to read
	termOff  int // the offset of the last term taken from the footer
	nextTerm int // the offset of the next unread term, lay.sz when none
	terms    int // terms read on this leaf: the first is stored whole

	i, end   int  // the doclist bytes still to read on this leaf
	literal  bool // the next rowid is a literal (after a term or at a page's first rowid)
	term     []byte
	prev     int64 // the last rowid of the current term's doclist
	havePrev bool
	bare     bool // the current term has no rowid yet
	bareLeaf int64
	bareOff  int

	pos     []Pos
	pd      posDec
	charged int64
	e       Entry
	done    bool
	err     error // the terminal error, once next has failed
}

func newCursor(s Segment, pages Pages, r *run) (*cursor, error) {
	if pages == nil || !s.valid() {
		return nil, fail(ErrInternal, 0, 0, fmt.Sprintf("segment %d pages %d..%d", s.ID, s.First, s.Last))
	}
	return &cursor{seg: s, pages: pages, r: r, done: s.Empty()}, nil
}

// close frees every charge of the cursor.
func (c *cursor) close() {
	if c.charged != 0 {
		c.r.budget.Free(c.charged)
		c.charged = 0
	}
	c.term, c.pos, c.b = nil, nil, nil
}

func (c *cursor) charge(n int64, off int) error {
	if c.r.budget.Alloc(n) != nil {
		return fail(ErrNoBudget, c.leaf, off, "budget")
	}
	c.charged += n
	return nil
}

// safeNext is next with a recover: a panic of the decoder is ErrInternal at the leaf being
// read, and terminal.
func (c *cursor) safeNext(ctx context.Context) (ok bool, err error) {
	defer func() {
		if recover() != nil {
			c.done, c.err = true, fail(ErrInternal, c.leaf, 0, "segment")
			ok, err = false, c.err
		}
	}()
	return c.next(ctx)
}

// next reads the next entry into c.e; false at the end of the segment. Any error ends the cursor
// (c.err).
func (c *cursor) next(ctx context.Context) (bool, error) {
	if c.done {
		return false, c.err
	}
	ok, err := c.advance(ctx)
	if err != nil {
		c.done, c.err = true, err
	}
	return ok, err
}

// advance does next's work.
func (c *cursor) advance(ctx context.Context) (bool, error) {
	for {
		switch {
		case c.b != nil && c.i < c.end:
			if err := c.entry(ctx); err != nil {
				return false, err
			}
			return true, nil
		case c.b != nil && c.nextTerm < c.lay.sz:
			if err := c.readTerm(); err != nil {
				return false, err
			}
		case c.b != nil && c.pg == c.seg.Last:
			c.done = true
			if c.bare {
				return false, fail(ErrTruncated, c.bareLeaf, c.bareOff, "term: no doclist at the segment's end")
			}
			return false, nil
		default:
			if err := c.load(ctx); err != nil {
				return false, err
			}
			if err := c.startData(4, c.dataEnd()); err != nil {
				return false, err
			}
		}
	}
}

// load reads and checks the next leaf of the segment (leaves are numbered from 1 and visited by
// strictly increasing page number, sqlite3.c:257201-257205).
func (c *cursor) load(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pg := c.seg.First
	if c.b != nil {
		pg = c.pg + 1
	}
	rowid := LeafRowid(c.seg.ID, pg)
	if err := c.r.step(rowid, 0, "page"); err != nil {
		return err
	}
	b, found, err := c.pages.Leaf(ctx, rowid)
	if err != nil {
		return fmt.Errorf("fts5: leaf rowid %d: %w", rowid, err)
	}
	if !found {
		return fail(ErrPage, rowid, 0, "page: listed by the structure, not held by the table")
	}
	if len(b) > MaxBlob {
		return fail(ErrTooLarge, rowid, 0, "page")
	}
	lay, err := checkLayout(b, rowid)
	if err != nil {
		return err
	}
	c.pg, c.leaf, c.b, c.lay = pg, rowid, b, lay
	c.foot, c.termOff, c.terms = lay.sz, 0, 0
	c.nextTerm = c.footer()
	return nil
}

// footer takes the next term offset from the footer, lay.sz when none is left (the footer was
// checked by checkLayout).
func (c *cursor) footer() int {
	if c.foot >= len(c.b) {
		return c.lay.sz
	}
	d, next, _ := varint(c.b, c.foot, len(c.b))
	c.foot = next
	c.termOff += int(d)
	return c.termOff
}

// dataEnd is where the bytes at the head of the leaf end: its first rowid, else its first term,
// else its footer.
func (c *cursor) dataEnd() int {
	if c.lay.firstRowid != 0 {
		return c.lay.firstRowid
	}
	return c.nextTerm
}

// startData sets the doclist region after the head of a leaf, which ended at i: a leaf's bytes
// before its first rowid or term belong to the poslist continued from the previous leaf, and a
// first rowid continues the current term's doclist as a literal rowid (sqlite3.c:257112-257125).
func (c *cursor) startData(i, end0 int) error {
	if i < end0 {
		return fail(ErrFooter, c.leaf, i, "page: bytes that belong to no entry")
	}
	if c.lay.firstRowid == 0 {
		c.i, c.end = end0, end0
		return nil
	}
	if c.term == nil {
		return fail(ErrOrder, c.leaf, c.lay.firstRowid, "page: a rowid before any term of the segment")
	}
	c.i, c.end, c.literal = c.lay.firstRowid, c.nextTerm, true
	return nil
}

// readTerm reads the term at c.nextTerm (fts5.term.layout, sqlite3.c:257050-257064): the first
// term of a leaf is stored whole (a varint size and the bytes, :257121-257125), every next one
// as the bytes it shares with the previous term, the new byte count and the new bytes. Terms
// start with '0' (FTS5_MAIN_PREFIX, sqlite3.c:256973), are at most MaxTerm bytes and strictly
// increase within the segment.
func (c *cursor) readTerm() error {
	off := c.nextTerm
	if c.bare {
		return fail(ErrTruncated, c.leaf, off, "term: the term before it has no doclist")
	}
	if err := c.r.step(c.leaf, off, "term"); err != nil {
		return err
	}
	nxt := c.footer()
	r := reader{b: c.b, rowid: c.leaf}
	keep, i := 0, off
	var n int
	var err error
	if c.terms > 0 {
		if keep, i, err = r.u32(i, c.lay.sz, "term: prefix length"); err != nil {
			return err
		}
	}
	if n, i, err = r.u32(i, c.lay.sz, "term: size"); err != nil {
		return err
	}
	switch {
	case keep > len(c.term):
		return fail(ErrCount, c.leaf, off, "term: prefix length past the previous term")
	case keep+n > MaxTerm:
		return fail(ErrCount, c.leaf, off, "term: longer than MaxTerm")
	case i+n > nxt:
		return fail(ErrTruncated, c.leaf, off, "term: runs past the next term")
	}
	nb := c.b[i : i+n]
	if keep == 0 && (n == 0 || nb[0] != '0') {
		return fail(ErrPrefix, c.leaf, off, "term")
	}
	// the new term is term[:keep]+nb: it follows the previous one iff nb follows term[keep:]
	if c.term != nil && bytes.Compare(nb, c.term[keep:]) <= 0 {
		return fail(ErrOrder, c.leaf, off, "term: does not follow the previous term")
	}
	if err := c.setTerm(keep, nb, off); err != nil {
		return err
	}
	i += n
	c.terms++
	c.nextTerm = nxt
	if i >= nxt && nxt != c.lay.sz {
		return fail(ErrTruncated, c.leaf, off, "term: no doclist before the next term")
	}
	// a term that ends its leaf may have its first rowid on the next leaf (the writer flushes a
	// full page before the rowid; the oracle's rule)
	c.i, c.end, c.literal, c.havePrev = i, nxt, true, false
	c.bare, c.bareLeaf, c.bareOff = true, c.leaf, off
	return nil
}

// setTerm makes the current term term[:keep]+nb, charging the buffer before it grows.
func (c *cursor) setTerm(keep int, nb []byte, off int) error {
	need := keep + len(nb)
	if need > cap(c.term) {
		nc := min(max(need, 2*cap(c.term), 32), MaxTerm)
		if err := c.charge(int64(nc-cap(c.term)), off); err != nil {
			return err
		}
		t := make([]byte, keep, nc)
		copy(t, c.term[:keep])
		c.term = t
	}
	c.term = append(c.term[:keep], nb...)
	return nil
}

// entry reads one (rowid, poslist) of the doclist at c.i (fts5.doclist.layout,
// sqlite3.c:257066-257073): a literal rowid after a term or at a leaf's first rowid, else a
// delta above 0; then the poslist size varint (byte count times 2, plus 1 for the delete flag,
// fts5GetPoslistSize sqlite3.c:258786-258794) and the body. A body that runs past the leaf's
// data continues on the next leaves (fts5.poslist.split); one that runs into the next term or
// rowid is ErrTruncated.
func (c *cursor) entry(ctx context.Context) error {
	at := c.i
	c.bare = false
	r := reader{b: c.b, rowid: c.leaf}
	v, i, err := r.u64(c.i, c.end, "doclist: rowid")
	if err != nil {
		return err
	}
	if err := c.r.step(c.leaf, at, "doclist"); err != nil {
		return err
	}
	var rowid int64
	if c.literal {
		rowid = int64(v)
		if c.havePrev && rowid <= c.prev {
			return fail(ErrOrder, c.leaf, at, "doclist: a literal rowid not after the previous rowid")
		}
	} else {
		if v == 0 || v > uint64(math.MaxInt64)-uint64(c.prev) {
			return fail(ErrOrder, c.leaf, at, "doclist: a rowid delta of 0 or past the largest rowid")
		}
		rowid = c.prev + int64(v)
	}
	c.literal, c.prev, c.havePrev = false, rowid, true
	size, i, err := r.u32(i, c.end, "doclist: poslist size")
	if err != nil {
		return err
	}
	n := size >> 1
	c.e = Entry{Term: c.term[1:len(c.term):len(c.term)], Rowid: rowid, Delete: size&1 == 1, Leaf: c.leaf, Offset: at}
	c.pos = c.pos[:0]
	c.pd.reset()
	if i+n <= c.end {
		if err := c.feed(i, i+n); err != nil {
			return err
		}
		c.i = i + n
		return c.endPoslist()
	}
	if c.end != c.lay.sz {
		return fail(ErrTruncated, c.leaf, at, "poslist: runs past the next term or rowid")
	}
	if err := c.feed(i, c.end); err != nil {
		return err
	}
	pending := n - (c.end - i)
	c.i = c.end
	for pending > 0 {
		if c.pg == c.seg.Last {
			return fail(ErrTruncated, c.e.Leaf, at, "poslist: cut at the segment's last leaf")
		}
		if err := c.load(ctx); err != nil {
			return err
		}
		end0 := c.dataEnd()
		take := min(pending, end0-4)
		if err := c.feed(4, 4+take); err != nil {
			return err
		}
		pending -= take
		if pending > 0 && end0 != c.lay.sz {
			return fail(ErrTruncated, c.leaf, end0, "poslist: a cut poslist ends at a rowid or term")
		}
		if pending == 0 {
			if err := c.startData(4+take, end0); err != nil {
				return err
			}
		}
	}
	return c.endPoslist()
}

// feed decodes poslist bytes c.b[from:to] into c.pos.
func (c *cursor) feed(from, to int) error {
	d := &c.pd
	for k := from; k < to; k++ {
		ch := c.b[k]
		if d.vn == 0 {
			d.vat, d.vleaf = k, c.leaf
		}
		var v uint64
		if d.vn == 8 {
			v = d.acc<<8 | uint64(ch)
		} else {
			d.acc = d.acc<<7 | uint64(ch&0x7f)
			d.vn++
			if ch >= 0x80 {
				continue
			}
			v = d.acc
		}
		d.acc, d.vn = 0, 0
		if err := c.posValue(v); err != nil {
			return err
		}
	}
	return nil
}

// posValue applies one poslist varint.
func (c *cursor) posValue(v uint64) error {
	d := &c.pd
	if d.wantCol {
		if v <= uint64(d.col) || v >= uint64(c.r.columns) {
			return fail(ErrColumn, d.vleaf, d.vat, "poslist: a column not after the previous one or past the table's")
		}
		d.col, d.prev, d.need, d.wantCol = int(v), 0, true, false
		return nil
	}
	switch v {
	case 1:
		if d.need {
			return fail(ErrColumn, d.vleaf, d.vat, "poslist: a column marker with no position")
		}
		d.wantCol = true
		return nil
	case 0:
		return fail(ErrVarint, d.vleaf, d.vat, "poslist: a zero varint")
	}
	if err := c.r.step(d.vleaf, d.vat, "poslist"); err != nil {
		return err
	}
	// the offset is the previous one plus v-2, bounded by 31 bits; d.prev <= maxOffset, so the
	// comparison cannot overflow
	if v-2 > uint64(maxOffset-d.prev) {
		return fail(ErrCount, d.vleaf, d.vat, "poslist: a position past 2^31-1")
	}
	off := d.prev + int64(v) - 2
	if len(c.pos) == cap(c.pos) {
		nc := max(16, 2*cap(c.pos))
		if err := c.charge(int64(nc-cap(c.pos))*posSize, d.vat); err != nil {
			return err
		}
		p := make([]Pos, len(c.pos), nc)
		copy(p, c.pos)
		c.pos = p
	}
	c.pos = append(c.pos, Pos{Col: d.col, Off: int(off)})
	d.prev, d.need = off, false
	return nil
}

// endPoslist checks the poslist ended whole and hands its positions to the entry.
func (c *cursor) endPoslist() error {
	d := &c.pd
	switch {
	case d.vn > 0 || d.wantCol:
		return fail(ErrTruncated, c.e.Leaf, c.e.Offset, "poslist: ends inside a varint or after a column marker")
	case d.need:
		return fail(ErrColumn, c.e.Leaf, c.e.Offset, "poslist: a column marker with no position")
	}
	c.e.Pos = c.pos[:len(c.pos):len(c.pos)]
	return nil
}
