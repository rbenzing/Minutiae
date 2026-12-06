package postbox

import (
	"encoding/binary"
	"slices"
)

// NamespaceReadState is the read state of one namespace of a peer (design section 4.3; a t14
// entry). A kind-0 (id-based) entry sets MaxIncomingReadID, MaxOutgoingReadID and MaxKnownID; a
// kind-1 (index-based) entry sets MaxIncomingRead and MaxOutgoingRead; the fields of the other
// kind are zero. Count and Flags are the wire values of either kind.
type NamespaceReadState struct {
	Namespace                                        int32
	Kind                                             uint8
	MaxIncomingReadID, MaxOutgoingReadID, MaxKnownID int32
	MaxIncomingRead, MaxOutgoingRead                 MessageIndex
	Count, Flags                                     int32
}

// MarkedUnread reports bit 0 of the state's flags, the marked-unread bit
// (PB/MessageHistoryReadStateTable.swift:69, :99; facts.tsv layout.t14.entry.kind0 and kind1).
func (s NamespaceReadState) MarkedUnread() bool { return s.Flags&1 != 0 }

// ReadStates is the read states of one peer (a t14 value) in wire order. Flags holds
// FlagDuplicateNamespace when a namespace occurs twice and FlagTrailingBytes when bytes follow
// the last entry.
type ReadStates struct {
	States  []NamespaceReadState
	Flags   Flag
	charged int64
}

// Charged is what the returned states charged to the budget (ReadStateCharge each); the caller
// frees it when it drops them. It is set on an error too, for the states returned with it.
func (r ReadStates) Charged() int64 { return r.charged }

// ReadStateCharge is what one returned NamespaceReadState charges (the 80-byte state on 64-bit
// and its share of the slice's growth; ruling F21). The live heap of MaxElements returned states
// measured 0.93 times their charge (TestPostboxReadStateChargeCoversLiveHeap).
const ReadStateCharge = 96

// The entry sizes of facts.tsv layout.t14.entry.kind0 (25) and kind1 (53, ruling A5).
const (
	readState0Size = 25
	readState1Size = 53
)

// ReadPeerReadStates reads the t14 value v (design section 4.3;
// PB/MessageHistoryReadStateTable.swift:46-99, facts.tsv layout.t14.entry.kind0 and kind1): an
// int32 entry count, then per entry the namespace, the kind byte and a kind-0 (25-byte) or
// kind-1 (53-byte) body. A negative count is ErrNegativeLength, and the count is checked against
// MaxElements and against the bytes left at 25 per entry before any entry (ErrCount, path "",
// Declared the count and Remaining the bytes after it). Each entry is read whole before it is kept,
// and each kept state charges ReadStateCharge to o.Budget (no budget or a refusal: ErrNoBudget).
// A kind other than 0 and 1 is ErrKind at the kind byte (the app reads any kind other than 0 as
// index-based but writes only 0 and 1, :56, :72, :529, :542); a cut entry is ErrTruncated at the
// entry's start with Declared its size; both carry the entry's index as path ("[1]").
//
// Partial result contract (ruling F12): on an error the states read wholly before the stop are
// returned with the error, and they are charged: the caller frees Charged() in every case,
// including an error, and must treat a partial result as partial (the states after the stop are
// unknown, never absent). A recovered panic is ErrInternal, with the states and charge so far.
func ReadPeerReadStates(v []byte, o Opts) (r ReadStates, err error) {
	if o.Budget == nil {
		return ReadStates{}, &Error{Err: ErrNoBudget}
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = &Error{Err: ErrInternal}
		}
	}()
	n, pe := readCount(v, 0, len(v), readState0Size)
	if pe != nil {
		return ReadStates{}, pe
	}
	off := 4
	for i := range n {
		s, size, pe := readState(v, off)
		if pe == nil && o.Budget.Alloc(ReadStateCharge) != nil {
			pe = &Error{Err: ErrNoBudget, Offset: off}
		}
		if pe != nil {
			pe.Path = index(i)
			r.Flags |= duplicates(r.States)
			return r, pe
		}
		r.charged += ReadStateCharge
		r.States = append(r.States, s)
		off += size
	}
	r.Flags |= duplicates(r.States)
	if off < len(v) {
		r.Flags |= FlagTrailingBytes
	}
	return r, nil
}

// readState reads the entry at off and returns it and its size.
func readState(v []byte, off int) (NamespaceReadState, int, *Error) {
	if pe := need(off, len(v), 5); pe != nil {
		return NamespaceReadState{}, 0, pe
	}
	le := binary.LittleEndian
	at := func(p int) int32 { return int32(le.Uint32(v[off+p:])) } //nolint:gosec // G115: the wire int32
	s := NamespaceReadState{Namespace: at(0), Kind: v[off+4]}
	size := readState0Size
	switch s.Kind {
	case 0:
	case 1:
		size = readState1Size
	default:
		return NamespaceReadState{}, 0, &Error{Err: ErrKind, Offset: off + 4}
	}
	if pe := need(off, len(v), size); pe != nil {
		return NamespaceReadState{}, 0, pe
	}
	if s.Kind == 0 {
		s.MaxIncomingReadID, s.MaxOutgoingReadID, s.MaxKnownID = at(5), at(9), at(13)
		s.Count, s.Flags = at(17), at(21)
		return s, size, nil
	}
	idx := func(p int) MessageIndex {
		return MessageIndex{
			Timestamp: at(p),
			PeerID:    int64(le.Uint64(v[off+p+4:])), //nolint:gosec // G115: the wire int64
			Namespace: at(p + 12),
			ID:        at(p + 16),
		}
	}
	s.MaxIncomingRead, s.MaxOutgoingRead = idx(5), idx(25)
	s.Count, s.Flags = at(45), at(49)
	return s, size, nil
}

// duplicates is FlagDuplicateNamespace when a namespace occurs twice among the states. It sorts
// a copy of the namespaces (4 bytes per state read, never a declared size), so it is O(n log n).
func duplicates(states []NamespaceReadState) Flag {
	if len(states) < 2 {
		return 0
	}
	ns := make([]int32, len(states))
	for i, s := range states {
		ns[i] = s.Namespace
	}
	slices.Sort(ns)
	for i := 1; i < len(ns); i++ {
		if ns[i] == ns[i-1] {
			return FlagDuplicateNamespace
		}
	}
	return 0
}
