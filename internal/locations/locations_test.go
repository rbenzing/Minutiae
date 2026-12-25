package locations_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/parsers"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func ptr(f float64) *float64 { return &f }

func msg(art string, locs ...message.Location) records.Record {
	m := message.Message{Channel: "whatsapp", Direction: "in", Kind: "unknown", ParticipantsUnknown: true, Locations: locs}
	return records.Record{Type: message.Type, ArtifactID: art, Payload: m.Payload()}
}

func event(art string, l map[string]any, raw map[string]any) records.Record {
	p := recordstest.ValidPayload(calendar.Type)
	delete(p, "location")
	if l != nil {
		p["location"] = l
	}
	if raw != nil {
		p["raw"] = raw
	}
	return records.Record{Type: calendar.Type, ArtifactID: art, Payload: p}
}

// walk is every location of the case f selects, as "id kind coordinates name", and the totals.
func walk(t *testing.T, c *evidence.Case, f records.Filter) ([]string, locations.Totals) {
	t.Helper()
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	tot, err := locations.Each(context.Background(), r, f, func(full records.Full, l locations.Location) error {
		out = append(out, fmt.Sprintf("%d %s %s %s", full.ID, l.Kind, locations.Coordinates(l), l.Name))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out, tot
}

// A calendar coordinate that the parser could not use is invalid, or missing when its cell was not read; it is never left out.
func TestCalendarValuesThatAreNoCoordinate(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	unknown := func(state string) map[string]any {
		return map[string]any{"unknown_columns": map[string]any{"Location.latitude": state, "Location.longitude": state}}
	}
	recordstest.Ingest(t, c, records.Parser{Name: "ios.calendar", Version: "1"}, []string{art.ID}, []records.Record{
		event(art.ID, map[string]any{"text": "Office"}, unknown("type-mismatch")),
		event(art.ID, nil, unknown("type-mismatch")),
		event(art.ID, nil, unknown("unread")),
	})
	got, tot := walk(t, c, records.Filter{})
	want := []string{"1 calendar no coordinates (invalid) Office", "2 calendar no coordinates (invalid) ", "3 calendar no coordinates (missing) "}
	if slices.Sort(got); !slices.Equal(got, want) || tot.Bad != 2 || tot.Missing != 1 {
		t.Errorf("%q %+v", got, tot)
	}
}

func TestEachListsEveryLocationAndCounts(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	recordstest.Ingest(t, c, records.Parser{Name: "test-parser", Version: "1"}, []string{art.ID}, []records.Record{
		msg(art.ID, message.NewLocation("live", 12.3456789012345, -98.7), message.NewLocation("live_final", 1.0, nil)),
		msg(art.ID),
		msg(art.ID, message.NewLocation("shared", 0.0, int64(0)), message.NewLocation("shared", nil, nil), message.NewLocation("shared", 91.0, 1.0)),
		event(art.ID, map[string]any{"text": "Office", "latitude": 52.5, "longitude": 13.0}, nil),
		event(art.ID, map[string]any{"text": "Room 1"}, nil),
		event(art.ID, nil, nil),
		event(art.ID, nil, map[string]any{"latitude_state": "out-of-range"}),
		{Type: "contact", ArtifactID: art.ID, Payload: recordstest.ValidPayload("contact")},
	})
	got, tot := walk(t, c, records.Filter{})
	slices.Sort(got)
	want := []string{
		"1 live latitude 12.3456789012345, longitude -98.7 ",
		"1 live_final no coordinates (partial) ",
		"3 shared latitude 0, longitude 0 (zero: a place, or none stored) ",
		"3 shared no coordinates (invalid) ",
		"3 shared no coordinates (missing) ",
		"4 calendar latitude 52.5, longitude 13 Office",
		"5 calendar no coordinates (missing) Room 1",
		"7 calendar no coordinates (invalid) ",
	}
	if !slices.Equal(got, want) {
		t.Errorf("locations\n%q\nwant\n%q", got, want)
	}
	if w := (locations.Totals{Records: 7, WithLocation: 5, Locations: 8, Missing: 2, Partial: 1, Bad: 2, Zero: 1}); tot != w {
		t.Errorf("totals %+v, want %+v", tot, w)
	}
	if got, tot := walk(t, c, records.Filter{Types: []string{"contact"}}); len(got) != 0 || tot != (locations.Totals{}) {
		t.Errorf("contacts only: %q %+v", got, tot)
	}
	if got, _ := walk(t, c, records.Filter{Types: []string{"calendar_event", "contact"}}); len(got) != 3 {
		t.Errorf("calendar only: %q", got)
	}
}

// A message of a parser version that listed no positions says nothing about them, whatever its recovery suffix.
func TestMessagesOfOldParserVersionsAreNotLifted(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		want          int64
	}{
		{"android.whatsapp.msgstore", "1.0.3", 1},
		{"android.whatsapp.msgstore", "1.1.0", 0},
		{"android.whatsapp.msgstore", "1.10.0", 0},
		{"ios.whatsapp.chats.recover", "1.0.2", 1},
		{"android.telegram", "1.2.5", 1},
		{"ios.telegram", "1.3.9", 1},
		{"ios.telegram", "2.0.0", 0},
		{"ios.telegram", "x", 1},
		{"ios.sms", "1.0.0", 0},
	} {
		c := recordstest.NewCase(t)
		art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
		recordstest.Ingest(t, c, records.Parser{Name: tc.name, Version: tc.version}, []string{art.ID}, []records.Record{msg(art.ID)})
		if _, tot := walk(t, c, records.Filter{}); tot.NotLifted != tc.want {
			t.Errorf("%s %s: not lifted %d, want %d", tc.name, tc.version, tot.NotLifted, tc.want)
		}
	}
}

// The compiled-in versions of the four parsers list positions: a message of theirs is never "not lifted".
func TestTheParsersOfThisBuildAreLifted(t *testing.T) {
	n := 0
	for _, p := range parsers.All() {
		m := p.Meta()
		var tot locations.Totals
		payload := []byte(`{"channel":"x","direction":"in","kind":"text","participants":[],"participants_unknown":true}`)
		if _, err := tot.Add(records.Full{Row: records.Row{Type: message.Type, PayloadV: 1, Parser: records.ParserInfo{Name: m.Name, Version: m.Version}}, Payload: payload}); err != nil {
			t.Fatal(err)
		}
		if tot.NotLifted != 0 {
			t.Errorf("%s %s is not lifted", m.Name, m.Version)
		}
		switch m.Name {
		case "android.whatsapp.msgstore", "ios.whatsapp.chats", "android.telegram", "ios.telegram":
			n++
		}
	}
	if n != 4 {
		t.Errorf("%d of the four parsers are registered under their names", n)
	}
}

func TestEachRefusals(t *testing.T) {
	c := recordstest.NewCase(t)
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	none := func(records.Full, locations.Location) error { return nil }
	if _, err := locations.Each(context.Background(), r, records.Filter{Text: &records.TextQuery{}}, none); !errors.Is(err, records.ErrInvalidFilter) {
		t.Errorf("a text condition: %v", err)
	}
	var tot locations.Totals
	if _, err := tot.Add(records.Full{Row: records.Row{Type: message.Type, PayloadV: 1}, Payload: []byte(`{}`)}); !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("a payload that does not decode: %v", err)
	}
}

func TestDegreesKeepsEveryDigit(t *testing.T) {
	for v, want := range map[float64]string{52.52: "52.52", 1e-9: "0.000000001", -180: "-180", 12.345678901234567: "12.345678901234567"} {
		if got := locations.Degrees(ptr(v)); got != want {
			t.Errorf("%v: %s", v, got)
		}
	}
}

// The position of a photo is listed like any other. A photo of a gallery that stores no positions is counted apart: an empty
// list does not mean that its file holds none. A stored position that could not be read is missing, not left out.
func TestPhotoLocations(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	photo := func(l *media.Location, state string) records.Record {
		it := media.Item{Source: "android_gallery", Kind: media.KindImage, Location: l}
		if state != "" {
			it.Raw = map[string]any{"location_state": state}
		}
		return records.Record{Type: media.Type, ArtifactID: art.ID, Payload: it.Payload()}
	}
	recordstest.Ingest(t, c, records.Parser{Name: "android.gallery", Version: "1.0.0"}, []string{art.ID}, []records.Record{
		photo(&media.Location{Latitude: ptr(-33.5), Longitude: ptr(-70.25)}, ""),
		photo(&media.Location{State: "invalid"}, ""),
		photo(nil, "not-indexed"),
		photo(nil, "none-recorded"),
		photo(nil, "unreadable"),
	})
	got, tot := walk(t, c, records.Filter{Types: []string{media.Type}})
	want := []string{"1 photo latitude -33.5, longitude -70.25 ", "2 photo no coordinates (invalid) ", "5 photo no coordinates (missing) "}
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if w := (locations.Totals{Records: 5, WithLocation: 3, Locations: 3, Missing: 1, Bad: 1, NotIndexed: 1}); tot != w {
		t.Errorf("totals %+v, want %+v", tot, w)
	}
}
