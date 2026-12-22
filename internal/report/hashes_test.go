package report

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/hashsets"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

func hexSHA256(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// hashesReport writes a report of a case with the artifacts one, two and the incomplete cut, each holding its own name.
func hashesReport(t *testing.T, o Options, sets ...hashsets.Source) (string, *evidence.Case) {
	t.Helper()
	c := recordstest.NewCase(t)
	recordstest.AddArtifact(t, c, "one", []byte("one"))
	recordstest.AddArtifact(t, c, "two", []byte("two"))
	recordstest.AddIncompleteArtifact(t, c, "cut", []byte("cut"))
	man, err := c.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	res, err := hashsets.Compare(ctx, man, sets)
	if err != nil {
		t.Fatal(err)
	}
	o.Hashes = &res
	dir, _ := mustCreate(t, c, o)
	return dir, c
}

func set(name string, role hashsets.Role, text string) hashsets.Source {
	return hashsets.Source{Name: name, Role: role, R: strings.NewReader(text)}
}

func TestReportHashesSection(t *testing.T) {
	known := hexSHA256("one") + "  " + hostile + "\n"
	// a record filter that matches nothing: the section still covers every artifact
	dir, c := hashesReport(t, Options{Filter: records.Filter{Types: []string{"call"}}, FilterText: []string{"--type call"}},
		set("same.txt", hashsets.Known, known), set("same.txt", hashsets.Notable, hexSHA256("two")+"\n"+strings.Repeat("a", 40)+"\n"))
	files, sums := tree(t, dir), read(t, dir, sumsName)
	for _, rel := range []string{
		"hashes/sets-0001.html", "hashes/matches-0001.html", "hashes/unmatched-0001.html",
		"csv/hashes-sets.csv", "csv/hashes-matches.csv", "csv/hashes-unmatched.csv",
	} {
		if files[rel] == "" || !strings.Contains(sums, files[rel]+"  "+rel+"\n") {
			t.Fatalf("%s is missing or not in the hash list", rel)
		}
		if strings.HasSuffix(rel, ".html") {
			checkInert(t, rel, read(t, dir, rel))
		}
	}
	sets := rowsOf(t, dir, "csv/hashes-sets.csv")
	if len(sets) != 2 || sets[0]["set"] != "1" || sets[0]["role"] != "notable" || sets[0]["sha1 only, not compared"] != "1" || sets[1]["sha256"] != hexSHA256(known) || sets[1]["artifacts"] != "1" {
		t.Fatalf("sets %v", sets)
	}
	matches := rowsOf(t, dir, "csv/hashes-matches.csv")
	if got := column(matches, "set"); !slices.Equal(got, []string{"1", "2"}) || matches[0]["role"] != "notable" || !strings.HasSuffix(matches[0]["artifact path"], "two") ||
		matches[0]["matched by"] != "SHA-256" || matches[0]["list line"] != "1" || matches[1]["state"] != "complete" || matches[1]["name in list"] == "" {
		t.Fatalf("matches %v", matches)
	}
	un := rowsOf(t, dir, "csv/hashes-unmatched.csv")
	if len(un) != 1 || un[0]["result"] != "undecided" || un[0]["state"] != "INCOMPLETE" {
		t.Fatalf("unmatched %v", un)
	}
	ov := read(t, dir, "report.html")
	checkInert(t, "report.html", ov)
	for _, want := range []string{
		"<h2>Hash sets</h2>", "same.txt", hexSHA256(known), `href="hashes/matches-0001.html"`, `href="csv/hashes-unmatched.csv"`,
		"does not mean harmless", "whatever the filter of its records", "was not extracted", "MD5 can be forged",
	} {
		if !strings.Contains(ov, want) {
			t.Errorf("the overview lacks %q", want)
		}
	}
	es, err := c.ReadAudit()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Action != ActionCreate {
			continue
		}
		l, _ := e.Details["hash_sets"].([]any)
		if len(l) != 2 {
			t.Fatalf("audit details %v", e.Details)
		}
		if m, _ := l[1].(map[string]any); m["name"] != "same.txt" || m["role"] != "known" || m["sha256"] != hexSHA256(known) {
			t.Fatalf("audit details %v", e.Details)
		}
		return
	}
	t.Fatal("no report.create entry")
}

func TestReportHashesWithoutAMatchSaysSo(t *testing.T) {
	dir, _ := hashesReport(t, Options{}, set("n.txt", hashsets.Notable, "sha256,md5\n"+hexSHA256("x")+",f97c5d29941bfb1b2fdab0874906ab82\n")) // the MD5 of "one"
	if rows := rowsOf(t, dir, "csv/hashes-matches.csv"); len(rows) != 0 {
		t.Fatalf("matches %v", rows)
	}
	if rows := rowsOf(t, dir, "csv/hashes-sets.csv"); rows[0]["same md5, other sha256"] != "1" {
		t.Fatalf("sets %v", rows)
	}
	ov := read(t, dir, "report.html")
	if strings.Contains(ov, `href="hashes/matches-0001.html"`) || !strings.Contains(ov, "only that these lists do not hold the hash") {
		t.Error("an empty list of matches has a page link, or the overview does not say what no match means")
	}
}

func TestReportWithoutHashSetsHasNoSection(t *testing.T) {
	dir, _ := mustCreate(t, recordstest.NewCase(t), Options{})
	if strings.Contains(read(t, dir, "report.html"), "Hash sets") {
		t.Error("a section without a set")
	}
	for rel := range tree(t, dir) {
		if strings.Contains(rel, "hashes") {
			t.Errorf("%s without a set", rel)
		}
	}
}
