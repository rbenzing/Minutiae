package report

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/keywords"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// keywordsReportCase holds three notes: "apple pie" (live), "apple tart" (deleted) and "pear".
func keywordsReportCase(t *testing.T) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	note := func(s string, deleted bool) records.Record {
		return records.Record{Type: "note", ArtifactID: art.ID, Summary: s, Deleted: deleted, Time: tlAt(0), Payload: recordstest.ValidPayload("note")}
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{note("apple pie", false), note("apple tart", true), note("pear", false)})
	return c
}

func keywordList(t *testing.T, text string) *keywords.List {
	t.Helper()
	l, err := keywords.ParseList("words.txt", strings.NewReader(text), false)
	if err != nil {
		t.Fatal(err)
	}
	return &l
}

func TestReportKeywordsSection(t *testing.T) {
	l := keywordList(t, "apple\nblue\n")
	dir, _ := mustCreate(t, keywordsReportCase(t), Options{Keywords: l})
	files := tree(t, dir)
	sums := read(t, dir, sumsName)
	for _, rel := range []string{"keywords/terms-0001.html", "keywords/term-0001-0001.html", "csv/keywords-terms.csv", "csv/keywords-hits.csv"} {
		if files[rel] == "" {
			t.Fatalf("%s is missing", rel)
		}
		if !strings.Contains(sums, files[rel]+"  "+rel+"\n") {
			t.Errorf("%s is not in the hash list", rel)
		}
	}
	if files["keywords/term-0002-0001.html"] != "" {
		t.Error("a term with no hit has a page")
	}
	terms := rowsOf(t, dir, "csv/keywords-terms.csv")
	if len(terms) != 2 || terms[0]["line"] != "1" || terms[0]["term"] != "apple" || terms[0]["hits"] != "2" || terms[0]["listed"] != "2" ||
		terms[0]["not live of listed"] != "1" || terms[1]["term"] != "blue" || terms[1]["hits"] != "0" || terms[1]["not live of listed"] != "state not read" {
		t.Fatalf("terms %v", terms)
	}
	hits := rowsOf(t, dir, "csv/keywords-hits.csv")
	if got := column(hits, "record id"); !slices.Equal(got, []string{"1", "2"}) || hits[1]["term"] != "apple" || hits[1]["line"] != "1" ||
		!strings.Contains(hits[1]["state"], "deleted") || hits[1]["summary"] != "apple tart" {
		t.Fatalf("hits %v", hits)
	}
	tp := read(t, dir, "keywords/terms-0001.html")
	if !strings.Contains(tp, `href="term-0001-0001.html"`) {
		t.Error("the terms page does not link the term's hits")
	}
	hp := read(t, dir, "keywords/term-0001-0001.html")
	if !strings.Contains(hp, `#r1"`) || !strings.Contains(hp, `#r2"`) || !strings.Contains(hp, "deleted") {
		t.Errorf("the hits page does not link its records or show their state:\n%s", hp)
	}
	checkInert(t, "terms-0001.html", tp)
	checkInert(t, "term-0001-0001.html", hp)
	ov := read(t, dir, "report.html")
	for _, want := range []string{"<h2>Keywords</h2>", `href="keywords/terms-0001.html"`, `href="csv/keywords-terms.csv"`, `href="csv/keywords-hits.csv"`, "words.txt", l.SHA256, "word"} {
		if !strings.Contains(ov, want) {
			t.Errorf("the overview lacks %s", want)
		}
	}
}

func TestReportKeywordsNoHitStillWritesTheTermsPage(t *testing.T) {
	dir, _ := mustCreate(t, keywordsReportCase(t), Options{Keywords: keywordList(t, "zzz\n")})
	files := tree(t, dir)
	if files["keywords/terms-0001.html"] == "" || len(rowsOf(t, dir, "csv/keywords-terms.csv")) != 1 || len(rowsOf(t, dir, "csv/keywords-hits.csv")) != 0 {
		t.Fatalf("files %v", files)
	}
	for rel := range files {
		if strings.HasPrefix(rel, "keywords/term-") {
			t.Errorf("a term with no hit has a page: %s", rel)
		}
	}
}

func TestReportKeywordsAuditDetails(t *testing.T) {
	c := keywordsReportCase(t)
	l := keywordList(t, "apple\n")
	mustCreate(t, c, Options{Keywords: l})
	es, err := c.ReadAudit()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Action == ActionCreate {
			if e.Details["keywords_list"] != "words.txt" || e.Details["keywords_sha256"] != l.SHA256 || e.Details["keywords_mode"] != "word" {
				t.Fatalf("details %v", e.Details)
			}
			return
		}
	}
	t.Fatal("no report.create entry")
}

func TestReportKeywordsIndexNotCurrentWritesNothing(t *testing.T) {
	c := keywordsReportCase(t)
	recordstest.SetFTSNormVersion(t, c.Dir, "building")
	dir := filepath.Join(t.TempDir(), "report")
	_, err := Create(ctx, c, dir, Options{Created: created, Keywords: keywordList(t, "apple\n")})
	if !errors.Is(err, records.ErrIndexNotCurrent) {
		t.Fatalf("err %v", err)
	}
	if got := auditActions(t, c); len(got) != 0 {
		t.Errorf("audited %v", got)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was made: %v", err)
	}
}

func TestReportWithoutKeywordsHasNoSection(t *testing.T) {
	dir, _ := mustCreate(t, keywordsReportCase(t), Options{})
	for rel := range tree(t, dir) {
		if strings.HasPrefix(rel, "keywords/") || strings.HasPrefix(rel, "csv/keywords-") {
			t.Errorf("a report without a list has %s", rel)
		}
	}
	if strings.Contains(read(t, dir, "report.html"), "<h2>Keywords</h2>") {
		t.Error("a report without a list has a keywords section")
	}
}

func TestReportKeywordsHostileTermIsInert(t *testing.T) {
	dir, _ := mustCreate(t, keywordsReportCase(t), Options{Keywords: keywordList(t, "apple \u202e<script>pie\napple \u202epie\n")})
	hits := 0
	for rel := range tree(t, dir) {
		if !strings.HasPrefix(rel, "keywords/") {
			continue
		}
		if strings.HasPrefix(rel, "keywords/term-") {
			hits++
		}
		page := read(t, dir, rel)
		checkInert(t, rel, page)
		if strings.Contains(page, "\u202e") {
			t.Errorf("%s holds a raw bidi override", rel)
		}
	}
	if hits == 0 {
		t.Fatal("no term page was checked")
	}
}

func TestReportKeywordsSaysWhatTheSearchIgnores(t *testing.T) {
	c := keywordsReportCase(t)
	dir, _ := mustCreate(t, c, Options{Keywords: keywordList(t, "apple\nblue\n")})
	ov := read(t, dir, "report.html")
	for _, want := range []string{"<td dir=\"auto\"><bdi>word</bdi></td>", "punctuation", "not proof"} {
		if !strings.Contains(ov, want) {
			t.Errorf("the word-mode overview lacks %q", want)
		}
	}
	if rows := rowsOf(t, dir, "csv/keywords-terms.csv"); rows[1]["not live of listed"] != "state not read" {
		t.Errorf("a term with no listed hit: %v", rows[1])
	}
	sub, err := keywords.ParseList("words.txt", strings.NewReader("pple\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ = mustCreate(t, c, Options{Keywords: &sub})
	if ov := read(t, dir, "report.html"); !strings.Contains(ov, "<td dir=\"auto\"><bdi>substring</bdi></td>") || strings.Contains(ov, "not proof") {
		t.Error("the substring-mode overview does not describe a substring search")
	}
}

func TestReportKeywordsMoreHitsThanListed(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recs := make([]records.Record, keywords.MaxListed+3)
	for i := range recs {
		recs[i] = records.Record{Type: "note", ArtifactID: art.ID, Summary: "apple", Payload: recordstest.ValidPayload("note")}
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	dir, _ := mustCreate(t, c, Options{Keywords: keywordList(t, "apple\n")})
	if r := rowsOf(t, dir, "csv/keywords-terms.csv")[0]; r["hits"] != "1003" || r["listed"] != "1000" {
		t.Errorf("row %v", r)
	}
	if n := len(rowsOf(t, dir, "csv/keywords-hits.csv")); n != keywords.MaxListed {
		t.Errorf("%d hits in the table", n)
	}
	if p := read(t, dir, "keywords/term-0001-0001.html"); !strings.Contains(p, "3 more hits are not listed") {
		t.Error("the page does not say how many hits are left out")
	}
}
