package iostelegram

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// Media detail I (design 4.9, 6.5, G2; plan 4I6b Task 8, P2, rulings Q9, Q10, Q16, A3, F2, F4, T2d, T5a): the flat
// keys of an image, a map, a contact, a dice and a story on the medium's own raw entry, each key read by the app's
// typed lookup (keyReader: <name>_state for a key the view cannot give, value_flags for the copies it saw). Never
// asked for: a resource object's body (its presence alone is resource_present), itd, th (ruling A3), rf, prf, em, gos,
// goa, and the map's adr and pnr (ruling T2d). No image is an attachment (Q9) and no map leaves raw (Q10).

// The classes of media detail I and the classes read inside them (design 4.9).
const (
	classImage    = "TelegramMediaImage"
	classImageRep = "TelegramMediaImageRepresentation"
	classMap      = "TelegramMediaMap"
	classMapVenue = "MapVenue"
	classContact  = "TelegramMediaContact"
	classDice     = "TelegramMediaDice"
	classStory    = "TelegramMediaStory"
)

// The detail states (plan "State vocabularies", design 6.5, 6.11).
const (
	stateInvalid       = "invalid"        // a NaN, infinite or out-of-range double: kept as the hex of its bytes
	stateClassMismatch = "class-mismatch" // a field object that is not its key's pinned class
	maxDetailText      = 4 << 10          // a venue title or address (C4)
)

// imageFlagLabel is the label facts.tsv gives bit of a TelegramMediaImage's fl (image.flag.<bit>, design 4.9), "" for a
// bit it names not.
func imageFlagLabel(bit int) string {
	switch bit {
	case 0:
		return imageFlag0
	case 1:
		return imageFlag1
	}
	return ""
}

// imageFlagLabels is the comma-joined labels of the set bits of fl, in bit order ("" when none is labelled).
func imageFlagLabels(fl int32) string {
	var out []string
	for bit := range 32 {
		if uint32(fl)&(1<<bit) != 0 { //nolint:gosec // G115: the flag bits
			if l := imageFlagLabel(bit); l != "" {
				out = append(out, l)
			}
		}
	}
	return strings.Join(out, ",")
}

// detailOf is the flat detail of a decoded medium of a class of media detail I (nil for any other class).
func detailOf(it item, dc detailCtx) map[string]any {
	var build func(o postbox.Object, dc detailCtx, k *keyReader)
	switch it.Class {
	case classImage:
		build = imageDetail
	case classMap:
		build = mapDetail
	case classContact:
		build = contactDetail
	case classDice:
		build = diceDetail
	case classStory:
		build = storyDetail
	default:
		return nil
	}
	k := &keyReader{out: map[string]any{}}
	build(it.Obj, dc, k)
	k.done()
	return k.out
}

// textKey states a free text cut at limit under name (a cleaned or cut text named name in the entry's text_flags).
func textKey(k *keyReader, o postbox.Object, key, name string, limit int) {
	if f, ok := k.get(o, key, postbox.TString, name); ok {
		if s := cleanInto(k.out, name, f.Bytes, limit); s != "" {
			k.out[name] = s
		}
	}
}

// identKey states an identifier as stored, never cut (ident: over its limit only its length and SHA-256).
func identKey(k *keyReader, o postbox.Object, key, name string) {
	if f, ok := k.get(o, key, postbox.TString, name); ok {
		if s, ok := ident(k.out, name, f.Bytes); ok && s != "" {
			k.out[name] = s
		}
	}
}

// intKey states an int32 or int64 key as stored.
func intKey(k *keyReader, o postbox.Object, key string, t postbox.Type, name string) {
	if f, ok := k.get(o, key, t, name); ok {
		k.out[name] = f.Int
	}
}

// imageDetail is a TelegramMediaImage's detail: image_id_namespace and image_id of its 12-byte MediaId i
// (image_id_state malformed for another length); representations_total, the count of r; largest_width and
// largest_height, the representation of the largest dx*dy among the decoded TelegramMediaImageRepresentation elements
// whose dx and dy read (ties keep the first; largest_state undecided when there are representations and none reads);
// resource_present, whether a decoded representation holds an r object (its body is never asked for); has_video (vid
// present); flags with flag_labels (facts.tsv image.flag.<bit>). An element the view cannot give (a refused charge)
// leaves largest and resource_present undecided. th is never read (ruling A3).
func imageDetail(o postbox.Object, dc detailCtx, k *keyReader) {
	if f, ok := k.get(o, "i", postbox.TBytes, "image_id"); ok {
		if id, err := postbox.ParseMediaID(f.Bytes); err != nil {
			k.out["image_id_state"] = stateMalformed
		} else {
			k.out["image_id_namespace"], k.out["image_id"] = int64(id.Namespace), id.ID
		}
	}
	if f, ok := k.get(o, "r", postbox.TObjectArray, "representations"); ok {
		k.out["representations_total"] = int64(f.Count)
		representations(f, dc.tab, k.out)
	}
	_, st, fl, ok := findTyped(o, "vid", postbox.TObject) // a presence key: absent (NilFirst included) is false
	k.flags |= fl
	if st != "" {
		k.out["has_video_state"] = st
	} else {
		k.out["has_video"] = ok
	}
	if f, ok := k.get(o, "fl", postbox.TInt32, "flags"); ok {
		k.out["flags"] = f.Int
		if l := imageFlagLabels(int32(f.Int)); l != "" { //nolint:gosec // G115: an int32 field
			k.out["flag_labels"] = l
		}
	}
}

// representations states the largest representation and resource_present of an image's r array (imageDetail). The
// keys of a representation are read by the typed lookup without stating their flags: the entry is the image's.
func representations(f postbox.Field, tab typeTable, out map[string]any) {
	var w, h int64
	best, res := false, false
	for i := range f.Count {
		el, err := f.Elem(i)
		if err != nil {
			out["largest_state"], out["resource_present_state"] = fieldUndecided, fieldUndecided
			return
		}
		if el.Obj.Sealed {
			continue
		}
		if name, st := tab.classOf(el.Obj.Hash); st != "" || name != classImageRep {
			continue
		}
		if _, _, _, ok := findTyped(el.Obj, "r", postbox.TObject); ok {
			res = true
		}
		dx, _, _, okx := findTyped(el.Obj, "dx", postbox.TInt32)
		dy, _, _, oky := findTyped(el.Obj, "dy", postbox.TInt32)
		if !okx || !oky {
			continue
		}
		if !best || dx.Int*dy.Int > w*h {
			w, h, best = dx.Int, dy.Int, true
		}
	}
	if best {
		out["largest_width"], out["largest_height"] = w, h
	} else if f.Count > 0 {
		out["largest_state"] = fieldUndecided
	}
	out["resource_present"] = res
}

// doubleHex is the 8 bytes of a stored double as one hex number (the IEEE bits, most significant first).
func doubleHex(v float64) string { return fmt.Sprintf("%016x", math.Float64bits(v)) }

// mapDetail is a TelegramMediaMap's detail (Q10: raw only, no location record): latitude and longitude as stored,
// never rounded (0, 0 is a place); a NaN, an infinity or a value outside +-90 / +-180 makes coordinate_state invalid
// with latitude_hex and longitude_hex of the stored bytes and no double; accuracy_m (accuracy_m_state invalid and
// accuracy_m_hex when not finite); heading; live_period with live_period_unit (facts.tsv unit.map_live_period, never
// a record time, Q16); the venue's title, address (cut at 4 KiB), provider, id and type (identifiers, never cut) from
// a MapVenue field object (venue_state class-mismatch for another class or a sealed object). The geo address adr is
// decoded by the app through a closure and is not mapped (ruling T2d).
func mapDetail(o postbox.Object, dc detailCtx, k *keyReader) {
	la, lok := k.get(o, "la", postbox.TDouble, "latitude")
	lo, ook := k.get(o, "lo", postbox.TDouble, "longitude")
	bad := func(f postbox.Field, ok bool, limit float64) bool {
		return ok && (math.IsNaN(f.Float) || math.IsInf(f.Float, 0) || math.Abs(f.Float) > limit)
	}
	if bad(la, lok, 90) || bad(lo, ook, 180) {
		k.out["coordinate_state"] = stateInvalid
		if lok {
			k.out["latitude_hex"] = doubleHex(la.Float)
		}
		if ook {
			k.out["longitude_hex"] = doubleHex(lo.Float)
		}
	} else {
		if lok {
			k.out["latitude"] = la.Float
		}
		if ook {
			k.out["longitude"] = lo.Float
		}
	}
	if acc, ok := k.get(o, "acc", postbox.TDouble, "accuracy_m"); ok {
		if math.IsNaN(acc.Float) || math.IsInf(acc.Float, 0) {
			k.out["accuracy_m_state"], k.out["accuracy_m_hex"] = stateInvalid, doubleHex(acc.Float)
		} else {
			k.out["accuracy_m"] = acc.Float
		}
	}
	intKey(k, o, "hdg", postbox.TInt32, "heading")
	if bt, ok := k.get(o, "bt", postbox.TInt32, "live_period"); ok {
		k.out["live_period"], k.out["live_period_unit"] = bt.Int, unitMapLivePeriod
	}
	ve, ok := k.get(o, "ve", postbox.TObject, "venue")
	if !ok {
		return
	}
	if name, st := dc.tab.classOf(ve.Obj.Hash); ve.Obj.Sealed || st != "" || name != classMapVenue {
		k.out["venue_state"] = stateClassMismatch
		return
	}
	textKey(k, ve.Obj, "ti", "venue_title", maxDetailText)
	textKey(k, ve.Obj, "ad", "venue_address", maxDetailText)
	identKey(k, ve.Obj, "pr", "venue_provider")
	identKey(k, ve.Obj, "id", "venue_id")
	identKey(k, ve.Obj, "ty", "venue_type")
}

// contactDetail is a TelegramMediaContact's detail: first_name and last_name (cut at 1 KiB), phone (an identifier,
// never cut), peer as an address through the joins (ruling F4; else its packed id with its peer state), and the
// vCard's vcard_len and vcard_sha256 (its text is never copied).
func contactDetail(o postbox.Object, dc detailCtx, k *keyReader) {
	textKey(k, o, "n.f", "first_name", maxName)
	textKey(k, o, "n.l", "last_name", maxName)
	identKey(k, o, "pn", "phone")
	if p, ok := k.get(o, "p", postbox.TInt64, "peer"); ok {
		peerInto(k.out, "peer", p.Int, dc.j)
	}
	if vc, ok := k.get(o, "vc", postbox.TString, "vcard"); ok {
		sum := sha256.Sum256(vc.Bytes)
		k.out["vcard_len"], k.out["vcard_sha256"] = int64(len(vc.Bytes)), hex.EncodeToString(sum[:])
	}
}

// diceDetail is a TelegramMediaDice's detail: emoji and value (its seeds gos and goa are never asked for).
func diceDetail(o postbox.Object, _ detailCtx, k *keyReader) {
	textKey(k, o, "e", "emoji", maxName)
	intKey(k, o, "v", postbox.TInt32, "value")
}

// storyDetail is a TelegramMediaStory's detail: peer as an address through the joins (ruling F4), story_id and
// is_mention.
func storyDetail(o postbox.Object, dc detailCtx, k *keyReader) {
	if p, ok := k.get(o, "pid", postbox.TInt64, "peer"); ok {
		peerInto(k.out, "peer", p.Int, dc.j)
	}
	intKey(k, o, "sid", postbox.TInt32, "story_id")
	if m, ok := k.get(o, "mns", postbox.TBool, "is_mention"); ok {
		k.out["is_mention"] = m.Int != 0
	}
}
