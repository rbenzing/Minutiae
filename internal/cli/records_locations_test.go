package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// locationsDataset is a closed case of the WhatsApp parser version given: a venue with a hostile name, a deleted message with
// a position, and a message without one.
func locationsDataset(t *testing.T, version string) string {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	msg := func(locs ...message.Location) records.Record {
		m := message.Message{Channel: "whatsapp", Direction: "in", Kind: "unknown", ParticipantsUnknown: true, Locations: locs}
		return records.Record{Type: "message", ArtifactID: art.ID, Summary: "m", Payload: m.Payload()}
	}
	venue := message.NewLocation(message.LocationVenue, 52.52, 13.405)
	venue.Name = hostileAddress
	venue.SetAccuracy(15.5)
	gone := msg(message.NewLocation(message.LocationShared, nil, 2.5))
	gone.Deleted = true
	recordstest.Ingest(t, c, records.Parser{Name: "android.whatsapp.msgstore", Version: version}, []string{art.ID}, []records.Record{msg(venue), gone, msg()})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return c.Dir
}

func TestRecordsLocationsText(t *testing.T) {
	code, out := run(t, Deps{}, "records", "locations", "--case", locationsDataset(t, "1.1.0"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{
		"no time  venue  latitude 52.52, longitude 13.405  accuracy 15.5 m  ", "  shared  no coordinates (partial)  #2  message  [deleted",
		"# messages, calendar entries, photos and videos read: 3\n", "# with a location: 2\n", "# locations: 2\n", "# with one coordinate only: 1\n",
		"It does not show where the device or a person was.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\u202e") || strings.Contains(out, "NOT LIFTED") {
		t.Errorf("output %q", out)
	}
	_, out = run(t, Deps{}, "records", "locations", "--limit", "1", "--case", locationsDataset(t, "1.0.3"))
	if !strings.Contains(out, "# more locations: 1\n") || !strings.Contains(out, "# locations: 2\n") || !strings.Contains(out, "# NOT LIFTED: 1 message(s)") {
		t.Errorf("--limit 1, an old parser version:\n%s", out)
	}
	if code, _ := run(t, Deps{}, "records", "locations", "--limit", "-1", "--case", "x"); code != 2 {
		t.Errorf("--limit -1: exit %d", code)
	}
}

// A stored name cannot look like the other parts of its line, and a long one is clipped with its length.
func TestLocationLineQuotesStoredText(t *testing.T) {
	l := message.NewLocation(message.LocationVenue, 1.5, 2.5)
	l.Name, l.Address = `Bar"  #7  message  [deleted]`, strings.Repeat("x", 5000)
	got := locationLine(records.Full{Row: records.Row{ID: 3, Type: "message", Summary: "m"}}, l)
	if !strings.Contains(got, `  name "Bar\"  #7  message  [deleted]"  address "xxx`) || !strings.Contains(got, `(5000 bytes)"  #3  message`) || len(got) > 1500 {
		t.Errorf("%q", got)
	}
}

func TestRecordsLocationsJSON(t *testing.T) {
	code, out := run(t, Deps{}, "records", "locations", "--json", "--case", locationsDataset(t, "1.0.3"))
	var got struct {
		Locations []map[string]any `json:"locations"`
		Totals    map[string]int64 `json:"totals"`
		Note      string           `json:"note"`
	}
	if i := strings.Index(out, "{"); code != 0 || i < 0 || json.Unmarshal([]byte(out[i:]), &got) != nil {
		t.Fatalf("exit %d: %s", code, out)
	}
	if len(got.Locations) != 2 || got.Totals["locations"] != 2 || got.Totals["not_lifted"] != 1 || got.Totals["with_one_coordinate"] != 1 {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(got.Note, "does not show where the device") {
		t.Errorf("note %q", got.Note)
	}
	a, b := got.Locations[0], got.Locations[1]
	if a["latitude"] != 52.52 || a["longitude"] != 13.405 || a["accuracy_m"] != 15.5 || a["name"] != hostileAddress {
		t.Errorf("%v", a)
	}
	if b["latitude"] != nil || b["longitude"] != nil || b["coordinate_state"] != "partial" || !strings.HasPrefix(b["state"].(string), "deleted") {
		t.Errorf("%v", b)
	}
}

// Photos of a gallery that stores no positions are not passed over in silence.
func TestRecordsLocationsCountsPhotosWithoutAnIndexedPosition(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	it := media.Item{Source: "android_gallery", Kind: media.KindImage, Raw: map[string]any{"location_state": "not-indexed"}}
	recordstest.Ingest(t, c, records.Parser{Name: "android.gallery", Version: "1.0.0"}, []string{art.ID}, []records.Record{{Type: media.Type, ArtifactID: art.ID, Payload: it.Payload()}})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	code, out := run(t, Deps{}, "records", "locations", "--case", c.Dir)
	if code != 0 || !strings.Contains(out, "# NOT INDEXED: 1 photo(s) or video(s)") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if _, out = run(t, Deps{}, "records", "locations", "--json", "--case", c.Dir); !strings.Contains(out, `"not_indexed": 1`) {
		t.Errorf("%s", out)
	}
}
