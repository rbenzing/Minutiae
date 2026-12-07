package iostelegram_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// mediaItem is the first raw.media entry of the record whose Body is body.
func mediaItem(t *testing.T, res []map[string]any, body string) map[string]any {
	t.Helper()
	if len(res) == 0 {
		t.Fatalf("%q: no raw.media entry", body)
	}
	return res[0]
}

// num is a raw number as int64 or float64 (a stored payload reads back as json.Number), and whether it is one.
func num(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case interface{ Float64() (float64, error) }:
		x, err := n.Float64()
		return x, err == nil
	}
	return 0, false
}

// TestTelegramIOSMediaDetail (design 6.5, G2; plan 4I6b Task 8, rulings Q9, Q10, A3, F4, F24, T2d, T5a): Parse of
// tgios-main states the flat detail of each decoded medium on its own raw.media entry: M40's image (its MediaId,
// three representations, the largest 1280x960, has_video from vid, flags 3 with both labels of facts.tsv
// image.flag.<bit>, resource_present) and no attachment (Q9); M41's map (the coordinates as stored, heading,
// accuracy, the live period with the facts' unit, the venue; no geo_* key, its adr is not mapped, T2d); M43's contact
// (names, the phone as stored, the peer as an address, the vCard's length and SHA-256, never its text); M44's dice;
// M45's story (its peer an address, story id, mention flag); and M37's referenced image's detail on its ref (F24).
// Plan 4I6b Task 9 (ruling T2a): M46's pending webpage (its MediaId, content_state from facts.tsv webpage.content.0,
// the pending URL and date with the facts' unit, Q16); M47's loaded one (content_state webpage.content.1, the URLs and
// type as stored, the description cut at 4 KiB and named in the entry's text_flags, the duration with the facts' unit,
// the presence of im, fi and stry, the im never walked). Plan 4I6c Task 10 lifts T2a: M48's poll and M49's quiz hold
// their poll detail (TestTelegramIOSPollDetail pins it) and their Body stays the message text.
// The Body is the message text and the payload version stays 1: the detail lives in raw only.
func TestTelegramIOSMediaDetail(t *testing.T) {
	res := runVariant(t, "tgios-main")
	if message.PayloadVersion != 1 {
		t.Errorf("message payload version %d, want 1", message.PayloadVersion)
	}
	item := func(body string) map[string]any {
		r := byBody(t, res.Records, body)
		return mediaItem(t, itemsOf(t, rawOf(r), "media"), body)
	}
	ints := func(what string, m map[string]any, want map[string]int64) {
		t.Helper()
		for k, w := range want {
			if got, ok := asInt(m[k]); !ok || got != w {
				t.Errorf("%s: %s = %v, want %d", what, k, m[k], w)
			}
		}
	}
	strs := func(what string, m map[string]any, want map[string]string) {
		t.Helper()
		for k, w := range want {
			if m[k] != w {
				t.Errorf("%s: %s = %v, want %q", what, k, m[k], w)
			}
		}
	}

	m40 := item("Image")
	ints("M40", m40, map[string]int64{"image_id_namespace": 0, "image_id": 700, "representations_total": 3, "largest_width": 1280, "largest_height": 960, "flags": 3})
	labels := factRows(t, "image.flag.0")["24638bc"] + "," + factRows(t, "image.flag.1")["24638bc"]
	if m40["has_video"] != true || m40["resource_present"] != true || m40["flag_labels"] != labels {
		t.Errorf("M40: has_video %v, resource_present %v, flag_labels %v (want true, true, %q)", m40["has_video"], m40["resource_present"], m40["flag_labels"], labels)
	}
	if a := attsText(byBody(t, res.Records, "Image")); a != "" {
		t.Errorf("M40: an image is no attachment (Q9), got %s", a)
	}

	m41 := item("Map")
	for k, w := range map[string]float64{"latitude": 37.7749, "longitude": -122.4194, "accuracy_m": 15.5} {
		if got, ok := num(m41[k]); !ok || got != w {
			t.Errorf("M41: %s = %v, want %v as stored", k, m41[k], w)
		}
	}
	ints("M41", m41, map[string]int64{"heading": 90, "live_period": 900})
	strs("M41", m41, map[string]string{
		"live_period_unit": factRows(t, "unit.map_live_period")["24638bc"], "venue_title": "Fixture Cafe",
		"venue_address": "1 Example St", "venue_provider": "fixture-provider", "venue_id": "v-1", "venue_type": "cafe",
	})
	for k := range m41 {
		if strings.HasPrefix(k, "geo_") || k == "coordinate_state" {
			t.Errorf("M41 holds %s (the geo address is not mapped, T2d; valid coordinates have no state)", k)
		}
	}

	m43 := item("Contact")
	strs("M43", m43, map[string]string{"first_name": "Dana", "last_name": "Example", "phone": "+1 555 000 0007", "peer": "user:1000007"})
	vcard := strings.Repeat("BEGIN:VCARD VERSION:3.0 FN:Dana Example TEL:+1 555 000 0007 END:VCARD ", 5)[:300]
	sum := sha256.Sum256([]byte(vcard))
	ints("M43", m43, map[string]int64{"vcard_len": 300})
	if m43["vcard_sha256"] != hex.EncodeToString(sum[:]) {
		t.Errorf("M43: vcard_sha256 %v, want the SHA-256 of the stored vCard", m43["vcard_sha256"])
	}
	for k, v := range m43 {
		if s, ok := v.(string); ok && strings.Contains(s, "BEGIN:VCARD") {
			t.Errorf("M43: %s holds the vCard text", k)
		}
	}

	m44 := item("Dice")
	strs("M44", m44, map[string]string{"emoji": "\U0001f3b2"})
	ints("M44", m44, map[string]int64{"value": 4})

	m45 := item("Story")
	strs("M45", m45, map[string]string{"peer": "user:1000002"})
	ints("M45", m45, map[string]int64{"story_id": 42})
	if m45["is_mention"] != true {
		t.Errorf("M45: is_mention %v, want true", m45["is_mention"])
	}

	m37 := byBody(t, res.Records, "Referenced image")
	r37 := refsOf(t, m37)
	if len(r37) != 1 {
		t.Fatalf("M37: %d refs", len(r37))
	}
	ints("M37 ref", r37[0], map[string]int64{"image_id_namespace": 0, "image_id": 563, "representations_total": 1, "largest_width": 640, "largest_height": 480, "flags": 0})
	if r37[0]["resource_present"] != true || r37[0]["has_video"] != false || attsText(m37) != "" {
		t.Errorf("M37 ref: resource_present %v, has_video %v, attachments %s", r37[0]["resource_present"], r37[0]["has_video"], attsText(m37))
	}

	// plan 4I6b Task 9 (media detail II, ruling T2a: webpage only)
	m46 := item("Pending webpage")
	ints("M46", m46, map[string]int64{"webpage_id_namespace": 0, "webpage_id": 800, "pending_date": 1700000005})
	strs("M46", m46, map[string]string{
		"content_state": factRows(t, "webpage.content.0")["24638bc"], "pending_url": "fixture.invalid/a",
		"pending_date_unit": factRows(t, "unit.webpage_pending_date")["24638bc"],
	})
	if _, ok := m46["url"]; ok {
		t.Errorf("M46: a pending webpage holds url %v", m46["url"])
	}
	m47 := item("Loaded webpage")
	ints("M47", m47, map[string]int64{"webpage_id_namespace": 0, "webpage_id": 801, "duration": 30})
	strs("M47", m47, map[string]string{
		"content_state": factRows(t, "webpage.content.1")["24638bc"], "url": "fixture.invalid/article",
		"display_url": "fixture.invalid", "type": "article", "site_name": "Fixture Site", "title": "Fixture title",
		"author": "Fixture Author", "duration_unit": factRows(t, "unit.webpage_duration")["24638bc"], "text_flags": "description",
	})
	desc, _ := m47["description"].(string)
	full := strings.Repeat("Fixture description text for the loaded webpage. ", 200)[:5000]
	if len(desc) != 4096 || !strings.HasPrefix(full, desc) {
		t.Errorf("M47: description of %d bytes, want the stored text cut at 4 KiB", len(desc))
	}
	if m47["has_image"] != true || m47["has_file"] != false || m47["has_story"] != false {
		t.Errorf("M47: has_image %v, has_file %v, has_story %v (want true, false, false)", m47["has_image"], m47["has_file"], m47["has_story"])
	}
	for _, k := range []string{"image_id", "representations_total", "resource_present", "largest_width"} {
		if _, ok := m47[k]; ok {
			t.Errorf("M47 holds %s: the webpage's im is never walked", k)
		}
	}
	for _, c := range []struct {
		body string
		id   int64
	}{{"Poll", 900}, {"Quiz", 901}} {
		if id, _ := asInt(item(c.body)["poll_id"]); id != c.id || byBody(t, res.Records, c.body).Body != c.body {
			t.Errorf("%s: poll_id %v, Body %q; want %d beside the message text (plan 4I6c Task 10)", c.body, item(c.body)["poll_id"],
				byBody(t, res.Records, c.body).Body, c.id)
		}
	}
}

// TestTelegramIOSMapZeroCoordinatesAreKept (Review Focus 4, design 6.5): M42's map at 0, 0 is a place, not an absent
// value: latitude 0, longitude 0 and no coordinate_state.
func TestTelegramIOSMapZeroCoordinatesAreKept(t *testing.T) {
	r := byBody(t, runVariant(t, "tgios-main").Records, "Map at zero")
	m := mediaItem(t, itemsOf(t, rawOf(r), "media"), "Map at zero")
	la, lok := num(m["latitude"])
	lo, ook := num(m["longitude"])
	if !lok || !ook || la != 0 || lo != 0 {
		t.Errorf("M42: latitude %v, longitude %v, want 0 and 0", m["latitude"], m["longitude"])
	}
	if _, ok := m["coordinate_state"]; ok {
		t.Errorf("M42: coordinate_state %v on a valid place", m["coordinate_state"])
	}
}

// TestTelegramIOSInvalidCoordinatesAreStated (design 6.5, 6.11): X47's NaN latitude and infinite longitude are
// coordinate_state invalid with each value kept as the hex of its 8 stored bytes, and no float key.
func TestTelegramIOSInvalidCoordinatesAreStated(t *testing.T) {
	r := byID(t, runVariant(t, "tgios-hostile"), 47)
	m := mediaItem(t, itemsOf(t, rawOf(r), "media"), "X47")
	if m["coordinate_state"] != "invalid" || m["latitude_hex"] != "7ff8000000000000" || m["longitude_hex"] != "7ff0000000000000" {
		t.Errorf("X47: coordinate_state %v, latitude_hex %v, longitude_hex %v", m["coordinate_state"], m["latitude_hex"], m["longitude_hex"])
	}
	for _, k := range []string{"latitude", "longitude"} {
		if _, ok := m[k]; ok {
			t.Errorf("X47 holds %s: an invalid coordinate gives no float", k)
		}
	}
}

// pbDouble is a Double field of the IEEE bits of x.
func pbDouble(key string, x float64) []byte {
	return pbField(key, postbox.TDouble, binary.LittleEndian.AppendUint64(nil, math.Float64bits(x)))
}

// pbRep is a TelegramMediaImageRepresentation of dx by dy, with a resource object when res.
func pbRep(dx, dy int, res bool) []byte {
	f := [][]byte{pbI32("dx", dx), pbI32("dy", dy)}
	if res {
		f = append(f, pbField("r", postbox.TObject, pbObj("CloudFileMediaResource")))
	}
	return pbObj("TelegramMediaImageRepresentation", f...)
}

// TestTelegramIOSMediaDetailStates (design 6.5, 6.11; plan 4I6b Task 8): what the fixtures do not hold. An image's
// MediaId of another length is image_id_state malformed; of representations of equal area the first is the largest,
// an element of another class is skipped; a Nil copy beside fl is flags_state conflict with value_flags nil-and-value;
// vid absent is has_video false; representations none of which reads whole are largest_state undecided and
// resource_present false. A latitude past 90 makes both coordinates invalid, kept as hex with no double; an infinite
// accuracy is accuracy_m_state invalid with its hex; a venue of another class is venue_state class-mismatch. A
// contact's phone over 1 KiB is never cut: phone_state too-long with its length and SHA-256.
func TestTelegramIOSMediaDetailStates(t *testing.T) {
	img := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaImage",
		pbField("i", postbox.TBytes, cat(le32(5), []byte{1, 2, 3, 4, 5})),
		pbArray("r", pbRep(40, 10, false), pbObj("TelegramMediaFile"), pbRep(20, 20, true), pbRep(10, 40, false)),
		pbI32("fl", 1), pbField("fl", postbox.TNil, nil))))
	if img["image_id_state"] != "malformed" || img["image_id"] != nil {
		t.Errorf("image_id_state %v, image_id %v", img["image_id_state"], img["image_id"])
	}
	w, _ := asInt(img["largest_width"])
	h, _ := asInt(img["largest_height"])
	n, _ := asInt(img["representations_total"])
	if w != 40 || h != 10 || n != 4 || img["resource_present"] != true {
		t.Errorf("largest %vx%v of %v, resource_present %v; want the first of equal area, 40x10 of 4, true", img["largest_width"], img["largest_height"], n, img["resource_present"])
	}
	if img["flags_state"] != "conflict" || img["flags"] != nil || img["value_flags"] != "nil-and-value" || img["has_video"] != false {
		t.Errorf("flags_state %v, flags %v, value_flags %v, has_video %v", img["flags_state"], img["flags"], img["value_flags"], img["has_video"])
	}
	none := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaImage", pbArray("r", pbObj("TelegramMediaImageRepresentation", pbI32("dx", 1))))))
	if none["largest_state"] != "undecided" || none["largest_width"] != nil || none["resource_present"] != false {
		t.Errorf("no representation read whole: largest_state %v, largest_width %v, resource_present %v", none["largest_state"], none["largest_width"], none["resource_present"])
	}

	mp := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaMap", pbDouble("la", 90.5), pbDouble("lo", 10),
		pbDouble("acc", math.Inf(-1)), pbField("ve", postbox.TObject, pbObj("TelegramMediaFile", pbStr("ti", "x"))))))
	want := map[string]any{
		"coordinate_state": "invalid", "latitude_hex": "4056a00000000000", "longitude_hex": "4024000000000000",
		"accuracy_m_state": "invalid", "accuracy_m_hex": "fff0000000000000", "venue_state": "class-mismatch",
	}
	for k, v := range want {
		if mp[k] != v {
			t.Errorf("map %s = %v, want %v", k, mp[k], v)
		}
	}
	for _, k := range []string{"latitude", "longitude", "accuracy_m", "venue_title"} {
		if _, ok := mp[k]; ok {
			t.Errorf("map holds %s = %v", k, mp[k])
		}
	}

	long := strings.Repeat("5", 1025)
	ct := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaContact", pbStr("pn", long))))
	sum := sha256.Sum256([]byte(long))
	if l, _ := asInt(ct["phone_len"]); ct["phone_state"] != "too-long" || l != 1025 || ct["phone_sha256"] != hex.EncodeToString(sum[:]) || ct["phone"] != nil {
		t.Errorf("phone_state %v, phone_len %v, phone %v", ct["phone_state"], ct["phone_len"], ct["phone"])
	}
}

// TestTelegramIOSResolvedDetailMergesValueFlags (design 6.4, 6.5; plan 4I6b Task 8): a t6 Direct image whose entry
// has trailing bytes and whose fl holds a Nil copy beside a value states, on its ref, both: value_flags
// trailing-bytes,nil-and-value, flags_state conflict, and the rest of its detail.
func TestTelegramIOSResolvedDetailMergesValueFlags(t *testing.T) {
	img := pbRoot(pbObj("TelegramMediaImage", pbArray("r", pbRep(30, 20, true)), pbI32("fl", 1), pbField("fl", postbox.TNil, nil)))
	direct := cat([]byte{0}, le32(len(img)), img, le32(1), []byte("trail"))
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), refEntry("x", nil, [2]int64{0, 800})}}
	t6 := fakeRow{table: "t6", cells: [][]byte{t6Key(800), direct}}
	m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) {
		return []parse.Row{t6}, nil
	}}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
	if errs[0] != nil || len(recs[0]) != 1 {
		t.Fatalf("%v, %d records", errs[0], len(recs[0]))
	}
	refs := refsOf(t, recs[0][0])
	if len(refs) != 1 {
		t.Fatalf("%d refs", len(refs))
	}
	r := refs[0]
	w, _ := asInt(r["largest_width"])
	if r["state"] != "resolved-direct" || r["value_flags"] != "trailing-bytes,nil-and-value" || r["flags_state"] != "conflict" || w != 30 {
		t.Errorf("ref %v", r)
	}
}

// TestTelegramIOSRepresentationsStateWhatTheyCannotDecide (plan 4I6b Task 8 fix round 1, rulings T8a, T8c, M1): an
// element of r whose class is not decided may be a representation, so beside a sized one it makes largest_state
// undecided with no size, and with no resource found resource_present_state undecided with no value; a found
// resource stays resource_present true. A representation whose dy copies differ is undecidable too, and its
// duplicate-key flag joins the image's value_flags. A venue whose class is not decided states that word, never
// class-mismatch.
func TestTelegramIOSRepresentationsStateWhatTheyCannotDecide(t *testing.T) {
	unknown := pbObj("NoSuchRepresentationClass", pbI32("dx", 9000), pbI32("dy", 9000))
	for _, c := range []struct {
		name     string
		reps     [][]byte
		resource any // resource_present, or nil when resource_present_state is undecided
		flags    any
	}{
		{"unknown class, resource found", [][]byte{pbRep(20, 20, true), unknown}, true, nil},
		{"unknown class, no resource found", [][]byte{pbRep(20, 20, false), unknown}, nil, nil},
		{"dy copies differ", [][]byte{pbRep(20, 20, false), pbObj("TelegramMediaImageRepresentation", pbI32("dx", 5), pbI32("dy", 1), pbI32("dy", 2))}, nil, "duplicate-key"},
	} {
		d := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaImage", pbArray("r", c.reps...))))
		if d["largest_state"] != "undecided" || d["largest_width"] != nil || d["largest_height"] != nil {
			t.Errorf("%s: largest_state %v, largest %vx%v; want undecided and no size", c.name, d["largest_state"], d["largest_width"], d["largest_height"])
		}
		if c.resource != nil && (d["resource_present"] != c.resource || d["resource_present_state"] != nil) {
			t.Errorf("%s: resource_present %v, state %v; want %v", c.name, d["resource_present"], d["resource_present_state"], c.resource)
		}
		if c.resource == nil && (d["resource_present_state"] != "undecided" || d["resource_present"] != nil) {
			t.Errorf("%s: resource_present %v, state %v; want resource_present_state undecided and no value", c.name, d["resource_present"], d["resource_present_state"])
		}
		if d["value_flags"] != c.flags {
			t.Errorf("%s: value_flags %v, want %v", c.name, d["value_flags"], c.flags)
		}
	}
	mp := iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaMap", pbField("ve", postbox.TObject, pbObj("NoSuchVenueClass", pbStr("ti", "x"))))))
	if mp["venue_state"] != "unknown-class" || mp["venue_title"] != nil {
		t.Errorf("venue of an unknown class: venue_state %v, venue_title %v; want unknown-class and no title", mp["venue_state"], mp["venue_title"])
	}
}

// TestTelegramIOSHostileImageAndVenueStates (plan 4I6b ruling T8d): the hostile rows the oracle compares reach the
// image and venue states no other fixture reaches. X55's sized representation without r beside a sealed element is
// largest_state and resource_present_state undecided with no size and no resource_present; X56's one representation
// writing r twice with two values (an r conflict) is both undecided too, its duplicate-key flag in value_flags; X57's
// sealed venue is venue_state sealed with no venue key. (PASSES ON ARRIVAL: mutation, the sealed element read as no
// representation, fails X55.)
func TestTelegramIOSHostileImageAndVenueStates(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	undecided := map[string]any{
		"largest_state": "undecided", "largest_width": nil, "largest_height": nil,
		"resource_present_state": "undecided", "resource_present": nil,
	}
	x55 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 55)), "media"), "X55")
	wantDetail(t, "X55", x55, undecided)
	wantDetail(t, "X55", x55, map[string]any{"representations_total": int64(2), "value_flags": nil})
	x56 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 56)), "media"), "X56")
	wantDetail(t, "X56", x56, undecided)
	wantDetail(t, "X56", x56, map[string]any{"representations_total": int64(1), "value_flags": "duplicate-key"})
	x57 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 57)), "media"), "X57")
	wantDetail(t, "X57", x57, map[string]any{"venue_state": "sealed", "venue_title": nil, "venue_provider": nil, "latitude": 1.5})
}

// TestTelegramIOSRepresentationRefusedByTheView (plan 4I6b Task 8 fix round 1, ruling T8b): under a budget that refuses
// every charge past a point, an image whose r array was read but whose elements the view stops giving states
// largest_state undecided with no size; when the stop comes before any resource was found resource_present_state is
// undecided with no value, and when an earlier representation already held one resource_present stays true. Every
// refusal point is tried, so the element read (Elem) and the key reads after it are both cut somewhere.
func TestTelegramIOSRepresentationRefusedByTheView(t *testing.T) {
	root := pbRoot(pbObj("TelegramMediaImage", pbArray("r", pbRep(10, 10, true), pbRep(30, 30, false), pbRep(20, 20, false))))
	whole := iostelegram.MediaDetailOf(root)
	if w, _ := asInt(whole["largest_width"]); w != 30 || whole["resource_present"] != true {
		t.Fatalf("whole read: %v", whole)
	}
	cutBefore, cutAfter := 0, 0
	for n := 0; n < 200; n++ {
		d := iostelegram.MediaDetailRefusedAfter(root, n)
		if total, ok := asInt(d["representations_total"]); !ok || total != 3 {
			continue // refused before the array was read
		}
		if d["largest_width"] != nil { // the refusal came after every representation was read
			if d["largest_state"] != nil || d["resource_present"] != true {
				t.Errorf("refused after %d: a size beside a state: %v", n, d)
			}
			continue
		}
		if d["largest_state"] != "undecided" {
			t.Errorf("refused after %d: largest_state %v, want undecided", n, d["largest_state"])
		}
		switch {
		case d["resource_present"] == true && d["resource_present_state"] == nil:
			cutAfter++
		case d["resource_present_state"] == "undecided" && d["resource_present"] == nil:
			cutBefore++
		default:
			t.Errorf("refused after %d: resource_present %v, state %v", n, d["resource_present"], d["resource_present_state"])
		}
	}
	if cutBefore == 0 || cutAfter == 0 {
		t.Errorf("cuts before the first resource %d, after it %d: the check proves nothing for one of them", cutBefore, cutAfter)
	}
}

// TestTelegramIOSDetailKeysRefusedByTheView (plan 4I6b final review I1, ruling FR1): a key the view cannot give (a
// charge the budget refuses) is <key>_state undecided with no value, never absent: an image's MediaId (image_id_state),
// a map's acc (accuracy_m_state) and venue (venue_state), and a reaction's cord (chosen_order_state). No SQLite fixture
// reaches them (the fixtures run under an open budget), so every refusal point is tried and each state must be met at
// least once. (Mutation: findTyped's refusal stated as absent, i.e. ok false with no state, fails every one.)
func TestTelegramIOSDetailKeysRefusedByTheView(t *testing.T) {
	seen := map[string]bool{}
	img := pbRoot(pbObj("TelegramMediaImage", pbField("i", postbox.TBytes, cat(le32(12), make([]byte, 12)))))
	mp := pbRoot(pbObj("TelegramMediaMap", pbDouble("la", 1.5), pbDouble("lo", 2.5), pbDouble("acc", 3),
		pbField("ve", postbox.TObject, pbObj("MapVenue", pbStr("ti", "Fixture Cafe")))))
	react := pbRoot(pbObj("ReactionsMessageAttribute", pbArray("r", pbObj("MessageReaction", pbI64("cfid", 7), pbI32("c", 1), pbI32("cord", 2)))))
	for n := 0; n < 200; n++ {
		if d := iostelegram.MediaDetailRefusedAfter(img, n); d["image_id_state"] == "undecided" {
			seen["image_id"] = true
			if d["image_id"] != nil || d["image_id_namespace"] != nil {
				t.Errorf("refused after %d: image_id_state undecided beside %v", n, d)
			}
		}
		d := iostelegram.MediaDetailRefusedAfter(mp, n)
		if d["accuracy_m_state"] == "undecided" {
			seen["accuracy_m"] = true
			if d["accuracy_m"] != nil {
				t.Errorf("refused after %d: accuracy_m_state undecided beside accuracy_m %v", n, d["accuracy_m"])
			}
		}
		if d["venue_state"] == "undecided" {
			seen["venue"] = true
			if d["venue_title"] != nil {
				t.Errorf("refused after %d: venue_state undecided beside venue_title %v", n, d["venue_title"])
			}
		}
		raw := iostelegram.SiteRawRefusedAfter([][]byte{react}, n)
		if res := itemsOf(t, raw, "reactions_results"); len(res) == 1 && res[0]["chosen_order_state"] == "undecided" {
			seen["chosen_order"] = true
			if res[0]["chosen_order"] != nil {
				t.Errorf("refused after %d: chosen_order_state undecided beside chosen_order %v", n, res[0]["chosen_order"])
			}
		}
	}
	for _, k := range []string{"image_id", "accuracy_m", "venue", "chosen_order"} {
		if !seen[k] {
			t.Errorf("no refusal point gave %s's state undecided: the check proves nothing for it", k)
		}
	}
}
