package postbox

import (
	"encoding/binary"
	"errors"
	"testing"
)

// Design section 4.4 (PB/MessageHistoryTable.swift:126-131, read :64-66): the message key is
// 20 bytes, peerId int64, namespace, timestamp and id int32, all big-endian.
func TestPostboxMessageKey(t *testing.T) {
	k := make([]byte, 0, 20)
	k = binary.BigEndian.AppendUint64(k, 1<<32|1000002)
	k = binary.BigEndian.AppendUint32(k, 1)
	k = binary.BigEndian.AppendUint32(k, 0xFFFFFFFE) // signed: -2
	k = binary.BigEndian.AppendUint32(k, 77)
	got, err := ParseMessageKey(k)
	if err != nil {
		t.Fatal(err)
	}
	if want := (MessageKey{PeerID: 1<<32 | 1000002, Namespace: 1, Timestamp: -2, ID: 77}); got != want {
		t.Errorf("key = %+v, want %+v", got, want)
	}
	for _, n := range []int{0, 19, 21} {
		_, err := ParseMessageKey(make([]byte, n))
		var pe *Error
		if !errors.Is(err, ErrKeySize) || !errors.As(err, &pe) || pe.Declared != 20 || pe.Remaining != int64(n) {
			t.Errorf("%d-byte key: %v", n, err)
		}
	}
}

// Design section 4.4 (PB/Peer.swift:148-181,195-236): low 32 id bits at bit 0, the 3-bit
// namespace at bit 32, high id bits at bit 35; 0x7fffffff<<32 is namespace .max (7); namespace 3
// with zero high bits sign-extends the low 32 bits.
func TestPostboxSplitPeerID(t *testing.T) {
	cases := []struct {
		name string
		n    int64
		want PeerID
	}{
		{"user", 0<<32 | 1000002, PeerID{Namespace: 0, ID: 1000002, Canonical: true}},
		{"group", 1<<32 | 5, PeerID{Namespace: 1, ID: 5, Canonical: true}},
		{"channel", 2<<32 | 3000001, PeerID{Namespace: 2, ID: 3000001, Canonical: true}},
		{"secret negative", 3<<32 | 0xFFFFFFFF, PeerID{Namespace: 3, ID: -1, Canonical: true}},
		{"secret positive", 3<<32 | 42, PeerID{Namespace: 3, ID: 42, Canonical: true}},
		{"high bits", 2<<32 | 7 | 5<<35, PeerID{Namespace: 2, ID: 5<<32 | 7, Canonical: true}},
		{"max", 0x7fffffff << 32, PeerID{Namespace: 7, Max: true, Canonical: true}},
		{"ns 7 id 0 is not the max form", 7 << 32, PeerID{Namespace: 7}},
		{"top bits of max, low bits set", 0x7fffffff<<32 | 9, PeerID{Namespace: 7, ID: 0x0fffffff<<32 | 9, Canonical: true}},
		{"ns 7 not max", 7<<32 | 9, PeerID{Namespace: 7, ID: 9, Canonical: true}},
	}
	for _, c := range cases {
		got := SplitPeerID(c.n)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.Canonical && got.Pack() != c.n {
			t.Errorf("%s: Pack %#x != %#x", c.name, got.Pack(), c.n)
		}
		if !got.Canonical && got.Pack() == c.n {
			t.Errorf("%s: non-canonical but Pack equals the input", c.name)
		}
	}
	// Namespace 7 with id 0 packs as the max form, so 7<<32 is the one value whose re-packing differs.
	if p := SplitPeerID(7 << 32); p.Pack() != 0x7fffffff<<32 {
		t.Errorf("ns 7 id 0 packs to %#x", p.Pack())
	}
	// Negative packed values (bit 63 set) split without a sign problem.
	if p := SplitPeerID(-1); !p.Canonical || p.Pack() != -1 {
		t.Errorf("-1: %+v", p)
	}
}
