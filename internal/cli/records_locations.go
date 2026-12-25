package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/records"
)

type locationJSON struct {
	Kind            string   `json:"kind"`
	Latitude        *float64 `json:"latitude"`
	Longitude       *float64 `json:"longitude"`
	CoordinateState string   `json:"coordinate_state,omitempty"`
	AccuracyM       *float64 `json:"accuracy_m"`
	Name            string   `json:"name,omitempty"`
	Address         string   `json:"address,omitempty"`
	State           string   `json:"state"` // of the record
	Record          rowJSON  `json:"record"`
}

type locationTotalsJSON struct {
	Records      int64 `json:"records"`
	WithLocation int64 `json:"records_with_location"`
	Locations    int64 `json:"locations"`
	Missing      int64 `json:"without_coordinates"`
	Partial      int64 `json:"with_one_coordinate"`
	Bad          int64 `json:"with_invalid_coordinates"`
	Zero         int64 `json:"at_zero"`
	NotLifted    int64 `json:"not_lifted"`
	NotIndexed   int64 `json:"not_indexed"`
}

func locationLine(f records.Full, l locations.Location) string {
	when := "no time"
	if f.TS != nil {
		when = f.TS.Display()
	}
	parts := []string{when, l.Kind, locations.Coordinates(l)}
	if l.AccuracyM != nil {
		parts = append(parts, "accuracy "+locations.Degrees(l.AccuracyM)+" m")
	}
	for _, v := range [][2]string{{"name", l.Name}, {"address", l.Address}} {
		if v[1] != "" {
			parts = append(parts, v[0]+" "+quoted(v[1]))
		}
	}
	parts = append(parts, "#"+strconv.FormatInt(f.ID, 10), printable(f.Type))
	if s := f.State(); s != "live" {
		parts = append(parts, "["+printable(s)+"]")
	}
	return strings.Join(append(parts, printable(f.Summary)), "  ")
}

// quoted is a stored text between quotes, clipped, so that no text can look like another part of its line.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(escapeText(comms.Clip(s))) + `"`
}

func newRecordsLocationsCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "locations",
		Short: "List the positions the selected messages, calendar entries and photos hold",
		Long: "For every position of the selected messages (sent places, live shares, venues, the point an app keeps with\n" +
			"a photo), calendar entries, photos and videos (of a gallery, or stated in the file itself): its time, kind, latitude and longitude with every stored digit, name and\n" +
			"address, and its record. " + strings.ReplaceAll(locations.Note, ". ", ".\n") + "\n" +
			"A position without usable coordinates is listed with the reason, and 0, 0 is marked. Positions in message\n" +
			"text and in links are not read. Messages read by a parser version that did not list\n" +
			"positions yet are counted as not lifted: parse their artifacts again to see theirs. Photos of a gallery that\n" +
			"stores no positions are counted as not indexed: their files may hold one, and it is listed when the parser\n" +
			"media.files has read them.",
		Args: exactArgs(0),
	}
	casePath := caseFlag(cmd)
	sel := recordFilterFlags(cmd)
	limit := cmd.Flags().Int("limit", 100, "locations to list (0: all)")
	verify := recordsVerifyFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		f, err := sel()
		if err != nil {
			return err
		}
		if *limit < 0 {
			return usageErrorf("--limit must be 0 or more, got %d", *limit)
		}
		c, r, err := openRecords(*casePath)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if err := recordsPreamble(cmd.Context(), d, c, *verify); err != nil {
			return err
		}
		list, n := []locationJSON{}, 0
		t, err := locations.Each(cmd.Context(), r, f, func(full records.Full, l locations.Location) error {
			if n++; *limit > 0 && n > *limit {
				return nil // counted
			}
			if !opts.json {
				_, err := fmt.Fprintln(d.Out, locationLine(full, l))
				return err
			}
			list = append(list, locationJSON{l.Kind, l.Latitude, l.Longitude, l.State, l.AccuracyM, l.Name, l.Address, full.State(), recRowJSON(full.Row)})
			return nil
		})
		if err != nil {
			return err
		}
		if opts.json {
			return writeJSON(d.Out, struct {
				Locations []locationJSON     `json:"locations"`
				Totals    locationTotalsJSON `json:"totals"`
				Note      string             `json:"note"`
			}{list, locationTotalsJSON(t), locations.Note})
		}
		if *limit > 0 && n > *limit {
			fmt.Fprintf(d.Out, "# more locations: %d\n", n-*limit)
		}
		fmt.Fprintf(d.Out, "# messages, calendar entries, photos and videos read: %d\n# with a location: %d\n# locations: %d\n# without coordinates: %d\n"+
			"# with one coordinate only: %d\n# with invalid coordinates: %d\n# at 0, 0: %d\n", t.Records, t.WithLocation, t.Locations, t.Missing, t.Partial, t.Bad, t.Zero)
		if t.NotLifted > 0 {
			fmt.Fprintf(d.Out, "# NOT LIFTED: %d message(s) were read by a parser version that did not list positions yet; parse their artifacts again\n", t.NotLifted)
		}
		if t.NotIndexed > 0 {
			fmt.Fprintf(d.Out, "# NOT INDEXED: %d photo(s) or video(s) are from a gallery that stores no position for them; their files may hold one, listed when media.files has read them\n", t.NotIndexed)
		}
		fmt.Fprintln(d.Out, "# "+locations.Note)
		return nil
	}
	return cmd
}
