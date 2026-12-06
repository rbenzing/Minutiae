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
