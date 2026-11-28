package postbox

import "encoding/binary"

// MediaKind is the type byte of a t6 media entry (MediaEntryType, PB/MessageMediaTable.swift:3-6).
type MediaKind uint8

// The two media entry kinds the app writes.
const (
	// MediaDirect: the medium's root object and its reference count.
	MediaDirect MediaKind = 0
	// MediaReference: the index of the one message whose entry embeds the medium.
	MediaReference MediaKind = 1
)

// MessageIndex is a message id (peer, namespace, id) and its timestamp, as a t6 Reference entry
// and a t14 index-based read state hold it.
type MessageIndex struct {
	PeerID                   int64
	Namespace, ID, Timestamp int32
}

// CompareIndex orders two indexes by timestamp, then namespace, then id, then the packed peer
// (signed), and returns -1, 0 or 1.
func CompareIndex(a, b MessageIndex) int {
	if c := order(a.Timestamp, b.Timestamp); c != 0 {
		return c
	}
	if c := order(a.Namespace, b.Namespace); c != 0 {
		return c
	}
	if c := order(a.ID, b.ID); c != 0 {
		return c
	}
	return order(a.PeerID, b.PeerID)
}

// MediaEntry is one t6 value (design section 4.2). A Direct entry holds Object, the bytes of the
// medium's stored value (later read with ReadRoot; a sub-slice of the input with cap == len), and
// RefCount when HasRefCount. A Reference entry holds Ref. Flags holds FlagTrailingBytes when bytes
// follow the entry.
type MediaEntry struct {
	Kind        MediaKind
	Object      []byte
	RefCount    int32
	HasRefCount bool
	Ref         MessageIndex
	Flags       Flag
}

// referenceSize is the size of a Reference entry after its type byte (facts.tsv
// layout.t6.reference: 21 bytes with the type byte).
const referenceSize = 20

// ReadMediaEntry reads the t6 value v (design section 4.2; PB/MessageMediaTable.swift, facts.tsv
// layout.t6.direct and layout.t6.reference). It allocates nothing and reads nothing past v. A
// type byte other than 0 and 1 is ErrKind (path "kind"). A Direct object length that is negative
// is ErrNegativeLength and one past the end ErrTruncated (path "object"). A missing or cut
// reference count is ErrTruncated at the count's offset (path "ref_count") with Kind and Object
// kept and HasRefCount false (plan P9: the app reads the count only when it changes it). A cut
// Reference is ErrTruncated (path "ref") with Ref zero. A recovered panic is ErrInternal.
func ReadMediaEntry(v []byte) (e MediaEntry, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, err = MediaEntry{}, &Error{Err: ErrInternal}
		}
	}()
	if pe := need(0, len(v), 1); pe != nil {
		pe.Path = "kind"
		return MediaEntry{}, pe
	}
	le := binary.LittleEndian
	switch MediaKind(v[0]) {
	case MediaDirect:
		n, pe := readLen(v, 1, len(v))
		if pe != nil {
			pe.Path = "object"
			return MediaEntry{}, pe
		}
		e = MediaEntry{Kind: MediaDirect, Object: v[5 : 5+n : 5+n]}
		at := 5 + n
		if pe := need(at, len(v), 4); pe != nil {
			pe.Path = "ref_count"
			return e, pe
		}
		e.RefCount, e.HasRefCount = int32(le.Uint32(v[at:])), true //nolint:gosec // G115: the wire int32
		if at+4 < len(v) {
			e.Flags |= FlagTrailingBytes
		}
		return e, nil
	case MediaReference:
		if pe := need(1, len(v), referenceSize); pe != nil {
			pe.Path = "ref"
			return MediaEntry{Kind: MediaReference}, pe
		}
		e = MediaEntry{Kind: MediaReference, Ref: MessageIndex{
			PeerID:    int64(le.Uint64(v[1:])),  //nolint:gosec // G115: the wire int64
			Namespace: int32(le.Uint32(v[9:])),  //nolint:gosec // G115: the wire int32
			ID:        int32(le.Uint32(v[13:])), //nolint:gosec // G115: the wire int32
			Timestamp: int32(le.Uint32(v[17:])), //nolint:gosec // G115: the wire int32
		}}
		if 1+referenceSize < len(v) {
			e.Flags |= FlagTrailingBytes
		}
		return e, nil
	}
	return MediaEntry{}, &Error{Err: ErrKind, Path: "kind"}
}

// mediaIDSize is the size of a MediaId and of a t6 key.
const mediaIDSize = 12

// ParseMediaID reads a MediaId as the app stores it inside values (facts.tsv layout.media_id;
// PB/Media.swift:21): exactly 12 bytes, namespace int32 then id int64, little-endian; else
// ErrMediaIDSize with Declared 12 and Remaining the bytes given.
func ParseMediaID(b []byte) (MediaRef, error) {
	if len(b) != mediaIDSize {
		return MediaRef{}, &Error{Err: ErrMediaIDSize, Declared: mediaIDSize, Remaining: int64(len(b))}
	}
	le := binary.LittleEndian
	return MediaRef{
		Namespace: int32(le.Uint32(b)),     //nolint:gosec // G115: the wire int32
		ID:        int64(le.Uint64(b[4:])), //nolint:gosec // G115: the wire int64
	}, nil
}

// MediaKey is the t6 key of a medium (facts.tsv layout.t6.key; PB/MessageMediaTable.swift:28-32):
// 12 bytes, namespace int32 then id int64, big-endian.
func MediaKey(r MediaRef) []byte {
	b := make([]byte, 0, mediaIDSize)
	b = binary.BigEndian.AppendUint32(b, uint32(r.Namespace)) //nolint:gosec // G115: the wire int32
	return binary.BigEndian.AppendUint64(b, uint64(r.ID))     //nolint:gosec // G115: the wire int64
}

// order is -1, 0 or 1 as a is less than, equal to or greater than b.
func order[T int32 | int64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
