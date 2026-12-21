package report

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

var tlStart = time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)

func tlAt(m int) *records.Time { return &records.Time{T: tlStart.Add(time.Duration(m) * time.Minute)} }

// timelineReportCase holds: record 1, a message at 09:00 with a sent time at 08:59 and a read time at 09:10; record 2,
// a call at 10:00 of unknown zone; record 3, a note with no time; record 4, a note at 09:30 whose summary is summary4.
func timelineReportCase(t *testing.T, summary4 string) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{
		{
			Type: "message", ArtifactID: art.ID, Summary: "hello", Time: tlAt(0), Payload: recordstest.ValidPayload("message"),
			Times: []records.NamedTime{{Kind: "sent", Time: *tlAt(-1)}, {Kind: "read", Time: *tlAt(10)}},
		},
		{
			Type: "call", ArtifactID: art.ID, Summary: "a call", Payload: recordstest.ValidPayload("call"),
			Time: &records.Time{T: tlStart.Add(time.Hour), Basis: records.BasisLocalUnknown},
		},
		{Type: "note", ArtifactID: art.ID, Summary: "no time", Payload: recordstest.ValidPayload("note")},
		{Type: "note", ArtifactID: art.ID, Summary: summary4, Time: tlAt(30), Payload: recordstest.ValidPayload("note")},
	})
	return c
}

func column(rows []map[string]string, name string) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r[name])
	}
	return out
}

func TestReportTimelinePagesAndTables(t *testing.T) {
	c := timelineReportCase(t, "a note")
	dir, _ := mustCreate(t, c, Options{})
	files := tree(t, dir)
	for _, rel := range []string{"timeline/timeline-0001.html", "timeline/unplaced-0001.html", "csv/timeline.csv", "csv/timeline-unplaced.csv"} {
		if files[rel] == "" {
			t.Fatalf("%s is missing", rel)
		}
		if sums := read(t, dir, sumsName); !strings.Contains(sums, files[rel]+"  "+rel+"\n") {
			t.Errorf("%s is not in the hash list", rel)
		}
	}
	rows := rowsOf(t, dir, "csv/timeline.csv")
	if got, want := column(rows, "kind"), []string{"time:sent", "time", "time:read", "time"}; !slices.Equal(got, want) {
		t.Fatalf("kinds %v, want %v", got, want)
	}
	if got, want := column(rows, "record id"), []string{"1", "1", "1", "4"}; !slices.Equal(got, want) {
		t.Fatalf("record ids %v, want %v", got, want)
	}
	if r := rows[0]; r["instant utc"] != "2026-10-04T08:59:00Z" || r["basis"] != "utc" || r["named"] != "yes" || r["type"] != "message" || r["summary"] != "hello" || r["offset"] != "" {
		t.Fatalf("first row %v", r)
	}
	un := rowsOf(t, dir, "csv/timeline-unplaced.csv")
	if len(un) != 1 || un[0]["record id"] != "2" || un[0]["instant utc"] != "" || un[0]["basis"] != "local-unknown" || un[0]["time"] != "2026-10-04T10:00:00~local" {
		t.Fatalf("unplaced rows %v", un)
	}
	page := read(t, dir, "timeline/timeline-0001.html")
	checkInert(t, "timeline-0001.html", page)
	msg := ""
	for rel := range files {
		if strings.HasPrefix(rel, "records/") && strings.Contains(read(t, dir, rel), `id="r1"`) {
			msg = rel
		}
	}
	if msg == "" || !strings.Contains(page, `href="../`+msg+`#r1"`) {
		t.Fatalf("the timeline does not link record 1 to its page %q:\n%s", msg, page)
	}
	checkInert(t, "unplaced-0001.html", read(t, dir, "timeline/unplaced-0001.html"))
	ov := read(t, dir, "report.html")
	for _, want := range []string{`href="timeline/timeline-0001.html"`, `href="csv/timeline.csv"`, `href="timeline/unplaced-0001.html"`, `href="csv/timeline-unplaced.csv"`} {
		if !strings.Contains(ov, want) {
			t.Errorf("the overview lacks %s", want)
		}
	}
	if !strings.Contains(ov, "<th scope=\"row\">Without any time (not in the timeline)</th><td dir=\"auto\">1</td>") {
		t.Errorf("the overview does not count the records with no time at all")
	}
}

func TestReportTimelineFollowsTheReportFilter(t *testing.T) {
	c := timelineReportCase(t, "a note")
	dir, _ := mustCreate(t, c, Options{Filter: records.Filter{Types: []string{"message"}}})
	if got := slices.Compact(column(rowsOf(t, dir, "csv/timeline.csv"), "type")); !slices.Equal(got, []string{"message"}) {
		t.Fatalf("types %v, want only message", got)
	}
	from, to := tlStart.Add(-30*time.Second), tlStart.Add(5*time.Minute)
	dir, _ = mustCreate(t, c, Options{Filter: records.Filter{From: &from, To: &to}})
	if got, want := column(rowsOf(t, dir, "csv/timeline.csv"), "kind"), []string{"time:sent", "time", "time:read"}; !slices.Equal(got, want) {
		t.Fatalf("kinds %v, want every time of the selected record %v", got, want)
	}
	if page := read(t, dir, "timeline/timeline-0001.html"); !strings.Contains(page, "a time window of the report applies to the main time of each record") {
		t.Fatalf("the head does not say what the window means:\n%s", page)
	}
}

func TestReportTimelineEmpty(t *testing.T) {
	c := recordstest.NewCase(t)
	dir, _ := mustCreate(t, c, Options{})
	files := tree(t, dir)
	for _, rel := range []string{"csv/timeline.csv", "csv/timeline-unplaced.csv"} {
		if rows := rowsOf(t, dir, rel); len(rows) != 0 {
			t.Errorf("%s has %d rows", rel, len(rows))
		}
	}
	if files["timeline/timeline-0001.html"] != "" {
		t.Error("an empty timeline has a page")
	}
	ov := read(t, dir, "report.html")
	if strings.Contains(ov, `href="timeline/`) || !strings.Contains(ov, "<td>Timeline</td><td>0</td>") {
		t.Errorf("the overview does not show the empty timeline as such:\n%s", ov)
	}
}

func TestReportTimelineEscapesEvidenceText(t *testing.T) {
	c := timelineReportCase(t, hostile)
	dir, _ := mustCreate(t, c, Options{})
	page := read(t, dir, "timeline/timeline-0001.html")
	checkInert(t, "timeline-0001.html", page)
	if strings.Contains(page, "<script>") {
		t.Fatal("the timeline holds markup of a record")
	}
	if got := column(rowsOf(t, dir, "csv/timeline.csv"), "summary"); !slices.Contains(got, cell(hostile)) {
		t.Fatalf("the table does not hold the summary as a cell: %q", got)
	}
}

func TestReportTimelinePrintsInParts(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	var recs []records.Record
	for i := range partEntries + 10 {
		recs = append(recs, records.Record{Type: "note", ArtifactID: art.ID, Time: tlAt(i), Payload: recordstest.ValidPayload("note")})
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	dir, _ := mustCreate(t, c, Options{PDF: &fakePrinter{}, PDFBy: "x"})
	files := tree(t, dir)
	if files["pdf/timeline/timeline-0001-part-0001.pdf"] == "" || files["pdf/timeline/timeline-0001-part-0002.pdf"] == "" {
		t.Fatal("the timeline page is not printed in parts")
	}
	if files["pdf/timeline/timeline-0001.pdf"] != "" {
		t.Fatal("a page in parts has a PDF of the whole too")
	}
}
