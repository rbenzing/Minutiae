package records_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

var tl0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// ev names an event by its record id and kind ("" = the main event).
type ev struct {
	ID   int64
	Kind string
}

func evOf(e records.Event) ev {
	if !e.Named {
		return ev{e.Row.ID, ""}
	}
	return ev{e.Row.ID, e.Kind}
}

func evsOf(es []records.Event) []ev {
	out := make([]ev, len(es))
	for i, e := range es {
		out[i] = evOf(e)
	}
	return out
}

func tlAt(d time.Duration) *records.Time { return &records.Time{T: tl0.Add(d)} }

func named(kind string, t records.Time) records.NamedTime {
	return records.NamedTime{Kind: kind, Time: t}
}

// timelineCase ingests recs (ids follow their order) and returns a reader.
func timelineCase(t *testing.T, recs []records.Record) *records.Reader {
	t.Helper()
	c, art := setup(t)
	for i := range recs {
		recs[i].ArtifactID = art.ID
		if recs[i].Type == "" {
			recs[i].Type = "note"
		}
	}
	recordstest.Ingest(t, c, testParser, []string{art.ID}, recs)
	return newReader(t, c)
}

// walkTimeline returns every event of q, page by page.
func walkTimeline(t *testing.T, r *records.Reader, q records.TimelineQuery, desc bool, limit int) []records.Event {
	t.Helper()
	var out []records.Event
	cur := ""
	for pages := 0; ; pages++ {
		res, err := r.Timeline(ctx, q, records.Page{Limit: limit, Cursor: cur, Desc: desc})
		if err != nil {
			t.Fatalf("timeline page %d: %v", pages, err)
		}
		out = append(out, res.Events...)
		if res.NextCursor == "" {
			return out
		}
		if cur = res.NextCursor; pages > 10_000 {
			t.Fatal("paging does not end")
		}
	}
}

func reversed[T any](s []T) []T {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}

func TestTimelineOrdersMainAndNamedEvents(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{Time: tlAt(2 * time.Second), Times: []records.NamedTime{named("sent", *tlAt(3 * time.Second))}},
		{Time: tlAt(0), Times: []records.NamedTime{named("read", *tlAt(0))}},
		{Time: tlAt(time.Second)},
	})
	want := []ev{{2, ""}, {2, "read"}, {3, ""}, {1, ""}, {1, "sent"}}
	if got := evsOf(walkTimeline(t, r, records.TimelineQuery{}, false, 100)); !slices.Equal(got, want) {
		t.Fatalf("ascending:\n got %v\nwant %v", got, want)
	}
	if got := evsOf(walkTimeline(t, r, records.TimelineQuery{}, true, 100)); !slices.Equal(got, reversed(want)) {
		t.Fatalf("descending:\n got %v\nwant %v", got, reversed(want))
	}
}

func TestTimelinePagesEveryEventOnceWithTies(t *testing.T) {
	var recs []records.Record
	var want []ev
	for i := range 5 {
		recs = append(recs, records.Record{Time: tlAt(0), Times: []records.NamedTime{named("bb", *tlAt(0)), named("aa", *tlAt(0))}})
		id := int64(i + 1)
		want = append(want, ev{id, ""}, ev{id, "aa"}, ev{id, "bb"})
	}
	r := timelineCase(t, recs)
	for _, limit := range []int{1, 2, 4, 15} {
		if got := evsOf(walkTimeline(t, r, records.TimelineQuery{}, false, limit)); !slices.Equal(got, want) {
			t.Fatalf("limit %d ascending:\n got %v\nwant %v", limit, got, want)
		}
		if got := evsOf(walkTimeline(t, r, records.TimelineQuery{}, true, limit)); !slices.Equal(got, reversed(want)) {
			t.Fatalf("limit %d descending:\n got %v\nwant %v", limit, got, reversed(want))
		}
	}
}

func TestTimelineSplitsPlacedAndUnplacedPerEvent(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{ // A: main of unknown zone, named sent in UTC
			Time:  &records.Time{T: tl0, Basis: records.BasisLocalUnknown},
			Times: []records.NamedTime{named("sent", *tlAt(time.Hour))},
		},
		{ // B: main with an offset, named read of unknown zone
			Time:  &records.Time{T: tl0.Add(30 * time.Minute), Basis: records.BasisLocalOffset, OffsetMin: 120},
			Times: []records.NamedTime{named("read", records.Time{T: tl0.Add(-time.Hour), Basis: records.BasisLocalUnknown})},
		},
	})
	placed := walkTimeline(t, r, records.TimelineQuery{}, false, 100)
	if got, want := evsOf(placed), []ev{{2, ""}, {1, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("placed: got %v, want %v", got, want)
	}
	unplaced := walkTimeline(t, r, records.TimelineQuery{Unplaced: true}, false, 100)
	if got, want := evsOf(unplaced), []ev{{2, "read"}, {1, ""}}; !slices.Equal(got, want) {
		t.Fatalf("unplaced: got %v, want %v", got, want)
	}
	for _, e := range unplaced {
		if e.Time.Basis != records.BasisLocalUnknown {
			t.Fatalf("unplaced event %v has basis %q", evOf(e), e.Time.Basis)
		}
	}
	for _, e := range placed {
		if e.Time.Basis == records.BasisLocalUnknown {
			t.Fatalf("placed event %v has an unknown zone", evOf(e))
		}
	}
}

func TestTimelineEventWindowAndKinds(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{Time: tlAt(0), Times: []records.NamedTime{named("sent", *tlAt(10 * time.Second))}},
		{Time: tlAt(20 * time.Second), Times: []records.NamedTime{named("read", *tlAt(5 * time.Second))}},
	})
	from, to := tl0.Add(5*time.Second), tl0.Add(11*time.Second)
	got := evsOf(walkTimeline(t, r, records.TimelineQuery{From: &from, To: &to}, false, 100))
	if want := []ev{{2, "read"}, {1, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("window: got %v, want %v", got, want)
	}
	got = evsOf(walkTimeline(t, r, records.TimelineQuery{Kinds: []records.EventKind{{Named: true, Kind: "sent"}}}, false, 100))
	if want := []ev{{1, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("kind sent: got %v, want %v", got, want)
	}
	got = evsOf(walkTimeline(t, r, records.TimelineQuery{Kinds: []records.EventKind{{}}}, false, 100))
	if want := []ev{{1, ""}, {2, ""}}; !slices.Equal(got, want) {
		t.Fatalf("main only: got %v, want %v", got, want)
	}
}

func TestTimelineRecordFilterAppliesToNamedEvents(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{Type: "note", Time: tlAt(0), Times: []records.NamedTime{named("sent", *tlAt(time.Hour))}},
		{Type: "note", Deleted: true, Time: tlAt(time.Minute), Times: []records.NamedTime{named("sent", *tlAt(2 * time.Hour))}},
		{Type: "message", Payload: recordstest.ValidPayload("message"), Time: tlAt(2 * time.Minute), Times: []records.NamedTime{named("read", *tlAt(3 * time.Hour))}},
	})
	got := evsOf(walkTimeline(t, r, records.TimelineQuery{Records: records.Filter{Types: []string{"note"}}}, false, 100))
	if want := []ev{{1, ""}, {2, ""}, {1, "sent"}, {2, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("type note: got %v, want %v", got, want)
	}
	got = evsOf(walkTimeline(t, r, records.TimelineQuery{Records: records.Filter{Deleted: records.Only}}, false, 100))
	if want := []ev{{2, ""}, {2, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("deleted only: got %v, want %v", got, want)
	}
	from, to := tl0.Add(time.Minute), tl0.Add(time.Minute+time.Second) // a window on the main time selects record 2
	got = evsOf(walkTimeline(t, r, records.TimelineQuery{Records: records.Filter{From: &from, To: &to}}, false, 100))
	if want := []ev{{2, ""}, {2, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("main-time window: got %v, want %v", got, want)
	}
}

func TestTimelineHidesSupersededRuns(t *testing.T) {
	c, art := setup(t)
	rec := func(s string) []records.Record {
		return []records.Record{{Type: "note", ArtifactID: art.ID, Summary: s, Time: tlAt(0), Times: []records.NamedTime{named("sent", *tlAt(time.Second))}}}
	}
	recordstest.Ingest(t, c, testParser, []string{art.ID}, rec("first"))
	w := newWriter(t, c, testParser, records.WriterOptions{})
	if err := w.Start(ctx, records.StartOptions{Artifacts: []string{art.ID}, AllowReingest: true}); err != nil {
		t.Fatal(err)
	}
	add(t, w, rec("second"))
	if _, err := w.End(ctx); err != nil {
		t.Fatal(err)
	}
	r := newReader(t, c)
	def := walkTimeline(t, r, records.TimelineQuery{}, false, 100)
	if got, want := evsOf(def), []ev{{2, ""}, {2, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("default: got %v, want %v", got, want)
	}
	all := walkTimeline(t, r, records.TimelineQuery{Records: records.Filter{IncludeSuperseded: true}}, false, 100)
	if got, want := evsOf(all), []ev{{1, ""}, {2, ""}, {1, "sent"}, {2, "sent"}}; !slices.Equal(got, want) {
		t.Fatalf("all runs: got %v, want %v", got, want)
	}
	for _, e := range all {
		if e.Row.Superseded != (e.Row.ID == 1) {
			t.Fatalf("event %v: superseded %v", evOf(e), e.Row.Superseded)
		}
	}
}

func TestTimelineRefusesBadQueries(t *testing.T) {
	r := timelineCase(t, []records.Record{{Time: tlAt(0)}})
	text, err := records.CompileQuery("word", records.TextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	from := tl0
	many := make([]records.EventKind, 1001)
	for i := range many {
		many[i] = records.EventKind{Named: true, Kind: fmt.Sprintf("k%04d", i)}
	}
	for _, tc := range []struct {
		name string
		q    records.TimelineQuery
		p    records.Page
		want error
	}{
		{"text", records.TimelineQuery{Records: records.Filter{Text: text}}, records.Page{}, records.ErrInvalidFilter},
		{"unplaced with a window", records.TimelineQuery{Unplaced: true, From: &from}, records.Page{}, records.ErrInvalidFilter},
		{"too many kinds", records.TimelineQuery{Kinds: many}, records.Page{}, records.ErrInvalidFilter},
		{"a kind that cannot be", records.TimelineQuery{Kinds: []records.EventKind{{Named: true, Kind: "Bad Kind"}}}, records.Page{}, records.ErrInvalidFilter},
		{"a main event with a kind", records.TimelineQuery{Kinds: []records.EventKind{{Kind: "sent"}}}, records.Page{}, records.ErrInvalidFilter},
		{"negative limit", records.TimelineQuery{}, records.Page{Limit: -1}, records.ErrInvalidPage},
	} {
		if _, err := r.Timeline(ctx, tc.q, tc.p); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestTimelineCursorIsBoundToItsQuery(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{Time: tlAt(0), Times: []records.NamedTime{named("sent", *tlAt(time.Second))}},
		{Time: tlAt(2 * time.Second), Times: []records.NamedTime{named("sent", *tlAt(3 * time.Second))}},
	})
	res, err := r.Timeline(ctx, records.TimelineQuery{}, records.Page{Limit: 1})
	if err != nil || res.NextCursor == "" {
		t.Fatalf("first page: %v, cursor %q", err, res.NextCursor)
	}
	from := tl0
	for name, q := range map[string]records.TimelineQuery{
		"kinds":    {Kinds: []records.EventKind{{}}},
		"unplaced": {Unplaced: true},
		"window":   {From: &from},
		"filter":   {Records: records.Filter{Types: []string{"note"}}},
	} {
		if _, err := r.Timeline(ctx, q, records.Page{Limit: 1, Cursor: res.NextCursor}); !errors.Is(err, records.ErrBadCursor) {
			t.Errorf("%s: %v, want ErrBadCursor", name, err)
		}
	}
	if _, err := r.Timeline(ctx, records.TimelineQuery{}, records.Page{Limit: 1, Cursor: res.NextCursor, Desc: true}); !errors.Is(err, records.ErrBadCursor) {
		t.Errorf("direction: %v, want ErrBadCursor", err)
	}
	if _, err := r.List(ctx, records.Filter{}, records.Page{Limit: 1, Cursor: res.NextCursor}); !errors.Is(err, records.ErrBadCursor) {
		t.Errorf("timeline cursor in List: %v, want ErrBadCursor", err)
	}
	lres, err := r.List(ctx, records.Filter{}, records.Page{Limit: 1})
	if err != nil || lres.NextCursor == "" {
		t.Fatalf("list page: %v", err)
	}
	if _, err := r.Timeline(ctx, records.TimelineQuery{}, records.Page{Limit: 1, Cursor: lres.NextCursor}); !errors.Is(err, records.ErrBadCursor) {
		t.Errorf("list cursor in Timeline: %v, want ErrBadCursor", err)
	}
}

func TestTimelineTooManyKinds(t *testing.T) {
	var recs []records.Record
	for i := range 17 {
		rec := records.Record{Time: tlAt(time.Duration(i) * time.Second)}
		for k := range 16 {
			if n := i*16 + k; n < 257 {
				rec.Times = append(rec.Times, named(fmt.Sprintf("k%03d", n), *tlAt(time.Duration(n) * time.Second)))
			}
		}
		recs = append(recs, rec)
	}
	r := timelineCase(t, recs)
	if _, err := r.Timeline(ctx, records.TimelineQuery{}, records.Page{}); !errors.Is(err, records.ErrTooManyKinds) {
		t.Fatalf("every kind: %v, want ErrTooManyKinds", err)
	}
	got, err := r.Timeline(ctx, records.TimelineQuery{Kinds: []records.EventKind{{Named: true, Kind: "k256"}}}, records.Page{})
	if err != nil || len(got.Events) != 1 {
		t.Fatalf("one kind: %d events, %v", len(got.Events), err)
	}
}

func TestTimelineMainEventCarriesEnd(t *testing.T) {
	r := timelineCase(t, []records.Record{
		{Time: tlAt(0), TimeEnd: tlAt(time.Minute), Times: []records.NamedTime{named("sent", *tlAt(time.Second))}},
	})
	es := walkTimeline(t, r, records.TimelineQuery{}, false, 100)
	if len(es) != 2 || es[0].Named || es[0].End == nil || !es[0].End.T.Equal(tl0.Add(time.Minute)) {
		t.Fatalf("main event: %+v", es)
	}
	if !es[1].Named || es[1].End != nil || es[1].Kind != "sent" || !es[1].Time.T.Equal(tl0.Add(time.Second)) {
		t.Fatalf("named event: %+v", es[1])
	}
}
