package iostelegram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// The entity mapping (design 4.8, 6.6, rulings Q4, Q11, Q16, F2, F4).
const (
	classTextEntities = "TextEntitiesMessageAttribute"
	maxEntities       = 256 // raw.entities is cut there; entities_total counts them all
	rangeInvalid      = "invalid"
)

// The MessageTextEntity types whose extra key the mapping reads (design 4.8: the _rawValue of the case).
const (
	entityPre           = 9
	entityTextURL       = 10
	entityTextMention   = 11
	entityBlockQuote    = 14
	entityCustomEmoji   = 18
	entityFormattedDate = 19
)

// entityTypeLabel is the label facts.tsv gives a MessageTextEntity type (entity.type.<n>, design 4.8), "" for one it
// names not.
func entityTypeLabel(n int32) string {
	switch n {
	case 1:
		return entityType1
	case 2:
		return entityType2
	case 3:
		return entityType3
	case 4:
		return entityType4
	case 5:
		return entityType5
	case 6:
		return entityType6
	case 7:
		return entityType7
	case 8:
		return entityType8
	case 9:
		return entityType9
	case 10:
		return entityType10
	case 11:
		return entityType11
	case 12:
		return entityType12
	case 13:
		return entityType13
	case 14:
		return entityType14
	case 15:
		return entityType15
	case 16:
		return entityType16
	case 17:
		return entityType17
	case 18:
		return entityType18
	case 19:
		return entityType19
	case 20:
		return entityType20
	case 2147483647:
		return entityType2147483647
	}
	return ""
}

// entitiesRaw states raw.entities from the TextEntitiesMessageAttribute items (design 6.6): the entries of the first
// maxEntities MessageTextEntity elements of its entities array, read as the site's class (siteItems), with
// raw.entities_total (0 for an attribute without the key) and raw.entities_truncated past the cap, and
// raw.entities_offset_unit (facts.tsv entity.offset_unit) beside a non-empty list. An attribute not decoded, or whose
// array the view cannot give, is raw.entities_state undecided; two whose lists differ are conflict; either way no
// list. The copies the entities key's typed lookup saw are raw.entities_value_flags. The text is never sliced by an entity: its offsets stay the stored integers.
// The error is a refused budget (plan 4I6c ruling T11b).
func entitiesRaw(raw map[string]any, attrs []item, s siteTable, j joins) error {
	lf := listFlags{}
	l, st, ok, err := siteAttrs(attrs, classTextEntities, func(o postbox.Object, whole bool) (siteList, string, string, error) {
		l, err := siteItems(o, classTextEntities, "entities", s, maxEntities, whole, func(el postbox.Object, k *keyReader) { entityOf(el, k, j) })
		if err != nil {
			return siteList{}, "", "", err
		}
		lf["entities"] |= l.flags
		l.present = true // an attribute without the array states a total of 0
		return l, l.digest, l.state, nil
	})
	if err != nil {
		return err
	}
	lf.put(raw)
	switch {
	case !ok:
		return nil
	case st != "":
		raw["entities_state"] = st
		return nil
	}
	l.put(raw, "entities", maxEntities)
	if l.total > 0 {
		raw["entities_offset_unit"] = entityOffsetUnit
	}
	return nil
}

// entityOf maps one MessageTextEntity (design 4.8, 6.6): type (the facts' label, else unknown:<n>; type_state
// undecided when the entity has none), start and end as stored (range_state invalid for a negative or reversed range,
// the values kept), url for TextUrl (an identifier, never cut), mention for TextMention (an address, else its packed
// id with the peer's state), language for Pre (cleaned at 1 KiB), custom_emoji_id for CustomEmoji (decimal), date
// with date_unit for FormattedDate (raw only, never a record time, ruling Q16) and collapsed for BlockQuote.
func entityOf(el postbox.Object, k *keyReader, j joins) {
	e := k.out
	t, hasType := k.get(el, "_rawValue", postbox.TInt32, "type")
	switch {
	case hasType:
		if l := entityTypeLabel(int32(t.Int)); l != "" { //nolint:gosec // G115: an Int32 field
			e["type"] = l
		} else {
			e["type"] = "unknown:" + strconv.FormatInt(t.Int, 10)
		}
	case e["type_state"] == nil:
		e["type_state"] = fieldUndecided
	}
	start, hasStart := k.get(el, "start", postbox.TInt32, "start")
	end, hasEnd := k.get(el, "end", postbox.TInt32, "end")
	if hasStart {
		e["start"] = start.Int
	}
	if hasEnd {
		e["end"] = end.Int
	}
	if (hasStart && start.Int < 0) || (hasEnd && end.Int < 0) || (hasStart && hasEnd && start.Int > end.Int) {
		e["range_state"] = rangeInvalid
	}
	if !hasType {
		return
	}
	switch t.Int {
	case entityPre:
		if f, ok := k.get(el, "language", postbox.TString, "language"); ok {
			if s := cleanInto(e, "language", f.Bytes, maxName); s != "" {
				e["language"] = s
			}
		}
	case entityTextURL:
		if f, ok := k.get(el, "url", postbox.TString, "url"); ok {
			if s, ok := ident(e, "url", f.Bytes); ok && s != "" {
				e["url"] = s
			}
		}
	case entityTextMention:
		if f, ok := k.get(el, "peerId", postbox.TInt64, "mention"); ok {
			k.keep(peerInto(e, "mention", "mention_peer", f.Int, j))
		}
	case entityBlockQuote:
		if f, ok := k.get(el, "cl", postbox.TBool, "collapsed"); ok {
			e["collapsed"] = f.Int != 0
		}
	case entityCustomEmoji:
		if f, ok := k.get(el, "f", postbox.TInt64, "custom_emoji_id"); ok {
			e["custom_emoji_id"] = strconv.FormatInt(f.Int, 10)
		}
	case entityFormattedDate:
		if f, ok := k.get(el, "date", postbox.TInt32, "date"); ok {
			e["date"], e["date_unit"] = f.Int, unitEntityDate
		}
	}
}
