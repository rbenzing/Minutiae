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
