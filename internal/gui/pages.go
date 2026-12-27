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
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
)

const (
	pageSize  = 100    // rows of a list page
	countTo   = 10_000 // a list counts no further: a larger number is "more than"
	maxGroups = 1000   // record types the first page lists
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
	if n.index.Kind != string(evidence.IndexCurrent) {
		d.Records[len(d.Records)-1].Value += "; build it with: minutiae records reindex --case " + s.c.Dir
	}
	for _, t := range n.types.Rows {
		d.Types = append(d.Types, typeRow{t.Key, title(t.Key), micros(t.TSMin), micros(t.TSMax), t.Count})
	}
	for _, a := range man {
		if a.Incomplete {
			d.Partial = append(d.Partial, present.Field{Name: "Artifact " + a.ID, Value: a.Path + "\n" + cmp.Or(a.Error, "incomplete, no reason recorded")})
		}
	}
	for _, g := range o.Gaps {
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
	case errors.Is(err, records.ErrBadCursor):
		text = "This page of the list is not one of this question. Go to the first page."
	}
	return view{Title: title, Name: name, Data: l, Code: http.StatusBadRequest, Warning: text}, nil
}

func (s *Server) records(r *http.Request) (view, error) {
	const title = "Records"
	q, err := ask(r)
	l := list{Form: q.form, Later: q.page.Cursor != ""}
	if err != nil {
		return rejected("records", title, l, err)
	}
	ctx, cancel := context.WithTimeoutCause(r.Context(), searchLimit, records.ErrSearchTimeout)
	defer cancel()
	var rows []records.Row
	hits := map[int64][]*records.Snippet{}
	var cursor string
	if q.filter.Text != nil {
		res, err := s.r.Search(ctx, q.filter, q.page, records.SearchOptions{Snippets: true})
		if err != nil {
			return rejected("records", title, l, err)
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
			return rejected("records", title, l, err)
		}
		rows, cursor = res.Rows, res.NextCursor
	}
	n, capped, err := s.r.Count(ctx, q.filter, countTo)
	if err != nil {
		return rejected("records", title, l, err)
	}
	l.Count, l.Next = counted(n, capped, "record"), q.form.next(cursor)
	states, err := s.states(ctx, rows)
	if err != nil {
		return rejected("records", title, l, err)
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
	q, err := ask(r)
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
	return view{Title: fmt.Sprintf("Record %d", id), Name: "one", Data: struct {
		Item     present.Item
		Title    string
		Artifact string
	}{present.ItemOf(full), title(full.Type), full.ArtifactID}}, nil
}

type artifactList struct {
	Text, Count, Prev, Next string
	Artifacts               []evidence.ManifestRecord
}

func (s *Server) artifacts(r *http.Request) (view, error) {
	v := r.URL.Query()
	no := 1
	if p := v.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			return view{}, failure{http.StatusBadRequest, "The address names no page of the list."}
		}
		no = n
	}
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	d := artifactList{Text: v.Get("q")}
	if want := strings.ToLower(d.Text); want != "" {
		man = slices.DeleteFunc(man, func(a evidence.ManifestRecord) bool {
			return !strings.Contains(strings.ToLower(a.Path+"\n"+a.ID+"\n"+a.SHA256+"\n"+a.MD5+"\n"+a.Source.RemotePath), want)
		})
	}
	d.Count = number(int64(len(man)), "artifact")
	pages := max(1, (len(man)+pageSize-1)/pageSize)
	if no > pages {
		return view{}, failure{http.StatusNotFound, fmt.Sprintf("The list has %d page(s).", pages)}
	}
	f := form{Path: r.URL.Path, values: v}
	if no > 1 {
		d.Prev = f.with("page", strconv.Itoa(no-1))
	}
	if no < pages {
		d.Next = f.with("page", strconv.Itoa(no+1))
	}
	d.Artifacts = man[(no-1)*pageSize : min(no*pageSize, len(man))]
	return view{Title: "Artifacts", Name: "artifacts", Data: d}, nil
}

func (s *Server) artifact(r *http.Request) (view, error) {
	id := r.URL.Query().Get("id")
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	is := func(a evidence.ManifestRecord) bool { return a.ID == id }
	i := slices.IndexFunc(man, is)
	if i < 0 {
		return view{}, failure{http.StatusNotFound, "The case holds no artifact with this id."}
	}
	if slices.IndexFunc(man[i+1:], is) >= 0 {
		return view{}, fmt.Errorf("%w: artifact id %q is in the manifest more than once", evidence.ErrIntegrity, id)
	}
	a := man[i]
	parent := ""
	if d := a.Source.Derived; d != nil {
		parent = d.ParentID
	}
	return view{Title: "Artifact", Name: "artifact", Data: struct {
		ID, Parent string
		Incomplete bool
		Error      string
		Fields     []present.Field
	}{id, parent, a.Incomplete, cmp.Or(a.Error, "no reason recorded"), artifactFields(a)}}, nil
}

// artifactFields are the lines of the manifest for one artifact, without those that say nothing.
func artifactFields(a evidence.ManifestRecord) []present.Field {
	s := a.Source
	out := []present.Field{
		{Name: "id", Value: a.ID},
		{Name: "path in the case", Value: a.Path},
		{Name: "bytes", Value: present.Count(a.Size)},
		{Name: "sha256", Value: a.SHA256},
		{Name: "md5", Value: a.MD5},
		{Name: "kind", Value: s.Kind},
		{Name: "device", Value: s.DeviceID},
		{Name: "path on the device", Value: s.RemotePath},
		{Name: "changed on the device", Value: s.RemoteMTime},
		{Name: "partition", Value: s.Partition},
		{Name: "imported from", Value: s.OriginalPath},
		{Name: "started", Value: a.Started},
		{Name: "finished", Value: a.Finished},
	}
	if s.Segments > 0 {
		out = append(out, present.Field{Name: "segment", Value: fmt.Sprintf("%d of %d", s.Segment, s.Segments)})
	}
	if d := s.Derived; d != nil {
		out = append(out, present.Field{Name: "made from artifact", Value: d.ParentID}, present.Field{Name: "path in the image", Value: d.FSPath})
		if d.FSType != "" {
			out = append(out, present.Field{Name: "file system", Value: fmt.Sprintf("%s, partition %d", d.FSType, d.Partition)})
		}
		for _, k := range slices.Sorted(maps.Keys(d.Times)) {
			out = append(out, present.Field{Name: "time: " + k, Value: d.Times[k]})
		}
		if x := d.Recovery; x != nil {
			out = append(out, present.Field{Name: "recovered", Value: recoveredText(x)})
		}
		if d.Snapshot != nil {
			out = append(out, present.Field{Name: "snapshot", Value: "read from a snapshot, not from the live files"})
		}
		if d.Encrypted {
			out = append(out, present.Field{Name: "encrypted", Value: "yes"})
		}
		if d.ParentIncomplete {
			out = append(out, present.Field{Name: "source", Value: "the artifact it was made from is incomplete"})
		}
		if d.AcquisitionGaps != nil {
			out = append(out, present.Field{Name: "gaps", Value: "it holds, or may hold, bytes the acquisition could not read (the manifest has the ranges)"})
		}
		if d.Decryption != nil {
			out = append(out, present.Field{Name: "decrypted", Value: decryptedText(d.Decryption)})
		}
	}
	return slices.DeleteFunc(out, func(f present.Field) bool { return f.Value == "" })
}

func recoveredText(x *evidence.Recovery) string {
	out := x.Class + ", method " + x.Method
	if x.Confidence != nil {
		out += fmt.Sprintf(", confidence %d of 100", *x.Confidence)
	}
	return strings.Join(append([]string{out}, x.Basis...), "\n")
}

func decryptedText(x *evidence.Decryption) string {
	out := "a decrypted copy (" + x.Scheme + "); the encrypted original stays in the case"
	if x.FailedPages > 0 {
		out += "\n" + number(x.FailedPages, "page") + " failed the check and hold zeros here: their content is not known"
	}
	return out
}
