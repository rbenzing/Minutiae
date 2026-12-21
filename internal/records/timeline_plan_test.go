package records_test

import (
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// Every stream of a timeline page is read in the order of an index: no page sorts the events of the case.
func TestTimelineStreamsAreIndexOrdered(t *testing.T) {
	c, art := setup(t)
	var recs []records.Record
	for i := range 40 {
		recs = append(recs, records.Record{
			Type: "note", ArtifactID: art.ID, Time: tlAt(time.Duration(i) * time.Second),
			Times: []records.NamedTime{named("sent", *tlAt(time.Duration(i) * time.Minute)), named("read", *tlAt(time.Duration(i) * time.Hour))},
		})
	}
	recordstest.Ingest(t, c, testParser, []string{art.ID}, recs)
	r := newReader(t, c)
	type logged struct {
		sql  string
		args []any
	}
	var qs []logged
	r.SetTimelineLog(func(s string, args []any) { qs = append(qs, logged{s, args}) })
	for _, q := range []records.TimelineQuery{
		{},
		{Records: records.Filter{Types: []string{"note"}}},
		{Records: records.Filter{Types: []string{"note", "message"}}},
		{Records: records.Filter{ArtifactIDs: []string{art.ID}}},
		{Unplaced: true},
	} {
		for _, desc := range []bool{false, true} {
			walkTimeline(t, r, q, desc, 7) // later pages run after a cursor
		}
	}
	if len(qs) == 0 {
		t.Fatal("no query was logged")
	}
	for _, q := range qs {
		plan := explain(t, c, q.sql, q.args)
		if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("a stream sorts:\n%s\n%s", q.sql, plan)
		}
		if strings.Contains(q.sql, "record_times t") && !strings.Contains(plan, "INDEX record_times_kind") {
			t.Fatalf("a kind stream is not read through record_times_kind:\n%s\n%s", q.sql, plan)
		}
	}
}
