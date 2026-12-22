package iostelegram

import (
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
	stateClassMismatch = "class-mismatch" // a field object of a decided class other than its key's pinned one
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

// detailOf is the flat detail of a decoded medium of a class of media detail I or II (webpage.go) or a poll (poll.go,
// plan 4I6c Task 10) and the poll's rows; nil for any other class. The error is a refused budget of a key read (plan 4I6c ruling
// T11b) or a poll's refused charge of its voter join (ruling T6c), fatal to the run: the medium then states nothing.
func detailOf(it item, dc detailCtx) (map[string]any, pollRows, error) {
	var build func(o postbox.Object, dc detailCtx, k *keyReader)
	switch it.Class {
	case classPoll:
		k := &keyReader{out: map[string]any{}}
		rows, err := pollDetail(it.Obj, dc, k)
		if err == nil {
			err = k.err
		}
		if err != nil {
			return nil, pollRows{}, err
		}
		k.done()
		return k.out, rows, nil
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
	case classWebpage:
		build = webpageDetail
	default:
		return nil, pollRows{}, nil
	}
	k := &keyReader{out: map[string]any{}}
	build(it.Obj, dc, k)
	if k.err != nil {
		return nil, pollRows{}, k.err
	}
	k.done()
	return k.out, pollRows{}, nil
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

// presentKey states whether an object key is there (its object is never walked): true for a copy of an object, false
// when absent (NilFirst included), <name>_state when the view cannot give it (conflict, undecided).
func presentKey(k *keyReader, o postbox.Object, key, name string) {
	_, st, ok := k.typed(o, key, postbox.TObject)
	switch {
	case k.err != nil:
	case st != "":
		k.out[name+"_state"] = st
	default:
		k.out[name] = ok
	}
}

// mediaIDKey states the 12-byte MediaId i (design 4.9) as <name>_namespace and <name>, <name>_state malformed for
// another length.
func mediaIDKey(k *keyReader, o postbox.Object, name string) {
	if f, ok := k.get(o, "i", postbox.TBytes, name); ok {
		mediaIDOf(k, f, name)
	}
}

// mediaIDOf states the 12-byte MediaId of the Bytes field f as <name>_namespace and <name>, <name>_state malformed for
// another length.
func mediaIDOf(k *keyReader, f postbox.Field, name string) {
	if id, err := postbox.ParseMediaID(f.Bytes); err != nil {
		k.out[name+"_state"] = stateMalformed
	} else {
		k.out[name+"_namespace"], k.out[name] = int64(id.Namespace), id.ID
	}
}

// intKey states an int32 or int64 key as stored.
func intKey(k *keyReader, o postbox.Object, key string, t postbox.Type, name string) {
	if f, ok := k.get(o, key, t, name); ok {
		k.out[name] = f.Int
	}
}

// imageDetail is a TelegramMediaImage's detail: image_id_namespace and image_id of its 12-byte MediaId i
// (image_id_state malformed for another length); representations_total, the count of r, with the largest
// representation and resource_present (representations); has_video (vid present); flags with flag_labels (facts.tsv
// image.flag.<bit>). th is never read (ruling A3).
func imageDetail(o postbox.Object, dc detailCtx, k *keyReader) {
	mediaIDKey(k, o, "image_id")
	if f, ok := k.get(o, "r", postbox.TObjectArray, "representations"); ok {
		k.out["representations_total"] = int64(f.Count)
		representations(f, dc.tab, k)
	}
	presentKey(k, o, "vid", "has_video")
	if f, ok := k.get(o, "fl", postbox.TInt32, "flags"); ok {
		k.out["flags"] = f.Int
		if l := imageFlagLabels(int32(f.Int)); l != "" { //nolint:gosec // G115: an int32 field
			k.out["flag_labels"] = l
		}
	}
}

// representations states the largest representation and resource_present of an image's r array (rulings T8a, T8c).
// An element is undecidable when the view cannot give it (a refused charge, a seek past its budget: nothing past it
// is read), when it is sealed or its class is not decided (unknown-class, ambiguous, sealed: it may be a
// representation), or when it is a TelegramMediaImageRepresentation whose dx, dy or r is conflict or undecided. An
// element of another decided class is not a representation. largest_width and largest_height are the largest dx*dy
// among the representations whose dx and dy read (ties keep the first); largest_state is undecided, with no size, when
// any element is undecidable or none gives a size. resource_present is true once a representation holds an r object
// (its body is never asked for), whatever follows; else resource_present_state undecided when any element is
// undecidable, else false. The flags the representations' keys saw join the image's value_flags. A refused budget
// (plan 4I6c ruling T11b) is kept on k and stops the read.
func representations(f postbox.Field, tab typeTable, k *keyReader) {
	var w, h int64
	best, res, undecidable := false, false, false
	for i := range f.Count {
		el, failed, err := elemOf(f, i)
		if err != nil {
			k.keep(err)
			return
		}
		if failed {
			undecidable = true
			break
		}
		name, st := tab.classOf(el.Obj.Hash)
		if el.Obj.Sealed || st != "" {
			undecidable = true
			continue
		}
		if name != classImageRep {
			continue
		}
		_, rst, rok := k.typed(el.Obj, "r", postbox.TObject)
		dx, xst, okx := k.typed(el.Obj, "dx", postbox.TInt32)
		dy, yst, oky := k.typed(el.Obj, "dy", postbox.TInt32)
		if k.err != nil {
			return
		}
		res = res || rok
		if rst != "" || xst != "" || yst != "" {
			undecidable = true
		}
		if okx && oky && (!best || dx.Int*dy.Int > w*h) {
			w, h, best = dx.Int, dy.Int, true
		}
	}
	switch {
	case best && !undecidable:
		k.out["largest_width"], k.out["largest_height"] = w, h
	case f.Count > 0:
		k.out["largest_state"] = fieldUndecided
	}
	switch {
	case res:
		k.out["resource_present"] = true
	case undecidable:
		k.out["resource_present_state"] = fieldUndecided
	default:
		k.out["resource_present"] = false
	}
}

// doubleHex is the 8 bytes of a stored double as one hex number (the IEEE bits, most significant first).
func doubleHex(v float64) string { return fmt.Sprintf("%016x", math.Float64bits(v)) }

// mapDetail is a TelegramMediaMap's detail (Q10: no location record; locationsOf lifts it into message.locations): latitude and longitude as stored,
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
	name, st := dc.tab.classOf(ve.Obj.Hash)
	switch {
	case st != "":
		k.out["venue_state"] = st // the class is not decided: its word (unknown-class, ambiguous, sealed)
		return
	case ve.Obj.Sealed:
		k.out["venue_state"] = itemSealed
		return
	case name != classMapVenue:
		k.out["venue_state"] = stateClassMismatch
		return
	}
	textKey(k, ve.Obj, "ti", "venue_title", maxText)
	textKey(k, ve.Obj, "ad", "venue_address", maxText)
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
		k.keep(peerInto(k.out, "peer", "peer", p.Int, dc.j))
	}
	if vc, ok := k.get(o, "vc", postbox.TString, "vcard"); ok {
		k.out["vcard_len"], k.out["vcard_sha256"] = int64(len(vc.Bytes)), sha256Hex(vc.Bytes)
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
		k.keep(peerInto(k.out, "peer", "peer", p.Int, dc.j))
	}
	intKey(k, o, "sid", postbox.TInt32, "story_id")
	if m, ok := k.get(o, "mns", postbox.TBool, "is_mention"); ok {
		k.out["is_mention"] = m.Int != 0
	}
}
