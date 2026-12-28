package gui

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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
			"8 positions", "3 more positions have no place on the map", "exactly 0, 0", "It does not show where the device or a person was", "Natural Earth", "[<bdi>deleted</bdi>]", "class=\"coast\"", "Office",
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
		ends := map[int]bool{}
		for _, next := range to {
			for step := 0; !strings.Contains(next, "at="); step++ {
				if step > 30 {
					t.Fatalf("%s does not end", next)
				}
				sum, on := circles(b.must(next))
				if sum == 0 {
					t.Fatalf("no circle in %s", next)
				}
				next = on[0]
			}
			for _, id := range listed(b.must(strings.TrimSuffix(next, "#places"))) {
				ends[id] = true
			}
		}
		if len(ends) == 0 || !ends[3] {
			t.Errorf("the circles lead to the records %v", ends)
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
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	err = opened(t, c, func(address string) {
		b := open(t, address)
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
