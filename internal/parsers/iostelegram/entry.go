package iostelegram

import (
	"errors"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// The states of a decode (plan "State vocabularies"): raw.entry_state of a t7 entry and the state of each attribute
// and media item share the error words.
const (
	stateDecoded          = "decoded"
	statePartial          = "partial"
	stateTruncated        = "truncated"
	stateMalformed        = "malformed"
	stateUnknownEntryType = "unknown-entry-type"
	stateCap              = "cap"
	stateBudget           = "budget"
)

// entryStates are the words of raw.entry_state in vocabulary order (the order of the entry_states note); the last
// three state a value cell that holds no BLOB (ruling T7a).
func entryStates() []string {
	return []string{
		stateDecoded, statePartial, stateTruncated, stateMalformed, stateUnknownEntryType, stateCap, stateBudget,
		cellNull, fieldTypeMismatch, fieldUndecided,
	}
}

// cellNull is the state of a NULL cell.
const cellNull = "null"

// itemStates are the words of an item's state in vocabulary order (the order of the object_states note).
func itemStates() []string {
	return []string{stateDecoded, itemUnknownClass, itemAmbiguous, itemSealed, stateMalformed, stateTruncated, stateCap, stateBudget}
}

// errState is the state word of a decoder error (plan "State vocabularies", error map): ErrTruncated truncated;
// ErrEntryType unknown-entry-type; ErrCount, ErrDepth, ErrSteps, ErrTooLarge cap; ErrNoBudget budget; every other
// (ErrNegativeLength, ErrBadType, ErrBadKeyLength, ErrRoot, ErrInternal, an error of no sentinel) malformed.
func errState(err error) string {
	switch {
	case errors.Is(err, postbox.ErrTruncated):
		return stateTruncated
	case errors.Is(err, postbox.ErrEntryType):
		return stateUnknownEntryType
	case errors.Is(err, postbox.ErrCount), errors.Is(err, postbox.ErrDepth), errors.Is(err, postbox.ErrSteps),
		errors.Is(err, postbox.ErrTooLarge):
		return stateCap
	case errors.Is(err, postbox.ErrNoBudget):
		return stateBudget
	}
	return stateMalformed
}

// messageFlag is one bit of MessageFlags and its label (design 4.7, PB/Message.swift:487-497 at the pin).
type messageFlag struct {
	bit   uint32
	label string
}

// messageFlags are the labelled MessageFlags bits in bit order.
func messageFlags() []messageFlag {
	return []messageFlag{
		{1, "unsent"},
		{2, "failed"},
		{4, "incoming"},
		{16, "top_indexable"},
		{32, "sending"},
		{64, "can_be_grouped_into_feed"},
		{128, "was_scheduled"},
		{256, "counted_as_incoming"},
		{512, "copy_protected"},
		{1024, "is_forum_topic"},
		{2048, "reactions_are_possible"},
	}
}

// The MessageFlags bits the mapping reads (design 10.1).
const (
	flagUnsent   = 1
	flagFailed   = 2
	flagIncoming = 4
	flagSending  = 32
)

// flagLabels is the comma-joined labels of the set bits of fl, in bit order ("" when none is labelled).
func flagLabels(fl uint32) string {
	var out []string
	for _, f := range messageFlags() {
		if fl&f.bit != 0 {
			out = append(out, f.label)
		}
	}
	return strings.Join(out, ",")
}

// entryRead is what the mapping knows of one entry read: the entry, the error that stopped it (nil when whole) and
// which fields were read whole.
type entryRead struct {
	en  postbox.Entry
	err error
}

// read says field f was read whole (every field before Done was).
func (r entryRead) read(f postbox.EntryField) bool { return r.en.Done > f }

// flagField says the data-flag field f of bit was present and read whole.
func (r entryRead) flagField(f postbox.EntryField, bit uint) bool {
	return r.read(f) && r.en.DataFlags&(1<<bit) != 0
}

// dataFlagField is one optional field of the data flags (design 4.7) and its raw key.
type dataFlagField struct {
	f   postbox.EntryField
	bit uint
	key string
}

func dataFlagFields() []dataFlagField {
	return []dataFlagField{
		{postbox.FGloballyUniqueID, 0, "globally_unique_id"},
		{postbox.FGlobalTags, 1, "global_tags"},
		{postbox.FGroupingKey, 2, "grouping_key"},
		{postbox.FGroupStableID, 3, "group_stable_id"},
		{postbox.FLocalTags, 4, "local_tags"},
		{postbox.FThreadID, 5, "thread_id"},
	}
}

// entryRaw states the plain fields of the entry that were read whole (design 11): stable_id, stable_version,
// data_flags, the data-flag fields present, flags with their labels, tags, author (the packed id as stored), the
// custom tag count; nothing of a field at or after the stop. The forward, the items and the media refs are stated by
// their own code.
func entryRaw(raw map[string]any, r entryRead) {
	en := r.en
	if r.read(postbox.FStableID) {
		raw["stable_id"] = int64(en.StableID)
	}
	if r.read(postbox.FStableVersion) {
		raw["stable_version"] = int64(en.StableVersion)
	}
	if r.read(postbox.FDataFlags) {
		raw["data_flags"] = int64(en.DataFlags)
	}
	for _, d := range dataFlagFields() {
		if !r.flagField(d.f, d.bit) {
			continue
		}
		switch d.f {
		case postbox.FGloballyUniqueID:
			raw[d.key] = en.GloballyUniqueID
		case postbox.FGlobalTags:
			raw[d.key] = int64(en.GlobalTags)
		case postbox.FGroupingKey:
			raw[d.key] = en.GroupingKey
		case postbox.FGroupStableID:
			raw[d.key] = int64(en.GroupStableID)
		case postbox.FLocalTags:
			raw[d.key] = int64(en.LocalTags)
		case postbox.FThreadID:
			raw[d.key] = en.ThreadID
		}
	}
	if r.read(postbox.FFlags) {
		raw["flags"] = int64(en.Flags)
		if l := flagLabels(en.Flags); l != "" {
			raw["flag_labels"] = l
		}
	}
	if r.read(postbox.FTags) {
		raw["tags"] = int64(en.Tags)
	}
	if r.read(postbox.FAuthor) && en.HasAuthor {
		raw["author"] = en.Author
	}
	if en.HasCustomTags {
		raw["custom_tag_count"] = int64(en.CustomTags)
	}
	if en.EFlags&postbox.FlagEntryTailUnknown != 0 {
		raw["entry_tail_state"] = fieldUndecided // bytes after the custom tags (ruling T7c)
	}
}

// entryState states raw.entry_state (plan "State vocabularies"): beside a stop, its state with entry_stop_field (the
// field the read stopped in) and entry_stop_offset (where that field begins); an entry read whole is partial when
// any of its items (every one, past the list cap too) is neither decoded nor sealed, else decoded.
func entryState(raw map[string]any, r entryRead, items []item) string {
	if r.err != nil {
		st := errState(r.err)
		raw["entry_state"] = st
		raw["entry_stop_field"] = r.en.Done.String()
		raw["entry_stop_offset"] = int64(r.en.StopOffset)
		return st
	}
	st := stateDecoded
	for _, it := range items {
		if it.State != stateDecoded && it.State != itemSealed {
			st = statePartial
			break
		}
	}
	raw["entry_state"] = st
	return st
}
