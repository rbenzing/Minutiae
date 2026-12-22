package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/report"
	"github.com/rbenzing/minutiae/internal/safetext"
)

func reportFile(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel))) //nolint:gosec // the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func reportTable(t *testing.T, dir, rel string) []map[string]string {
	t.Helper()
	all, err := csv.NewReader(strings.NewReader(reportFile(t, dir, rel))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]string, 0, len(all))
	for _, r := range all[1:] {
		m := map[string]string{}
		for i, v := range r {
			m[all[0][i]] = v
		}
		out = append(out, m)
	}
	return out
}

// A device database goes through capture, parse and report, and the report holds what the fixture's independent oracle
// says: every record of three parsers with its text, time and place, after a clean verify.
func TestReportEndToEnd(t *testing.T) {
	c := recordstest.NewCase(t)
	if _, err := c.Audit.Append("acquire.start", "D1", map[string]any{"acquisition_id": "A1", "type": "logical"}); err != nil {
		t.Fatal(err)
	}
	type key struct{ typ, time, body string }
	want, summaries := map[key]int{}, map[string]int{}
	total := 0
	for _, x := range []struct{ pkg, name, remote string }{
		{"androidmms", "aosp-baseline", mmsLogical},
		{"androidcalllog", "features-subid", "/data/data/com.android.providers.contacts/databases/calllog.db"},
		{"androidcontacts", "unicode-rtl", "/data/data/com.android.providers.contacts/databases/contacts2.db"},
	} {
		fx := parsertest.LoadFixture(t, filepath.Join("..", "parsers", x.pkg, "testdata"), x.name)
		pcapture(t, c, "files/"+x.name+".db", evidence.Source{Kind: "file", RemotePath: x.remote}, string(fx.Files["db"]))
		for _, r := range fx.Expect.Records {
			k := key{typ: r.Type, time: "no time"}
			if r.Time != nil {
				k.time = *r.Time
			}
			if r.Body != nil {
				k.body = safetext.Document(*r.Body) // as a report shows it
			}
			want[k]++
			total++
			if r.Summary != nil { // the oracle compares the others nowhere
				summaries[safetext.Document(*r.Summary)]++
			}
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if r := parseRunReal(t, c.Dir); r.Code != 0 || r.Summary.Records != int64(total) {
		t.Fatalf("parse run: exit %d, %d records, want %d\n%s", r.Code, r.Summary.Records, total, r.Err)
	}
	dir := filepath.Join(t.TempDir(), "report")
	code, out, errOut := runP(t, nil, "report", "create", "--case", c.Dir, "--out", dir, "--verify", "--json")
	var res report.Result
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || res.Records != int64(total) {
		t.Fatalf("report: exit %d, %+v, %v\n%s", code, res, err, errOut)
	}
	if first := reportFile(t, dir, "report.html"); !strings.Contains(first, "no problem found") {
		t.Error("the clean check is not on the first page")
	}
	rows := 0
	for _, typ := range []string{"message", "call", "contact"} {
		table := reportTable(t, dir, "csv/"+typ+".csv")
		if page := reportFile(t, dir, "records/"+typ+"-0001.html"); strings.Count(page, "<article") != len(table) {
			t.Errorf("%s: %d rows but %d entries on the page", typ, len(table), strings.Count(page, "<article"))
		}
		for _, r := range table {
			rows++
			for _, col := range strings.Split(r["escaped_columns"], ";") {
				r[col] = strings.TrimPrefix(r[col], "'")
			}
			summaries[r["summary"]]--
			k := key{r["type"], r["time"], r["body"]}
			if want[k]--; want[k] < 0 {
				t.Errorf("a row the oracle does not have: %+v", k)
			}
		}
	}
	for s, n := range summaries {
		if n > 0 {
			t.Errorf("a summary of the oracle is in no row: %q", s)
		}
	}
	if rows != total {
		t.Errorf("%d rows, the oracles have %d records", rows, total)
	}
}

func TestReportCreateCommand(t *testing.T) {
	rc := recDataset(t, true)
	dir := filepath.Join(t.TempDir(), "r1")
	before := dirDigest(t, rc.dir, true)
	code, out := run(t, Deps{}, "report", "create", "--case", rc.dir, "--out", dir, "--type", "call", "--from", "2026-06-01T00:00:00Z", "--title", "My report")
	if code != 0 || !strings.Contains(out, "1 records") || !strings.Contains(out, "integrity was not checked") {
		t.Fatalf("exit %d: %s", code, out)
	}
	first := reportFile(t, dir, "report.html")
	for _, want := range []string{"My report", "--type [call]", "--from 2026-06-01T00:00:00Z", "6 of 7 stored", "Integrity was not checked"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first page lacks %q", want)
		}
	}
	if strings.Contains(first, "--out") || strings.Contains(first, "--title") {
		t.Error("a flag that is no filter is printed as one")
	}
	if dirDigest(t, rc.dir, true) != before {
		t.Error("the case changed beyond its audit log")
	}
	if code, out := run(t, Deps{}, "case", "verify", "--case", rc.dir); code != 0 {
		t.Errorf("verify after the report: %d %s", code, out)
	}
	for name, args := range map[string][]string{
		"no out":       {"--case", rc.dir},
		"bad filter":   {"--case", rc.dir, "--out", dir + "x", "--deleted", "maybe"},
		"an argument":  {"--case", rc.dir, "--out", dir + "x", "extra"},
		"missing case": {"--out", dir + "x"},
	} {
		if code, out := run(t, Deps{}, append([]string{"report", "create"}, args...)...); code != 2 {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
	if code, _ := run(t, Deps{}, "report", "create", "--case", rc.dir, "--out", dir); code != 1 {
		t.Errorf("an existing folder: exit %d, want 1", code)
	}
	if code, _ := run(t, Deps{}, "report", "create", "--case", rc.dir, "--out", filepath.Join(rc.dir, "r")); code != 2 {
		t.Errorf("inside the case: exit %d, want 2", code)
	}
}

// A failed check does not stop the report: the report says so first, and the exit code is 4.
func TestReportVerifyFailureExits4(t *testing.T) {
	rc := recDataset(t, false)
	recordstest.SetArtifactFileBytes(t, rc.dir, rc.art2.ID, []byte("altered"))
	dir := filepath.Join(t.TempDir(), "r")
	code, out := run(t, Deps{}, "report", "create", "--case", rc.dir, "--out", dir, "--verify")
	if code != 4 {
		t.Fatalf("exit %d, want 4: %s", code, out)
	}
	if first := reportFile(t, dir, "report.html"); !strings.Contains(first, "THE INTEGRITY CHECK FAILED") || !strings.Contains(first, rc.art2.ID) {
		t.Error("the first page does not name the problem")
	}
	if _, err := os.Stat(filepath.Join(dir, "INCOMPLETE.txt")); err == nil {
		t.Error("the report was written whole, but is marked incomplete")
	}
}

// When the check fails and the report cannot be written either, the exit code is still 4 and the problems are printed.
func TestReportVerifyFailureIsNotMasked(t *testing.T) {
	rc := recDataset(t, false)
	recordstest.SetArtifactFileBytes(t, rc.dir, rc.art2.ID, []byte("altered"))
	check := func(name string, ctx context.Context, out string) {
		t.Helper()
		code, _, errOut := runSplit(ctx, t, Deps{}, "report", "create", "--case", rc.dir, "--out", out, "--verify")
		if code != 4 || !strings.Contains(errOut, "PROBLEM:") || !strings.Contains(errOut, rc.art2.ID) {
			t.Errorf("%s: exit %d, want 4 with the problem named: %s", name, code, errOut)
		}
	}
	check("the folder exists", context.Background(), t.TempDir())
	check("inside the case", context.Background(), filepath.Join(rc.dir, "r"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	verify := runVerify
	t.Cleanup(func() { runVerify = verify })
	runVerify = func(c context.Context, d Deps, cs *evidence.Case, o evidence.VerifyOptions) (evidence.VerifyReport, error) {
		defer cancel()
		return verify(c, d, cs, o)
	}
	check("cancelled after the check", ctx, filepath.Join(t.TempDir(), "r"))
}

// Without a browser --pdf stops before anything is written or audited.
func TestReportPDFNeedsABrowser(t *testing.T) {
	rc := recDataset(t, true)
	find := findBrowser
	t.Cleanup(func() { findBrowser = find })
	findBrowser = func(path string) (browserpdf.Browser, error) {
		if path == "" {
			return browserpdf.Browser{}, browserpdf.ErrNoBrowser
		}
		return find(path)
	}
	dir, before := filepath.Join(t.TempDir(), "r"), dirDigest(t, rc.dir, false)
	for name, args := range map[string][]string{
		"no browser":             {"--pdf"},
		"no such browser":        {"--pdf", "--browser", filepath.Join(rc.dir, "none")},
		"a folder":               {"--pdf", "--browser", rc.dir},
		"--browser and no --pdf": {"--browser", "x"},
		"an empty --browser":     {"--pdf", "--browser", ""},
	} {
		code, out := run(t, Deps{}, append([]string{"report", "create", "--case", rc.dir, "--out", dir}, args...)...)
		if code != 2 || !strings.Contains(out, "--pdf") {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
	if _, err := os.Stat(dir); err == nil || dirDigest(t, rc.dir, false) != before {
		t.Error("a refused report wrote something")
	}
}

func TestReportKeywordsFlags(t *testing.T) {
	dir := keywordsDataset(t)
	auditLen := func() int {
		b, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
	out := filepath.Join(t.TempDir(), "rep")
	if code, msg := run(t, Deps{}, "report", "create", "--case", dir, "--out", out, "--keywords-substring"); code != 2 {
		t.Fatalf("--keywords-substring alone: exit %d %s", code, msg)
	}
	if code, msg := run(t, Deps{}, "report", "create", "--case", dir, "--out", out, "--keywords", ""); code != 2 {
		t.Fatalf("an empty --keywords: exit %d %s", code, msg)
	}
	before := auditLen()
	if code, msg := run(t, Deps{}, "report", "create", "--case", dir, "--out", out, "--keywords", listFile(t, "ok\nbad\x00\n")); code != 2 || !strings.Contains(msg, "line 2:") {
		t.Fatalf("a bad list: exit %d %s", code, msg)
	}
	if auditLen() != before {
		t.Fatal("a bad list was audited")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("a bad list made the folder: %v", err)
	}
	if code, msg := run(t, Deps{}, "report", "create", "--case", dir, "--out", out, "--type", "note", "--keywords", listFile(t, "apple\n")); code != 0 {
		t.Fatalf("exit %d %s", code, msg)
	}
	ov := reportFile(t, out, "report.html")
	if !strings.Contains(ov, "<h2>Keywords</h2>") || !strings.Contains(ov, "words.txt") || strings.Contains(ov, "--keywords") {
		t.Fatalf("overview: the section is missing or the filter text names --keywords")
	}
	if rows := reportTable(t, out, "csv/keywords-terms.csv"); len(rows) != 1 || rows[0]["hits"] != "3" {
		t.Fatalf("terms %v", rows)
	}
}
