// Package gui shows a case in a window: pages this program serves to one browser window on the same computer. It reads
// the case through records.Reader, Case.Manifest and Case.OpenArtifact, and writes nothing to it. Only what AskWith is given
// writes: the questions and answers of the page Ask.
package gui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/safetext"
)

// policy lets a page load the style sheet, pictures, videos and sound from here, send its form back here and run the one
// script of this program, which can ask only here. Nothing else: no other script, no other address.
var policy = "default-src 'none'; style-src 'self'; img-src 'self'; media-src 'self'; connect-src 'self'; script-src " + scriptHash() + "; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const (
	cookieName  = "minutiae"
	searchLimit = 30 * time.Second // what a text search may take, as in records search
	endLimit    = 30 * time.Second // what the requests still running may take to stop
)

// ErrNotOpened says that the window ended without asking for one page: the browser did not show the case.
var ErrNotOpened = errors.New("the browser ended without opening the case")

//go:embed templates/*.html
var templateFiles embed.FS

//go:embed templates/gui.css
var ownStyle string

var templates = template.Must(present.Templates().Funcs(template.FuncMap{"tab": newTab, "script": script, "anyShown": anyShown, "marked": marked, "px": px}).ParseFS(templateFiles, "templates/*.html"))

// Server serves the pages of one case.
type Server struct {
	c   *evidence.Case
	r   *records.Reader
	log *log.Logger
	mux *http.ServeMux

	host       string // the one address the pages have
	key        string // opens the session, once
	session    string // the cookie of the window
	keyIsTaken atomic.Bool

	checks sync.Map // artifact id to *checked: the files whose bytes were compared with the manifest

	searchLimit time.Duration

	conversations once[[]comms.Conversation]
	mediaFiles    once[mediaList] // every picture, video and sound among the artifacts
	contacts      once[*people]
	allPlaces     once[*places] // the positions of all current records

	asks *asking // nil without a language model

	mu        sync.Mutex
	summary   *summary // the numbers of the first page: nothing changes them while the case is held
	integrity error    // the first integrity failure a page met
}

// New is a server for c, which stays open until Run returns. Nothing but the questions of AskWith may add to it meanwhile. Failures of the server itself go to logTo.
func New(c *evidence.Case, logTo io.Writer) (*Server, error) {
	r, err := records.NewReader(c)
	if err != nil {
		return nil, err
	}
	s := &Server{c: c, r: r, log: log.New(escaped{logTo}, "window: ", 0), mux: http.NewServeMux(), key: secret(), session: secret(), searchLimit: searchLimit, conversations: newOnce[[]comms.Conversation](), mediaFiles: newOnce[mediaList](), contacts: newOnce[*people](), allPlaces: newOnce[*places]()}
	s.mux.HandleFunc("/{$}", s.page(s.overview))
	s.mux.HandleFunc("/records", s.page(s.records, append(listFields, "q", "mode", "untimed")...))
	s.mux.HandleFunc("/record", s.page(s.record, "id"))
	s.mux.HandleFunc("/timeline", s.page(s.timeline, append(listFields, "q", "zone")...))
	s.mux.HandleFunc("/conversations", s.page(s.conversationList, "page"))
	s.mux.HandleFunc("/conversation", s.page(s.conversation, "no", "page"))
	s.mux.HandleFunc("/people", s.page(s.peopleList, "page"))
	s.mux.HandleFunc("/person", s.page(s.person, "no", "address", "list", "page"))
	s.mux.HandleFunc("/graph", s.page(s.graph, "page"))
	s.mux.HandleFunc("/map", s.page(s.mapped, "type", "from", "to", "deleted", "recovered", "runs", "artifact", "untimed", "lat", "lon", "span", "at", "show", "page"))
	s.mux.HandleFunc("/media", s.page(s.media, append(listFields, "untimed")...))
	s.mux.HandleFunc("/files", s.page(s.files, "page"))
	s.mux.HandleFunc("/artifacts", s.page(s.artifacts, "q", "page"))
	s.mux.HandleFunc("/artifact", s.page(s.artifact, "id"))
	s.mux.HandleFunc("/bytes", s.page(s.bytes, "id", "at"))
	s.mux.HandleFunc("/ask", s.askPage)
	s.mux.HandleFunc("/ask/stop", s.askStop)
	s.mux.HandleFunc("/file", s.raw(s.file))
	s.mux.HandleFunc("/heic", s.raw(s.heic))
	s.mux.HandleFunc("/", s.page(func(*http.Request) (view, error) {
		return view{}, failure{http.StatusNotFound, "There is no such page."}
	}))
	s.mux.HandleFunc("/style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = io.WriteString(w, present.Style+ownStyle) // a window that is gone needs no answer
	})
	return s, nil
}

// escaped writes to w what is given to it, with control and hidden characters escaped: an error can hold device text.
type escaped struct{ w io.Writer }

func (e escaped) Write(b []byte) (int, error) {
	if _, err := io.WriteString(e.w, safetext.Multiline(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

func secret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails: it ends the program instead
	return hex.EncodeToString(b)
}

// Run serves the pages on this computer only, at a port the system picks, for as long as window runs. window is given the
// address that opens the session, which works once. The result is that of the window joined with the first integrity
// failure a page met.
func (s *Server) Run(ctx context.Context, window func(ctx context.Context, address string) error) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("window: %w", err)
	}
	s.host = l.Addr().String()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	srv := &http.Server{
		Handler: s, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 64 << 10, ErrorLog: s.log,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	s.asks.begin(ctx)
	served := make(chan error, 1)
	go func() {
		err := srv.Serve(l)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		cancel(err) // a window without its server has nothing to show
		served <- err
	}()
	err = window(ctx, "http://"+s.host+"/open?key="+s.key)
	if err == nil && !s.keyIsTaken.Load() {
		err = ErrNotOpened
	}
	cancel(nil) // ends the requests still running: the case is closed after this
	end, stop := context.WithTimeout(context.WithoutCancel(ctx), endLimit)
	defer stop()
	err = errors.Join(err, srv.Shutdown(end), <-served, s.asks.end())
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.integrity, err)
}

// ServeHTTP answers only the window: a request to the exact address, not sent by a page of another place, that holds the
// cookie the key was exchanged for. Every other program on the computer can reach the port.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", policy)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	site := r.Header.Get("Sec-Fetch-Site")
	switch {
	case r.Host != s.host, site != "" && site != "same-origin" && site != "none":
		http.Error(w, "refused", http.StatusForbidden)
	case r.Method != http.MethodGet && r.Method != http.MethodHead && !s.takes(r):
		http.Error(w, "this window only reads", http.StatusMethodNotAllowed)
	case r.URL.Path == "/open":
		if !same(r.URL.Query().Get("key"), s.key) || !s.keyIsTaken.CompareAndSwap(false, true) {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		//nolint:gosec // no Secure: the address is http on this computer, and nothing leaves it
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	default:
		if c, err := r.Cookie(cookieName); err != nil || !same(c.Value, s.session) {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		s.mux.ServeHTTP(w, r)
	}
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// view is what one page shows: its title, the template of its content and the data of that.
type view struct {
	Title, Name string
	Data        any
	Code        int    // 0 = 200
	Warning     string // what the reader asked for and cannot have; the page is shown with it
	Again       bool   // the page loads itself again, as something is still being made
}

// failure is an answer in words instead of a page.
type failure struct {
	code int
	text string
}

func (f failure) Error() string { return f.text }

// understood refuses an address with a part that would be ignored: one that cannot be read, or a field that the page does
// not have or that is there twice.
func understood(r *http.Request, fields []string) error {
	v, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return failure{http.StatusBadRequest, "The address cannot be read: " + err.Error()}
	}
	for _, k := range slices.Sorted(maps.Keys(v)) {
		switch {
		case !slices.Contains(fields, k):
			return failure{http.StatusBadRequest, fmt.Sprintf("The address has the field %q, which this page does not have.", k)}
		case len(v[k]) > 1:
			return failure{http.StatusBadRequest, fmt.Sprintf("The address has the field %q more than once.", k)}
		}
	}
	return nil
}

// page writes what show returns for an address that holds no other fields than these. A page is made whole before the
// first byte is sent, so half a page is never shown.
func (s *Server) page(show func(*http.Request) (view, error), fields ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var v view
		err := understood(r, fields)
		if err == nil {
			v, err = show(r)
		}
		if err != nil {
			v = s.failed(r, err)
		}
		var b bytes.Buffer
		if err := templates.ExecuteTemplate(&b, "page", struct {
			view
			Case, Path string
		}{v, s.c.Meta.ID, r.URL.Path}); err != nil {
			s.log.Print(err)
			http.Error(w, "the page could not be made: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if v.Again {
			w.Header().Set("Refresh", "2")
		}
		if v.Code != 0 {
			w.WriteHeader(v.Code)
		}
		_, _ = b.WriteTo(w) // a window that is gone needs no answer
	}
}

// failed is the page of an error. It never looks like a page without records.
func (s *Server) failed(r *http.Request, err error) view {
	v := view{Title: "Not shown", Name: "failed", Code: http.StatusInternalServerError, Data: err.Error()}
	var f failure
	switch {
	case errors.As(err, &f):
		v.Code = f.code
	case errors.Is(err, evidence.ErrIntegrity):
		v.Title = "INTEGRITY FAILURE"
		s.damaged(err)
	case r.Context().Err() == nil:
		s.log.Print(err)
	}
	return v
}

// damaged keeps the first integrity failure, which is the result of the window.
func (s *Server) damaged(err error) {
	s.mu.Lock()
	if s.integrity == nil {
		s.integrity = err
	}
	s.mu.Unlock()
	s.log.Print(err)
}

// number is n with the word for what is counted.
func number(n int64, one string) string {
	if n != 1 {
		one += "s"
	}
	return present.Count(n) + " " + one
}

// px is a number of a drawing.
func px(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

type tab struct {
	Path, Label string
	Here        bool
}

func newTab(path, label, here string) tab { return tab{path, label, path == here} }

// marked are the parts of a snippet with the hits marked. A text with a right-to-left script is one part without a mark:
// its order is worked out over the whole of it, and a cut at a hit could show a number the wrong way around.
func marked(x *records.Snippet) []records.Span {
	var whole strings.Builder
	for _, p := range x.Spans {
		whole.WriteString(p.Text)
	}
	if present.HasRightToLeft(whole.String()) {
		return []records.Span{{Text: whole.String()}}
	}
	return x.Spans
}
