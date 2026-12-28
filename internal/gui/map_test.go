package gui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// sent is a message with positions.
func sent(art string, at time.Time, locs ...message.Location) records.Record {
	m := message.Message{Channel: "whatsapp", Direction: "in", Kind: "unknown", ParticipantsUnknown: true, Locations: locs}
	return records.Record{Type: message.Type, ArtifactID: art, Time: &records.Time{T: at}, Payload: m.Payload()}
}

func posn(lat, lon any) message.Location { return message.NewLocation("shared", lat, lon) }

var (
	circleOf   = regexp.MustCompile(`<a class="circle[^"]*" href="([^"]*)"><title>([\d,]+) position`)
	noPosition = "There is no position in this view."
)

// circles are the numbers of the circles of a page and where they lead.
func circles(page string) (sum int, to []string) {
	for _, m := range circleOf.FindAllStringSubmatch(page, -1) {
		n, _ := strconv.Atoi(strings.ReplaceAll(m[2], ",", ""))
		sum += n
		to = append(to, strings.ReplaceAll(m[1], "&amp;", "&"))
	}
	return sum, to
}

// The circles hold every position with coordinates once, what has no place on the map is counted and listed, and a circle
// leads nearer until it leads to its records.
func TestMapPage(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	day := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	event := recordstest.ValidPayload(calendar.Type)
	event["location"] = map[string]any{"text": "Office", "latitude": 52.5, "longitude": 13.4}
	named := posn(52.5001, 13.4001)
	named.Name = hostile
	gone := sent(art.ID, day.AddDate(0, 0, 2), posn(-33.9, 18.4))
	gone.Deleted = true
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{
		sent(art.ID, day, named, posn(90.0, 0.0), posn(-90.0, 180.0)),
		sent(art.ID, day.AddDate(0, 0, 1), posn(0.0, 180.0), posn(0.0, -180.0), posn(0.0, 0.0)),
		gone,
		{Type: calendar.Type, ArtifactID: art.ID, Payload: event},
		sent(art.ID, day, posn(nil, nil), posn(1.0, nil), posn(91.0, 1.0)),
		note(art.ID, "no place", day),
	})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		page := b.must("/map")
		if sum, _ := circles(page); sum != 8 {
			t.Errorf("the circles hold %d positions, want 8", sum)
		}
		for _, want := range []string{
			"8 positions", "1 position of those on the map at exactly 0, 0", "3 more positions have no place on the map", "It does not show where the device or a person was", "Natural Earth", "[<bdi>deleted</bdi>]", "class=\"coast\"", "Office",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("the map does not say %q", want)
			}
		}
		if strings.Contains(page, "<script") || strings.Contains(page, "\u202e") {
			t.Error("text of the case is not inert on the map")
		}
		if strings.Contains(page, "http://") || strings.Contains(page, "https://") {
			t.Error("the map names an address outside")
		}
		if page := b.must("/map?show=nowhere"); len(listed(page)) != 3 || !strings.Contains(page, "no coordinates (partial)") {
			t.Errorf("the positions without a place: %s", page)
		}
		// nearer and nearer, to the list of the records of one circle
		_, to := circles(page)
		ends, seen := map[string]bool{}, map[string]bool{}
		for len(to) > 0 {
			next := strings.TrimSuffix(to[0], "#places")
			if to = to[1:]; seen[next] {
				continue
			}
			seen[next] = true
			if len(seen) > 200 {
				t.Fatal("the circles do not end")
			}
			u, err := url.Parse(next)
			if err != nil {
				t.Fatal(err)
			}
			page := b.must(next)
			if u.Query().Has("at") {
				for _, m := range regexp.MustCompile(`latitude (-?[\d.]+), longitude (-?[\d.]+)( \(|<)`).FindAllStringSubmatch(page[strings.Index(page, `id="places"`):], -1) {
					ends[m[1]+" "+m[2]] = true
				}
				continue
			}
			sum, on := circles(page)
			if sum == 0 {
				t.Errorf("no circle in %s", next)
			}
			to = append(to, on...)
		}
		if len(ends) != 8 || !ends["90 0"] || !ends["-90 180"] {
			t.Errorf("the circles lead to %v", ends)
		}
		mixed := b.must("/map?lat=52&lon=13&span=170&at=0")
		if !strings.Contains(b.must("/map?deleted=only"), "1 not live") {
			t.Error("a hollow circle does not say why")
		}
		if !strings.Contains(mixed, `class="mark"`) {
			t.Error("the chosen circle is not marked")
		}
		// a filter is one for the circles, the numbers and the list
		page = b.must("/map?from=2026-03-02&to=2026-03-02")
		if sum, _ := circles(page); sum != 3 || !strings.Contains(page, "From 2026-03-02T00:00:00Z") {
			t.Errorf("of one day: %d positions", sum)
		}
		if sum, to := circles(b.must("/map?deleted=only")); sum != 1 || !strings.Contains(to[0], "deleted=only") {
			t.Errorf("deleted only: %d %v", sum, to)
		}
		if sum, _ := circles(b.must("/map?type=" + calendar.Type)); sum != 1 {
			t.Errorf("appointments only: %d", sum)
		}
		if page := b.must("/map?lat=0&lon=-90&span=1"); !strings.Contains(page, noPosition) || strings.Contains(page, `class="coast"`) {
			t.Error("a near view without positions")
		}
		for path, code := range map[string]int{
			"/map?lat=x&lon=0&span=1": http.StatusBadRequest, "/map?lat=1": http.StatusBadRequest, "/map?type=note": http.StatusBadRequest, "/map?at=99": http.StatusNotFound,
			"/map?at=x": http.StatusBadRequest, "/map?show=x": http.StatusBadRequest, "/map?from=x": http.StatusBadRequest, "/map?page=9": http.StatusNotFound, "/map?q=x": http.StatusBadRequest,
		} {
			if got, page := b.get(path); got != code || len(listed(page)) != 0 {
				t.Errorf("%s: %d, want %d", path, got, code)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// Many positions at one place are one circle, and all of them are in its list. Past the bound there is no map, never a part.
func TestMapOfManyAndOfNone(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	err := opened(t, c, func(address string) {
		if page := open(t, address).must("/map"); !strings.Contains(page, noPosition) || !strings.Contains(page, "0 positions") {
			t.Errorf("an empty case: %s", page)
		}
	})
	if err != nil {
		t.Error(err)
	}
	var recs []records.Record
	for i := range 250 {
		recs = append(recs, sent(art.ID, time.Unix(1e9+int64(i), 0), posn(48.2, 16.4)))
	}
	recs[7].Deleted = true
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	err = opened(t, c, func(address string) {
		b := open(t, address)
		for _, path := range []string{"/map", "/map?at=0"} { // chosen or not, it says that not all are live
			if page := b.must(path); !strings.Contains(page, `class="circle mixed"`) || !strings.Contains(page, "250 positions, 1 not live") || !strings.Contains(page, ">(1)</text>") {
				t.Errorf("%s does not say that one is not live", path)
			}
		}
		seen := map[int]bool{}
		for no := 1; no <= 3; no++ {
			for _, id := range listed(b.must(fmt.Sprintf("/map?at=0&page=%d", no))) {
				seen[id] = true
			}
		}
		if len(seen) != 250 {
			t.Errorf("%d records on the pages of the circle", len(seen))
		}
	})
	if err != nil {
		t.Error(err)
	}
	defer func(n int) { maxPlaces = n }(maxPlaces)
	maxPlaces = 249
	err = opened(t, c, func(address string) {
		b := open(t, address)
		if code, page := b.get("/map"); code != http.StatusBadRequest || !strings.Contains(page, "more than 249 positions") || strings.Contains(page, "<svg") {
			t.Errorf("past the bound: %d %s", code, page)
		}
		if sum, _ := circles(b.must("/map?to=" + url.QueryEscape("2001-09-09 01:47"))); sum == 0 || sum > 249 {
			t.Errorf("asked for fewer: %d", sum)
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// The United States have borders, roads and names behind the positions, built into the program: not in the far view, not nearer
// than they are good for, and the page says whose they are.
func TestMapOfTheUnitedStates(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{sent(art.ID, time.Unix(1e9, 0), posn(39.74, -104.99))})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		const says, near = "of its Census Bureau", "are not drawn in a view this near"
		world := b.must("/map")
		if strings.Contains(world, says) || strings.Contains(world, near) || strings.Contains(world, `class="state-line"`) {
			t.Error("the whole world has the map of one country")
		}
		link := regexp.MustCompile(`<a href="([^"]*)">United States</a>`).FindStringSubmatch(world)
		if link == nil {
			t.Fatal("no link to the United States")
		}
		country := b.must(strings.ReplaceAll(link[1], "&amp;", "&"))
		for _, want := range []string{says, `class="outline"`, `class="state-line"`, `class="motorway"`, ">New York</text>", ">Chicago</text>"} {
			if !strings.Contains(country, want) {
				t.Errorf("the country has no %q", want)
			}
		}
		if sum, _ := circles(country); sum != 1 {
			t.Errorf("%d positions", sum)
		}
		town := b.must("/map?lat=39.74&lon=-104.99&span=0.3")
		for _, want := range []string{says, `class="highway"`, `class="road"`, "I-25"} {
			if !strings.Contains(town, want) {
				t.Errorf("the town has no %q", want)
			}
		}
		if street := b.must("/map?lat=39.74&lon=-104.99&span=0.05"); !strings.Contains(street, near) || strings.Contains(street, `class="motorway"`) {
			t.Error("a view too near does not say so")
		}
		for _, page := range []string{country, town} {
			if strings.Contains(page, "<script") || strings.Contains(page, "https://") {
				t.Error("the map brings a script or an address")
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// What is wrong with the address does not hide that the case is damaged.
func TestMapTellsOfADamagedCase(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	err := opened(t, c, func(address string) {
		b := open(t, address)
		f, err := os.OpenFile(filepath.Join(c.Dir, "manifest.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("no json\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if code, page := b.get("/map?at=zz&artifact=" + art.ID); code != http.StatusInternalServerError || !strings.Contains(page, "INTEGRITY") {
			t.Errorf("%d %s", code, page)
		}
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}
