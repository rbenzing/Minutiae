package postbox

import (
	"encoding/binary"
	"strconv"
)

// EntryField is one field of a message entry, in wire order (design section 4.7).
type EntryField uint8

// The fields of a message entry in the order the reader takes them; FEnd is "all read".
const (
	FType EntryField = iota
	FStableID
	FStableVersion
	FDataFlags
	FGloballyUniqueID
	FGlobalTags
	FGroupingKey
	FGroupStableID
	FLocalTags
	FThreadID
	FFlags
	FTags
	FForward
	FAuthor
	FText
	FAttributes
	FMedia
	FMediaRefs
	FCustomTags
	FEnd
)

var entryFieldNames = [...]string{
	"type", "stable_id", "stable_version", "data_flags", "globally_unique_id", "global_tags",
	"grouping_key", "group_stable_id", "local_tags", "thread_id", "flags", "tags", "forward", "author",
	"text", "attributes", "media", "media_refs", "custom_tags", "end",
}

// String is the field's name in the plan's facts (entry.layout); a value past FEnd is "field(N)".
func (f EntryField) String() string {
	if int(f) < len(entryFieldNames) {
		return entryFieldNames[f]
	}
	return "field(" + strconv.Itoa(int(f)) + ")"
}

// Forward is the forward info of a message (forward flags other than 0). Flags is the byte read;
// Author 0 means none. SourcePeer, SourceMessage, AuthorSignature, PSAType and ForwardFlags are
// read iff their bit (1, 2, 3, 4, 5) is set and are zero otherwise. The byte slices are
// sub-slices of the input.
type Forward struct {
	Flags           uint8
	Author          int64
	Date            int32
	SourcePeer      int64
	SourceMessage   MessageRef
	AuthorSignature []byte
	PSAType         []byte
	ForwardFlags    int32
}

// MessageRef is a message id as the forward info holds it: peer, namespace, id.
type MessageRef struct {
	Peer          int64
	Namespace, ID int32
}

// MediaRef is a referenced media: namespace and id.
type MediaRef struct {
	Namespace int32
	ID        int64
}

// Entry is a message entry (t7 value; design section 4.7). Done is the first field not read:
// FEnd when the whole entry was, else the field the read stopped in (the returned error says why).
// Fields at or after Done are zero, and each field is assigned only after it was read whole.
// StopOffset is where field Done begins (the end of the custom tags when Done is FEnd). Attributes
// and Media are the byte ranges of the embedded objects, each later read with ReadRoot; Text, the
// items and the forward's byte slices are sub-slices of the input. CustomTags is the count of
// custom tags (their bytes are not kept); HasCustomTags tells a count of zero from no tail.
type Entry struct {
	StableID, StableVersion uint32
	DataFlags               uint8
	GloballyUniqueID        int64
	GroupingKey, ThreadID   int64
	GlobalTags              uint32
	GroupStableID           uint32
	LocalTags, Flags, Tags  uint32
	Forward                 *Forward
	HasAuthor               bool
	Author                  int64
	Text                    []byte
	Attributes, Media       [][]byte
	MediaRefs               []MediaRef
	CustomTags              int
	HasCustomTags           bool
	Done                    EntryField
	StopOffset              int
	EFlags                  Flag
	charged                 int64
}

// Charged is what the entry's items charged to the budget (FieldOverhead for each attribute and
// media item, 16 bytes for each media ref); the caller frees it when it drops the entry. It is
// set on an error too, for the items read before it.
func (e Entry) Charged() int64 { return e.charged }

// mediaRefCharge is what one MediaRef (16 bytes) charges.
const mediaRefCharge = 16

// entryReader reads one entry. cur and start name the field being read and where it began.
type entryReader struct {
	b     []byte
	off   int
	bud   Budget
	cur   EntryField
	start int
	e     Entry
	fwd   Forward
}

func (r *entryReader) begin(f EntryField) { r.cur, r.start = f, r.off }

func (r *entryReader) u8() (byte, *Error) {
	if e := need(r.off, len(r.b), 1); e != nil {
		return 0, e
	}
	r.off++
	return r.b[r.off-1], nil
}

func (r *entryReader) u32() (uint32, *Error) {
	if e := need(r.off, len(r.b), 4); e != nil {
		return 0, e
	}
	r.off += 4
	return binary.LittleEndian.Uint32(r.b[r.off-4:]), nil
}

func (r *entryReader) i32() (int32, *Error) {
	v, e := r.u32()
	return int32(v), e //nolint:gosec // G115: the wire int32
}

func (r *entryReader) i64() (int64, *Error) {
	if e := need(r.off, len(r.b), 8); e != nil {
		return 0, e
	}
	r.off += 8
	return int64(binary.LittleEndian.Uint64(r.b[r.off-8:])), nil //nolint:gosec // G115: the wire int64
}

// bytes reads an int32 length and that many bytes, as a capped sub-slice of the input.
func (r *entryReader) bytes() ([]byte, *Error) {
	n, e := readLen(r.b, r.off, len(r.b))
	if e != nil {
		return nil, e
	}
	s := r.b[r.off+4 : r.off+4+n : r.off+4+n]
	r.off += 4 + n
	return s, nil
}

// count reads an element count whose elements are at least minSize bytes, before any element.
func (r *entryReader) count(minSize int) (int, *Error) {
	n, e := readCount(r.b, r.off, len(r.b), minSize)
	if e != nil {
		return 0, e
	}
	r.off += 4
	return n, nil
}

// charge charges cost to the budget; a refusal is ErrNoBudget.
func (r *entryReader) charge(cost int64) *Error {
	if r.bud.Alloc(cost) != nil {
		return &Error{Err: ErrNoBudget, Offset: r.off}
	}
	r.e.charged += cost
	return nil
}

// items reads a count and that many length-prefixed byte ranges, each charged FieldOverhead.
func (r *entryReader) items() ([][]byte, *Error) {
	n, e := r.count(4)
	if e != nil {
		return nil, e
	}
	out := [][]byte{}
	for range n {
		if e = r.charge(FieldOverhead); e != nil {
			return nil, e
		}
		s, e := r.bytes()
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, nil
}

// optional reads a data-flag field iff its bit of flags is set, in the order of design section
// 4.7, the read closure assigning the field only once it was read whole.
func (r *entryReader) optional(f EntryField, flags byte, bit uint, read func() *Error) *Error {
	r.begin(f)
	if flags&(1<<bit) == 0 {
		return nil
	}
	return read()
}

// forward reads the forward info after its flags byte (design section 4.7).
func (r *entryReader) forward() (*Forward, *Error) {
	fl, e := r.u8()
	if e != nil || fl == 0 {
		return nil, e
	}
	f := &r.fwd
	*f = Forward{Flags: fl}
	if f.Author, e = r.i64(); e != nil {
		return nil, e
	}
	if f.Date, e = r.i32(); e != nil {
		return nil, e
	}
	if fl&2 != 0 {
		if f.SourcePeer, e = r.i64(); e != nil {
			return nil, e
		}
	}
	if fl&4 != 0 {
		if f.SourceMessage.Peer, e = r.i64(); e != nil {
			return nil, e
		}
		if f.SourceMessage.Namespace, e = r.i32(); e != nil {
			return nil, e
		}
		if f.SourceMessage.ID, e = r.i32(); e != nil {
			return nil, e
		}
	}
	if fl&8 != 0 {
		if f.AuthorSignature, e = r.bytes(); e != nil {
			return nil, e
		}
	}
	if fl&16 != 0 {
		if f.PSAType, e = r.bytes(); e != nil {
			return nil, e
		}
	}
	if fl&32 != 0 {
		if f.ForwardFlags, e = r.i32(); e != nil {
			return nil, e
		}
	}
	return f, nil
}

// run reads the entry; on an error the field and where it began are r.cur and r.start.
func (r *entryReader) run() *Error {
	e := &r.e
	var err *Error
	r.begin(FType)
	t, err := r.u8()
	if err != nil {
		return err
	}
	if t != 0 {
		return &Error{Err: ErrEntryType, Offset: r.start}
	}
	r.begin(FStableID)
	if e.StableID, err = r.u32(); err != nil {
		return err
	}
	r.begin(FStableVersion)
	if e.StableVersion, err = r.u32(); err != nil {
		return err
	}
	r.begin(FDataFlags)
	df, err := r.u8()
	if err != nil {
		return err
	}
	e.DataFlags = df
	if err = r.optional(FGloballyUniqueID, df, 0, func() (x *Error) { e.GloballyUniqueID, x = r.i64(); return }); err != nil {
		return err
	}
	if err = r.optional(FGlobalTags, df, 1, func() (x *Error) { e.GlobalTags, x = r.u32(); return }); err != nil {
		return err
	}
	if err = r.optional(FGroupingKey, df, 2, func() (x *Error) { e.GroupingKey, x = r.i64(); return }); err != nil {
		return err
	}
	if err = r.optional(FGroupStableID, df, 3, func() (x *Error) { e.GroupStableID, x = r.u32(); return }); err != nil {
		return err
	}
	if err = r.optional(FLocalTags, df, 4, func() (x *Error) { e.LocalTags, x = r.u32(); return }); err != nil {
		return err
	}
	if err = r.optional(FThreadID, df, 5, func() (x *Error) { e.ThreadID, x = r.i64(); return }); err != nil {
		return err
	}
	r.begin(FFlags)
	if e.Flags, err = r.u32(); err != nil {
		return err
	}
	r.begin(FTags)
	if e.Tags, err = r.u32(); err != nil {
		return err
	}
	r.begin(FForward)
	if e.Forward, err = r.forward(); err != nil {
		return err
	}
	r.begin(FAuthor)
	ha, err := r.u8()
	if err != nil {
		return err
	}
	if ha == 1 { // the app reads an author iff the byte is 1 (:2473 ff.)
		if e.Author, err = r.i64(); err != nil {
			return err
		}
		e.HasAuthor = true
	}
	r.begin(FText)
	if e.Text, err = r.bytes(); err != nil {
		return err
	}
	r.begin(FAttributes)
	if e.Attributes, err = r.items(); err != nil {
		return err
	}
	r.begin(FMedia)
	if e.Media, err = r.items(); err != nil {
		return err
	}
	if err = r.mediaRefs(); err != nil {
		return err
	}
	return r.customTags()
}

func (r *entryReader) mediaRefs() *Error {
	r.begin(FMediaRefs)
	n, err := r.count(12)
	if err != nil {
		return err
	}
	out := []MediaRef{}
	for range n {
		if err = r.charge(mediaRefCharge); err != nil {
			return err
		}
		var m MediaRef
		if m.Namespace, err = r.i32(); err != nil {
			return err
		}
		if m.ID, err = r.i64(); err != nil {
			return err
		}
		out = append(out, m)
	}
	r.e.MediaRefs = out
	return nil
}

// customTags reads the custom tags iff bytes remain, and flags bytes after them.
func (r *entryReader) customTags() *Error {
	r.begin(FCustomTags)
	if r.off == len(r.b) {
		return nil
	}
	n, err := r.count(4)
	if err != nil {
		return err
	}
	for range n {
		if _, err = r.bytes(); err != nil {
			return err
		}
	}
	r.e.CustomTags, r.e.HasCustomTags = n, true
	if r.off < len(r.b) {
		r.e.EFlags |= FlagEntryTailUnknown
	}
	return nil
}

// ReadMessageEntry reads a message entry (design section 4.7; PB/MessageHistoryTable.swift:2473-2657
// at the pin) from the stored value v. It never reads past v, allocates nothing from a declared
// count or length (each is checked against the bytes that remain first), and charges each
// attribute and media item FieldOverhead and each media ref 16 bytes to o.Budget; the caller
// frees Entry.Charged() when it drops the entry. On an error the entry holds the fields read
// before the failed one, Done names it, and the error carries its name as Path. A type byte other
// than 0 is ErrEntryType; a recovered panic is ErrInternal.
func ReadMessageEntry(v []byte, o Opts) (e Entry, err error) {
	if len(v) > MaxValue {
		return Entry{}, &Error{Err: ErrTooLarge}
	}
	if o.Budget == nil {
		return Entry{}, &Error{Err: ErrNoBudget}
	}
	r := &entryReader{b: v, bud: o.Budget}
	defer func() {
		if rec := recover(); rec != nil {
			e = Entry{Done: r.cur, StopOffset: r.start, charged: r.e.charged}
			err = &Error{Err: ErrInternal, Offset: r.start, Path: r.cur.String()}
		}
	}()
	if pe := r.run(); pe != nil {
		pe.Path = r.cur.String()
		e = r.e
		e.Done, e.StopOffset = r.cur, r.start
		return e, pe
	}
	e = r.e
	e.Done, e.StopOffset = FEnd, r.off
	return e, nil
}
