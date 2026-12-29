package gui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// askedOf is a model that answers so; ended counts how often it was ended.
type askedOf struct {
	answer func(ctx context.Context, question string) (ask.Exchange, error)
	fail   error
	ended  int
}

func (m *askedOf) start(context.Context) (Asker, func() error, error) {
	return m.answer, func() error { m.ended++; return nil }, m.fail
}

func says(text string, cited ...int64) ask.Exchange {
	return ask.Exchange{Note: ask.Note, File: "ai/7/1.json", Answer: ask.Answer{Text: text, Cited: cited, Supported: true}}
}

// asked runs a window with the model for fn and returns the error of Run.
func asked(t *testing.T, m *askedOf, fn func(b *browser)) error {
	t.Helper()
	s, err := New(recordstest.NewCase(t), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	s.AskWith(m.start)
	return s.Run(context.Background(), func(_ context.Context, address string) error {
		fn(open(t, address))
		return nil
	})
}

var tokenField = regexp.MustCompile(`name="token" value="([0-9a-f]{64})"`)

// until is the page Ask once it holds want.
func (b *browser) until(want string) string {
	b.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		page := b.must("/ask")
		if strings.Contains(page, want) {
			return page
		}
		if time.Now().After(end) {
			b.t.Fatalf("no %q in %s", want, page)
		}
	}
}

func (b *browser) post(path string, change func(*http.Request), fields ...string) (int, string) {
	b.t.Helper()
	v := url.Values{}
	for x := range slices.Chunk(fields, 2) {
		v.Add(x[0], x[len(x)-1])
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.base+path, strings.NewReader(v.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if change != nil {
		change(req)
	}
	return b.do(req)
}

// token waits for the form and is the token in it.
func (b *browser) token() string {
	b.t.Helper()
	return tokenField.FindStringSubmatch(b.until(`<textarea`))[1]
}

func TestAskWithoutAModel(t *testing.T) {
	c := recordstest.NewCase(t)
	before, err := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	err = opened(t, c, func(address string) {
		b := open(t, address)
		if page := b.must("/ask"); !strings.Contains(page, "--model-sha256") || strings.Contains(page, "<form") {
			t.Errorf("%s", page)
		}
		for _, path := range []string{"/ask", "/ask/stop", "/"} {
			if code, _ := b.post(path, nil, "question", "q?"); code != http.StatusMethodNotAllowed {
				t.Errorf("%s: %d", path, code)
			}
		}
	})
	after, readErr := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil || readErr != nil || string(after) != string(before) {
		t.Errorf("%v %v, the audit log changed: %v", err, readErr, string(after) != string(before))
	}
}

func TestAskAnswers(t *testing.T) {
	let := make(chan struct{})
	x := says("Two calls [4], and 9 (not checked) \"see [4]\".", 4)
	x.Answer.Counts = []ask.Count{{N: 2, What: "calls"}}
	x.Answer.Unchecked = []string{"9"}
	x.Records = []ask.CitedRecord{{ID: 4, Type: "call", State: "deleted", Time: "2026-03-01T10:00:00Z", Summary: "Lee", ArtifactID: "art-1"}}
	var got string
	m := &askedOf{answer: func(_ context.Context, q string) (ask.Exchange, error) {
		got = q
		<-let
		return x, nil
	}}
	err := asked(t, m, func(b *browser) {
		code, page := b.post("/ask", nil, "token", b.token(), "question", " who called?\r\n")
		if code != http.StatusOK || !strings.Contains(page, "The model is searching") || strings.Contains(page, "<textarea") {
			t.Errorf("while it runs: %d %s", code, page)
		}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+"/ask", nil)
		res, err := b.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.Header.Get("Refresh") != "2" {
			t.Error("the page does not load itself again")
		}
		close(let)
		page = b.until("Two calls")
		for _, want := range []string{
			"<h3>The model says</h3>", `calls <a href="/record?id=4">[4]</a>, and`, "Counted by Minutiae", "<td>2</td>", "Records cited", "deleted", "2026-03-01T10:00:00Z", `/artifact?id=art-1`,
			"neither counted by Minutiae nor in a cited record: 9", ask.Note, "kept in the case as ai/7/1.json", "who called?", "<textarea", "An answer is a lead",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("no %q in %s", want, page)
			}
		}
		if n := strings.Count(page, `<a href="/record?id=4">`); n != 2 { // the citation and the list, not the quotation
			t.Errorf("%d links to the record", n)
		}
	})
	if err != nil || got != "who called?" || m.ended != 1 {
		t.Errorf("%v, asked %q, ended %d times", err, got, m.ended)
	}
}

func TestAskNeedsTheForm(t *testing.T) {
	n := 0
	m := &askedOf{answer: func(context.Context, string) (ask.Exchange, error) { n++; return says("x"), nil }}
	err := asked(t, m, func(b *browser) {
		token := b.token()
		foreign := func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }
		for name, x := range map[string]struct {
			change func(*http.Request)
			fields []string
			want   int
		}{
			"no token":       {nil, []string{"question", "q?"}, http.StatusForbidden},
			"a wrong token":  {nil, []string{"token", strings.Repeat("0", 64), "question", "q?"}, http.StatusForbidden},
			"two tokens":     {nil, []string{"token", token, "token", token, "question", "q?"}, http.StatusBadRequest},
			"another field":  {nil, []string{"token", token, "question", "q?", "x", "1"}, http.StatusBadRequest},
			"another site":   {foreign, []string{"token", token, "question", "q?"}, http.StatusForbidden},
			"no question":    {nil, []string{"token", token, "question", " "}, http.StatusBadRequest},
			"a long one":     {nil, []string{"token", token, "question", strings.Repeat("é", 2001)}, http.StatusBadRequest},
			"a huge one":     {nil, []string{"token", token, "question", strings.Repeat("a", 1<<20)}, http.StatusRequestEntityTooLarge},
			"by the address": {func(r *http.Request) { r.URL.RawQuery = "question=q&token=" + token }, nil, http.StatusBadRequest},
		} {
			if code, page := b.post("/ask", x.change, x.fields...); code != x.want {
				t.Errorf("%s: %d %s", name, code, page)
			}
		}
		if code, _ := b.get("/ask?question=q&token=" + token); code != http.StatusBadRequest {
			t.Errorf("by a GET: %d", code)
		}
		if code, _ := b.get("/ask/stop"); code != http.StatusMethodNotAllowed {
			t.Errorf("a stop by a GET: %d", code)
		}
		stranger := &browser{t: t, base: b.base}
		if code, _ := stranger.post("/ask", nil, "token", token, "question", "q?"); code != http.StatusForbidden {
			t.Errorf("a stranger: %d", code)
		}
		if code, _ := b.post("/records", nil, "token", token); code != http.StatusMethodNotAllowed {
			t.Errorf("another page: %d", code)
		}
		if _, page := b.post("/ask", nil, "token", token, "question", strings.Repeat("long ", 500)); !strings.Contains(page, "long long") {
			t.Error("the text of a refused question is lost")
		}
	})
	if err != nil || n != 0 {
		t.Errorf("%v, %d questions asked", err, n)
	}
}

func TestOneQuestionAtATimeAndStop(t *testing.T) {
	n := 0
	m := &askedOf{answer: func(ctx context.Context, _ string) (ask.Exchange, error) {
		if n++; n > 1 {
			return says("the second"), nil
		}
		<-ctx.Done()
		return ask.Exchange{}, context.Cause(ctx)
	}}
	err := asked(t, m, func(b *browser) {
		token := b.token()
		b.post("/ask", nil, "token", token, "question", "first?")
		if code, page := b.post("/ask", nil, "token", token, "question", "other words"); code != http.StatusConflict || !strings.Contains(page, "other words</textarea>") || !strings.Contains(page, `<a href="/ask">go to the answer</a>`) {
			t.Errorf("a second question: %d %s", code, page)
		}
		if code, page := b.post("/ask", nil, "token", token, "question", " first?\r\n"); code != http.StatusOK || strings.Contains(page, "<textarea") {
			t.Errorf("sent twice: %d %s", code, page)
		}
		b.post("/ask/stop", nil, "token", token, "no", "7") // of another question
		if page := b.must("/ask"); !strings.Contains(page, "The model is searching") || strings.Count(page, "first?") != 1 {
			t.Errorf("%s", page)
		}
		if code, _ := b.post("/ask/stop", nil, "token", "x", "no", "1"); code != http.StatusForbidden {
			t.Errorf("a stop without the token: %d", code)
		}
		b.post("/ask/stop", nil, "token", token, "no", "1")
		b.until("No answer: <bdi>stopped by the examiner")
		b.post("/ask", nil, "token", token, "question", "second?")
		page := b.until("the second")
		if strings.Index(page, "second?") > strings.Index(page, "first?") {
			t.Error("the newest question is not the first")
		}
	})
	if err != nil {
		t.Error(err)
	}
}

func TestHostileAnswerIsInert(t *testing.T) {
	x := says(hostile+" [1]\nCounted by Minutiae", 1)
	x.Answer.Counts, x.Answer.Limits = []ask.Count{{N: 1, What: hostile}}, []string{hostile}
	x.Records = []ask.CitedRecord{{ID: 1, Type: hostile, State: "live", Summary: hostile, ArtifactID: hostile}}
	m := &askedOf{answer: func(context.Context, string) (ask.Exchange, error) { return x, nil }}
	err := asked(t, m, func(b *browser) {
		b.post("/ask", nil, "token", b.token(), "question", "</textarea>"+hostile)
		page := b.until("Records cited")
		for _, bad := range []string{"<script", "<img", "javascript:alert(1)\">", "\" onmouseover", "\u202e"} {
			if strings.Contains(page, bad) {
				t.Errorf("%q in %s", bad, page)
			}
		}
		_, page = b.post("/ask", nil, "token", b.token(), "question", "</textarea><b>"+strings.Repeat("x", 2000))
		if strings.Contains(page, "<b>") || !strings.Contains(page, "&lt;b&gt;xxx") {
			t.Errorf("%s", page)
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A text that runs from right to left is not cut at its citations: its order is worked out over the whole of it.
func TestRightToLeftAnswerIsWhole(t *testing.T) {
	m := &askedOf{answer: func(context.Context, string) (ask.Exchange, error) { return says("שלום [1] 23", 1), nil }}
	if err := asked(t, m, func(b *browser) {
		b.post("/ask", nil, "token", b.token(), "question", "q?")
		if page := b.until("The model says"); strings.Contains(page, `">[1]</a>`) {
			t.Errorf("%s", page)
		}
	}); err != nil {
		t.Error(err)
	}
}

func TestAModelThatFails(t *testing.T) {
	broken := errors.New("no such model")
	if err := asked(t, &askedOf{fail: broken}, func(b *browser) {
		if page := b.until("no such model"); strings.Contains(page, "<form") {
			t.Error("a question can be asked")
		}
		b.must("/records")
	}); !errors.Is(err, broken) {
		t.Errorf("%v", err)
	}
	for _, end := range []error{errors.New("the server ended"), ask.ErrNotAudited, evidence.ErrIntegrity} {
		m := &askedOf{answer: func(context.Context, string) (ask.Exchange, error) { return ask.Exchange{}, end }}
		if err := asked(t, m, func(b *browser) {
			token := b.token()
			b.post("/ask", nil, "token", token, "question", "q?")
			b.until("No more questions can be asked")
			if code, _ := b.post("/ask", nil, "token", token, "question", "q?"); code != http.StatusConflict {
				t.Errorf("%v: another question: %d", end, code)
			}
		}); !errors.Is(err, end) || strings.Count(err.Error(), end.Error()) != 1 || m.ended != 1 {
			t.Errorf("%v: %v, ended %d times", end, err, m.ended)
		}
	}
	m := &askedOf{answer: func(context.Context, string) (ask.Exchange, error) { return ask.Exchange{}, ask.ErrTime }}
	if err := asked(t, m, func(b *browser) {
		b.post("/ask", nil, "token", b.token(), "question", "q?")
		b.until("<textarea")
	}); err != nil {
		t.Errorf("a question that took too long: %v", err)
	}
}

var errFull = errors.New("the disk is full")

// The window waits for the end of a question and of the start before it lets the case go, and damage found then is told.
func TestCloseEndsTheQuestion(t *testing.T) {
	for name, x := range map[string]struct{ also, want error }{"cancelled": {nil, nil}, "damage": {evidence.ErrIntegrity, evidence.ErrIntegrity}, "not audited": {ask.ErrNotAudited, ask.ErrNotAudited}, "a full disk": {nil, errFull}} {
		done := false
		m := &askedOf{answer: func(ctx context.Context, _ string) (ask.Exchange, error) {
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond)
			done = true
			if x.want == errFull {
				return ask.Exchange{}, errFull
			}
			return ask.Exchange{}, errors.Join(context.Cause(ctx), x.also)
		}}
		err := asked(t, m, func(b *browser) { b.post("/ask", nil, "token", b.token(), "question", "q?") })
		if !done || m.ended != 1 || !errors.Is(err, x.want) {
			t.Errorf("%s: done %v, ended %d times, %v", name, done, m.ended, err)
		}
	}
	s, err := New(recordstest.NewCase(t), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	started := false
	s.AskWith(func(ctx context.Context) (Asker, func() error, error) {
		<-ctx.Done()
		started = true
		return nil, nil, context.Cause(ctx)
	})
	err = s.Run(context.Background(), func(_ context.Context, address string) error {
		if page := open(t, address).must("/ask"); !strings.Contains(page, "being checked") || strings.Contains(page, "<form") {
			t.Errorf("%s", page)
		}
		return nil
	})
	if err != nil || !started {
		t.Errorf("closed during the start: %v, waited %v", err, started)
	}
}

func TestQuestionPages(t *testing.T) {
	m := &askedOf{answer: func(_ context.Context, q string) (ask.Exchange, error) { return says("to " + q), nil }}
	if err := asked(t, m, func(b *browser) {
		token := b.token()
		var want []string
		for i := range questionsOnPage + 1 {
			q := "question-" + string(rune('A'+i))
			b.post("/ask", nil, "token", token, "question", q)
			b.until("to " + q)
			want = append(want, q)
		}
		slices.Reverse(want)
		var got []string
		for _, page := range []string{b.must("/ask"), b.must("/ask?page=2")} {
			for _, x := range regexp.MustCompile(`<h2><bdi>(question-.)`).FindAllStringSubmatch(page, -1) {
				got = append(got, x[1])
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%v", got)
		}
	}); err != nil {
		t.Error(err)
	}
}
