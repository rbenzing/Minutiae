package postbox

import (
	"errors"
	"fmt"
	"testing"
)

// seg is one field of a test entry: the field and its bytes.
type seg struct {
	f EntryField
	b []byte
}

func joinSegs(segs []seg) []byte {
	var b []byte
	for _, s := range segs {
		b = append(b, s.b...)
	}
	return b
}

// layoutVector is the message entry of facts.tsv row entry.layout at tools/fixtures/schemas/
// telegram-ios (pin 24638bc, MessageHistoryTable.swift:2473, readIntermediateEntry; the rows at
// release-11.5 and release-12.6 are the same): every data-flag bit (0x3f) and every forward bit
// (0x3e) set, thread_id, PSA, forward flags and custom_tags present. The values are made up.
func layoutVector() []seg {
	fwd := cat([]byte{0x3e}, le64(555), le32(1700000000), le64(0x0200000000+99),
		le64(0x0200000000+98), le32(3), le32(4), lp([]byte("sig")), lp([]byte("psa")), le32(0x21))
	return []seg{
		{FType, []byte{0}},
		{FStableID, le32(11)},
		{FStableVersion, le32(3)},
		{FDataFlags, []byte{0x3f}},
		{FGloballyUniqueID, le64(0x0102030405060708)},
		{FGlobalTags, le32(5)},
		{FGroupingKey, le64(77)},
		{FGroupStableID, le32(9)},
		{FLocalTags, le32(6)},
		{FThreadID, le64(1234)},
		{FFlags, le32(4 | 512)},
		{FTags, le32(8)},
		{FForward, fwd},
		{FAuthor, cat([]byte{1}, le64(4242))},
		{FText, lp([]byte("hello"))},
		{FAttributes, cat(le32(2), lp([]byte("A1")), lp([]byte("attr2")))},
		{FMedia, cat(le32(1), lp([]byte("M1")))},
		{FMediaRefs, cat(le32(2), le32(1), le64(100), le32(2), le64(200))},
		{FCustomTags, cat(le32(2), lp([]byte("t1")), lp([]byte("tag2")))},
	}
}

func readEntry(v []byte) (Entry, *testBudget, error) {
	b := open()
	e, err := ReadMessageEntry(v, Opts{Budget: b})
	return e, b, err
}

// isZeroField reports whether e's field f holds its zero value.
func isZeroField(e Entry, f EntryField) bool {
	switch f {
	case FStableID:
		return e.StableID == 0
	case FStableVersion:
		return e.StableVersion == 0
	case FDataFlags:
		return e.DataFlags == 0
	case FGloballyUniqueID:
		return e.GloballyUniqueID == 0
	case FGlobalTags:
		return e.GlobalTags == 0
	case FGroupingKey:
		return e.GroupingKey == 0
	case FGroupStableID:
		return e.GroupStableID == 0
	case FLocalTags:
		return e.LocalTags == 0
	case FThreadID:
		return e.ThreadID == 0
	case FFlags:
		return e.Flags == 0
	case FTags:
		return e.Tags == 0
	case FForward:
		return e.Forward == nil
	case FAuthor:
		return !e.HasAuthor && e.Author == 0
	case FText:
		return e.Text == nil
	case FAttributes:
		return e.Attributes == nil
	case FMedia:
		return e.Media == nil
	case FMediaRefs:
		return e.MediaRefs == nil
	case FCustomTags:
		return e.CustomTags == 0 && !e.HasCustomTags
	}
	return true
}

// zeroFrom errors when a field at or after from is not zero.
func zeroFrom(e Entry, from EntryField) error {
	for f := max(from, FType+1); f < FEnd; f++ {
		if !isZeroField(e, f) {
			return fmt.Errorf("field %v after the stop at %v is not zero: %+v", f, from, e)
		}
	}
	return nil
}

// Design section 4.7: each field is read in order, a data-flag field iff its bit is set.
func TestPostboxEntryLayout(t *testing.T) {
	segs := layoutVector()
	v := joinSegs(segs)
	e, bud, err := readEntry(v)
	if err != nil {
		t.Fatal(err)
	}
	if e.Done != FEnd || e.StopOffset != len(v) || e.EFlags != 0 {
		t.Errorf("Done %v stop %d flags %v", e.Done, e.StopOffset, e.EFlags)
	}
	if e.StableID != 11 || e.StableVersion != 3 || e.DataFlags != 0x3f || e.GloballyUniqueID != 0x0102030405060708 ||
		e.GlobalTags != 5 || e.GroupingKey != 77 || e.GroupStableID != 9 || e.LocalTags != 6 || e.ThreadID != 1234 ||
		e.Flags != 4|512 || e.Tags != 8 || !e.HasAuthor || e.Author != 4242 || string(e.Text) != "hello" {
		t.Errorf("entry = %+v", e)
	}
	f := e.Forward
	if f == nil || f.Flags != 0x3e || f.Author != 555 || f.Date != 1700000000 || f.SourcePeer != 0x0200000000+99 ||
		f.SourceMessage != (MessageRef{Peer: 0x0200000000 + 98, Namespace: 3, ID: 4}) ||
		string(f.AuthorSignature) != "sig" || string(f.PSAType) != "psa" || f.ForwardFlags != 0x21 {
		t.Errorf("forward = %+v", f)
	}
	if len(e.Attributes) != 2 || string(e.Attributes[0]) != "A1" || string(e.Attributes[1]) != "attr2" ||
		len(e.Media) != 1 || string(e.Media[0]) != "M1" {
		t.Errorf("attributes %q media %q", e.Attributes, e.Media)
	}
	if len(e.MediaRefs) != 2 || e.MediaRefs[0] != (MediaRef{Namespace: 1, ID: 100}) || e.MediaRefs[1] != (MediaRef{Namespace: 2, ID: 200}) {
		t.Errorf("media refs %+v", e.MediaRefs)
	}
	if !e.HasCustomTags || e.CustomTags != 2 {
		t.Errorf("custom tags %v %d", e.HasCustomTags, e.CustomTags)
	}
	// Charges: two attributes and one media item at FieldOverhead, two refs at 16 bytes.
	if want := int64(3*FieldOverhead + 2*16); e.Charged() != want || bud.held != want {
		t.Errorf("charged %d, held %d, want %d", e.Charged(), bud.held, want)
	}
	// The sub-slices are the input.
	at := 0
	for _, s := range segs[:FText] {
		at += len(s.b)
	}
	if &e.Text[0] != &v[at+4] || cap(e.Text) != len(e.Text) {
		t.Error("Text is not a capped sub-slice of the input")
	}

	// release-5.11 row of facts.tsv entry.layout (MessageHistoryTable.swift:1952): no thread_id
	// (data flag bit 5), no PSA (forward bit 4), no forward flags (bit 5), no custom tags.
	old := []seg{
		{FType, []byte{0}},
		{FStableID, le32(1)},
		{FStableVersion, le32(2)},
		{FDataFlags, []byte{0x1f}},
		{FGloballyUniqueID, le64(8)},
		{FGlobalTags, le32(1)},
		{FGroupingKey, le64(2)},
		{FGroupStableID, le32(3)},
		{FLocalTags, le32(4)},
		{FFlags, le32(1)},
		{FTags, le32(2)},
		{FForward, cat([]byte{0x0e}, le64(0), le32(9), le64(10), le64(11), le32(0), le32(12), lp([]byte("s")))},
		{FAuthor, []byte{0}},
		{FText, lp(nil)},
		{FAttributes, le32(0)},
		{FMedia, le32(0)},
		{FMediaRefs, le32(0)},
	}
	e, _, err = readEntry(joinSegs(old))
	if err != nil || e.Done != FEnd || e.ThreadID != 0 || e.HasCustomTags || e.EFlags != 0 {
		t.Fatalf("5.11 layout: %+v %v", e, err)
	}
	if e.Forward == nil || e.Forward.Author != 0 || e.Forward.Date != 9 || string(e.Forward.AuthorSignature) != "s" ||
		e.Forward.PSAType != nil || e.Forward.ForwardFlags != 0 || e.HasAuthor || e.Text == nil || len(e.Text) != 0 {
		t.Errorf("5.11 entry = %+v, forward %+v", e, e.Forward)
	}

	// Nothing optional: data flags 0, forward 0, no author, no custom tags.
	minimal := joinSegs([]seg{
		{FType, []byte{0}},
		{FStableID, le32(1)},
		{FStableVersion, le32(1)},
		{FDataFlags, []byte{0}},
		{FFlags, le32(0)},
		{FTags, le32(0)},
		{FForward, []byte{0}},
		{FAuthor, []byte{0}},
		{FText, lp(nil)},
		{FAttributes, le32(0)},
		{FMedia, le32(0)},
		{FMediaRefs, le32(0)},
	})
	e, _, err = readEntry(minimal)
	if err != nil || e.Done != FEnd || e.Forward != nil || e.HasAuthor || e.HasCustomTags || e.CustomTags != 0 {
		t.Fatalf("minimal: %+v %v", e, err)
	}

	// Custom tags: a count of zero is present; bytes after the tags are flagged.
	e, _, err = readEntry(append(append([]byte{}, minimal...), le32(0)...))
	if err != nil || !e.HasCustomTags || e.CustomTags != 0 || e.EFlags != 0 {
		t.Errorf("zero custom tags: %+v %v", e, err)
	}
	e, _, err = readEntry(append(append([]byte{}, v...), 0xAA, 0xBB))
	if err != nil || e.CustomTags != 2 || e.EFlags != FlagEntryTailUnknown || e.Done != FEnd || e.StopOffset != len(v) {
		t.Errorf("tail: %+v %v", e, err)
	}
}

// Design section 7: a value cut at any field boundary, or one byte into any field, stops at that
// field with ErrTruncated and every later field zero (a cut before the custom tags is a whole
// entry without them).
func TestPostboxEntryStopsAtEveryBoundary(t *testing.T) {
	segs := layoutVector()
	v := joinSegs(segs)
	at := 0
	for _, s := range segs {
		cuts := []int{at}
		if len(s.b) > 1 {
			cuts = append(cuts, at+1)
		}
		for _, cut := range cuts {
			e, _, err := readEntry(v[:cut])
			if s.f == FCustomTags && cut == at {
				if err != nil || e.Done != FEnd || e.HasCustomTags {
					t.Errorf("cut before custom tags: %+v %v", e, err)
				}
				continue
			}
			var pe *Error
			if !errors.Is(err, ErrTruncated) || !errors.As(err, &pe) {
				t.Errorf("%v cut %d: err %v, want ErrTruncated", s.f, cut, err)
				continue
			}
			if e.Done != s.f || e.StopOffset != at {
				t.Errorf("%v cut %d: Done %v stop %d (field at %d)", s.f, cut, e.Done, e.StopOffset, at)
			}
			if s.f > FStableID && e.StableID != 11 {
				t.Errorf("%v cut %d: the earlier StableID is lost", s.f, cut)
			}
			if err := zeroFrom(e, s.f); err != nil {
				t.Errorf("cut %d: %v", cut, err)
			}
			if pe.Path != s.f.String() {
				t.Errorf("%v cut %d: path %q", s.f, cut, pe.Path)
			}
		}
		at += len(s.b)
	}
}

// Design section 4.7: only entry type 0 is a message (the app traps on any other, :2657).
func TestPostboxEntryType(t *testing.T) {
	for _, tb := range []byte{1, 0xFF} {
		v := joinSegs(layoutVector())
		v[0] = tb
		e, _, err := readEntry(v)
		var pe *Error
		if !errors.Is(err, ErrEntryType) || !errors.As(err, &pe) || pe.Offset != 0 || pe.Path != "type" {
			t.Errorf("type %#x: %v", tb, err)
		}
		if e.Done != FType || e.StableID != 0 {
			t.Errorf("type %#x: Done %v, %+v", tb, e.Done, e)
		}
	}
}

// Design section 7: counts and lengths are checked against the bytes that remain before any item.
func TestPostboxEntryCounts(t *testing.T) {
	with := func(f EntryField, b []byte) []byte {
		segs := layoutVector()
		for i := range segs {
			if segs[i].f == f {
				segs[i].b = b
			}
		}
		return joinSegs(segs)
	}
	e, bud, err := readEntry(with(FAttributes, le32(MaxElements+1)))
	if !errors.Is(err, ErrCount) || e.Done != FAttributes || bud.held != 0 {
		t.Errorf("100,001 attributes: %v, Done %v, held %d", err, e.Done, bud.held)
	}
	// A count whose minimum items run past the end is refused before the first item.
	for _, f := range []EntryField{FAttributes, FMedia, FMediaRefs, FCustomTags} {
		var cut int
		at := 0
		for _, s := range layoutVector() {
			if s.f == f {
				cut = at
			}
			at += len(s.b)
		}
		b := append(joinSegs(layoutVector())[:cut:cut], le32(1000)...)
		b = append(b, make([]byte, 8)...)
		e, bud, err = readEntry(b)
		if !errors.Is(err, ErrCount) || e.Done != f || bud.held != e.Charged() {
			t.Errorf("%v count 1000: %v, Done %v, held %d, charged %d", f, err, e.Done, bud.held, e.Charged())
		}
	}
	if _, _, err = readEntry(with(FAttributes, le32(0x7fffffff))); !errors.Is(err, ErrCount) {
		t.Errorf("huge count: %v", err)
	}
	if _, _, err = readEntry(with(FAttributes, le32(0xFFFFFFFF))); !errors.Is(err, ErrNegativeLength) {
		t.Errorf("negative count: %v", err)
	}
	e, _, err = readEntry(with(FText, le32(0xFFFFFFFF)))
	if !errors.Is(err, ErrNegativeLength) || e.Done != FText {
		t.Errorf("negative text length: %v, Done %v", err, e.Done)
	}
	if _, _, err = readEntry(with(FText, le32(1<<30))); !errors.Is(err, ErrTruncated) {
		t.Errorf("text past the end: %v", err)
	}
	if _, _, err = readEntry(with(FAttributes, cat(le32(1), le32(0xFFFFFFFF)))); !errors.Is(err, ErrNegativeLength) {
		t.Errorf("negative item length: %v", err)
	}
	// Budget refusal, a missing budget and a value over the cap.
	b := open()
	b.refuse = true
	e, err = ReadMessageEntry(joinSegs(layoutVector()), Opts{Budget: b})
	if !errors.Is(err, ErrNoBudget) || e.Done != FAttributes || e.Attributes != nil {
		t.Errorf("refused: %v, Done %v", err, e.Done)
	}
	if _, err = ReadMessageEntry(joinSegs(layoutVector()), Opts{}); !errors.Is(err, ErrNoBudget) {
		t.Errorf("no budget: %v", err)
	}
	if _, err = ReadMessageEntry(make([]byte, MaxValue+1), Opts{Budget: open()}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
}

// EntryField names (design section 4.7) and the order the plan fixes.
func TestPostboxEntryFieldNames(t *testing.T) {
	want := []string{
		"type", "stable_id", "stable_version", "data_flags", "globally_unique_id", "global_tags",
		"grouping_key", "group_stable_id", "local_tags", "thread_id", "flags", "tags", "forward", "author",
		"text", "attributes", "media", "media_refs", "custom_tags", "end",
	}
	for i, w := range want {
		if got := EntryField(i).String(); got != w {
			t.Errorf("field %d = %q, want %q", i, got, w)
		}
	}
	if FEnd != EntryField(len(want)-1) || EntryField(99).String() != "field(99)" {
		t.Error("FEnd or the unknown name")
	}
}
