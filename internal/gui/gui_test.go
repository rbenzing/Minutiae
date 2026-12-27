package gui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

const hostile = "</td></article><script>alert(1)</script><img src=x onerror=alert(1)><a href=\"javascript:alert(1)\">x</a>\" onmouseover=\"x\u202egpj.exe"

var parser = records.Parser{Name: "test-parser", Version: "1"}

// opened runs a server for c and calls fn with its address as the window would get it. It returns the error of Run.
func opened(t *testing.T, c *evidence.Case, fn func(address string)) error {
	t.Helper()
	s, err := New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return s.Run(context.Background(), func(_ context.Context, address string) error {
		fn(address)
		return nil
	})
}

type browser struct {
	t    *testing.T
	http http.Client
	base string
}

// open is a browser that has followed the address of the window.
func open(t *testing.T, address string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, http: http.Client{Jar: jar, Timeout: time.Minute}}
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	b.base = u.Scheme + "://" + u.Host
	if code, page := b.get(strings.TrimPrefix(address, b.base)); code != http.StatusOK || !strings.Contains(page, "RECCASE") {
		t.Fatalf("the first page: %d %s", code, page)
	}
	return b
}

func (b *browser) get(path string) (int, string) {
	b.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.do(req)
}

func (b *browser) do(req *http.Request) (int, string) {
	b.t.Helper()
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	for k, want := range map[string]string{
		"Content-Security-Policy": policy, "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
	} {
		if got := res.Header.Get(k); got != want {
			b.t.Errorf("%s: %s is %q", req.URL, k, got)
		}
	}
	return res.StatusCode, string(body)
}

// must is the page at path, which must answer.
func (b *browser) must(path string) string {
	b.t.Helper()
	code, page := b.get(path)
	if code != http.StatusOK {
		b.t.Fatalf("%s: %d %s", path, code, page)
	}
	return page
}

func note(art, summary string, at time.Time) records.Record {
	r := records.Record{Type: "note", ArtifactID: art, Summary: summary, Payload: map[string]any{}}
	if !at.IsZero() {
		r.Time = &records.Time{T: at}
	}
	return r
}

var recordLink = regexp.MustCompile(`href="/record\?id=(\d+)"`)

// fieldValue is what a field of the form holds: exactly what was typed.
var fieldValue = regexp.MustCompile(` value="[^"]*"`)

func listed(page string) []int {
	var out []int
	for _, m := range recordLink.FindAllStringSubmatch(page, -1) {
		n, _ := strconv.Atoi(m[1])
		out = append(out, n)
	}
	return out
}

// Only the window that was opened with the key reads the case: not another program, not a page of another site, and not
// one who saw the key after it was used.
func TestOnlyTheWindowReadsTheCase(t *testing.T) {
	c := recordstest.NewCase(t)
	err := opened(t, c, func(address string) {
		b := open(t, address)
		stranger := &browser{t: t, base: b.base}
		for _, path := range []string{"/", "/records", "/record?id=1", "/timeline", "/artifacts", "/artifact?id=x", "/style.css", "/nothing", "/open", "/open?key=", strings.TrimPrefix(address, b.base)} {
			if code, page := stranger.get(path); code != http.StatusForbidden || strings.Contains(page, "RECCASE") {
				t.Errorf("a stranger at %s: %d %s", path, code, page)
			}
		}
		ask := func(name string, change func(*http.Request), want int) {
			t.Helper()
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			change(req)
			if code, page := b.do(req); code != want || strings.Contains(page, "RECCASE") {
				t.Errorf("%s: %d %s", name, code, page)
			}
		}
		ask("another host name", func(r *http.Request) { r.Host = "localhost:" + r.URL.Port() }, http.StatusForbidden)
		ask("a name that leads here", func(r *http.Request) { r.Host = "evil.example:" + r.URL.Port() }, http.StatusForbidden)
		ask("another site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden)
		ask("another port", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, http.StatusForbidden)
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodPatch} {
			ask(m, func(r *http.Request) { r.Method = m }, http.StatusMethodNotAllowed)
		}
		if code, _ := b.get("/nothing"); code != http.StatusNotFound {
			t.Errorf("a page that is not there: %d", code)
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// Looking at a case changes no file of it.
func TestLookingChangesNothing(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{note(art.ID, "one", time.Unix(1e9, 0))})
	state := func() map[string]string {
		out := map[string]string{}
		for _, name := range []string{"audit.jsonl", "manifest.jsonl", "artifacts.db", "case.json"} {
			b, err := os.ReadFile(filepath.Join(c.Dir, name))
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(b)
		}
		return out
	}
	before := state()
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for _, p := range []string{"/records?q=one", "/record?id=1", "/timeline", "/artifacts", "/artifact?id=" + art.ID} {
			b.must(p)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, was := range before {
		if state()[name] != was {
			t.Errorf("%s changed", name)
		}
	}
}

// Every selected record is on exactly one page of the list, whatever the number of pages, and the number shown is true.
func TestRecordsPages(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	recs := make([]records.Record, 0, 250)
	for i := range 250 {
		recs = append(recs, note(art.ID, fmt.Sprintf("note %d", i), time.Unix(int64(1e9+i/3), 0)))
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	next := regexp.MustCompile(`<a rel="next" href="([^"]+)"`)
	for _, start := range []string{"/records", "/records?order=newest", "/records?q=note", "/timeline"} {
		err := opened(t, c, func(address string) {
			b := open(t, address)
			var got []int
			pages := 0
			for path := start; path != ""; pages++ {
				page := b.must(path)
				got = append(got, listed(page)...)
				if pages == 0 && start != "/timeline" && !strings.Contains(page, "250 records") {
					t.Errorf("%s does not show the number of records", start)
				}
				path = ""
				if m := next.FindStringSubmatch(page); m != nil {
					path = strings.ReplaceAll(m[1], "&amp;", "&")
				}
			}
			slices.Sort(got)
			if pages != 3 || len(got) != 250 || got[0] != 1 || got[249] != 250 || len(slices.Compact(got)) != 250 {
				t.Errorf("%s: %d pages, %d records", start, pages, len(got))
			}
		})
		if err != nil {
			t.Error(err)
		}
	}
}

// Each field of the form selects what it says, keeps its value on the page, and a value it does not know is refused with
// the name of the field, never ignored.
func TestFilters(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	other := recordstest.AddArtifact(t, c, "b.db", make([]byte, 65))
	day := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	gone := note(art.ID, "charlie", day.AddDate(0, 0, 2))
	gone.Deleted = true
	plain := records.Record{Type: "message", ArtifactID: other.ID, Summary: "delta", Payload: recordstest.ValidPayload("message")}
	recordstest.Ingest(t, c, parser, []string{art.ID, other.ID}, []records.Record{
		note(art.ID, "alpha", day), note(art.ID, "bravo", day.AddDate(0, 0, 1)), gone, plain,
	})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for query, want := range map[string][]int{
			"":                                    {1, 2, 3, 4},
			"type=note":                           {1, 2, 3},
			"type=message":                        {4},
			"q=bravo":                             {2},
			"q=rav&mode=substring":                {2},
			"q=rav":                               nil,
			"deleted=only":                        {3},
			"deleted=none":                        {1, 2, 4},
			"recovered=only":                      nil,
			"from=2026-03-02":                     {2, 3},
			"from=2026-03-02&untimed=yes":         {2, 3, 4},
			"to=2026-03-02":                       {1},
			"from=2026-03-01+12:00&to=2026-03-03": {1, 2},
			"from=2026-03-01T13:00:00%2B01:00":    {1, 2, 3},
			"artifact=" + other.ID:                {4},
			"runs=all":                            {1, 2, 3, 4},
		} {
			got := listed(b.must("/records?" + query))
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", query, got, want)
			}
		}
		for query, name := range map[string]string{
			"deleted=maybe": "Deleted", "recovered=x": "Recovered", "from=yesterday": "From", "to=2026-13-01": "To", "order=up": "Order",
			"runs=x": "Runs", "mode=x": "Search", "untimed=x": "time", "q=%22open": "Search", "cursor=x": "page", "q=ab&mode=substring": "Search",
		} {
			code, page := b.get("/records?" + query)
			if code != http.StatusBadRequest || !strings.Contains(page, `class="warn"`) || !strings.Contains(page, name) || len(listed(page)) > 0 {
				t.Errorf("%s: %d %s", query, code, page)
			}
		}
		page := b.must("/records?q=%22al%22+OR+alpha&type=note&from=2026-03-01")
		for _, want := range []string{`value="&#34;al&#34; OR alpha"`, `<option value="note" selected>`, `value="2026-03-01"`} {
			if !strings.Contains(page, want) {
				t.Errorf("the form does not keep %s:\n%s", want, page)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A list says of every record what qualifies it, in the words of the record's own page, and one record page holds the
// whole stored data and its source.
func TestStatesAndRecordPage(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	part := recordstest.AddIncompleteArtifact(t, c, "part.db", []byte("cut"))
	snap := note(art.ID, "from the past", time.Unix(1e9, 0))
	snap.Payload = map[string]any{"snapshot": map[string]any{"id": 1}, "secret_field": "kept value"}
	recordstest.Ingest(t, c, parser, []string{art.ID, part.ID}, []records.Record{note(art.ID, "plain", time.Unix(1e9, 0)), snap, note(part.ID, "partial", time.Time{})})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for _, path := range []string{"/records", "/timeline"} {
			page := b.must(path)
			for _, want := range []string{"[<bdi>live</bdi>]", "[<bdi>from a snapshot</bdi>]"} {
				if strings.Count(page, want) != 1 {
					t.Errorf("%s: %q is there %d times", path, want, strings.Count(page, want))
				}
			}
		}
		if page := b.must("/timeline"); !strings.Contains(page, "1 record without any time") {
			t.Error("the timeline does not say what it leaves out")
		}
		page := b.must("/record?id=2")
		for _, want := range []string{"from a snapshot", "kept value", art.SHA256, "test-parser", `href="/artifact?id=` + art.ID} {
			if !strings.Contains(page, want) {
				t.Errorf("the record page has no %q", want)
			}
		}
		for path, want := range map[string]int{"/record?id=99": 404, "/record?id=x": 400, "/record": 400, "/artifact?id=zz": 404, "/artifacts?page=0": 400, "/artifacts?page=9": 404} {
			if code, _ := b.get(path); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
		if page := b.must("/"); !strings.Contains(page, "integrity was not checked") || !strings.Contains(page, part.ID) {
			t.Error("the first page does not say what is not checked or not complete")
		}
		if page := b.must("/artifacts?q=PART"); !strings.Contains(page, part.ID) || strings.Contains(page, art.ID) || !strings.Contains(page, "incomplete") {
			t.Error("the list of artifacts")
		}
		if page := b.must("/artifact?id=" + part.ID); !strings.Contains(page, part.SHA256) || !strings.Contains(page, "acquisition cut off") {
			t.Error("the artifact page")
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// Text of a device and of the address is text on every page.
func TestHostileTextIsInert(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	r := note(art.ID, hostile, time.Unix(1e9, 0))
	r.Body, r.SourcePath, r.Payload = hostile, hostile, map[string]any{"k": hostile}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{r})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		q := url.QueryEscape(hostile)
		for _, path := range []string{"/", "/records", "/records?q=alert", "/records?q=" + q, "/records?type=" + q, "/records?artifact=" + q, "/records?from=" + q, "/record?id=1", "/record?id=" + q, "/timeline", "/timeline?type=" + q, "/artifacts?q=" + q, "/artifact?id=" + q} {
			_, page := b.get(path)
			for _, bad := range []string{"<script", "<img", `href="javascript`, `" onmouseover="`} {
				if strings.Contains(page, bad) {
					t.Errorf("%s holds %q:\n%s", path, bad, page)
				}
			}
			if strings.Contains(fieldValue.ReplaceAllString(page, ""), "\u202e") {
				t.Errorf("%s holds a hidden character outside a field:\n%s", path, page)
			}
		}
		_, page := b.get("/records?artifact=" + q)
		if !strings.Contains(page, "x\u202egpj.exe\"") { // a field holds what was typed, or asking again would ask something else
			t.Error("the field does not keep what was typed")
		}
		if page := b.must("/records?q=alert"); !strings.Contains(page, "<mark>") {
			t.Error("a hit is not marked")
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// What cannot be read is an error on the page, never an empty list, and an integrity failure is the result of the window.
func TestAFailedReadIsNoEmptyList(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 64))
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{note(art.ID, "one", time.Unix(1e9, 0))})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		b.must("/records")
		f, err := os.OpenFile(filepath.Join(c.Dir, "audit.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("no json\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/records", "/record?id=1", "/timeline"} {
			code, page := b.get(path)
			if code != http.StatusInternalServerError || !strings.Contains(page, "INTEGRITY") || strings.Contains(page, "No record") {
				t.Errorf("%s: %d %s", path, code, page)
			}
		}
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// The end of the window ends the server and every request still running; an error of the window is the result.
func TestRunEnds(t *testing.T) {
	c := recordstest.NewCase(t)
	var address string
	if err := opened(t, c, func(a string) { address = a }); !errors.Is(err, ErrNotOpened) {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := client.Do(req); err == nil {
		_ = res.Body.Close()
		t.Error("the server still answers")
	}
	s, err := New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("no window")
	if err := s.Run(context.Background(), func(context.Context, string) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("Run: %v", err)
	}
}
