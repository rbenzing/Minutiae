package report

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/records"
)

// indexed is where a record of the report is shown, and its state as its page gives it. The timeline links each event
// to it and repeats the state, so the two never differ.
type indexed struct {
	id    int64
	page  string // the record's page, from the report folder
	state string
}

// windowNote is the head note of a timeline page of a report that has a time window.
const windowNote = "This report selects records by a time window: a time window of the report applies to the main time of each record, so a record it selects shows every one of its times here, also those outside the window."

var (
	eventCols      = []string{"time", "kind", "record", "type", "state", "summary"}
	eventTableCols = []string{
		"time", "instant utc", "basis", "offset", "kind", "named", "record id", "type", "deleted", "recovered", "method",
		"confidence", "summary", "source path", "artifact id", "parser", "parser version",
	}
)

// eventItem is one event as a timeline page shows it.
type eventItem struct {
	Time, Kind, Link, Type, State, Summary string
	ID                                     int64
}

// writeTimeline writes the events of the report's records: the placed ones in one run of pages and one table, the ones of
// unknown zone in another.
func (w *writer) writeTimeline(ctx context.Context, ov *overview) error {
	slices.SortFunc(w.index, func(a, b indexed) int { return cmp.Compare(a.id, b.id) })
	counts, err := w.r.TimelineCounts(ctx, records.TimelineQuery{Records: w.o.Filter}, 0)
	if err != nil {
		return err
	}
	w.untimedAll = counts.Untimed
	for _, x := range []struct {
		title, name string
		unplaced    bool
	}{
		{"Timeline", "timeline", false},
		{"Times of unknown zone", "unplaced", true},
	} {
		l, err := w.writeEvents(ctx, x.title, x.name, x.unplaced)
		if err != nil {
			return err
		}
		ov.Timeline = append(ov.Timeline, l)
	}
	return nil
}

// writeEvents writes one run of timeline pages and its table.
func (w *writer) writeEvents(ctx context.Context, title, name string, unplaced bool) (l listed, err error) {
	q := records.TimelineQuery{Records: w.o.Filter, Unplaced: unplaced}
	total, _, err := w.r.CountEvents(ctx, q, 0)
	if err != nil {
		return l, err
	}
	table := "csv/timeline.csv"
	if unplaced {
		table = "csv/timeline-unplaced.csv"
	}
	l = listed{Title: title, Count: total, Table: table}
	csv, err := newTable(w.f, table, eventTableCols)
	if err != nil {
		return l, err
	}
	defer func() { err = errors.Join(err, csv.Close()) }()
	head := w.head(title, "events")
	head.Total, head.Cols = total, eventCols
	if w.o.Filter.From != nil || w.o.Filter.To != nil {
		head.Note = windowNote
	}
	p := newPages(w.f, "timeline/"+name, "event", head)
	defer func() { err = errors.Join(err, p.end()) }()
	l.Page = p.first()
	cur := ""
	for {
		res, err := w.r.Timeline(ctx, q, records.Page{Limit: records.MaxLimit, Cursor: cur})
		if err != nil {
			return l, err
		}
		for _, e := range res.Events {
			it, err := w.eventItem(e)
			if err != nil {
				return l, err
			}
			if err := p.add(it); err != nil {
				return l, err
			}
			if err := csv.add(eventRow(e)); err != nil {
				return l, err
			}
		}
		if cur = res.NextCursor; cur == "" {
			break
		}
	}
	return l, p.Close()
}

// eventItem is e as a page shows it. Every event's record is on a record page of the report: one that is not is an error,
// as the two would then not show the same records.
func (w *writer) eventItem(e records.Event) (eventItem, error) {
	i, ok := slices.BinarySearchFunc(w.index, e.Row.ID, func(x indexed, id int64) int { return cmp.Compare(x.id, id) })
	if !ok {
		return eventItem{}, fmt.Errorf("report: the timeline holds record %d, which no record page of the report shows", e.Row.ID)
	}
	when := e.Time.Display()
	if e.End != nil {
		when += " to " + e.End.Display()
	}
	return eventItem{
		Time: when, Kind: kindText(e), Link: "../" + w.index[i].page + "#r" + strconv.FormatInt(e.Row.ID, 10),
		Type: e.Row.Type, State: w.index[i].state, Summary: e.Row.Summary, ID: e.Row.ID,
	}, nil
}

// kindText is the kind of an event: time for a record's main time, time:KIND for a named time.
func kindText(e records.Event) string {
	if !e.Named {
		return "time"
	}
	return "time:" + e.Kind
}

// eventRow is e as a row of a timeline table, in the order of eventTableCols.
func eventRow(e records.Event) []string {
	when, instant, offset := e.Time.Display(), "", ""
	if e.End != nil {
		when += " to " + e.End.Display()
	}
	if e.Time.Basis != records.BasisLocalUnknown {
		instant = records.Time{T: e.Time.T}.Display()
	}
	if e.Time.Basis == records.BasisLocalOffset {
		offset = strconv.Itoa(e.Time.OffsetMin)
	}
	conf := ""
	if e.Row.Confidence != nil {
		conf = strconv.Itoa(*e.Row.Confidence)
	}
	basis := string(e.Time.Basis)
	if basis == "" {
		basis = string(records.BasisUTC)
	}
	return []string{
		when, instant, basis, offset, kindText(e), yesOrNo(e.Named), strconv.FormatInt(e.Row.ID, 10), e.Row.Type,
		yesOrNo(e.Row.Deleted), yesOrNo(e.Row.Recovered), e.Row.Method, conf, e.Row.Summary, e.Row.SourcePath,
		e.Row.ArtifactID, e.Row.Parser.Name, e.Row.Parser.Version,
	}
}

func yesOrNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// intern returns the one copy of s the index keeps: most records share a few state texts.
func (w *writer) intern(s string) string {
	if v, ok := w.states[s]; ok {
		return v
	}
	if w.states == nil {
		w.states = map[string]string{}
	}
	w.states[s] = s
	return s
}
