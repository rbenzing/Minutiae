package report

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/present"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/records"
)

var (
	locationCols      = []string{"time", "kind", "position", "accuracy (m)", "name", "address", "record", "state"}
	locationTableCols = []string{"time", "kind", "latitude", "longitude", "coordinate state", "accuracy m", "name", "address", "record id", "type", "state", "summary"}
)

// locationItem is one location of the report's records; Link is its record's page.
type locationItem struct {
	Time, Kind, Position, Accuracy, Name, Address, Link, State string
	ID                                                         int64
	row                                                        []string
}

// addLocations keeps the locations of full, whose page is page and state is state, until every record page is written.
func (w *writer) addLocations(full records.Full, page, state string) error {
	locs, err := w.locTotals.Add(full)
	if err != nil {
		return err
	}
	for _, l := range locs {
		acc := locations.Degrees(l.AccuracyM)
		w.locs = append(w.locs, locationItem{
			Time: present.TimeText(full.TS), Kind: l.Kind, Position: locations.Coordinates(l), Accuracy: acc, Name: comms.Clip(l.Name), Address: comms.Clip(l.Address),
			Link: "../" + page + "#r" + n64(full.ID), State: state, ID: full.ID,
			row: []string{
				present.TimeText(full.TS), l.Kind, locations.Degrees(l.Latitude), locations.Degrees(l.Longitude), l.State, acc, l.Name, l.Address,
				n64(full.ID), full.Type, state, full.Summary,
			},
		})
	}
	return nil
}

// writeLocations writes the locations of the report's records as pages and a table.
func (w *writer) writeLocations(ov *overview) error {
	t, note := w.locTotals, ""
	if t.NotLifted > 0 {
		note = "The locations are not complete: " + present.Count(t.NotLifted) + " messages were read by a parser version that did not list positions yet. Parse their artifacts again to see theirs."
	}
	if t.NotIndexed > 0 {
		note = strings.TrimSpace(note + " " + present.Count(t.NotIndexed) + " photos or videos are from a gallery that stores no position for them: their files may hold one, listed here when the parser media.files has read them.")
	}
	l, err := writeEntries(w, "Locations", strings.TrimSpace(locations.Note+" "+note), "locations", "locations", "location", "csv/locations.csv", locationCols, locationTableCols, w.locs,
		func(it locationItem) (any, []string) { return it, it.row })
	if err != nil {
		return err
	}
	ov.Locations = []listed{l}
	ov.LocationTotals = []field{
		{"Messages, calendar entries, photos and videos read", n64(t.Records)},
		{"With a location", n64(t.WithLocation)},
		{"Locations without coordinates", n64(t.Missing)},
		{"Locations with one coordinate only", n64(t.Partial)},
		{"Locations with invalid coordinates", n64(t.Bad)},
		{"Locations at 0, 0 (a place, or none stored)", n64(t.Zero)},
	}
	ov.LocationNote = note
	return nil
}
