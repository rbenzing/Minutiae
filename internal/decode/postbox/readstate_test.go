package postbox

import (
	"errors"
	"runtime"
	"testing"
)

// The t14 layouts of facts.tsv at tools/fixtures/schemas/telegram-ios (pin 24638bc,
// MessageHistoryReadStateTable.swift): the value is an int32le entry count (:46-47), then
// layout.t14.entry.kind0  namespace:int32le,kind:int8=0,max_incoming_read_id:int32le,
//
//	max_outgoing_read_id:int32le,max_known_id:int32le,count:int32le,flags:int32le;25 (:50-71)
//
// layout.t14.entry.kind1  namespace:int32le,kind:int8=1,in_timestamp:int32le,in_peer:int64le,
//
//	in_namespace:int32le,in_id:int32le,out_timestamp:int32le,out_peer:int64le,
//	out_namespace:int32le,out_id:int32le,count:int32le,flags:int32le;53 (:73-99, ruling A5)
func kind0(ns, in, out, known, count, flags int32) []byte {
	return cat(le32(uint32(ns)), []byte{0}, le32(uint32(in)), le32(uint32(out)), le32(uint32(known)),
		le32(uint32(count)), le32(uint32(flags)))
}

func kind1(ns int32, in, out MessageIndex, count, flags int32) []byte {
	idx := func(m MessageIndex) []byte {
		return cat(le32(uint32(m.Timestamp)), le64(uint64(m.PeerID)), le32(uint32(m.Namespace)), le32(uint32(m.ID)))
	}
	return cat(le32(uint32(ns)), []byte{1}, idx(in), idx(out), le32(uint32(count)), le32(uint32(flags)))
}

func states(entries ...[]byte) []byte {
	return cat(append([][]byte{le32(uint32(len(entries)))}, entries...)...)
}

// Design section 4.3 and ruling A5: the read states of one peer, a kind-0 (id-based, 25 bytes)
// or kind-1 (index-based, 53 bytes) entry per namespace.
func TestPostboxReadStateLayout(t *testing.T) {
	in := MessageIndex{PeerID: 1000002, Namespace: 0, ID: 40, Timestamp: 1700000000}
	out := MessageIndex{PeerID: 1000002, Namespace: 0, ID: 41, Timestamp: 1700000100}
	e0, e1 := kind0(0, 10, 11, 12, 3, 1), kind1(1, in, out, 4, 2)
	if len(e0) != 25 || len(e1) != 53 {
		t.Fatalf("entries are %d and %d bytes, want 25 and 53", len(e0), len(e1))
	}
	bud := open()
	r, err := ReadPeerReadStates(states(e0, e1), Opts{Budget: bud})
	if err != nil || len(r.States) != 2 || r.Flags != 0 {
		t.Fatalf("two states: %+v %v", r, err)
	}
	want0 := NamespaceReadState{Namespace: 0, Kind: 0, MaxIncomingReadID: 10, MaxOutgoingReadID: 11, MaxKnownID: 12, Count: 3, Flags: 1}
	want1 := NamespaceReadState{Namespace: 1, Kind: 1, MaxIncomingRead: in, MaxOutgoingRead: out, Count: 4, Flags: 2}
	if r.States[0] != want0 || r.States[1] != want1 {
		t.Errorf("states %+v, want %+v and %+v", r.States, want0, want1)
	}
	if !r.States[0].MarkedUnread() || r.States[1].MarkedUnread() {
		t.Errorf("marked unread by bit 0: %v %v", r.States[0].MarkedUnread(), r.States[1].MarkedUnread())
	}
	if r.Charged() != 2*96 || bud.held != 2*96 {
		t.Errorf("charged %d, budget holds %d, want %d", r.Charged(), bud.held, 2*96)
	}
	bud.Free(r.Charged())
	if bud.held != 0 {
		t.Errorf("after the caller frees Charged() the budget holds %d", bud.held)
	}

	// One byte less of either entry: ErrTruncated at the cut entry, the entries before it kept.
	v := states(e1)
	r, err = ReadPeerReadStates(v[:len(v)-1], opts())
	pe := wantErr(t, "kind-1 cut", err, ErrTruncated, 4, "[0]")
	if pe.Declared != 53 || pe.Remaining != 52 || len(r.States) != 0 {
		t.Errorf("kind-1 cut: %+v %+v", pe, r)
	}
	v = states(e1, e0)
	r, err = ReadPeerReadStates(v[:len(v)-1], opts())
	wantErr(t, "kind-0 cut", err, ErrTruncated, 4+53, "[1]")
	if len(r.States) != 1 || r.States[0] != want1 {
		t.Errorf("kind-0 cut: %+v", r)
	}

	// A count whose entries at 25 bytes cannot fit is refused before any entry, with the declared count and the bytes
	// that remained after it (T3b M1); a negative count is ErrNegativeLength (T3b M2).
	for _, c := range []struct {
		v                   []byte
		declared, remaining int64
	}{{cat(le32(0x7fffffff), make([]byte, 60)), 0x7fffffff, 60}, {cat(le32(3), make([]byte, 56)), 3, 56}} {
		bud := open()
		r, err := ReadPeerReadStates(c.v, Opts{Budget: bud})
		pe := wantErr(t, "count", err, ErrCount, 0, "")
		if pe.Declared != c.declared || pe.Remaining != c.remaining || len(r.States) != 0 || bud.held != 0 {
			t.Errorf("count: declared %d, remaining %d (want %d, %d); %+v held %d", pe.Declared, pe.Remaining, c.declared, c.remaining, r, bud.held)
		}
	}
	r, err = ReadPeerReadStates(cat(le32(0xffffffff), e0), opts())
	if pe := wantErr(t, "negative count", err, ErrNegativeLength, 0, ""); pe.Declared != 0 || len(r.States) != 0 {
		t.Errorf("negative count: declared %d, %+v", pe.Declared, r)
	}
	_, err = ReadPeerReadStates(nil, opts())
	wantErr(t, "empty", err, ErrTruncated, 0, "")

	// Kind 2 after a good entry: the good state and ErrKind at the bad entry's kind byte.
	bad := kind0(1, 0, 0, 0, 0, 0)
	bad[4] = 2
	bud = open()
	r, err = ReadPeerReadStates(states(e0, bad), Opts{Budget: bud})
	wantErr(t, "kind 2", err, ErrKind, 4+25+4, "[1]")
	if len(r.States) != 1 || r.States[0] != want0 || r.Charged() != 96 || bud.held != 96 {
		t.Errorf("kind 2: %+v charged %d held %d", r, r.Charged(), bud.held)
	}

	// A namespace seen twice is a fact, not an error; bytes after the entries are flagged.
	r, err = ReadPeerReadStates(states(e0, kind0(0, 1, 1, 1, 0, 0)), opts())
	if err != nil || len(r.States) != 2 || r.Flags != FlagDuplicateNamespace {
		t.Errorf("namespace twice: %+v %v", r, err)
	}
	r, err = ReadPeerReadStates(append(states(e0), 7), opts())
	if err != nil || len(r.States) != 1 || r.Flags != FlagTrailingBytes {
		t.Errorf("trailing: %+v %v", r, err)
	}

	// A refusing budget: ErrNoBudget at the first entry, nothing returned or charged.
	r, err = ReadPeerReadStates(states(e0), Opts{Budget: &testBudget{refuse: true}})
	if !errors.Is(err, ErrNoBudget) || len(r.States) != 0 || r.Charged() != 0 {
		t.Errorf("refused: %+v %v", r, err)
	}
	if _, err = ReadPeerReadStates(states(e0), Opts{}); !errors.Is(err, ErrNoBudget) {
		t.Errorf("no budget: %v", err)
	}
}

// TestPostboxReadStateChargeCoversLiveHeap (plan 4I6b ruling F21, T3b M3): ReadStateCharge (96 bytes) covers what a
// returned state holds on the heap: the live heap of MaxElements kind-1 states, the largest a value may declare, is at
// most liveFactor times their charge, as TestPostboxBudgetCoversLiveHeap measures for a Field.
func TestPostboxReadStateChargeCoversLiveHeap(t *testing.T) {
	entries := make([][]byte, MaxElements)
	e1 := kind1(1, MessageIndex{PeerID: 1, ID: 2, Timestamp: 3}, MessageIndex{PeerID: 1, ID: 4, Timestamp: 5}, 0, 0)
	for i := range entries {
		entries[i] = e1
	}
	v := states(entries...)
	bud := open()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r, err := ReadPeerReadStates(v, Opts{Budget: bud})
	runtime.GC()
	runtime.ReadMemStats(&after)
	if err != nil || len(r.States) != MaxElements {
		t.Fatalf("%d states: %v", len(r.States), err)
	}
	live := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	if want := int64(MaxElements) * ReadStateCharge; r.Charged() != want || bud.held != want {
		t.Errorf("Charged %d, budget holds %d; want %d", r.Charged(), bud.held, want)
	}
	if float64(live) > liveFactor*float64(r.Charged()) {
		t.Errorf("live heap %d bytes > %.2f x charge %d (%.2fx)", live, liveFactor, r.Charged(), float64(live)/float64(r.Charged()))
	}
	t.Logf("live %d bytes, charged %d (%.2fx)", live, r.Charged(), float64(live)/float64(r.Charged()))
	runtime.KeepAlive(r)
	runtime.KeepAlive(v)
}
