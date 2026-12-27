package report

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

func appendAudit(t *testing.T, c *evidence.Case, action string, details map[string]any) {
	t.Helper()
	if _, err := c.Audit.Append(action, "", details); err != nil {
		t.Fatal(err)
	}
}

// A record an aborted ingest left behind is never called live, and the first page counts the run.
func TestReportAbortedIngestIsNotLive(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	w, err := records.NewWriter(c, parser, records.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(ctx, records.StartOptions{Artifacts: []string{art.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(ctx, records.Record{Type: "note", ArtifactID: art.ID, Summary: "left", Payload: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Abort(ctx, errors.New("damaged database")); err != nil {
		t.Fatal(err)
	}
	dir, _ := mustCreate(t, c, Options{})
	row := rowsOf(t, dir, "csv/other-01-note.csv")[0]
	if row["state"] != "from an ingest that ended incomplete" || row["ingest outcome"] != "incomplete" {
		t.Errorf("state %q, outcome %q", row["state"], row["ingest outcome"])
	}
	first := read(t, dir, "report.html")
	if !strings.Contains(first, "1 ended incomplete") || strings.Contains(first, "no parser was run") {
		t.Error("the first page does not name the incomplete ingest, or says nothing was run")
	}
}

// The first page gives the earliest and latest time as the records do, so a local time is not called UTC.
func TestReportRangeKeepsTheBasis(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	rec := func(at time.Time, b records.Basis) records.Record {
		return records.Record{Type: "note", ArtifactID: art.ID, Summary: "s", Time: &records.Time{T: at, Basis: b}, Payload: map[string]any{}}
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{
		rec(created.Add(time.Hour), records.BasisUTC), rec(created, records.BasisLocalUnknown), {Type: "note", ArtifactID: art.ID, Summary: "untimed", Payload: map[string]any{}},
	})
	dir, _ := mustCreate(t, c, Options{})
	first := read(t, dir, "report.html")
	if !strings.Contains(first, "<td>2026-01-02T03:04:05~local</td><td>2026-01-02T04:04:05Z</td>") {
		t.Error("the range of times does not keep the basis of its ends")
	}
}

// A table holds the bytes of a cell as stored: a newline stays a newline.
func TestTableKeepsNewlines(t *testing.T) {
	f, err := newFolder(filepath.Join(t.TempDir(), "r"), createExclusive)
	if err != nil {
		t.Fatal(err)
	}
	tab, err := newTable(f, "x.csv", []string{"a b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(tab.add([]string{"one\ntwo", "=1"}), tab.add([]string{"=2", "=3"}), tab.Close()); err != nil {
		t.Fatal(err)
	}
	if got := read(t, f.dir, "x.csv"); got != "a b,c,escaped_columns\n\"one\ntwo\",'=1,c\n'=2,'=3,a b;c\n" {
		t.Errorf("%q", got)
	}
}

// A negative number is no formula: a coordinate stays one a program can read. All else with a sign before it is text.
func TestCellKeepsPlainNumbers(t *testing.T) {
	for _, v := range []string{"-13.405", "-0.1278", "-5"} {
		if got := cell(v); got != v {
			t.Errorf("cell(%q) = %q", v, got)
		}
	}
	for _, v := range []string{"-", "-.", "-1.", "-.5", "-1.2.3", "-1.5+1", "-1e5", "--1", "+1.5", "=1.5", "-1.5\n=1"} {
		if got := cell(v); got != "'"+v {
			t.Errorf("cell(%q) = %q", v, got)
		}
	}
}

// A job that had nothing to do is not a gap; a run that stopped before its last job is one.
func TestReportParseRuns(t *testing.T) {
	c := recordstest.NewCase(t)
	start := func(id string) {
		appendAudit(t, c, artparse.ActionAnalysisStart, artparse.AnalysisStart{AnalysisID: id, Op: "parse"}.Details())
	}
	job := func(id string, n int, e artparse.JobEnd) {
		e.AnalysisID, e.Job = id, n
		appendAudit(t, c, artparse.ActionParseJobStart, artparse.JobStart{AnalysisID: id, Job: n}.Details())
		appendAudit(t, c, artparse.ActionParseJobEnd, e.Details())
	}
	start("again")
	job("again", 1, artparse.JobEnd{Outcome: artparse.OutcomeSkipped, Reason: "already parsed"})
	appendAudit(t, c, artparse.ActionAnalysisEnd, artparse.AnalysisEnd{AnalysisID: "again"}.Details())
	// an analysis that is no parse run has other details and is none of this list's business
	appendAudit(t, c, artparse.ActionAnalysisStart, map[string]any{"analysis_id": "ext", "op": "extract"})
	appendAudit(t, c, artparse.ActionAnalysisError, map[string]any{"analysis_id": "ext", "error": "x", "files": 1})
	dir, _ := mustCreate(t, c, Options{})
	if first := read(t, dir, "report.html"); strings.Contains(first, "What is not complete") || !strings.Contains(first, "skipped: 1") {
		t.Error("a fully parsed case is said to be incomplete")
	}

	job("again", 2, artparse.JobEnd{Outcome: artparse.OutcomeSkipped, Reason: artparse.ReasonBundleDiffers + ": wal (none) vs art9"})
	dir, _ = mustCreate(t, c, Options{})
	if first := read(t, dir, "report.html"); !strings.Contains(first, "1 did not end complete") {
		t.Error("a recovery that was not done because the files differ is not named")
	}

	start("cut")
	job("cut", 1, artparse.JobEnd{Outcome: artparse.OutcomeIncomplete, Rejected: 4, TimedOut: true, Abandoned: true, ArtifactIncomplete: []string{"art7"}})
	appendAudit(t, c, artparse.ActionAnalysisError, artparse.AnalysisError{AnalysisID: "cut", Error: "the run stopped: cancelled", NotRun: 3}.Details())
	start("crashed")
	dir, _ = mustCreate(t, c, Options{})
	first := read(t, dir, "report.html")
	for _, want := range []string{
		"2 did not end complete", "Parse run cut", "the run stopped: cancelled; 3 job(s) never started", "Parse run crashed", "never finished",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("the first page lacks %q", want)
		}
	}
	row := rowsOf(t, dir, "csv/jobs.csv")[2]
	if row["rejected"] != "4" || row["reason"] != "timed out\nabandoned\ninput is an incomplete artifact: art7" {
		t.Errorf("job row %v", row)
	}
}

// The mark goes only after the audit log took the closing entry.
func TestReportKeepsTheMarkWithoutAClosingEntry(t *testing.T) {
	c := recordstest.NewCase(t)
	dir := filepath.Join(t.TempDir(), "report")
	_, err := Create(ctx, c, dir, Options{Created: created, open: func(name string) (io.WriteCloser, error) {
		if filepath.Base(name) == sumsName {
			if err := c.Audit.Close(); err != nil {
				t.Fatal(err)
			}
		}
		return createExclusive(name)
	}})
	if err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(filepath.Join(dir, markName)); err != nil {
		t.Errorf("a report the audit log does not close looks whole: %v", err)
	}
}

// A report never shows another number of entries than it counted.
func TestPagesHoldTheCountedNumber(t *testing.T) {
	f, err := newFolder(filepath.Join(t.TempDir(), "r"), createExclusive)
	if err != nil {
		t.Fatal(err)
	}
	few := newPages(f, "x/few", "row", page{Title: "T", Total: 2})
	if err := few.add([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := few.Close(); err == nil {
		t.Error("one entry fewer than counted is no error")
	}
	many := newPages(f, "x/many", "row", page{Title: "T", Total: 1})
	if err := many.add([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := many.add([]string{"b"}); err == nil {
		t.Error("one entry more than counted is no error")
	}
	if err := many.end(); err != nil {
		t.Fatal(err)
	}
}
