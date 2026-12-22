package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/keywords"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

const hostileKeywordSummary = "apple \x1b[31m\u202eevil"

// keywordsDataset is a closed case of four notes: "apple pie" (live), "apple tart" (deleted), "pear" (live) and
// one apple note whose summary is hostile.
func keywordsDataset(t *testing.T) string {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	note := func(s string, deleted bool) records.Record {
		return records.Record{
			Type: "note", ArtifactID: art.ID, Summary: s, Deleted: deleted, Payload: recordstest.ValidPayload("note"),
			Time: &records.Time{T: time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)},
		}
	}
	recordstest.Ingest(t, c, recParser, []string{art.ID}, []records.Record{
		note("apple pie", false), note("apple tart", true), note("pear", false), note(hostileKeywordSummary, false),
	})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return c.Dir
}

// listFile writes a keyword list outside the case and returns its path.
func listFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "words.txt")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecordsKeywordsTextAndJSON(t *testing.T) {
	dir := keywordsDataset(t)
	lst := listFile(t, "apple\n\nplum\n")
	code, out := run(t, Deps{}, "records", "keywords", "--case", dir, "--list", lst)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, w := range []string{
		"1  hits 3  state not read  apple\n", "3  hits 0  state not read  plum\n",
		"# terms: 2\n", "# terms with hits: 1\n", "# list: words.txt\n", "# list lines: 3\n", "# mode: word\n", "# list sha256: ",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("text lacks %q:\n%s", w, out)
		}
	}
	code, out = run(t, Deps{}, "records", "keywords", "--case", dir, "--list", lst, "--hits", "2")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, "1  hits 3  listed 2, not live 1 (of listed)  apple\n") || !strings.Contains(out, "\n  1  note  ") ||
		!strings.Contains(out, "\n  2  note  ") || strings.Contains(out, "\n  4  note  ") || !strings.Contains(out, "deleted") {
		t.Fatalf("hits:\n%s", out)
	}
	code, out = run(t, Deps{}, "records", "keywords", "--case", dir, "--list", lst, "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var j struct {
		List struct {
			Name, SHA256, Mode string
			Lines, Terms       int
			Size               int64
		} `json:"list"`
		Terms []struct {
			Line          int             `json:"line"`
			Term          string          `json:"term"`
			Hits          int64           `json:"hits"`
			Listed        int64           `json:"listed"`
			NotLiveListed *int64          `json:"not_live_listed"`
			More          int64           `json:"more"`
			Records       json.RawMessage `json:"records"`
		} `json:"terms"`
		Totals struct {
			Terms         int `json:"terms"`
			TermsWithHits int `json:"terms_with_hits"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if j.List.Name != "words.txt" || len(j.List.SHA256) != 64 || j.List.Mode != "word" || j.List.Lines != 3 || j.List.Terms != 2 ||
		j.List.Size != 12 || len(j.Terms) != 2 || j.Terms[0].Hits != 3 || j.Terms[0].NotLiveListed != nil || j.Terms[0].More != 3 ||
		string(j.Terms[0].Records) != "[]" || j.Terms[1].Line != 3 || j.Totals.Terms != 2 || j.Totals.TermsWithHits != 1 {
		t.Fatalf("json %+v", j)
	}
}

func TestRecordsKeywordsJSONListsHitsWithState(t *testing.T) {
	dir := keywordsDataset(t)
	code, out := run(t, Deps{}, "records", "keywords", "--case", dir, "--list", listFile(t, "tart\n"), "--hits", "5", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !strings.Contains(out, `"not_live_listed": 1`) || !strings.Contains(out, `"id": 2`) || !strings.Contains(out, `"state": "deleted`) ||
		!strings.Contains(out, `"summary": "apple tart"`) {
		t.Fatalf("json: %s", out)
	}
}

func TestRecordsKeywordsBadListExits2(t *testing.T) {
	dir := keywordsDataset(t)
	code, out, errOut := splitRun(t, "records", "keywords", "--case", dir, "--list", listFile(t, "fine\nbad\x00line\n"))
	if code != 2 || out != "" || !strings.Contains(errOut, "line 2:") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errOut)
	}
}

func TestRecordsKeywordsFlagErrors(t *testing.T) {
	dir := keywordsDataset(t)
	for _, args := range [][]string{
		{"records", "keywords", "--case", dir},
		{"records", "keywords", "--case", dir, "--list", listFile(t, "x\n"), "--hits", "1001"},
		{"records", "keywords", "--case", dir, "--list", listFile(t, "x\n"), "--timeout", "-1s"},
	} {
		if code, out := run(t, Deps{}, args...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
	// a list that cannot be opened is an error, not a usage error
	if code, out := run(t, Deps{}, "records", "keywords", "--case", dir, "--list", filepath.Join(t.TempDir(), "missing.txt")); code != 1 || !strings.Contains(out, "keyword list") {
		t.Errorf("a missing list: exit %d %s", code, out)
	}
}

func TestRecordsKeywordsEscapes(t *testing.T) {
	dir := keywordsDataset(t)
	code, out := run(t, Deps{}, "records", "keywords", "--case", dir, "--list", listFile(t, "evil\na\u202eb\n"), "--hits", "5")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Fatalf("raw control or bidi text reached the terminal: %q", out)
	}
	if !strings.Contains(out, `\u202e`) {
		t.Fatalf("not escaped: %s", out)
	}
}

func TestRecordsKeywordsPrintsTheNotice(t *testing.T) {
	dir := keywordsDataset(t)
	code, out, errOut := splitRun(t, "records", "keywords", "--case", dir, "--list", listFile(t, "apple\n"))
	if code != 0 || strings.Count(errOut, "NOTICE: not verified:") != 1 || strings.Contains(out, "NOTICE") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errOut)
	}
}

func TestKeywordsHitLineEscapesEveryStoredText(t *testing.T) {
	got := keywordsHitLine(keywords.Hit{ID: 7, Type: "no\x1b[31mte", State: "li\u202eve", Summary: "s\x07"})
	if strings.ContainsAny(got, "\x1b\u202e\x07") || !strings.HasPrefix(got, "  7  ") || !strings.Contains(got, "untimed") {
		t.Fatalf("line %q", got)
	}
}
