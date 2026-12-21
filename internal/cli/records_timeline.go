package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/records"
)

// timelineCountLimit caps the counts `records timeline` prints of what it leaves out (a variable so a test can lower it).
var timelineCountLimit = 100_000

type eventJSON struct {
	Time   *timeJSON `json:"time"`
	Named  bool      `json:"named"`
	Kind   string    `json:"kind"`
	End    *timeJSON `json:"end"`
	Record rowJSON   `json:"record"`
}

// parseKind reads a --kind value: "time" is the main event, "time:K" and any other K the named kind K.
func parseKind(s string) (records.EventKind, error) {
	if s == "time" {
		return records.EventKind{}, nil
	}
	k := strings.TrimPrefix(s, "time:")
	if k == "" {
		return records.EventKind{}, usageErrorf("--kind %s names no kind (time, time:KIND or KIND)", printable(s))
	}
	return records.EventKind{Named: true, Kind: k}, nil
}

// eventKindText is the kind of an event as text: time for the main event, time:KIND for a named one.
func eventKindText(e records.Event) string {
	if !e.Named {
		return "time"
	}
	return "time:" + printable(e.Kind)
}

// countText is a count that may be capped.
func countText(n int64, capped bool) string {
	if capped {
		return "at least " + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

func newRecordsTimelineCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "timeline",
		Short: "List every time of the selected records in one time order",
		Long: "List the events of the selected records: each record's main time (shown as time, with its end) and each\n" +
			"of its named times (shown as time:KIND, for example time:sent or time:read), oldest first (--sort -ts:\n" +
			"newest first). Times of unknown zone (~local) cannot be placed among the others: they are left out and\n" +
			"counted, and --zone unknown lists them on their own, by wall clock. --from and --to select events by\n" +
			"their own time. The records with no time at all are counted after the events. --kind time selects the\n" +
			"main times; --kind KIND or --kind time:KIND a named time (time:time is a named time called time).",
		Args: exactArgs(0),
	}
	casePath := caseFlag(cmd)
	sel := recordSelectFlags(cmd)
	from := cmd.Flags().String("from", "", "only events at or after this time (RFC 3339)")
	to := cmd.Flags().String("to", "", "only events before this time (RFC 3339)")
	kinds := cmd.Flags().StringArray("kind", nil, "only this kind of time: time, time:KIND or KIND (repeatable)")
	zone := cmd.Flags().String("zone", "", "unknown: list the times of unknown zone instead")
	sort := cmd.Flags().String("sort", "ts", "order: ts (oldest first) or -ts (newest first)")
	limit := cmd.Flags().Int("limit", records.DefaultLimit, fmt.Sprintf("events per page (1-%d)", records.MaxLimit))
	cursor := cmd.Flags().String("cursor", "", "continue after the page that ended with this cursor")
	verify := recordsVerifyFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		f, err := sel()
		if err != nil {
			return err
		}
		q := records.TimelineQuery{Records: f}
		if q.From, err = parseTimeFlag("from", *from); err != nil {
			return err
		}
		if q.To, err = parseTimeFlag("to", *to); err != nil {
			return err
		}
		for _, k := range *kinds {
			ek, err := parseKind(k)
			if err != nil {
				return err
			}
			q.Kinds = append(q.Kinds, ek)
		}
		switch *zone {
		case "":
		case "unknown":
			q.Unplaced = true
		default:
			return usageErrorf("--zone must be unknown, got %s", printable(*zone))
		}
		if *sort != "ts" && *sort != "-ts" {
			return usageErrorf("--sort must be ts or -ts, got %s", printable(*sort))
		}
		if *limit < 1 || *limit > records.MaxLimit {
			return usageErrorf("--limit must be between 1 and %d, got %d", records.MaxLimit, *limit)
		}
		c, r, err := openRecords(*casePath)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if err := recordsPreamble(cmd.Context(), d, c, *verify); err != nil {
			return err
		}
		res, err := r.Timeline(cmd.Context(), q, records.Page{Limit: *limit, Cursor: *cursor, Desc: *sort == "-ts"})
		if err != nil {
			return recordsError(err, *cursor)
		}
		counts, err := r.TimelineCounts(cmd.Context(), q, timelineCountLimit)
		if err != nil {
			return err
		}
		if opts.json {
			out := struct {
				Events         []eventJSON `json:"events"`
				NextCursor     string      `json:"next_cursor"`
				UntimedRecords int64       `json:"untimed_records"`
				UntimedCapped  bool        `json:"untimed_capped"`
				UnplacedEvents int64       `json:"unplaced_events"`
				UnplacedCapped bool        `json:"unplaced_capped"`
			}{
				Events: make([]eventJSON, 0, len(res.Events)), NextCursor: res.NextCursor,
				UntimedRecords: counts.Untimed, UntimedCapped: counts.UntimedCapped,
				UnplacedEvents: counts.Unplaced, UnplacedCapped: counts.UnplacedCapped,
			}
			for _, e := range res.Events {
				out.Events = append(out.Events, eventJSON{
					Time: recTimeJSON(&e.Time), Named: e.Named, Kind: e.Kind, End: recTimeJSON(e.End), Record: recRowJSON(e.Row),
				})
			}
			return writeJSON(d.Out, out)
		}
		incomplete, err := incompleteArtifacts(c)
		if err != nil {
			return err
		}
		for _, e := range res.Events {
			when := e.Time.Display()
			if e.End != nil {
				when += ".." + e.End.Display()
			}
			parts := []string{when, eventKindText(e), "#" + strconv.FormatInt(e.Row.ID, 10), printable(e.Row.Type)}
			if m := markers(e.Row, incomplete[e.Row.ArtifactID]); m != "" {
				parts = append(parts, m)
			}
			parts = append(parts, printable(e.Row.Summary))
			fmt.Fprintln(d.Out, strings.Join(parts, "  "))
		}
		if res.NextCursor != "" {
			fmt.Fprintf(d.Out, "# more events: --cursor %s\n", printable(res.NextCursor))
		}
		fmt.Fprintf(d.Out, "# records with no time: %s\n", countText(counts.Untimed, counts.UntimedCapped))
		if !q.Unplaced {
			fmt.Fprintf(d.Out, "# events of unknown zone not shown: %s", countText(counts.Unplaced, counts.UnplacedCapped))
			if counts.Unplaced > 0 {
				fmt.Fprint(d.Out, " (list them with --zone unknown)")
			}
			fmt.Fprintln(d.Out)
		}
		return nil
	}
	return cmd
}
