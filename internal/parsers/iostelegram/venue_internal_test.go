package iostelegram

import (
	"encoding/binary"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// TestTelegramIOSVenueAmbiguousClass (plan 4I6b ruling T11b): a venue whose stored hash two type-table rows share is
// venue_state ambiguous with no venue value, never named as MapVenue. The pinned typehashes.tsv holds no shared hash,
// so no tgios-* row reaches this state and the oracle never compares it: the table here gives MapVenue's hash a
// second row. A medium root of that hash is item state ambiguous (the word a resolved medium's item_state copies;
// plan 4I6b final review, ruling FR1).
func TestTelegramIOSVenueAmbiguousClass(t *testing.T) {
	field := func(key string, ty postbox.Type, v []byte) []byte {
		return append(append([]byte{byte(len(key))}, key...), append([]byte{byte(ty)}, v...)...)
	}
	obj := func(class string, body []byte) []byte {
		out := binary.LittleEndian.AppendUint32(nil, postbox.TypeHash(class))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(body))) //nolint:gosec // G115: a test body's length
		return append(out, body...)
	}
	str := func(s string) []byte { return append(binary.LittleEndian.AppendUint32(nil, uint32(len(s))), s...) } //nolint:gosec // G115: a short literal
	venue := obj("MapVenue", append(field("ti", postbox.TString, str("Fixture Cafe")), field("pr", postbox.TString, str("fixture-provider"))...))
	root := append([]byte{1, '_', byte(postbox.TObject)}, obj("TelegramMediaMap", field("ve", postbox.TObject, venue))...)

	tab := buildTypeTable(append(typeRows(), typeRow{
		Hash: postbox.TypeHash("MapVenue"),
		Row:  classRow{Name: "OtherVenue", Rendering: renderTopLevel, Status: statusDeclared, Source: "test"},
	}))
	if _, st := tab.classOf(postbox.TypeHash("MapVenue")); st != itemAmbiguous {
		t.Fatalf("MapVenue's hash in the test table is %q, want ambiguous: the test proves nothing", st)
	}
	items, vals := readItems([][]byte{root}, tab, postboxOpts(openBudget{}))
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	if items[0].State != stateDecoded {
		t.Fatalf("the map item is %s, want decoded", items[0].State)
	}
	d, _, err := mediumDetail(items[0], detailCtx{tab: tab, s: newSiteTable(), raw: map[string]any{}, label: "media"})
	if err != nil {
		t.Fatal(err)
	}
	// a medium root of that hash is item state ambiguous: the word a t6 medium's item_state copies (describe)
	ambiguous := append([]byte{1, '_', byte(postbox.TObject)}, venue...)
	amb, avals := readItems([][]byte{ambiguous}, tab, postboxOpts(openBudget{}))
	for _, v := range avals {
		v.Release()
	}
	if amb[0].State != itemAmbiguous {
		t.Errorf("a root of the shared hash is %q, want ambiguous", amb[0].State)
	}
	if d["venue_state"] != itemAmbiguous {
		t.Errorf("venue_state %v, want ambiguous", d["venue_state"])
	}
	for _, k := range []string{"venue_title", "venue_address", "venue_provider", "venue_id", "venue_type"} {
		if v, has := d[k]; has {
			t.Errorf("%s = %v beside an ambiguous venue class, want it absent", k, v)
		}
	}
}
