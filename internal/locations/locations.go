// Package locations lists the positions the records of a case hold (plan 6E): those of messages (message.Location), of
// calendar entries and of the photos and videos of a gallery or in a file. A position is what an app stored: it does not show where the device or a person was. The package reads
// records and writes nothing.
package locations

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// KindCalendar is the kind of the place of a calendar entry; the others are the kinds of message.Location.
const KindCalendar = "calendar"

// Location is one position of a record: both coordinates, or neither and State (message.CoordinatesMissing and its peers).
type Location = message.Location

// Totals counts what was read.
type Totals struct {
	Records               int64 // read: messages, calendar entries, photos and videos
	WithLocation          int64 // of Records
	Locations             int64
	Missing, Partial, Bad int64 // of Locations, without coordinates: none read, only one read, a value that is no coordinate
	Zero                  int64 // of Locations: exactly 0, 0, a place that programs also write for none
	NotLifted             int64 // messages of an app that stores positions, read by a parser version that did not list them yet
	NotIndexed            int64 // photos and videos of a gallery that stores no position: their files may hold one
}

// lifted is the first version of each parser that puts the positions it reads into message.locations.
func lifted(parser string) ([3]int, bool) {
	switch strings.TrimSuffix(parser, ".recover") {
	case "android.whatsapp.msgstore", "ios.whatsapp.chats":
		return [3]int{1, 1, 0}, true
	case "android.telegram":
		return [3]int{1, 3, 0}, true
	case "ios.telegram":
		return [3]int{1, 4, 0}, true
	}
	return [3]int{}, false
}

// notLifted says that a message was read by a version of its parser older than the list of positions, or by one whose version
// cannot be read: that it lists none then says nothing.
func notLifted(p records.ParserInfo) bool {
	first, ok := lifted(p.Name)
	if !ok {
		return false
	}
	parts := strings.Split(p.Version, ".")
	if len(parts) != 3 {
		return true
	}
	var v [3]int
	for i, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil {
			return true
		}
		v[i] = n
	}
	return slices.Compare(v[:], first[:]) < 0
}

// Add gives the locations of f, in stored order, and counts them; a record of another type has none and is not counted. A
// stored payload that does not decode is evidence.ErrIntegrity naming the record: the validator admitted it at ingest.
func (t *Totals) Add(f records.Full) ([]Location, error) {
	var out []Location
	switch f.Type {
	case message.Type:
		m, err := message.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return nil, undecodable(f, err)
		}
		out = m.Locations
		if len(out) == 0 && notLifted(f.Parser) {
			t.NotLifted++
		}
	case calendar.Type:
		e, err := calendar.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return nil, undecodable(f, err)
		}
		out = calendarLocation(e)
	case media.Type:
		i, err := media.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return nil, undecodable(f, err)
		}
		out = photoLocation(i)
		if i.Raw["location_state"] == "not-indexed" {
			t.NotIndexed++
		}
	default:
		return nil, nil
	}
	t.Records++
	if len(out) > 0 {
		t.WithLocation++
	}
	for _, l := range out {
		t.Locations++
		switch l.State {
		case "":
			if *l.Latitude == 0 && *l.Longitude == 0 {
				t.Zero++
			}
		case message.CoordinatesMissing:
			t.Missing++
		case message.CoordinatesPartial:
			t.Partial++
		default:
			t.Bad++
		}
	}
	return out, nil
}

// calendarLocation is the place of a calendar entry, often only a text. What the parser says of a coordinate it did not state
// (raw.<name>_state, raw.unknown_columns) tells a stored value that is no coordinate from none.
func calendarLocation(e calendar.Event) []Location {
	unknown, _ := e.Raw["unknown_columns"].(map[string]any)
	unread := false
	stored := func(name string, v *float64) any {
		if v != nil {
			return *v
		}
		state, flagged := unknown["Location."+name]
		if s, bad := e.Raw[name+"_state"]; bad {
			return s
		}
		if state == "type-mismatch" {
			return state
		}
		unread = unread || flagged
		return nil
	}
	var where calendar.Location
	if e.Location != nil {
		where = *e.Location
	}
	l := message.NewLocation(KindCalendar, stored("latitude", where.Latitude), stored("longitude", where.Longitude))
	l.Name, l.Address = where.Text, where.Address
	if e.Location == nil && l.State == message.CoordinatesMissing && !unread {
		return nil
	}
	return []Location{l}
}

// photoLocation is the position stored with a photo or video. One that is stored and could not be read is missing.
func photoLocation(i media.Item) []Location {
	switch {
	case i.Location != nil:
		return []Location{{Kind: message.LocationPhoto, Latitude: i.Location.Latitude, Longitude: i.Location.Longitude, State: i.Location.State}}
	case i.Raw["location_state"] == "unreadable":
		return []Location{message.NewLocation(message.LocationPhoto, nil, nil)}
	}
	return nil
}

func undecodable(f records.Full, err error) error {
	return fmt.Errorf("%w: locations: record %d: the stored %s does not decode: %w", evidence.ErrIntegrity, f.ID, f.Type, err)
}

// Types narrows the types a filter names (none: all) to those that can hold a location, in a fixed order.
func Types(named []string) []string {
	var out []string
	for _, t := range []string{calendar.Type, media.Type, message.Type} {
		if len(named) == 0 || slices.Contains(named, t) {
			out = append(out, t)
		}
	}
	return out
}

// Each calls fn for every location of the records f selects, in the order of records.Reader.List, and gives the totals. Its
// types are narrowed to those that can hold a location. A full-text condition is records.ErrInvalidFilter.
func Each(ctx context.Context, r *records.Reader, f records.Filter, fn func(records.Full, Location) error) (Totals, error) {
	var t Totals
	if f.Text != nil {
		return t, fmt.Errorf("%w: the locations take no full-text condition", records.ErrInvalidFilter)
	}
	f.Types = Types(f.Types)
	if len(f.Types) == 0 {
		return t, nil
	}
	err := r.EachFull(ctx, f, func(full records.Full) error {
		locs, err := t.Add(full)
		if err != nil {
			return err
		}
		for _, l := range locs {
			if err := fn(full, l); err != nil {
				return err
			}
		}
		return nil
	})
	return t, err
}

// Coordinates is l's position as text, every stored digit kept and each number named, or why there is none.
func Coordinates(l Location) string {
	if l.State != "" {
		return "no coordinates (" + l.State + ")"
	}
	s := "latitude " + Degrees(l.Latitude) + ", longitude " + Degrees(l.Longitude)
	if *l.Latitude == 0 && *l.Longitude == 0 {
		s += " (zero: a place, or none stored)"
	}
	return s
}

// Degrees is a coordinate or an accuracy with every digit it has, "" for none.
func Degrees(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// Note is what every list of locations says of itself.
const Note = "A location is a position an app stored in a record: sent, received, kept with a photo or in its file, or the place of an appointment. It does not show where the device or a person was."
