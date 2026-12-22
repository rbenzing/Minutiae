package report

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"path"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// The templates hold no script and no outside reference, and print a value only through the functions below or the
// escaping of html/template.
//
//go:embed templates/*.html
var templateFiles embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{
	"text":  safetext.Document, // a value in a title, which holds no markup
	"runs":  runs,              // every other value that can come from a device, through the template "value"
	"json":  jsonParts,
	"count": count,
}).ParseFS(templateFiles, "templates/*.html"))

// jsonPart is a piece of a stored payload.
type jsonPart struct {
	Text string
	Own  bool // the inside of a string with right-to-left text: it is a text of its own, so it cannot move what is around it
}

// jsonParts cuts a payload at its strings with right-to-left text. Joined, the pieces are the payload; a payload that is no
// JSON is cut too, at what looks like a string.
func jsonParts(s string) []jsonPart {
	var out []jsonPart
	from, open := 0, -1 // s[:from] is in out; open is where the inside of the open string starts
	inside := func(end int) {
		if strings.ContainsFunc(s[open:end], rightToLeft) {
			out = append(out, jsonPart{Text: s[from:open]}, jsonPart{Text: s[open:end], Own: true})
			from = end
		}
	}
	for i := 0; i < len(s); i++ {
		switch {
		case open < 0 && s[i] == '"':
			open = i + 1
		case open >= 0 && s[i] == '\\':
			i++
		case open >= 0 && s[i] == '"':
			inside(i)
			open = -1
		}
	}
	if open >= 0 {
		inside(len(s))
	}
	return append(out, jsonPart{Text: s[from:]})
}

// perPage is how many entries one page holds.
const perPage = 1000

// page is what the head and the foot of a page print.
type page struct {
	Title, Report, Case string
	Root                string // the way back to the report folder: "" or "../"
	What                string // "records", "artifacts", ...
	From, To, Total     int64
	Prev, Next          string // file names in the same folder, "" at the ends
	Cols                []string
	Note                string // a line under the heading; "" for none
	Term                string // the keyword the page lists the hits of; "" on other pages
}

// pages writes a run of entries as numbered pages of perPage entries.
type pages struct {
	f     *folder
	stem  string // folder and name without the number, such as records/message
	entry string // the template of one entry
	head  page
	out   *outFile
	name  string // the open page, from the report folder
	n     int64
}

func newPages(f *folder, stem, entry string, head page) *pages {
	head.Root = "../"
	return &pages{f: f, stem: stem, entry: entry, head: head}
}

func pageName(stem string, no int64) string { return fmt.Sprintf("%s-%04d.html", stem, no) }

// current is the open page, from the report folder.
func (p *pages) current() string { return p.name }

// first is the page the overview links to.
func (p *pages) first() string { return pageName(p.stem, 1) }

func (p *pages) add(v any) error {
	if p.n >= p.head.Total {
		return fmt.Errorf("%s: more than the %d counted before", p.head.Title, p.head.Total)
	}
	if p.n%perPage == 0 {
		if err := p.turn(); err != nil {
			return err
		}
	}
	p.n++
	p.out.cut()
	return templates.ExecuteTemplate(p.out, p.entry, v)
}

// turn ends the open page and starts the next.
func (p *pages) turn() error {
	if err := p.end(); err != nil {
		return err
	}
	no := p.n/perPage + 1
	p.name = pageName(p.stem, no)
	out, err := p.f.create(p.name)
	if err != nil {
		return err
	}
	p.out = out
	h := &p.head // the foot of the page prints the same links
	h.From, h.To, h.Prev, h.Next = p.n+1, min(p.n+perPage, h.Total), "", ""
	if no > 1 {
		h.Prev = path.Base(pageName(p.stem, no-1))
	}
	if h.To < h.Total {
		h.Next = path.Base(pageName(p.stem, no+1))
	}
	return templates.ExecuteTemplate(out, "head", *h)
}

func (p *pages) end() error {
	if p.out == nil {
		return nil
	}
	out := p.out
	p.out = nil
	out.cut()
	return errors.Join(templates.ExecuteTemplate(out, "foot", p.head), out.Close())
}

// Close ends the last page. Fewer entries than were counted is an error: a report never says a number it does not show.
func (p *pages) Close() error {
	err := p.end()
	if err == nil && p.n != p.head.Total {
		err = fmt.Errorf("%s: %d written, %d counted before", p.head.Title, p.n, p.head.Total)
	}
	return err
}

// count prints n with thousands separators.
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
