package postbox

import "encoding/binary"

// IndexKey is the key of a message-index row (t4): peerId int64, namespace and id int32, all
// big-endian, 16 bytes (PB/MessageHistoryIndexTable.swift:16-27). It carries no timestamp: the
// timestamp lives in the row's value.
type IndexKey struct {
	PeerID        int64
	Namespace, ID int32
}

// indexKeySize is the size of a message-index key.
const indexKeySize = 16

// indexEntryMin is the size of the fixed part of a message-index value: a flags byte and an
// int32 timestamp.
const indexEntryMin = 5

// ParseIndexKey reads a message-index key: exactly 16 bytes, else ErrIndexKeySize.
func ParseIndexKey(k []byte) (IndexKey, error) {
	if len(k) != indexKeySize {
		return IndexKey{}, &Error{Err: ErrIndexKeySize, Declared: indexKeySize, Remaining: int64(len(k))}
	}
	be := binary.BigEndian
	return IndexKey{
		PeerID:    int64(be.Uint64(k)),      //nolint:gosec // G115: the wire int64
		Namespace: int32(be.Uint32(k[8:])),  //nolint:gosec // G115: the wire int32
		ID:        int32(be.Uint32(k[12:])), //nolint:gosec // G115: the wire int32
	}, nil
}

// Bytes is the key as stored: ParseIndexKey's inverse.
func (k IndexKey) Bytes() []byte {
	be := binary.BigEndian
	b := be.AppendUint64(make([]byte, 0, indexKeySize), uint64(k.PeerID)) //nolint:gosec // G115: the bits are stored
	b = be.AppendUint32(b, uint32(k.Namespace))                           //nolint:gosec // G115: the bits are stored
	return be.AppendUint32(b, uint32(k.ID))                               //nolint:gosec // G115: the bits are stored
}

// MessageKey is the t7 message key of the indexed message at the given timestamp.
func (k IndexKey) MessageKey(timestamp int32) MessageKey {
	return MessageKey{PeerID: k.PeerID, Namespace: k.Namespace, Timestamp: timestamp, ID: k.ID}
}

// IndexEntry is the fixed part of a message-index value (t4): a flags byte (bit 0 the entry
// type, bit 1 incoming) and the message timestamp as a little-endian int32
// (PB/MessageHistoryIndexTable.swift:59-65). TailLen is the count of bytes after the fixed
// part; the reader states them and does not read them.
type IndexEntry struct {
	Flags     uint8
	Timestamp int32
	TailLen   int
}

// EntryType is bit 0 of the flags. The reader states it; the caller decides what a value of 1
// means.
func (e IndexEntry) EntryType() uint8 { return e.Flags & 1 }

// Incoming is bit 1 of the flags.
func (e IndexEntry) Incoming() bool { return e.Flags&2 != 0 }

// ReadIndexEntry reads the fixed part of a message-index value. Fewer than 5 bytes is
// ErrTruncated; a recovered panic is ErrInternal. It allocates nothing.
func ReadIndexEntry(v []byte) (e IndexEntry, err error) {
	defer func() {
		if recover() != nil {
			e, err = IndexEntry{}, &Error{Err: ErrInternal}
		}
	}()
	if len(v) < indexEntryMin {
		return IndexEntry{}, &Error{Err: ErrTruncated, Declared: indexEntryMin, Remaining: int64(len(v))}
	}
	return IndexEntry{
		Flags:     v[0],
		Timestamp: int32(binary.LittleEndian.Uint32(v[1:])), //nolint:gosec // G115: the wire int32
		TailLen:   len(v) - indexEntryMin,
	}, nil
}
