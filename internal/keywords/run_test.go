package keywords_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/keywords"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

var (
	ctx    = context.Background()
	parser = records.Parser{Name: "test-parser", Version: "1"}
)

// note is a note record of artifact art with the given summary.
func note(art, summary string) records.Record {
	return records.Record{Type: "note", ArtifactID: art, Summary: summary, Payload: recordstest.ValidPayload("note")}
}

// textCase ingests one note per summary into one artifact and returns the case and the artifact id.
func textCase(t *testing.T, summaries ...string) (*evidence.Case, string) {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16))
	recs := make([]records.Record, len(summaries))
	for i, s := range summaries {
		recs[i] = note(art.ID, s)
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	return c, art.ID
}

func list(t *testing.T, text string, substring bool) keywords.List {
	t.Helper()
	l, err := keywords.ParseList("list.txt", strings.NewReader(text), substring)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func run(t *testing.T, c *evidence.Case, f records.Filter, l keywords.List, perTerm int) (keywords.Result, error) {
	t.Helper()
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	return keywords.Run(ctx, r, f, l, perTerm)
}

func mustRun(t *testing.T, c *evidence.Case, f records.Filter, l keywords.List, perTerm int) keywords.Result {
	t.Helper()
	res, err := run(t, c, f, l, perTerm)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func ids(hs []keywords.Hit) []int64 {
	out := make([]int64, len(hs))
	for i, h := range hs {
		out[i] = h.ID
	}
	return out
}

func TestRunCountsAndListsEachTerm(t *testing.T) {
	c, _ := textCase(t, "red apple", "green apple", "red car")
	res := mustRun(t, c, records.Filter{}, list(t, "apple\nred\nblue\n", false), keywords.MaxListed)
	if len(res.Terms) != 3 || res.WithHits != 2 {
		t.Fatalf("result %+v", res)
	}
	want := []struct {
		text  string
		count int64
		ids   []int64
	}{{"apple", 2, []int64{1, 2}}, {"red", 2, []int64{1, 3}}, {"blue", 0, []int64{}}}
	for i, w := range want {
		tr := res.Terms[i]
		if tr.Text != w.text || tr.Line != i+1 || tr.Count != w.count || tr.Listed != w.count || tr.More != 0 || tr.NotLiveListed != 0 {
			t.Errorf("term %d: %+v", i, tr)
		}
		if got := ids(tr.Hits); len(got) != len(w.ids) || (len(got) > 0 && (got[0] != w.ids[0] || got[1] != w.ids[1])) {
			t.Errorf("term %q hits %v, want %v", w.text, got, w.ids)
		}
		for _, h := range tr.Hits {
			if h.Type != "note" || h.State != "live" || h.Summary == "" {
				t.Errorf("hit %+v", h)
			}
		}
	}
}

func TestRunNotLiveIsStateNotLive(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16))
	gone := note(art.ID, "secret plan")
	gone.Deleted = true
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{note(art.ID, "secret one"), gone})
	tr := mustRun(t, c, records.Filter{}, list(t, "secret", false), 10).Terms[0]
	if tr.Count != 2 || tr.NotLiveListed != 1 {
		t.Fatalf("term %+v", tr)
	}
	if tr.Hits[0].State != "live" || !strings.Contains(tr.Hits[1].State, "deleted") {
		t.Fatalf("states %q, %q", tr.Hits[0].State, tr.Hits[1].State)
	}
}

func TestRunCountsPastTheListing(t *testing.T) {
	c, _ := textCase(t, "x one", "x two", "x three", "x four", "x five")
	tr := mustRun(t, c, records.Filter{}, list(t, "x", false), 2).Terms[0]
	if tr.Count != 5 || tr.Listed != 2 || tr.More != 3 || len(tr.Hits) != 2 || tr.Hits[0].ID != 1 || tr.Hits[1].ID != 2 {
		t.Fatalf("term %+v", tr)
	}
}

func TestRunCountsOnlyReadsNoRecord(t *testing.T) {
	c, _ := textCase(t, "x one", "x two")
	res := mustRun(t, c, records.Filter{}, list(t, "x", false), 0)
	tr := res.Terms[0]
	if tr.Count != 2 || tr.Listed != 0 || tr.More != 2 || tr.Hits != nil || res.WithHits != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestRunRecordHittingSeveralTermsIsListedUnderEach(t *testing.T) {
	c, _ := textCase(t, "red apple")
	res := mustRun(t, c, records.Filter{}, list(t, "red\napple", false), 10)
	for _, tr := range res.Terms {
		if tr.Count != 1 || len(tr.Hits) != 1 || tr.Hits[0].ID != 1 {
			t.Fatalf("term %+v", tr)
		}
	}
}

func TestRunTermsAreLiteral(t *testing.T) {
	c, _ := textCase(t, `near "x" a:b`, "xylophone")
	res := mustRun(t, c, records.Filter{}, list(t, "NEAR\n\"x\"\na:b\nx*\n", false), 10)
	for i, want := range []int64{1, 1, 1, 1} {
		if res.Terms[i].Count != want || res.Terms[i].Hits[0].ID != 1 {
			t.Errorf("term %q: %+v", res.Terms[i].Text, res.Terms[i])
		}
	}
}

func TestRunSubstringMode(t *testing.T) {
	c, _ := textCase(t, "apple", "pear")
	tr := mustRun(t, c, records.Filter{}, list(t, "pple", true), 10).Terms[0]
	if tr.Count != 1 || tr.Hits[0].ID != 1 {
		t.Fatalf("term %+v", tr)
	}
}

func TestRunHonoursTheFilter(t *testing.T) {
	c := recordstest.NewCase(t)
	a := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16))
	b := recordstest.AddArtifact(t, c, "b.db", make([]byte, 1<<15))
	recordstest.Ingest(t, c, parser, []string{a.ID, b.ID}, []records.Record{note(a.ID, "word"), note(b.ID, "word")})
	tr := mustRun(t, c, records.Filter{ArtifactIDs: []string{b.ID}}, list(t, "word", false), 10).Terms[0]
	if tr.Count != 1 || tr.Hits[0].ID != 2 {
		t.Fatalf("term %+v", tr)
	}
}

func TestRunRefusesPerTermOutOfRange(t *testing.T) {
	c, _ := textCase(t, "x")
	for _, n := range []int{-1, keywords.MaxListed + 1} {
		if _, err := run(t, c, records.Filter{}, list(t, "x", false), n); !errors.Is(err, records.ErrInvalidPage) {
			t.Errorf("perTerm %d: %v", n, err)
		}
	}
}

func TestRunNeedsACurrentIndex(t *testing.T) {
	c, _ := textCase(t, "x")
	recordstest.SetFTSNormVersion(t, c.Dir, "building")
	if _, err := run(t, c, records.Filter{}, list(t, "x", false), 10); !errors.Is(err, records.ErrIndexNotCurrent) {
		t.Fatalf("err %v", err)
	}
}
