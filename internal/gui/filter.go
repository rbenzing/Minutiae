package gui

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
)

// choice is one value of a field with a fixed set of them.
type choice struct {
	Value, Label string
	On           bool
}

// form is what the reader asked for, as the fields of the page show it again.
type form struct {
	Path                     string // the page it belongs to
	Text                     string
	Mode, Deleted, Recovered []choice
	Runs, Order, Types       []choice
	From, To, Artifact       string
	Untimed                  bool
	values                   url.Values
}

var (
	modes  = []choice{{Value: "words", Label: "words"}, {Value: "substring", Label: "any part of the text"}}
	tris   = []choice{{Value: "any", Label: "with the others"}, {Value: "only", Label: "only these"}, {Value: "none", Label: "without these"}}
	runs   = []choice{{Value: "current", Label: "current results"}, {Value: "all", Label: "older results too"}}
	orders = []choice{{Value: "oldest", Label: "oldest first"}, {Value: "newest", Label: "newest first"}}
)

// listFields are the fields that both lists have.
var listFields = []string{"type", "from", "to", "deleted", "recovered", "runs", "order", "artifact", "cursor"}

// badField is a value the form does not know: the page says which, and shows no records.
type badField struct{ field, text string }

func (e badField) Error() string { return e.field + ": " + e.text }

// pick is the chosen value of a field, its first when nothing is asked for.
func pick(v url.Values, key, field string, from []choice) (string, []choice, error) {
	out := slices.Clone(from)
	got := cmp.Or(v.Get(key), from[0].Value)
	i := slices.IndexFunc(out, func(c choice) bool { return c.Value == got })
	if i < 0 {
		return "", out, badField{field, fmt.Sprintf("%q is none of the choices", got)}
	}
	out[i].On = true
	return got, out, nil
}

// moment reads a date, a date with a time, or an RFC 3339 time. What names no zone is UTC, as the form says. A date alone
// is its first moment, or as the end of a period the first moment after it: the day is in the period.
func moment(s, field string, end bool) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return &t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", time.DateTime, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t, nil
		}
	}
	return nil, badField{field, fmt.Sprintf("%q is no time; write 2026-03-01, 2026-03-01 12:30 or 2026-03-01T12:30:00+01:00", s)}
}

// period says which times from and to select, "" when both are nil.
func period(from, to *time.Time) string {
	at := func(t *time.Time) string { return t.UTC().Format(time.RFC3339) }
	switch {
	case from != nil && to != nil:
		return "From " + at(from) + " until before " + at(to) + "."
	case from != nil:
		return "From " + at(from) + "."
	case to != nil:
		return "Until before " + at(to) + "."
	}
	return ""
}

// question is what a list page was asked.
type question struct {
	form   form
	filter records.Filter
	page   records.Page
}

// ask reads the fields of a list page. Every bad value is reported, and the form is filled whatever is wrong.
func (s *Server) ask(r *http.Request) (question, error) {
	v := r.URL.Query()
	q := question{form: form{
		Path: r.URL.Path, Text: v.Get("q"), From: v.Get("from"), To: v.Get("to"), Artifact: v.Get("artifact"), values: v,
	}, page: records.Page{Limit: pageSize, Cursor: v.Get("cursor")}}
	var errs [9]error
	var mode, deleted, recovered, run, order string
	mode, q.form.Mode, errs[0] = pick(v, "mode", "Search", modes)
	deleted, q.form.Deleted, errs[1] = pick(v, "deleted", "Deleted", tris)
	recovered, q.form.Recovered, errs[2] = pick(v, "recovered", "Recovered", tris)
	run, q.form.Runs, errs[3] = pick(v, "runs", "Runs", runs)
	order, q.form.Order, errs[4] = pick(v, "order", "Order", orders)
	q.filter.From, errs[5] = moment(q.form.From, "From", false)
	q.filter.To, errs[6] = moment(q.form.To, "To", true)
	switch u := v.Get("untimed"); u {
	case "":
	case "yes":
		q.form.Untimed, q.filter.IncludeUntimed = true, true
	default:
		errs[7] = badField{"Records without a time", fmt.Sprintf("%q is not yes", u)}
	}
	typ := v.Get("type")
	q.form.Types = types(typ)
	if typ != "" {
		q.filter.Types = []string{typ}
	}
	if a := strings.TrimSpace(q.form.Artifact); a != "" {
		man, err := s.c.Manifest()
		if err != nil {
			return q, err
		}
		if !slices.ContainsFunc(man, func(m evidence.ManifestRecord) bool { return m.ID == a }) {
			errs[8] = badField{"Artifact", fmt.Sprintf("the case holds no artifact with the id %q", a)}
		}
		q.filter.ArtifactIDs = []string{a}
	}
	tri := map[string]records.Tri{"any": records.Any, "only": records.Only, "none": records.None}
	q.filter.Deleted, q.filter.Recovered = tri[deleted], tri[recovered]
	q.filter.IncludeSuperseded = run == "all"
	q.page.Desc = order == "newest"
	if err := errors.Join(errs[:]...); err != nil {
		return q, err
	}
	if q.form.Text != "" {
		t, err := records.CompileQuery(q.form.Text, records.TextOptions{Substring: mode == "substring"})
		if err != nil {
			return q, badField{"Search", err.Error()}
		}
		q.filter.Text = t
	}
	return q, nil
}

// types are the record types to choose from, with the one asked for even when this build does not know it.
func types(on string) []choice {
	out := []choice{{Value: "", Label: "every type", On: on == ""}}
	for _, t := range records.Types() {
		out = append(out, choice{t.Name, title(t.Name), t.Name == on})
	}
	if !slices.ContainsFunc(out, func(c choice) bool { return c.On }) {
		out = append(out, choice{on, on, true})
	}
	return out
}

// next is the address of the page that starts at cursor, "" when there is none.
func (f form) next(cursor string) string {
	if cursor == "" {
		return ""
	}
	return f.with("cursor", cursor)
}

// First is the address of the first page.
func (f form) First() string { return f.with("cursor", "") }

func (f form) with(key, value string) string { return f.changed(key, value) }

// changed is the address of f with these fields changed, given as names and values; an empty value leaves the field out.
func (f form) changed(pairs ...string) string {
	v := url.Values{}
	for k, x := range f.values {
		if len(x) > 0 && x[0] != "" {
			v.Set(k, x[0])
		}
	}
	for ; len(pairs) >= 2; pairs = pairs[2:] {
		v.Del(pairs[0])
		if pairs[1] != "" {
			v.Set(pairs[0], pairs[1])
		}
	}
	if len(v) == 0 {
		return f.Path
	}
	return f.Path + "?" + v.Encode()
}

// refused says whether err is about what was asked, not about the case: the reader can change it.
func refused(err error) bool {
	if errors.Is(err, evidence.ErrIntegrity) {
		return false
	}
	var b badField
	return errors.As(err, &b) || errors.Is(err, evidence.ErrNeedsUpgrade) || errors.Is(err, records.ErrInvalidFilter) || errors.Is(err, records.ErrInvalidQuery) ||
		errors.Is(err, records.ErrNotIndexable) || errors.Is(err, records.ErrIndexNotCurrent) || errors.Is(err, records.ErrSearchTimeout) ||
		errors.Is(err, records.ErrBadCursor)
}
