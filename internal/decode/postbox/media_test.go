package postbox

import (
	"encoding/binary"
	"testing"
)

// The t6 layouts of facts.tsv at tools/fixtures/schemas/telegram-ios (pin 24638bc):
// layout.t6.direct  type:int8=0,length:int32le,object:root[length],ref_count:int32le
//
//	(MessageMediaTable.swift:152-164, read :42-47)
//
// layout.t6.reference  type:int8=1,peer:int64le,namespace:int32le,id:int32le,timestamp:int32le;21
//
//	(MessageMediaTable.swift:133-147, read :48-58)
func directEntry(obj []byte, count ...int32) []byte {
	b := cat([]byte{0}, lp(obj))
	for _, c := range count {
		b = append(b, le32(uint32(c))...)
	}
	return b
}

func referenceEntry(peer int64, ns, id, ts int32) []byte {
	return cat([]byte{1}, le64(uint64(peer)), le32(uint32(ns)), le32(uint32(id)), le32(uint32(ts)))
}

// Design section 4.2: a t6 value is a Direct entry (the medium's root object and its reference
// count) or a Reference entry (the index of the one message that embeds the medium).
func TestPostboxMediaEntryLayout(t *testing.T) {
	obj := fields().i32("a", 1).root(0x1234)
	in := directEntry(obj, 3)
	e, err := ReadMediaEntry(in)
	if err != nil || e.Kind != MediaDirect || string(e.Object) != string(obj) || cap(e.Object) != len(e.Object) ||
		!e.HasRefCount || e.RefCount != 3 || e.Flags != 0 {
		t.Fatalf("direct: %+v %v", e, err)
	}
	if &e.Object[0] != &in[5] {
		t.Errorf("direct: Object is not a sub-slice of the input")
	}

	const ts = 1700000000
	ref := referenceEntry(1000002, 0, 7, ts)
	if len(ref) != 21 {
		t.Fatalf("reference is %d bytes, want 21 (facts.tsv layout.t6.reference)", len(ref))
	}
	e, err = ReadMediaEntry(ref)
	if want := (MessageIndex{PeerID: 1000002, Namespace: 0, ID: 7, Timestamp: ts}); err != nil ||
		e.Kind != MediaReference || e.Ref != want || e.Object != nil || e.HasRefCount || e.Flags != 0 {
		t.Fatalf("reference: %+v %v", e, err)
	}

	for _, k := range []byte{2, 255} {
		_, err := ReadMediaEntry(cat([]byte{k}, ref[1:]))
		wantErr(t, "kind", err, ErrKind, 0, "kind")
	}
	_, err = ReadMediaEntry(nil)
	wantErr(t, "empty", err, ErrTruncated, 0, "kind")

	past := cat([]byte{0}, le32(uint32(len(obj)+1)), obj, le32(3))
	past = past[:len(past)-4]
	pe := wantErr(t, "length past the end", nil2(ReadMediaEntry(past)), ErrTruncated, 1, "object")
	if pe.Declared != int64(len(obj)+1) || pe.Remaining != int64(len(obj)) {
		t.Errorf("length past the end: declared %d remaining %d", pe.Declared, pe.Remaining)
	}
	wantErr(t, "negative", nil2(ReadMediaEntry(cat([]byte{0}, le32(0xFFFFFFFF), obj))), ErrNegativeLength, 1, "object")

	// A missing or cut count keeps the object (P9) and states no count.
	for _, cut := range []int{0, 1, 3} {
		v := directEntry(obj, 3)
		v = v[:5+len(obj)+cut]
		e, err = ReadMediaEntry(v)
		wantErr(t, "no count", err, ErrTruncated, 5+len(obj), "ref_count")
		if e.Kind != MediaDirect || string(e.Object) != string(obj) || e.HasRefCount || e.RefCount != 0 {
			t.Errorf("cut %d: %+v", cut, e)
		}
	}

	e, err = ReadMediaEntry(append(directEntry(obj, 3), 9))
	if err != nil || e.Flags != FlagTrailingBytes || e.RefCount != 3 {
		t.Errorf("direct trailing: %+v %v", e, err)
	}
	e, err = ReadMediaEntry(append(referenceEntry(1, 0, 1, 1), 9))
	if err != nil || e.Flags != FlagTrailingBytes {
		t.Errorf("reference trailing: %+v %v", e, err)
	}
	e, err = ReadMediaEntry(ref[:19])
	wantErr(t, "19-byte reference", err, ErrTruncated, 1, "ref")
	if e.Ref != (MessageIndex{}) {
		t.Errorf("19-byte reference: Ref %+v", e.Ref)
	}
}

func nil2(_ MediaEntry, err error) error { return err }

// The MediaId of facts.tsv layout.media_id (namespace:int32le,id:int64le, Media.swift:21) and the
// t6 key of layout.t6.key (namespace:int32be,id:int64be;12, MessageMediaTable.swift:28-32).
func TestPostboxMediaID(t *testing.T) {
	b := cat(le32(0xFFFFFFFE), le64(0x0102030405060708))
	r, err := ParseMediaID(b)
	if want := (MediaRef{Namespace: -2, ID: 0x0102030405060708}); err != nil || r != want {
		t.Fatalf("media id = %+v %v, want %+v", r, err, want)
	}
	for _, n := range []int{0, 11, 13} {
		_, err := ParseMediaID(make([]byte, n))
		pe := wantErr(t, "media id size", err, ErrMediaIDSize, 0, "")
		if pe.Declared != 12 || pe.Remaining != int64(n) {
			t.Errorf("%d bytes: declared %d remaining %d", n, pe.Declared, pe.Remaining)
		}
	}
	key := []byte{0xFF, 0xFF, 0xFF, 0xFE, 1, 2, 3, 4, 5, 6, 7, 8}
	if got := MediaKey(r); string(got) != string(key) {
		t.Errorf("MediaKey = % x, want % x", got, key)
	}
	mk := MessageKey{PeerID: 1<<32 | 1000002, Namespace: 1, Timestamp: -2, ID: 77}
	kb := mk.Bytes()
	if len(kb) != 20 || binary.BigEndian.Uint64(kb) != 1<<32|1000002 || binary.BigEndian.Uint32(kb[12:]) != 0xFFFFFFFE {
		t.Errorf("MessageKey.Bytes = % x", kb)
	}
	if back, err := ParseMessageKey(kb); err != nil || back != mk {
		t.Errorf("round-trip: %+v %v", back, err)
	}
}

// MessageIndex order: timestamp first, then namespace, id and the packed peer.
func TestPostboxCompareIndex(t *testing.T) {
	base := MessageIndex{PeerID: 5, Namespace: 1, ID: 10, Timestamp: 100}
	cases := []struct {
		a, b MessageIndex
		want int
	}{
		{base, base, 0},
		{base, MessageIndex{PeerID: 1, Namespace: 0, ID: 0, Timestamp: 101}, -1},
		{base, MessageIndex{PeerID: 9, Namespace: 9, ID: 99, Timestamp: 99}, 1},
		{base, MessageIndex{PeerID: 1, Namespace: 2, ID: 0, Timestamp: 100}, -1},
		{base, MessageIndex{PeerID: 1, Namespace: 1, ID: 9, Timestamp: 100}, 1},
		{base, MessageIndex{PeerID: 6, Namespace: 1, ID: 10, Timestamp: 100}, -1},
		{base, MessageIndex{PeerID: -1, Namespace: 1, ID: 10, Timestamp: 100}, 1},
	}
	for i, c := range cases {
		if got := CompareIndex(c.a, c.b); got != c.want {
			t.Errorf("case %d: %d, want %d", i, got, c.want)
		}
		if got := CompareIndex(c.b, c.a); got != -c.want {
			t.Errorf("case %d reversed: %d, want %d", i, got, -c.want)
		}
	}
}
