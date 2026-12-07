package fts5

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
)

// liveFactor is the documented gap between the budget charge of a resolution and the live heap
// of what it keeps (the decode/postbox form): the charge covers each kept entry at EntryOverhead
// plus its term bytes and 16 bytes a position, each version and each Current term at
// groupOverhead, and each Current rowid at 8 bytes; the allocator's size classes stay
// uncharged.
const liveFactor = 1.25

// mapLeaves is a page source over a map that allocates nothing per lookup.
type mapLeaves map[int64][]byte

func (m mapLeaves) Leaf(_ context.Context, rowid int64) ([]byte, bool, error) {
	b, ok := m[rowid]
	return b, ok, nil
}

func liveHeap() int64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64())
}

// Design 6.1 ("retained residue entries charge term bytes plus 16 bytes per position plus a
// fixed EntryOverhead"), ruling BC3: the live heap of 100,000 kept residue entries is at most
// liveFactor times the charge Resolve leaves on the budget, Release frees exactly that charge, and
// a refusing budget is ErrNoBudget with the zero Result. The leaf bytes are not in the charge:
// the Pages owner holds them (the parser's sqlitedb.Context keeps every row it served charged
// until Close).
func TestFTS5ChargeCoversLiveHeap(t *testing.T) {
	const rowsN, words = 1000, 97 // each row: collectionId, itemId, 97 words, tags = 100 entries
	s := newEngineStore(t)
	// no merge may move the inserted rows' entries or their markers: every entry stays residue
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('automerge', 0)")
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('crisismerge', 1999)")
	var text []string
	for k := range words {
		text = append(text, fmt.Sprintf("k%d", k))
	}
	s.tx(func() {
		for r := range rowsN {
			s.insert(fmt.Sprintf("p4000002a0b%d", r+1), strings.Join(text, " "))
		}
	})
	s.tx(func() {
		for r := range rowsN {
			s.remove(fmt.Sprintf("p4000002a0b%d", r+1))
		}
	})
	rows := s.rows()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil {
		t.Fatal(err)
	}
	pages := mapLeaves(rows)
	b := &testBudget{}

	runtime.GC()
	before := liveHeap()
	res, err := Resolve(context.Background(), st, pages, Opts{Columns: 4, Budget: b})
	runtime.GC()
	live := liveHeap() - before
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, v := range res.Residue {
		n += len(v.Entries)
	}
	if n != rowsN*(words+3) {
		t.Fatalf("%d residue entries in %d versions, want %d; structure %+v, marker-only %d", n, len(res.Residue), rowsN*(words+3), st, res.MarkerOnly)
	}
	charge := res.Charged()
	if charge <= 0 || b.used != charge {
		t.Fatalf("the result holds %d, the budget %d", charge, b.used)
	}
	if float64(live) > liveFactor*float64(charge) {
		t.Errorf("live heap %d bytes > %.2f x charge %d (%.2fx)", live, liveFactor, charge, float64(live)/float64(charge))
	}
	t.Logf("live %d bytes, charged %d (%.2fx), %d entries", live, charge, float64(live)/float64(charge), n)
	runtime.KeepAlive(res)
	res.Release(b)
	if b.used != 0 || res.Charged() != 0 {
		t.Errorf("after Release the budget holds %d, the result %d", b.used, res.Charged())
	}

	refuse := &testBudget{limit: charge / 2}
	res, err = Resolve(context.Background(), st, pages, Opts{Columns: 4, Budget: refuse})
	var fe *Error
	if !errors.As(err, &fe) || !errors.Is(err, ErrNoBudget) || !reflect.DeepEqual(res, Result{}) || refuse.used != 0 {
		t.Errorf("a refusing budget: %v, %d versions, %d bytes charged; want ErrNoBudget, the zero Result, none", err, len(res.Residue), refuse.used)
	}
}

// Fix round 1 of plan 4I6d Task 6 (review M1): a version or a CurrentEntries list of many
// entries grows its backing array, and the charge covers it: the peak charge is at least the
// final charge plus one entrySlot per kept entry (the spare capacity and the clip's copy, held
// at once just before the clip), and nothing beyond the result stays charged.
func TestFTS5ChargeCoversGrowingLists(t *testing.T) {
	const words = 5000 // one rowid with 5,003 distinct terms
	var text []string
	for k := range words {
		text = append(text, fmt.Sprintf("w%d", k))
	}
	s := newEngineStore(t)
	s.insert("p4000002a0b1", strings.Join(text, " "))
	live := s.rows()
	s.remove("p4000002a0b1")
	removed := s.rows()

	st, err := ParseStructure(removed[RowidStructure])
	if err != nil {
		t.Fatal(err)
	}
	b := &peakBudget{}
	res, err := Resolve(context.Background(), st, mapLeaves(removed), Opts{Columns: 4, Budget: b})
	if err != nil || len(res.Residue) != 1 || len(res.Residue[0].Entries) != words+3 {
		t.Fatalf("Resolve: %v, %d versions", err, len(res.Residue))
	}
	n := int64(len(res.Residue[0].Entries))
	if b.used != res.Charged() || b.peak < res.Charged()+n*entrySlot {
		t.Errorf("Resolve: peak charge %d, final %d (budget %d); want the peak at least the final plus %d slots of %d bytes", b.peak, res.Charged(), b.used, n, entrySlot)
	}
	res.Release(b)

	st, err = ParseStructure(live[RowidStructure])
	if err != nil {
		t.Fatal(err)
	}
	b = &peakBudget{}
	m, err := CurrentEntries(context.Background(), st, mapLeaves(live), []int64{1}, Opts{Columns: 4, Budget: b})
	if err != nil || len(m[1]) != words+3 {
		t.Fatalf("CurrentEntries: %v, %d entries", err, len(m[1]))
	}
	final := b.used
	ReleaseEntries(b, m)
	if b.used != 0 || b.peak < final+int64(len(m[1]))*entrySlot {
		t.Errorf("CurrentEntries: peak charge %d, final %d, %d left after ReleaseEntries; want the peak at least the final plus %d slots", b.peak, final, b.used, len(m[1]))
	}
}
