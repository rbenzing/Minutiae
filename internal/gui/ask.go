package gui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
)

const (
	questionsOnPage = 20
	maxAskBody      = 64 << 10 // a question of the greatest length, escaped, is well below
)

var errStopped = errors.New("stopped by the examiner")

// Asker answers a question about the case. What it returns was stored and audited before.
type Asker func(ctx context.Context, question string) (ask.Exchange, error)

// asking is the language model of a window and what it was asked. One question runs at a time.
type asking struct {
	s     *Server
	start func(ctx context.Context) (Asker, func() error, error)
	token string // stands in the forms of this window only
	work  sync.WaitGroup

	mu      sync.Mutex
	ctx     context.Context //nolint:containedctx // that of Run: a question outlives the request that asked it
	closed  bool            // nothing may begin any more
	answer  Asker           // nil until the model is ready
	stop    func() error
	failed  error // why no more can be asked
	list    []*inquiry
	running *inquiry // the last of list, or nil
	cancel  context.CancelCauseFunc
}

type inquiry struct {
	text string
	no   int // counted from 1, in the form that stops it
	at   time.Time
	got  ask.Exchange
	err  error
}

// AskWith lets the window ask a language model. start makes it ready, in the background of Run; the function it returns ends
// the model and is called once, after the last question. To be called before Run.
func (s *Server) AskWith(start func(ctx context.Context) (Asker, func() error, error)) {
	s.asks = &asking{s: s, start: start, token: secret()}
}

func (a *asking) begin(ctx context.Context) {
	if a == nil {
		return
	}
	a.ctx = ctx
	a.work.Go(func() {
		answer, stop, err := a.start(ctx)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.answer, a.stop = answer, stop
		if err != nil {
			a.give(err)
		}
	})
}

// give ends the asking for err. What only says that the window was closed is no failure.
func (a *asking) give(err error) {
	if a.ctx.Err() != nil && errors.Is(err, context.Cause(a.ctx)) && !errors.Is(err, evidence.ErrIntegrity) && !errors.Is(err, ask.ErrNotAudited) {
		return
	}
	a.failed = err
	if errors.Is(err, evidence.ErrIntegrity) {
		a.s.damaged(err)
		return
	}
	a.s.log.Print(err)
}

// end waits for the question that runs, whose context has ended, ends the model and tells what failed.
func (a *asking) end() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.work.Wait()
	err := a.failed
	if errors.Is(err, evidence.ErrIntegrity) { // the server has it as the result of the window
		err = nil
	}
	if a.stop != nil {
		err = errors.Join(err, a.stop())
	}
	return err
}

// ask begins a question, or says why not.
func (a *asking) ask(text string) error {
	text = strings.TrimSpace(text)
	if err := ask.CheckQuestion(text); err != nil {
		return failure{http.StatusBadRequest, "The question was not asked: " + err.Error() + "."}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.closed || a.failed != nil:
		return failure{http.StatusConflict, "The question was not asked: no more can be asked in this window."}
	case a.answer == nil:
		return failure{http.StatusConflict, "The question was not asked: the model is not ready."}
	case a.running != nil && a.running.text == text: // sent twice
		return nil
	case a.running != nil:
		return failure{http.StatusConflict, "The question was not asked: another one is running. Ask it again when that one has ended."}
	}
	q := &inquiry{text: text, no: len(a.list) + 1, at: time.Now().UTC()}
	ctx, cancel := context.WithCancelCause(a.ctx)
	a.list, a.running, a.cancel = append(a.list, q), q, cancel
	a.work.Go(func() {
		defer cancel(nil)
		got, err := a.answer(ctx, q.text)
		a.mu.Lock()
		defer a.mu.Unlock()
		q.got, q.err, a.running = got, err, nil
		stopped := errors.Is(context.Cause(ctx), errStopped) && !errors.Is(err, evidence.ErrIntegrity) && !errors.Is(err, ask.ErrNotAudited)
		switch {
		case err == nil, ask.EndsOnlyTheQuestion(err):
		case stopped:
			q.err = errStopped
		default:
			a.give(err)
		}
	})
	return nil
}

// stopQuestion stops question no if it still runs: the button may be pressed on an old page.
func (a *asking) stopQuestion(no string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running != nil && strconv.Itoa(a.running.no) == no {
		a.cancel(errStopped)
	}
}

// takes tells whether r may change something: only a question or its stop may, and only with a model.
func (s *Server) takes(r *http.Request) bool {
	return s.asks != nil && r.Method == http.MethodPost && (r.URL.Path == "/ask" || r.URL.Path == "/ask/stop")
}

// posted are the fields of a form of this window, which its token proves.
func (s *Server) posted(w http.ResponseWriter, r *http.Request, fields ...string) (url.Values, error) {
	if err := understood(r, nil); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAskBody))
	if err != nil {
		return nil, failure{http.StatusRequestEntityTooLarge, "The form was not taken: " + err.Error() + "."}
	}
	v, err := url.ParseQuery(string(b))
	if err != nil {
		return nil, failure{http.StatusBadRequest, "The form cannot be read: " + err.Error()}
	}
	for k, x := range v {
		if len(x) != 1 || k != "token" && !slices.Contains(fields, k) {
			return nil, failure{http.StatusBadRequest, "The form does not have the fields of this page."}
		}
	}
	if !same(v.Get("token"), s.asks.token) {
		return nil, failure{http.StatusForbidden, "The form is not one of this window. Open the page Ask again."}
	}
	return v, nil
}

func (s *Server) askPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.page(s.asked, "page")(w, r)
		return
	}
	v, err := s.posted(w, r, "question")
	if err == nil {
		if err = s.asks.ask(v.Get("question")); err == nil {
			http.Redirect(w, r, "/ask", http.StatusSeeOther)
			return
		}
	}
	s.page(func(r *http.Request) (view, error) {
		var f failure
		if v == nil || !errors.As(err, &f) {
			return view{}, err
		}
		out, err := s.asked(r) // the page with what was typed, which stands still until it is sent again
		if err != nil {
			return view{}, err
		}
		d := out.Data.(askData)
		d.Text, d.Form = v.Get("question"), true
		out.Data, out.Again, out.Code, out.Warning = d, false, f.code, f.text
		return out, nil
	})(w, r)
}

func (s *Server) askStop(w http.ResponseWriter, r *http.Request) {
	var err error = failure{http.StatusMethodNotAllowed, "A question is stopped with the button of the page Ask."}
	if r.Method == http.MethodPost {
		var v url.Values
		if v, err = s.posted(w, r, "no"); err == nil {
			s.asks.stopQuestion(v.Get("no"))
		}
	}
	if err != nil {
		s.page(func(*http.Request) (view, error) { return view{}, err })(w, r)
		return
	}
	http.Redirect(w, r, "/ask", http.StatusSeeOther)
}

// askData is the page Ask.
type askData struct {
	Off, Starting, Form bool
	Token, Text         string
	Ended               string // why no more can be asked
	Running             *answered
	Answers             []answered
	Part                part
}

// answered is a question with what came of it.
type answered struct {
	No                            int
	Question, Asked, Failed, File string
	Note                          string // goes with every answer
	Said                          []ask.Part
	Warnings                      []string
	Counts                        []ask.Count
	Records                       []ask.CitedRecord
}

func answeredOf(q *inquiry) answered {
	out := answered{No: q.no, Question: q.text, Asked: q.at.Format("2006-01-02 15:04:05") + " UTC"}
	if q.err != nil {
		out.Failed = q.err.Error()
		return out
	}
	a := q.got.Answer
	out.Note, out.File, out.Said, out.Warnings, out.Counts, out.Records = q.got.Note, q.got.File, a.Parts(), a.Warnings(), a.Counts, q.got.Records
	if present.HasRightToLeft(a.Text) { // its order is worked out over the whole of it; the list below leads to the records
		out.Said = []ask.Part{{Text: a.Text}}
	}
	return out
}

func (s *Server) asked(r *http.Request) (view, error) {
	v := view{Title: "Ask", Name: "ask"}
	a := s.asks
	if a == nil {
		v.Data = askData{Off: true}
		return v, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d := askData{Token: a.token, Starting: a.answer == nil && a.failed == nil}
	done := a.list
	if a.running != nil {
		x := answeredOf(a.running)
		d.Running, done = &x, done[:len(done)-1]
	}
	if a.failed != nil {
		d.Ended = a.failed.Error()
	}
	v.Again = d.Starting || d.Running != nil
	d.Form = !v.Again && a.failed == nil
	var err error
	if d.Part, err = pageOf(r, len(done), questionsOnPage); err != nil {
		return view{}, err
	}
	for i := d.Part.From; i < d.Part.To; i++ {
		d.Answers = append(d.Answers, answeredOf(done[len(done)-1-i]))
	}
	v.Data = d
	return v, nil
}
