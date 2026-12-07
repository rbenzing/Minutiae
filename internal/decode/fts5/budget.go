package fts5

import (
	"bytes"
	"slices"
)

// EntryOverhead is what each entry a resolution keeps charges to the budget besides its term
// bytes and posSize (16) bytes a position: the Entry itself (80 bytes on a 64-bit host) and the
// allocator's rounding of its term and positions. TestFTS5ChargeCoversLiveHeap measures the live
// heap of 100,000 kept entries against the charge.
const EntryOverhead = 80

// groupOverhead is what each kept version, each Current term and each rowid CurrentEntries is
// asked for charges: a map entry and the Version (or the slice header) it names.
const groupOverhead = 128

// rowidSize is what one rowid of Result.Current charges.
const rowidSize = 8

// entrySlot is one Entry in the backing array of a growing entry list (80 bytes on a 64-bit
// host). A kept entry's EntryOverhead covers its slot in the final, clipped list; while a list
// grows, every slot of its backing array is charged again here, so the spare capacity and the
// copies made while growing and clipping are covered too.
const entrySlot = 80

// entryCharge is what a kept entry charges.
func entryCharge(e Entry) int64 {
	return EntryOverhead + int64(len(e.Term)) + posSize*int64(len(e.Pos))
}

// charger tracks what one resolution has charged to its budget.
type charger struct {
	budget  Budget
	charged int64
}

// alloc charges n; a refusal is ErrNoBudget at (rowid, off).
func (c *charger) alloc(n int64, rowid int64, off int) error {
	if c.budget.Alloc(n) != nil {
		return fail(ErrNoBudget, rowid, off, "budget")
	}
	c.charged += n
	return nil
}

func (c *charger) free(n int64) {
	if n != 0 {
		c.budget.Free(n)
		c.charged -= n
	}
}

// keep copies e out of the cursor's buffers (they are reused by its next entry), charging the
// copy first.
func (c *charger) keep(e Entry) (Entry, error) {
	if err := c.alloc(entryCharge(e), e.Leaf, e.Offset); err != nil {
		return Entry{}, err
	}
	e.Term = bytes.Clone(e.Term)
	e.Pos = slices.Clone(e.Pos)
	return e, nil
}

// appendEntry appends e to es. When es is full it charges a backing array of twice the slots,
// copies es into it and frees the old array's slots, so the charge covers both arrays while they
// coexist.
func (c *charger) appendEntry(es []Entry, e Entry) ([]Entry, error) {
	if len(es) == cap(es) {
		nc := max(4, 2*cap(es))
		if err := c.alloc(int64(nc)*entrySlot, e.Leaf, e.Offset); err != nil {
			return es, err
		}
		grown := make([]Entry, len(es), nc)
		copy(grown, es)
		c.free(int64(cap(es)) * entrySlot)
		es = grown
	}
	return append(es, e), nil
}

// clipEntries returns es at its exact length (a copy when it has spare capacity) and frees the
// slots of its growing backing array: the kept entries' EntryOverhead covers the result.
func (c *charger) clipEntries(es []Entry) []Entry {
	slots := int64(cap(es)) * entrySlot
	if cap(es) > len(es) {
		es = append(make([]Entry, 0, len(es)), es...)
	}
	c.free(slots)
	return es
}

// Charged is what r holds charged to the budget it was resolved with: its kept entries, its
// versions and its Current terms and rowids. The leaf bytes are not in it: the Pages owner holds
// them.
func (r *Result) Charged() int64 { return r.charged }

// Release frees exactly Charged() to b, the budget r was resolved with. r stays readable; a
// second Release frees nothing.
func (r *Result) Release(b Budget) {
	if r.charged != 0 {
		b.Free(r.charged)
		r.charged = 0
	}
}

// ReleaseEntries frees to b, the budget CurrentEntries was given, exactly what it charged for m:
// groupOverhead a rowid and the charge of every entry. m must be as CurrentEntries returned it.
func ReleaseEntries(b Budget, m map[int64][]Entry) {
	var n int64
	for _, es := range m {
		n += groupOverhead
		for _, e := range es {
			n += entryCharge(e)
		}
	}
	if n != 0 {
		b.Free(n)
	}
}
