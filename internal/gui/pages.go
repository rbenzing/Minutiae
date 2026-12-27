package gui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
)

const (
	pageSize   = 100    // rows of a list page
	countTo    = 10_000 // a list counts no further: a larger number is "more than"
	maxGroups  = 1000   // record types the first page lists
	maxPartial = 200    // incomplete artifacts, and as many unfinished runs, the first page lists
)

// title is the heading of a record type.
func title(typ string) string { return present.LayoutOf(typ).Title }

// summary is what the first page says of the records.
type summary struct {
	over  records.Overview
	types records.StatsResult
	index records.IndexStatus
}

func (s *Server) sums(ctx context.Context) (*summary, error) {
	s.mu.Lock()
	have := s.summary
	s.mu.Unlock()
	if have != nil {
		return have, nil
	}
	var n summary
	var err error
	if n.over, n.types, err = s.r.OverviewAndTypes(ctx, records.Filter{}, maxGroups); err != nil {
		return nil, err
	}
	if n.index, err = s.r.IndexStatus(ctx); err != nil {
		return nil, err
	}
	slices.SortFunc(n.types.Rows, func(a, b records.StatRow) int { return present.TypeOrder(a.Key, b.Key) })
	s.mu.Lock()
	s.summary = &n
	s.mu.Unlock()
	return &n, nil
}

type typeRow struct {
	Type, Title, First, Last string
	Count                    int64
}

func (s *Server) overview(r *http.Request) (view, error) {
	n, err := s.sums(r.Context())
	if err != nil {
		return view{}, err
	}
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	d := struct {
		Case, Records, Partial []present.Field
		Types                  []typeRow
		More                   bool
		Dir                    string
	}{Dir: s.c.Dir, More: n.types.More}
	m := s.c.Meta
	d.Case = []present.Field{
		{Name: "Case", Value: m.ID},
		{Name: "Examiner", Value: cmp.Or(m.Examiner, present.NoneRecorded)},
		{Name: "Description", Value: cmp.Or(m.Description, present.NoneRecorded)},
		{Name: "Created", Value: m.Created + " with " + m.ToolVersion},
		{Name: "Folder", Value: s.c.Dir},
		{Name: "Artifacts", Value: present.Count(int64(len(man)))},
		{Name: "Last check", Value: lastCheck(s.c.Audit)},
	}
	o := n.over
	d.Records = []present.Field{
		{Name: "Records", Value: present.Count(o.Records)},
		{Name: "Deleted", Value: present.Count(o.Deleted) + " (recovered ones included)"},
		{Name: "Recovered", Value: present.Count(o.Recovered)},
		{Name: "Without a time", Value: present.Count(o.Untimed)},
		{Name: "Older results", Value: present.Count(o.SupersededRecords) + ", replaced by a later run of the same parser and left out of these numbers"},
		{Name: "Text search", Value: "index " + n.index.Kind},
	}
	switch n.index.Kind {
	case string(evidence.IndexCurrent):
	case "unavailable":
		d.Records[len(d.Records)-1].Value += ": the case was made by an older version; run: minutiae case upgrade --case " + s.c.Dir
	default:
		d.Records[len(d.Records)-1].Value += "; build it with: minutiae records reindex --case " + s.c.Dir
	}
	for _, t := range n.types.Rows {
		d.Types = append(d.Types, typeRow{t.Key, title(t.Key), micros(t.TSMin), micros(t.TSMax), t.Count})
	}
	partial := 0
	for _, a := range man {
		if !a.Incomplete {
			continue
		}
		if partial++; partial <= maxPartial {
			d.Partial = append(d.Partial, present.Field{Name: "Artifact " + a.ID, Value: a.Path + "\n" + cmp.Or(a.Error, "incomplete, no reason recorded")})
		}
	}
	if partial > maxPartial {
		d.Partial = append(d.Partial, present.Field{Name: "Artifacts", Value: present.Count(int64(partial-maxPartial)) + " more are incomplete and not listed here; the list of artifacts shows the state of each"})
	}
	for i, g := range o.Gaps {
		if i == maxPartial {
			d.Partial = append(d.Partial, present.Field{Name: "Runs", Value: present.Count(int64(len(o.Gaps)-maxPartial)) + " more did not end properly and are not listed here; minutiae records stats lists all"})
			break
		}
		v := "never concluded"
		if g.Recovered {
			v = "interrupted, closed by a later run"
		}
		if b := len(g.AbsentBatches); b > 0 {
			v += fmt.Sprintf("; %d batch(es) in the audit log are not in the database", b)
		}
		d.Partial = append(d.Partial, present.Field{Name: "Run " + g.IngestID, Value: g.Parser + " " + g.ParserVersion + ": " + v})
	}
	for _, k := range slices.Sorted(maps.Keys(o.Runs)) {
		if k != records.RunComplete {
			d.Partial = append(d.Partial, present.Field{Name: "Runs that ended " + k, Value: present.Count(o.Runs[k])})
		}
	}
	return view{Title: "Overview", Name: "overview", Data: d}, nil
}

// lastCheck is what the audit log says of the last case verify: history, not a check.
func lastCheck(a *evidence.AuditLog) string {
	e, outcome, found := a.LastVerify()
	if !found {
		return "no check is recorded in the audit log"
	}
	return fmt.Sprintf("%s, on %s (entry %d of the audit log)", outcome, e.Time, e.Seq)
}

func micros(us *int64) string {
	if us == nil {
		return "no time"
	}
	return records.Time{T: time.UnixMicro(*us)}.Display()
}

// line is one row of a list.
type line struct {
	ID                               int64
	Time, Kind, Type, State, Summary string
	Hits                             []*records.Snippet
}

// list is a page of rows.
type list struct {
	Form      form
	Lines     []line
	Tiles     []tile
	Count     string
	Next      string
	Later     bool // not the first page
	Notes     []string
	Timeline  bool
	Unplaced  bool
	OtherView string // the address of the other half of the timeline
}

// states are the states of rows by record id, in the words of the page of each record.
func (s *Server) states(ctx context.Context, rows []records.Row) (map[int64]string, error) {
	seen, once := map[int64]string{}, make([]records.Row, 0, len(rows))
	for _, r := range rows {
		if _, dup := seen[r.ID]; !dup {
			seen[r.ID] = ""
			once = append(once, r)
		}
	}
	err := s.r.EachOf(ctx, once, func(f records.Full) error {
		seen[f.ID] = f.State()
		return nil
	})
	return seen, err
}

func when(t *records.Time) string {
	if t == nil {
		return "no time"
	}
	return t.Display()
}

// rejected is the page l with what is wrong with the question, and no rows.
func rejected(name, title string, l list, err error) (view, error) {
	if !refused(err) {
		return view{}, err
	}
	l.Lines, l.Next = nil, ""
	text := err.Error()
	switch {
	case errors.Is(err, records.ErrIndexNotCurrent):
		text += "\nThe text index of this case must be built first: close this window and run minutiae records reindex."
	case errors.Is(err, evidence.ErrNeedsUpgrade):
		text = "This case was made by an older version and has no text index: close this window and run minutiae case upgrade."
	case errors.Is(err, records.ErrSearchTimeout):
		text = "The search did not end within 30 seconds, so nothing is shown. Ask for less, or use minutiae records search."
	case errors.Is(err, records.ErrBadCursor):
		text = "This page of the list is not one of this question. Go to the first page."
	}
	return view{Title: title, Name: name, Data: l, Code: http.StatusBadRequest, Warning: text}, nil
}

func (s *Server) records(r *http.Request) (view, error) {
	const title = "Records"
	q, err := s.ask(r)
	l := list{Form: q.form, Later: q.page.Cursor != ""}
	if err != nil {
		return rejected("records", title, l, err)
	}
	ctx := r.Context()
	if q.filter.Text != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, s.searchLimit, records.ErrSearchTimeout)
		defer cancel()
	}
	v, err := s.found(ctx, title, q, l)
	if err != nil && errors.Is(context.Cause(ctx), records.ErrSearchTimeout) && !errors.Is(err, evidence.ErrIntegrity) {
		err = fmt.Errorf("%w: %w", records.ErrSearchTimeout, err) // whichever read the time ran out in
	}
	if err != nil {
		return rejected("records", title, l, err)
	}
	return v, nil
}

// periodNotes say what a list of records between two times holds.
func periodNotes(q question) []string {
	p := period(q.filter.From, q.filter.To)
	if p == "" {
		return nil
	}
	p += " A local time of unknown zone (~local) counts here as if it were UTC."
	if !q.form.Untimed {
		p += " Records without a time are left out."
	}
	return []string{p}
}

// found is the page of the records q selects.
func (s *Server) found(ctx context.Context, title string, q question, l list) (view, error) {
	l.Notes = append(l.Notes, periodNotes(q)...)
	var rows []records.Row
	hits := map[int64][]*records.Snippet{}
	var cursor string
	if q.filter.Text != nil {
		res, err := s.r.Search(ctx, q.filter, q.page, records.SearchOptions{Snippets: true})
		if err != nil {
			return view{}, err
		}
		for _, h := range res.Hits {
			rows = append(rows, h.Row)
			for _, x := range []*records.Snippet{h.Summary, h.Body} {
				if x != nil && slices.ContainsFunc(x.Spans, func(p records.Span) bool { return p.Match }) {
					hits[h.Row.ID] = append(hits[h.Row.ID], x)
				}
			}
		}
		cursor = res.NextCursor
	} else {
		res, err := s.r.List(ctx, q.filter, q.page)
		if err != nil {
			return view{}, err
		}
		rows, cursor = res.Rows, res.NextCursor
	}
	n, capped, err := s.r.Count(ctx, q.filter, countTo)
	if err != nil {
		return view{}, err
	}
	l.Count, l.Next = counted(n, capped, "record"), q.form.next(cursor)
	states, err := s.states(ctx, rows)
	if err != nil {
		return view{}, err
	}
	for _, x := range rows {
		at := when(x.TS)
		if x.TSEnd != nil {
			at += " to " + x.TSEnd.Display()
		}
		l.Lines = append(l.Lines, line{ID: x.ID, Time: at, Type: x.Type, State: states[x.ID], Summary: x.Summary, Hits: hits[x.ID]})
	}
	return view{Title: title, Name: "records", Data: l}, nil
}

func counted(n int64, capped bool, one string) string {
	if capped {
		return "more than " + number(n, one)
	}
	return number(n, one)
}

func (s *Server) timeline(r *http.Request) (view, error) {
	const title = "Timeline"
	q, err := s.ask(r)
	l := list{Form: q.form, Later: q.page.Cursor != "", Timeline: true}
	switch z := r.URL.Query().Get("zone"); z {
	case "":
	case "unknown":
		l.Unplaced = true
	default:
		err = errors.Join(err, badField{"Zone", strconv.Quote(z) + " is none of the choices"})
	}
	if q.form.Text != "" {
		err = errors.Join(err, badField{"Search", "a timeline is not searched by text; search the records"})
	}
	if l.Unplaced && (q.filter.From != nil || q.filter.To != nil) {
		err = errors.Join(err, badField{"From, To", "a time of unknown zone cannot be compared with these"})
	}
	if err != nil {
		return rejected("records", title, l, err)
	}
	f := q.filter
	f.From, f.To, f.IncludeUntimed = nil, nil, false // the window is on the events, not on the records
	tq := records.TimelineQuery{Records: f, From: q.filter.From, To: q.filter.To, Unplaced: l.Unplaced}
	res, err := s.r.Timeline(r.Context(), tq, q.page)
	if err != nil {
		return rejected("records", title, l, err)
	}
	n, capped, err := s.r.CountEvents(r.Context(), tq, countTo)
	if err != nil {
		return rejected("records", title, l, err)
	}
	out, err := s.r.TimelineCounts(r.Context(), records.TimelineQuery{Records: f}, countTo)
	if err != nil {
		return rejected("records", title, l, err)
	}
	l.Count, l.Next = counted(n, capped, "time"), q.form.next(res.NextCursor)
	first := q.form
	first.values = maps.Clone(first.values)
	first.values.Del("cursor")
	if l.Unplaced {
		l.OtherView = first.with("zone", "")
	} else {
		first.values.Del("from")
		first.values.Del("to")
		l.OtherView = first.with("zone", "unknown")
	}
	if p := period(q.filter.From, q.filter.To); p != "" {
		l.Notes = append(l.Notes, p)
	}
	if out.Untimed > 0 {
		l.Notes = append(l.Notes, counted(out.Untimed, out.UntimedCapped, "record")+" without any time: in the list of records only.")
	}
	if out.Unplaced > 0 && !l.Unplaced {
		l.Notes = append(l.Notes, counted(out.Unplaced, out.UnplacedCapped, "time")+" of unknown zone: not in this list, as their place in it is not known.")
	}
	rows := make([]records.Row, len(res.Events))
	for i, e := range res.Events {
		rows[i] = e.Row
	}
	states, err := s.states(r.Context(), rows)
	if err != nil {
		return rejected("records", title, l, err)
	}
	for _, e := range res.Events {
		at, kind := e.Time.Display(), "time"
		if e.End != nil {
			at += " to " + e.End.Display()
		}
		if e.Named {
			kind = e.Kind
		}
		l.Lines = append(l.Lines, line{ID: e.Row.ID, Time: at, Kind: kind, Type: e.Row.Type, State: states[e.Row.ID], Summary: e.Row.Summary})
	}
	return view{Title: title, Name: "records", Data: l}, nil
}

func (s *Server) record(r *http.Request) (view, error) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		return view{}, failure{http.StatusBadRequest, "The address names no record."}
	}
	full, err := s.r.Get(r.Context(), id)
	if errors.Is(err, records.ErrNotFound) {
		return view{}, failure{http.StatusNotFound, fmt.Sprintf("The case holds no record %d.", id)}
	}
	if err != nil {
		return view{}, err
	}
	bytesOf := ""
	if full.Range != nil {
		bytesOf = bytesAt(full.ArtifactID, full.Range.Offset)
	}
	var files []shown
	if of := filesOf(full.Payload); len(of) > 0 {
		man, err := s.c.Manifest()
		if err != nil {
			return view{}, err
		}
		byID := index(man)
		for _, x := range of {
			files = append(files, s.look(r, x, byID))
		}
	}
	return view{Title: fmt.Sprintf("Record %d", id), Name: "one", Data: struct {
		Item     present.Item
		Title    string
		Artifact string
		Files    []shown
		Bytes    string
	}{present.ItemOf(full), title(full.Type), full.ArtifactID, files, bytesOf}}, nil
}
