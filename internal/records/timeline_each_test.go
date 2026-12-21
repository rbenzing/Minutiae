package records_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// eachEvents returns every event EachEvent gives for q.
func eachEvents(t *testing.T, r *records.Reader, q records.TimelineQuery, desc bool) []records.Event {
	t.Helper()
	var out []records.Event
	if err := r.EachEvent(ctx, q, desc, func(e records.Event) error { out = append(out, e); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

// manyKindsCase: 30 records on 10 distinct instants (ties across records), each with up to five named kinds, some of
// unknown zone, and a few deleted.
func manyKindsCase(t *testing.T) *records.Reader {
	t.Helper()
	var recs []records.Record
	for i := range 30 {
		rec := records.Record{Time: tlAt(time.Duration(i%10) * time.Second), Deleted: i%7 == 0}
		if i%9 == 0 {
			rec.Time = &records.Time{T: tl0.Add(time.Duration(i) * time.Second), Basis: records.BasisLocalUnknown}
		}
		for k := range i % 6 {
			tm := *tlAt(time.Duration((i+k)%10) * time.Second)
			if (i+k)%8 == 0 {
				tm = records.Time{T: tm.T, Basis: records.BasisLocalUnknown}
			}
			rec.Times = append(rec.Times, named(fmt.Sprintf("k%d", k+10), tm))
		}
		recs = append(recs, rec)
	}
	return timelineCase(t, recs)
}

func TestEachEventMatchesTheTimeline(t *testing.T) {
	r := manyKindsCase(t)
	defer records.SetEachEventChunk(2)()
	from := tl0.Add(3 * time.Second)
	for name, q := range map[string]records.TimelineQuery{
		"placed":       {},
		"unplaced":     {Unplaced: true},
		"window":       {From: &from},
		"deleted only": {Records: records.Filter{Deleted: records.Only}},
		"two kinds":    {Kinds: []records.EventKind{{}, {Named: true, Kind: "k12"}}},
		"two types":    {Records: records.Filter{Types: []string{"note", "message"}}},
	} {
		for _, desc := range []bool{false, true} {
			want := evsOf(walkTimeline(t, r, q, desc, 3))
			if got := evsOf(eachEvents(t, r, q, desc)); !slices.Equal(got, want) {
				t.Fatalf("%s desc=%v:\n got %v\nwant %v", name, desc, got, want)
			}
		}
	}
}

// Every row of every stream is read once: memory and reading do not grow with the number of kinds.
func TestEachEventReadsEachRowOnce(t *testing.T) {
	r := manyKindsCase(t)
	defer records.SetEachEventChunk(2)()
	before := r.RowsRead()
	n := len(eachEvents(t, r, records.TimelineQuery{}, false))
	if read := r.RowsRead() - before; read != n {
		t.Fatalf("read %d rows for %d events", read, n)
	}
}

func TestEachEventStopsAtTheFirstError(t *testing.T) {
	r := manyKindsCase(t)
	stop := errors.New("stop")
	calls := 0
	err := r.EachEvent(ctx, records.TimelineQuery{}, false, func(records.Event) error { calls++; return stop })
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("%v after %d calls, want stop after 1", err, calls)
	}
	if err := r.EachEvent(ctx, records.TimelineQuery{Records: records.Filter{Text: &records.TextQuery{}}}, false, func(records.Event) error { return nil }); !errors.Is(err, records.ErrInvalidFilter) {
		t.Fatalf("a text query: %v, want ErrInvalidFilter", err)
	}
}

// A kind no writer stores can only come from an altered database: it is an integrity failure, never a bad cursor.
func TestTimelineRefusesAStoredKindOutsideThePattern(t *testing.T) {
	c, art := setup(t)
	recordstest.Ingest(t, c, testParser, []string{art.ID}, []records.Record{{Type: "note", ArtifactID: art.ID, Time: tlAt(0)}})
	recordstest.InjectRecordTime(t, c.Dir, 1, "Bad\x1bKind", tl0.UnixMicro())
	r := newReader(t, c)
	checks := map[string]error{}
	_, checks["Timeline"] = r.Timeline(ctx, records.TimelineQuery{}, records.Page{})
	_, _, checks["CountEvents"] = r.CountEvents(ctx, records.TimelineQuery{}, 0)
	_, checks["TimelineCounts"] = r.TimelineCounts(ctx, records.TimelineQuery{}, 0)
	checks["EachEvent"] = r.EachEvent(ctx, records.TimelineQuery{}, false, func(records.Event) error { return nil })
	for name, err := range checks {
		if !errors.Is(err, evidence.ErrIntegrity) || strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), "Bad") {
			t.Errorf("%s: %v, want an integrity error naming the kind, escaped", name, err)
		}
	}
}
