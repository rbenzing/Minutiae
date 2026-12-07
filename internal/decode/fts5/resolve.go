package fts5

import (
	"bytes"
	"context"
	"slices"
)

// Version is one superseded version (a residue unit, plan 4I6d ruling Q3): the superseded entries
// with positions of one rowid in one segment, in term order. Level is the segment's level (0 the
// newest) and AgeRank its rank within the level, 0 for the newest (last-listed) segment, empty
// segments counted (sqlite3.c:260912-260937). Every entry is copied out of the reader and charged.
type Version struct {
	Segment uint32
	Level   int
	AgeRank int
	Rowid   int64
	Entries []Entry
}

// Result is one resolution of a structure (design 6.2).
//
//   - Residue: every superseded version, ordered by level, age rank and rowid.
//   - MarkerOnly: the superseded (segment, rowid) groups holding delete markers only, counted and
//     never returned (ruling Q4).
//   - Current: for every term holding a superseded entry with a column-1 position, the rowids, in
//     order, whose current entry of that term has a column-1 position (an empty list when none).
//   - Steps: the steps the resolution took.
//
// A Result holds a charge on the budget it was resolved with (Charged); the caller frees it with
// Release.
type Result struct {
	Residue    []Version
	MarkerOnly int
	Current    map[string][]int64
	Steps      int64
	charged    int64
}

// source is one non-empty segment's cursor in the merge, with its place in the age order.
type source struct {
	c     *cursor
	age   int // 0 for the newest segment of the structure
	level int
	rank  int
}

// sources makes one cursor per non-empty segment of st, newest first: level 0 to the last level,
// and within a level the last-listed segment first (sqlite3.c:260912-260937). A structure
// ParseStructure would not return (more than MaxLevels levels or MaxSegments segments, an
// invalid segment, an id listed twice) is ErrInternal.
func sources(st Structure, pages Pages, r *run) ([]*source, error) {
	if len(st.Levels) > MaxLevels {
		return nil, fail(ErrInternal, RowidStructure, 0, "structure: levels")
	}
	n := 0
	for _, l := range st.Levels {
		n += len(l.Segments)
	}
	if n > MaxSegments {
		return nil, fail(ErrInternal, RowidStructure, 0, "structure: segments")
	}
	var seen [maxSegid/64 + 1]uint64
	out := make([]*source, 0, n)
	age := 0
	for li, l := range st.Levels {
		for rank := range len(l.Segments) {
			s := l.Segments[len(l.Segments)-1-rank]
			if !s.valid() || seen[s.ID/64]&(1<<(s.ID%64)) != 0 {
				return nil, fail(ErrInternal, RowidStructure, 0, "structure: a segment ParseStructure never returns")
			}
			seen[s.ID/64] |= 1 << (s.ID % 64)
			if !s.Empty() {
				c, err := newCursor(s, pages, r)
				if err != nil {
					return nil, err
				}
				out = append(out, &source{c: c, age: age, level: li, rank: rank})
			}
			age++
		}
	}
	return out, nil
}

// mergeHeap orders sources by their head entry: term, rowid, then age (newest first).
type mergeHeap []*source

func (h mergeHeap) less(i, j int) bool {
	a, b := &h[i].c.e, &h[j].c.e
	if c := bytes.Compare(a.Term, b.Term); c != 0 {
		return c < 0
	}
	if a.Rowid != b.Rowid {
		return a.Rowid < b.Rowid
	}
	return h[i].age < h[j].age
}

func (h *mergeHeap) push(s *source) {
	*h = append(*h, s)
	for i := len(*h) - 1; i > 0; {
		p := (i - 1) / 2
		if !h.less(i, p) {
			break
		}
		(*h)[i], (*h)[p] = (*h)[p], (*h)[i]
		i = p
	}
}

func (h *mergeHeap) pop() *source {
	old := *h
	top := old[0]
	last := len(old) - 1
	old[0] = old[last]
	old[last] = nil
	*h = old[:last]
	for i := 0; ; {
		l, m := 2*i+1, i
		if l < last && h.less(l, m) {
			m = l
		}
		if l+1 < last && h.less(l+1, m) {
			m = l + 1
		}
		if m == i {
			break
		}
		(*h)[i], (*h)[m] = (*h)[m], (*h)[i]
		i = m
	}
	return top
}

// ctxEvery is how many keys the merge visits between checks of the context (the cursors also
// check it at every leaf).
const ctxEvery = 4096

// merge is the engine's newest-wins merge (fts5MultiIterDoCompare, sqlite3.c:259981-260022): it
// visits every (term, rowid) key of srcs in term then rowid order and hands fn the sources whose
// head holds that key, newest first: the first is current, every other one superseded. The heads
// are compared, and handed to fn, before any cursor advances (each cursor reuses its buffers), and
// are valid only until fn returns. Every cursor error is returned as it is.
func merge(ctx context.Context, srcs []*source, fn func(g []*source) error) error {
	h := make(mergeHeap, 0, len(srcs))
	for _, s := range srcs {
		ok, err := s.c.safeNext(ctx)
		if err != nil {
			return err
		}
		if ok {
			h.push(s)
		}
	}
	g := make([]*source, 0, len(srcs))
	for n := 0; len(h) > 0; n++ {
		if n%ctxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		g = append(g[:0], h.pop())
		for len(h) > 0 && h[0].c.e.Rowid == g[0].c.e.Rowid && bytes.Equal(h[0].c.e.Term, g[0].c.e.Term) {
			g = append(g, h.pop())
		}
		if err := fn(g); err != nil {
			return err
		}
		for _, s := range g {
			ok, err := s.c.safeNext(ctx)
			if err != nil {
				return err
			}
			if ok {
				h.push(s)
			}
		}
	}
	return nil
}

func closeAll(srcs []*source) {
	for _, s := range srcs {
		s.c.close()
	}
}

// walk checks o, makes the cursors of st and merges them with fn, recovering a panic of its own
// code as ErrInternal; the cursors are closed (their charges freed) when it returns.
func walk(ctx context.Context, st Structure, pages Pages, o Opts, fn func(r *run) func(g []*source) error) (err error) {
	r, err := o.check()
	if err != nil {
		return err
	}
	srcs, err := sources(st, pages, r)
	defer closeAll(srcs)
	if err != nil {
		return err
	}
	defer func() {
		if recover() != nil {
			err = fail(ErrInternal, 0, 0, "resolve")
		}
	}()
	return merge(ctx, srcs, fn(r))
}

func hasColumn(ps []Pos, col int) bool {
	for _, p := range ps {
		if p.Col == col {
			return true
		}
	}
	return false
}

type groupKey struct {
	age   int
	rowid int64
}

// resolver is the state of one Resolve.
type resolver struct {
	charger
	r       *run
	entries int64
	groups  map[groupKey]*Version
	current map[string][]int64

	// the term being merged and the rowids whose current entry of it has a column-1 position
	term        []byte
	haveTerm    bool
	termLeaf    int64 // where the term's first entry starts: a refused charge at its end names it
	termOff     int
	pending     []int64
	termResidue bool // a superseded entry of the term has a column-1 position
	scratch     int64
}

// grow charges the growth of a scratch buffer from capacity have to want elements of size each.
func (z *resolver) grow(have, want int, size int64, rowid int64, off int) error {
	if err := z.alloc(int64(want-have)*size, rowid, off); err != nil {
		return err
	}
	z.scratch += int64(want-have) * size
	return nil
}

// key takes one (term, rowid) key: g[0] holds the current entry, every other source a superseded
// one.
func (z *resolver) key(g []*source) error {
	e := &g[0].c.e
	if !z.haveTerm || !bytes.Equal(e.Term, z.term) {
		if err := z.endTerm(); err != nil {
			return err
		}
		if len(e.Term) > cap(z.term) {
			nc := max(len(e.Term), 2*cap(z.term), 32)
			if err := z.grow(cap(z.term), nc, 1, e.Leaf, e.Offset); err != nil {
				return err
			}
			z.term = make([]byte, 0, nc)
		}
		z.term, z.haveTerm = append(z.term[:0], e.Term...), true
		z.termLeaf, z.termOff = e.Leaf, e.Offset
	}
	if hasColumn(e.Pos, 1) {
		if len(z.pending) == cap(z.pending) {
			nc := max(16, 2*cap(z.pending))
			if err := z.grow(cap(z.pending), nc, rowidSize, e.Leaf, e.Offset); err != nil {
				return err
			}
			z.pending = append(make([]int64, 0, nc), z.pending...)
		}
		z.pending = append(z.pending, e.Rowid)
	}
	for _, s := range g[1:] {
		se := s.c.e
		k := groupKey{s.age, se.Rowid}
		v, ok := z.groups[k]
		if !ok {
			if err := z.alloc(groupOverhead, se.Leaf, se.Offset); err != nil {
				return err
			}
			v = &Version{Segment: s.c.seg.ID, Level: s.level, AgeRank: s.rank, Rowid: se.Rowid}
			z.groups[k] = v
		}
		// every superseded entry counts, a delete marker too: a store of many superseded marker
		// groups reaches the cap (ErrLimit), never only the budget (plan 4I6d ruling T6a)
		z.entries++
		if z.entries > z.r.entryLimit {
			return fail(ErrLimit, se.Leaf, se.Offset, "resolve: more superseded entries than the entry limit")
		}
		if len(se.Pos) == 0 {
			continue
		}
		kept, err := z.keep(se)
		if err != nil {
			return err
		}
		if v.Entries, err = z.appendEntry(v.Entries, kept); err != nil {
			return err
		}
		z.termResidue = z.termResidue || hasColumn(se.Pos, 1)
	}
	return nil
}

// endTerm ends the term being merged: when a superseded entry of it has a column-1 position, its
// current column-1 rowids are kept in Current.
func (z *resolver) endTerm() error {
	if z.termResidue {
		ids := make([]int64, len(z.pending))
		if err := z.alloc(groupOverhead+int64(len(z.term))+rowidSize*int64(len(ids)), z.termLeaf, z.termOff); err != nil {
			return err
		}
		copy(ids, z.pending)
		z.current[string(z.term)] = ids
	}
	z.pending, z.termResidue = z.pending[:0], false
	return nil
}

// result builds the Result: versions with entries in order, marker-only groups counted and
// their charge freed, the scratch buffers' charge freed.
func (z *resolver) result() Result {
	res := Result{Current: z.current, Steps: z.r.steps}
	for _, v := range z.groups {
		if len(v.Entries) == 0 {
			res.MarkerOnly++
			z.free(groupOverhead)
			continue
		}
		v.Entries = z.clipEntries(v.Entries)
		res.Residue = append(res.Residue, *v)
	}
	slices.SortFunc(res.Residue, func(a, b Version) int {
		switch {
		case a.Level != b.Level:
			return a.Level - b.Level
		case a.AgeRank != b.AgeRank:
			return a.AgeRank - b.AgeRank
		case a.Rowid < b.Rowid:
			return -1
		case a.Rowid > b.Rowid:
			return 1
		}
		return 0
	})
	z.free(z.scratch)
	z.scratch = 0
	res.charged = z.charged
	return res
}

// Resolve applies the engine's newest-wins rule to every segment of st in one pass, one cursor
// per non-empty segment, newest first (design 6.2): for each (term, rowid) key the newest entry
// is current and every older one superseded. Superseded entries with positions are grouped by
// (segment, rowid) into Residue; groups of delete markers only are counted in MarkerOnly. A
// current entry is live data and is returned only through Current (and CurrentEntries).
//
// It is all or nothing: any error (a format error of any segment, ErrSteps, ErrLimit past the
// entry limit of superseded entries, delete markers included, ErrNoBudget, the page source's or the context's error) returns the zero Result
// with every charge freed, since the merge cannot tell superseded from current once a segment
// stops reading. A structure ParseStructure would not return is ErrInternal. The kept entries,
// versions and Current terms are charged to o.Budget (EntryOverhead, budget.go) and stay charged
// until Release; the cursors' buffers are freed on return.
func Resolve(ctx context.Context, st Structure, pages Pages, o Opts) (res Result, err error) {
	z := &resolver{groups: map[groupKey]*Version{}, current: map[string][]int64{}}
	defer func() {
		if err != nil {
			z.free(z.charged)
			res = Result{}
		}
	}()
	z.budget = o.Budget
	if err := walk(ctx, st, pages, o, func(r *run) func([]*source) error {
		z.r = r
		return z.key
	}); err != nil {
		return Result{}, err
	}
	if err := z.endTerm(); err != nil {
		return Result{}, err
	}
	return z.result(), nil
}

// CurrentEntries returns the current entries with positions (the live entries) of each named
// rowid, in term order, by the same merge as Resolve (a second pass, design 6.4.2 step 5). Every
// named rowid is a key of the map, with an empty list when it has no live entry. It is all or
// nothing as Resolve; past o.EntryLimit kept entries it is ErrLimit. The entries are copied and
// charged to o.Budget (groupOverhead a rowid, each entry as in Resolve); the caller frees the
// charge with ReleaseEntries.
func CurrentEntries(ctx context.Context, st Structure, pages Pages, rowids []int64, o Opts) (m map[int64][]Entry, err error) {
	c := charger{budget: o.Budget}
	defer func() {
		if err != nil {
			c.free(c.charged)
			m = nil
		}
	}()
	if _, err := o.check(); err != nil {
		return nil, err
	}
	out := map[int64][]Entry{}
	for _, id := range rowids {
		if _, ok := out[id]; !ok {
			if err := c.alloc(groupOverhead, 0, 0); err != nil {
				return nil, err
			}
			out[id] = nil
		}
	}
	var kept int64
	err = walk(ctx, st, pages, o, func(r *run) func([]*source) error {
		return func(g []*source) error {
			e := g[0].c.e
			es, want := out[e.Rowid]
			if !want || len(e.Pos) == 0 {
				return nil
			}
			kept++
			if kept > r.entryLimit {
				return fail(ErrLimit, e.Leaf, e.Offset, "current: more entries than the entry limit")
			}
			k, err := c.keep(e)
			if err != nil {
				return err
			}
			out[e.Rowid], err = c.appendEntry(es, k)
			return err
		}
	})
	if err != nil {
		return nil, err
	}
	for id, es := range out {
		if es != nil {
			out[id] = c.clipEntries(es)
		}
	}
	return out, nil
}
