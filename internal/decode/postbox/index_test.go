package postbox

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

func indexKeyBytes(peer byte, ns, id byte) []byte {
	k := make([]byte, 16)
	k[7] = peer
	k[11] = ns
	k[15] = id
	return k
}

// TestPostboxIndexKeyBytesRoundTrip (plan 4I6d Task 11): Bytes is ParseIndexKey's inverse, extremes and negative parts
// included, and gives the literal bytes of a key whose parts are all multi-byte.
func TestPostboxIndexKeyBytesRoundTrip(t *testing.T) {
	for _, k := range []IndexKey{
		{},
		{PeerID: 1, Namespace: 2, ID: 3},
		{PeerID: math.MinInt64, Namespace: math.MinInt32, ID: math.MinInt32},
		{PeerID: math.MaxInt64, Namespace: math.MaxInt32, ID: math.MaxInt32},
		{PeerID: -1, Namespace: -1, ID: -1},
	} {
		if back, err := ParseIndexKey(k.Bytes()); err != nil || back != k {
			t.Errorf("%+v: %+v, %v", k, back, err)
		}
	}
	lit := []byte{0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10, 0x01, 0x02, 0x03, 0x04, 0x7f, 0x6e, 0x5d, 0x4c}
	if got := (IndexKey{PeerID: -81985529216486896, Namespace: 16909060, ID: 2137939276}).Bytes(); !bytes.Equal(got, lit) {
		t.Errorf("bytes %x, want %x", got, lit)
	}
}

func TestPostboxIndexEntryLayout(t *testing.T) {
	k, err := ParseIndexKey(indexKeyBytes(1, 0, 42))
	if err != nil || k != (IndexKey{PeerID: 1, Namespace: 0, ID: 42}) {
		t.Fatalf("key = %+v, %v", k, err)
	}
	// a literal vector of multi-byte parts, the peer negative (ruling T7a): pins the big-endian offsets 0, 8 and 12
	lit := []byte{0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10, 0x01, 0x02, 0x03, 0x04, 0x7f, 0x6e, 0x5d, 0x4c}
	k, err = ParseIndexKey(lit)
	if want := (IndexKey{PeerID: -81985529216486896, Namespace: 16909060, ID: 2137939276}); err != nil || k != want {
		t.Errorf("literal key = %+v, %v; want %+v", k, err, want)
	}
	for _, n := range []int{15, 17} {
		_, err := ParseIndexKey(make([]byte, n))
		var pe *Error
		if !errors.Is(err, ErrIndexKeySize) || !errors.As(err, &pe) || pe.Declared != 16 || pe.Remaining != int64(n) {
			t.Errorf("%d bytes: %v", n, err)
		}
	}
	mk := IndexKey{PeerID: -5, Namespace: 3, ID: 99}.MessageKey(1700000000)
	back, err := ParseMessageKey(mk.Bytes())
	if err != nil || back != mk || mk.Timestamp != 1700000000 || mk.PeerID != -5 || mk.ID != 99 {
		t.Errorf("round trip = %+v, %v", back, err)
	}

	e, err := ReadIndexEntry([]byte{2, 0x10, 0x27, 0, 0})
	if err != nil || e.Flags != 2 || !e.Incoming() || e.EntryType() != 0 || e.Timestamp != 10000 || e.TailLen != 0 {
		t.Fatalf("entry = %+v, %v", e, err)
	}
	e, err = ReadIndexEntry([]byte{2, 0x10, 0x27, 0, 0, 7, 8, 9})
	if err != nil || e.TailLen != 3 {
		t.Errorf("tail = %+v, %v", e, err)
	}
	_, err = ReadIndexEntry([]byte{2, 0x10, 0x27, 0})
	var pe *Error
	if !errors.Is(err, ErrTruncated) || !errors.As(err, &pe) || pe.Declared != 5 || pe.Remaining != 4 {
		t.Errorf("4 bytes: %v", err)
	}
	e, err = ReadIndexEntry([]byte{1, 0, 0, 0, 0})
	if err != nil || e.EntryType() != 1 || e.Incoming() {
		t.Errorf("flags 1 = %+v, %v", e, err)
	}
	e, _ = ReadIndexEntry([]byte{0, 0, 0, 0, 0x80})
	if e.Timestamp >= 0 {
		t.Errorf("timestamp = %d, want negative", e.Timestamp)
	}
}
