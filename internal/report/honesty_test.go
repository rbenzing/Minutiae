package report

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/safetext"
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

// Text the parsers cut or altered is named next to the record, whatever the type and wherever the mark is.
func TestAlterations(t *testing.T) {
	for in, want := range map[string][]string{
		`{}`: nil,
		`{"body_truncated":true,"body_total_bytes":4194304,"body_flags":["truncated"]}`:                                       {"body cut: 4194304 bytes in the source"},
		`{"body_truncated":false,"attendees_total":3}`:                                                                        nil,
		`{"body_flags":["invalid_utf8","truncated"]}`:                                                                         {"body cut and altered"},
		`{"attendees_truncated":true,"attendees_total":900}`:                                                                  {"attendees cut: 900 in the source"},
		`{"truncated_fields":["location","title"],"raw":{"text_flags":"note,title"}}`:                                         {"location cut", "note altered or cut", "title cut, perhaps also altered"},
		`{"raw":{"text_flags":["title","url"],"url_truncated":true,"url_total_bytes":70000,"title_total_bytes":9}}`:           {"title cut, perhaps also altered: 9 bytes in the source", "url cut, perhaps also altered: 70000 bytes in the source"},
		`{"body_truncated":true,"body_total_bytes":9,"body_flags":["nul","truncated"]}`:                                       {"body cut and altered: 9 bytes in the source"},
		`{"raw":{"members_cut":true,"members_total":1001}}`:                                                                   {"members cut: 1001 in the source"},
		`{"raw":{"number_flags":["invalid_utf8"],"attach_path_flags":"truncated","parts":[{"value_flags":"nul,truncated"}]}}`: {"attach_path cut", "number altered", "parts[0].value cut and altered"},
		`{"raw":{"row_flags":["bad_serial"],"value_flags":"trailing-bytes","data_flags":3,"blob_flags":"","x_flags":[]}}`:     nil,
		`{"raw":{"total_bytes":5,"list":[{"name_total_bytes":7}]}}`:                                                           {"list[0].name cut: 7 bytes in the source"},
	} {
		if got := alterations([]byte(in)); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", in, got, want)
		}
	}
	m := map[string]any{}
	for i := range maxAlterations + 3 {
		m["f"+strconv.Itoa(1000+i)+"_truncated"] = true
	}
	b, _ := json.Marshal(m)
	if got := alterations(b); len(got) != maxAlterations+1 || got[maxAlterations] != "3 more: see the stored data" {
		t.Errorf("%d entries, the last %q", len(got), got[len(got)-1])
	}
	it := itemOf(records.Full{Row: records.Row{Type: "note"}, Payload: []byte(`{"body_truncated":true}`)})
	var page strings.Builder
	if err := templates.ExecuteTemplate(&page, "record", it); err != nil || !strings.Contains(page.String(), "body cut") {
		t.Errorf("the page does not say that the body is cut: %v", err)
	}
	if !slices.Contains(it.row(), "body cut") {
		t.Error("the table does not say that the body is cut")
	}
}

// A list of image offsets the reader cut is never printed as if it were whole.
func TestImageOffsetsSayTheyAreCut(t *testing.T) {
	o := records.OffsetInfo{
		Image: []records.ImageExtent{{ImageOffset: 5, Length: 2}, {Hole: true, Length: 3}},
		Hops:  []records.OffsetHop{{Total: 300, Truncated: true}},
	}
	if got := imageOffsets(o); got != "5+2\nhole of 3 bytes\n300 in all, only the first 2 are listed" {
		t.Errorf("%q", got)
	}
	o.Hops[0] = records.OffsetHop{Total: 2}
	if got := imageOffsets(o); got != "5+2\nhole of 3 bytes" {
		t.Errorf("%q", got)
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

// In right-to-left text a browser would show +1555 as 1555+, turn the groups of a number around and tear 5th apart, so
// these stand in a part that reads left to right; what it shows right is left alone. The order of these lines was measured
// in a browser.
func TestNumbersKeepTheirOrderInRightToLeftText(t *testing.T) {
	for in, want := range map[string]string{ // [a part], [a part]rtl and [a part]ltr with that mark
		"":              "",
		"to: +15550100": "to: +15550100", // left to right already
		// signs
		"דני: +15550000001":        "דני: [+15550000001]",
		"מ +500, מ +900":           "מ [+500], מ [+900]",
		"חום -5 או ב-7":            "חום [-5] או ב-7",
		"יתרה -₪50 (-5 מעלות)":     "יתרה [-₪50] ([-5] מעלות)",
		"יתרה:-500":                "יתרה:[-500]",
		"*100# קוד":                "[*100#] קוד",
		"اطلب ##002# او #100":      "اطلب [##002#] او [#100]",
		"السعر $5 او 50% او ٥٠٪":   "السعر [$5] او [50%] او [٥٠٪]",
		"קובץ /sdcard/x שלח @dani": "קובץ [/sdcard/x] שלח [@dani]",
		// numbers with spaces between them
		"דני 055 123-4567 (בית)":      "דני [055 123-4567] (בית)",
		"דני (055) 123-4567.":         "דני [(055) 123-4567].",
		"דני (+1 (555) 010-0001)":     "דני ([+1 (555) 010-0001])",
		"דני 055 123 4567 10:30":      "דני [055 123 4567 10:30]",
		"דני 055 123 4567, 24/7":      "דני [055 123 4567], 24/7",
		"דני 055 1234567/055 7654321": "דני [055 1234567/055 7654321]",
		"א 02-01-2026 055 123.4567":   "א [02-01-2026 055 123.4567]",
		"א 4580 1234 5678 0123":       "א [4580 1234 5678 0123]",
		"מחיר 100 000₪ או ₪100 000":   "מחיר [100 000₪] או [₪100 000]",
		"المبلغ 10 000 000,50":        "المبلغ [10 000 000,50]",
		"محمد +964 770 123 0456":      "محمد [+964 770 123 0456]",
		"محمد ٠٥٥ ١٢٣-٤٥٦٧":           "محمد [٠٥٥ ١٢٣-٤٥٦٧]",
		"א 1 2 3":                     "א [1 2 3]",
		// a pair of coordinates is one part, another list with commas is left to the browser
		"מיקום 32.0853, 34.7818":              "מיקום [32.0853, 34.7818]",
		"מיקום (32.0853, -34.7818), דני":      "מיקום ([32.0853, -34.7818]), דני",
		"מיקום -32.0853°, 34.7818° (בית)":     "מיקום [-32.0853°, 34.7818°] (בית)",
		"موقع 32.0853, 34.7818 هنا":           "موقع [32.0853, 34.7818] هنا",
		"At חיפה 32.0853, 34.7818":            "At חיפה [32.0853, 34.7818]rtl",
		"מחיר 12.50, 3 ילדים":                 "מחיר 12.50, 3 ילדים",
		"חיפה (latitude 32.5, longitude -34)": "חיפה (latitude 32.5, longitude -34)",
		// a hyphen after a letter of the Arabic script, the signs that are such letters included
		"محمد 2026-01-02":       "محمد [2026-01-02]",
		"محمد +٢٠١٢ <b>":        "محمد [+٢٠١٢] <b>",
		"1447 هـ 2026-01-02":    "1447 هـ [2026-01-02]",
		"هل هذا Ali؟ +15550100": "هل هذا Ali؟ [+15550100]",
		"هل Ali؛ +1 او Ali۔ +2": "هل Ali؛ [+1] او Ali۔ [+2]",
		// numbers with Latin letters or Latin text after them
		"כתובת 221B Baker Street 5, דני": "כתובת [221B Baker Street 5], דני",
		"תאריך 2 Jan 2026, 5 kg":         "תאריך [2 Jan 2026, 5 kg]",
		"ב 10:00AM - 11:00AM":            "ב [10:00AM - 11:00AM]",
		"קובץ 20260102-WA1.jpg כאן":      "קובץ [20260102-WA1.jpg] כאן",
		// a code of safetext
		"محمد \u202eevil one": `محمد [\u202eevil one]`,
		"محمد\u202e, 5":       `محمد[\u202e], 5`,
		// in a line that runs left to right a part keeps its place
		"Loan: דני +500, יוסי 900": "Loan: דני [+500]rtl, יוסי 900",
		"I told אבא @dani took it": "I told אבא [@dani took it]ltr",
		"at אבא 221B Baker, דני 5": "at אבא [221B Baker]ltr, דני 5",
		"Ali ٠١٢-٣٤ محمد":          "Ali [٠١٢-٣٤] محمد",
		// and a component of a path stays behind the folder before it
		"https://x.test/כתבה/12345":     "https://x.test/כתבה[/12345]ltr",
		"/sdcard/תמונות/20260102 (דני)": "/sdcard/תמונות[/20260102]ltr (דני)",
		`C:\תמונות\2026\5`:              `C:\תמונות[\2026\5]ltr`,
		"a דני\u202e5":                  `a דני[\u202e5]rtl`,
		"a דני /5":                      "a דני [/5]rtl",
		"a\n+5 שלום\nb שלום +5":         "a\n[+5] שלום\nb שלום [+5]rtl",
		// a browser shows these right
		"דני 500, יוסי 900":              "דני 500, יוסי 900",
		"מחיר 1,234 או 50% או $5 או ₪7!": "מחיר 1,234 או 50% או $5 או ₪7!",
		"דני ±5 או 5‰":                   "דני ±5 או 5‰",
		"בין 10:00 - 12:00 (2 ילדים)":    "בין 10:00 - 12:00 (2 ילדים)",
		"חג 2026-01-02":                  "חג 2026-01-02",
		"السعر ٣٫٥ او ٣،٥ او 3،5":        "السعر ٣٫٥ او ٣،٥ او 3،5",
		"السعر ١٬٢٣٤ او ١، ٢":            "السعر ١٬٢٣٤ او ١، ٢",
		"שלום dani83 +5":                 "שלום dani83 +5",
		"שלי iPhone 12 Pro":              "שלי iPhone 12 Pro",
		"שלום https://x.test/p/123":      "שלום https://x.test/p/123",
		"+5 to דני 6":                    "+5 to דני 6",
		"5th Avenue, דני":                "5th Avenue, דני",
		"ߊ ߁߂-5":                         "ߊ ߁߂-5", // digits written right to left
	} {
		var b strings.Builder
		for _, r := range runs(in) {
			if r.LTR {
				r.Text = "[" + r.Text + "]" + r.Mark
			}
			b.WriteString(r.Text)
		}
		if got := b.String(); got != want {
			t.Errorf("%q:\n got %s\nwant %s", in, got, want)
		}
	}
	var b strings.Builder
	want := `<bdi>a <bdo dir="ltr">٠-١</bdo> א <span class="rtl"><bdo dir="ltr">&#43;6</bdo></span>&lt;</bdi>`
	if err := templates.ExecuteTemplate(&b, "inline", "a ٠-١ א +6<"); err != nil || b.String() != want {
		t.Errorf("%v\n got %s\nwant %s", err, b.String(), want)
	}
}

// A string of the stored data with right-to-left text is a text of its own: it cannot move the names and values around it.
func TestStoredDataKeepsItsOrder(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"b"}`: `{"a":"b"}`,
		`{"body":"דני +1","date":1,"name":"יוסי"}`: `{"body":"<bdi>דני <bdo dir="ltr">+1</bdo></bdi>","date":1,"name":"<bdi>יוסי</bdi>"}`,
		`["a\"א","\\","ב"]`:                        `["<bdi>a\"א</bdi>","\\","<bdi>ב</bdi>"]`,
		`"א`:                                       `"<bdi>א</bdi>`,
		`א"`:                                       `א"`,
		`"\`:                                       `"\`,
	} {
		var b strings.Builder
		if err := templates.ExecuteTemplate(&b, "json", in); err != nil {
			t.Fatal(err)
		}
		if got := strings.NewReplacer("&#34;", `"`, "&#43;", "+").Replace(b.String()); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

// Splitting a text for display loses and changes nothing.
func FuzzRuns(f *testing.F) {
	for _, s := range []string{"", `{"a":"א\"+1","b":"c\\"}`, "דני +1 (2) 3", "م\x00م 5", hostile} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var b strings.Builder
		for _, r := range runs(s) {
			b.WriteString(r.Text)
		}
		if b.String() != safetext.Document(s) {
			t.Errorf("runs(%q) joined are %q", s, b.String())
		}
		b.Reset()
		for _, p := range jsonParts(s) {
			b.WriteString(p.Text)
		}
		if b.String() != s {
			t.Errorf("jsonParts(%q) joined are %q", s, b.String())
		}
	})
}
