package postbox

import (
	"encoding/binary"
	"math"
)

// MessageKey is the key of a message row (t7): peerId int64, namespace, timestamp and id int32,
// all big-endian (design section 4.4; PB/MessageHistoryTable.swift:126-131, read :64-66).
type MessageKey struct {
	PeerID                   int64
	Namespace, Timestamp, ID int32
}

// keySize is the size of a message key.
const keySize = 20

// ParseMessageKey reads a message key: exactly 20 bytes, else ErrKeySize.
func ParseMessageKey(k []byte) (MessageKey, error) {
	if len(k) != keySize {
		return MessageKey{}, &Error{Err: ErrKeySize, Declared: keySize, Remaining: int64(len(k))}
	}
	be := binary.BigEndian
	return MessageKey{
		PeerID:    int64(be.Uint64(k)),      //nolint:gosec // G115: the wire int64
		Namespace: int32(be.Uint32(k[8:])),  //nolint:gosec // G115: the wire int32
		Timestamp: int32(be.Uint32(k[12:])), //nolint:gosec // G115: the wire int32
		ID:        int32(be.Uint32(k[16:])), //nolint:gosec // G115: the wire int32
	}, nil
}

// Bytes is the 20-byte big-endian key of the message (the inverse of ParseMessageKey).
func (k MessageKey) Bytes() []byte {
	b := make([]byte, 0, keySize)
	b = binary.BigEndian.AppendUint64(b, uint64(k.PeerID))    //nolint:gosec // G115: the wire int64
	b = binary.BigEndian.AppendUint32(b, uint32(k.Namespace)) //nolint:gosec // G115: the wire int32
	b = binary.BigEndian.AppendUint32(b, uint32(k.Timestamp)) //nolint:gosec // G115: the wire int32
	return binary.BigEndian.AppendUint32(b, uint32(k.ID))     //nolint:gosec // G115: the wire int32
}

// PeerID is a packed peer id split by design section 4.4 (PB/Peer.swift:148-181,195-236): the
// low 32 id bits at bit 0, the namespace (3 bits) at bit 32, the high id bits at bit 35. A value
// whose top 32 bits are 0x7fffffff with low 32 bits 0 is namespace .max (Max; ID is 0). In namespace 3 (secret chat)
// with zero high bits the id is the low 32 bits sign-extended. Canonical is false when Pack of
// the split differs from the value: the app packs namespace 7 with id 0 as the max form, so 7<<32
// is the one such int64 (Peer.swift _toInt64 at the pin).
type PeerID struct {
	Namespace int32
	ID        int64
	Max       bool
	Canonical bool
}

// SplitPeerID splits a packed peer id.
func SplitPeerID(n int64) PeerID {
	u := uint64(n) //nolint:gosec // G115: the bits of the packed id
	var p PeerID
	if u>>32 == 0x7fffffff && uint32(u) == 0 { //nolint:gosec // G115: the low 32 bits
		p = PeerID{Namespace: 7, Max: true}
	} else {
		low, high := u&0xffffffff, u>>35
		p = PeerID{Namespace: int32((u >> 32) & 7), ID: int64(high<<32 | low)} //nolint:gosec // G115: below 2^61
		if p.Namespace == 3 && high == 0 {
			p.ID = int64(int32(uint32(low))) //nolint:gosec // G115: the sign-extension the app applies
		}
	}
	p.Canonical = p.Pack() == n
	return p
}

// Pack is the packed int64 of the split: the inverse of SplitPeerID for a canonical value.
func (p PeerID) Pack() int64 {
	if p.Max || (p.Namespace == 7 && p.ID == 0) {
		return 0x7fffffff << 32
	}
	u := uint64(p.ID) //nolint:gosec // G115: the bits of the id
	high := (u >> 32) & 0x1fffffff
	if p.Namespace == 3 && p.ID >= math.MinInt32 && p.ID <= math.MaxInt32 {
		high = 0
	}
	return int64(uint64(p.Namespace&7)<<32 | u&0xffffffff | high<<35) //nolint:gosec // G115: the packed bits
}
