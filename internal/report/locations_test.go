package report

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func locationsReportCase(t *testing.T, version string) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	venue := message.NewLocation(message.LocationVenue, 52.52, -13.405)
	venue.Name = `<script>alert(1)</script>=cmd`
	rec := func(deleted bool, locs ...message.Location) records.Record {
		m := message.Message{Channel: "telegram", Direction: "in", Kind: "unknown", ParticipantsUnknown: true, Locations: locs}
		return records.Record{Type: "message", ArtifactID: art.ID, Summary: "m", Time: tlAt(0), Deleted: deleted, Payload: m.Payload()}
	}
	recordstest.Ingest(t, c, records.Parser{Name: "android.telegram", Version: version}, []string{art.ID}, []records.Record{
		rec(false, venue), rec(true, message.NewLocation(message.LocationShared, "bad", 1.0)), rec(false),
	})
	return c
}

func TestReportLocations(t *testing.T) {
	dir, _ := mustCreate(t, locationsReportCase(t, "1.3.0"), Options{})
	files := tree(t, dir)
	for _, rel := range []string{"locations/locations-0001.html", "csv/locations.csv"} {
		if files[rel] == "" || !strings.Contains(read(t, dir, sumsName), files[rel]+"  "+rel+"\n") {
			t.Fatalf("%s is missing or not in the hash list", rel)
		}
	}
	rows := rowsOf(t, dir, "csv/locations.csv")
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	if a := rows[0]; a["latitude"] != "52.52" || a["longitude"] != "-13.405" || a["kind"] != "venue" || a["state"] != "live" || a["record id"] != "1" {
		t.Errorf("first row %v", a)
	}
	if b := rows[1]; b["latitude"] != "" || b["longitude"] != "" || b["coordinate state"] != "invalid" || !strings.HasPrefix(b["state"], "deleted") {
		t.Errorf("second row %v", b)
	}
	html := read(t, dir, "locations/locations-0001.html")
	checkInert(t, "locations-0001.html", html)
	for _, want := range []string{"latitude 52.52, longitude -13.405", "It does not show where the device or a person was.", "no coordinates (invalid)", `href="../records/message-0001.html#r1"`, "&lt;script&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	ov := read(t, dir, "report.html")
	for _, want := range []string{"<h2>Locations</h2>", `href="locations/locations-0001.html"`, "It does not show where the device or a person was."} {
		if !strings.Contains(ov, want) {
			t.Errorf("the overview lacks %s", want)
		}
	}
	if strings.Contains(ov, "locations are not complete") {
		t.Error("the overview calls the locations of a current parser incomplete")
	}
}

func TestReportLocationsOfAnOldParserVersionAreNotComplete(t *testing.T) {
	dir, _ := mustCreate(t, locationsReportCase(t, "1.2.5"), Options{})
	if ov := read(t, dir, "report.html"); !strings.Contains(ov, "The locations are not complete: 1 messages were read by a parser version that did not list positions yet.") {
		t.Error("the overview does not say that a record was not lifted")
	}
	if page := read(t, dir, "locations/locations-0001.html"); !strings.Contains(page, "The locations are not complete: 1 messages") {
		t.Error("the page of locations does not say that a record was not lifted")
	}
	dir, _ = mustCreate(t, locationsReportCase(t, "1.3.0"), Options{Filter: records.Filter{Types: []string{"call"}}})
	if ov := read(t, dir, "report.html"); !strings.Contains(ov, "<td>Locations</td><td>0</td>") {
		t.Error("the overview does not show the empty list as such")
	}
}

// Photos of a gallery that stores no positions are not passed over: the first page and the list say that their files may hold one, listed here when the parser media.files has read them.
func TestReportSaysThatPhotosHaveNoIndexedPosition(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	it := media.Item{Source: "android_gallery", Kind: media.KindImage, Raw: map[string]any{"location_state": "not-indexed"}}
	at := media.Item{Source: "android_gallery", Kind: media.KindImage, Location: &media.Location{State: "invalid"}}
	recordstest.Ingest(t, c, records.Parser{Name: "android.gallery", Version: "1.0.1"}, []string{art.ID}, []records.Record{
		{Type: media.Type, ArtifactID: art.ID, Payload: it.Payload()}, {Type: media.Type, ArtifactID: art.ID, Payload: at.Payload()},
	})
	dir, _ := mustCreate(t, c, Options{})
	for _, page := range []string{"report.html", "locations/locations-0001.html"} {
		if !strings.Contains(read(t, dir, page), "1 photos or videos are from a gallery that stores no position for them: their files may hold one, listed here when the parser media.files has read them.") {
			t.Errorf("%s does not say so", page)
		}
	}
}
