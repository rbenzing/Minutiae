// Package ask answers a question about a case with a language model. The model only chooses among a few searches, all of
// them read-only and bounded, and words the answer; this package counts, and checks what the answer cites.
package ask

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/safetext"
)

const (
	maxResult  = 8 << 10 // bytes of a result: several must fit into what the model can take
	maxListed  = 50
	listed     = 10 // without a limit
	maxText    = 300
	maxOneText = 2000
	maxName    = 80
	maxParties = 6
	timeForm   = "2006-01-02T15:04:05Z"
)

// Count is a number this package counted, and of what.
type Count struct {
	What string `json:"what"`
	N    int64  `json:"n"`
}

// Result is what a tool gives the model, and what is known of it here.
type Result struct {
	JSON       []byte
	Given      []int64 // the records the model was shown
	Counts     []Count
	Zero       bool   // nothing matches, and that is certain
	Cut        bool   // more matches than are shown
	Incomplete bool   // the case or its index does not allow a full search
	Err        string // the tool did not run; JSON tells the model
	cause      error  // behind Err
}

// Tools are the searches of one case. They are not for use by several goroutines at once.
type Tools struct {
	r     *records.Reader
	comms *comms.Summary
	cards []party // of the contact cards, nil until they are read
	gaps  *string // what is not whole about the case, "" when nothing
}

// NewTools gives the tools of the case r reads. The case must not change while they are used.
func NewTools(r *records.Reader) *Tools { return &Tools{r: r} }

// errArguments is a mistake of the model, told to it.
var errArguments = errors.New("wrong arguments")

func wrong(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errArguments, fmt.Sprintf(format, a...))
}

// List describes the tools to the model.
func (t *Tools) List() []llm.Tool {
	var types []string
	for _, x := range records.Types() {
		types = append(types, x.Name)
	}
	names, _ := json.Marshal(types)
	filter := `"text":{"type":"string","description":"words the record must hold"},` +
		`"types":{"type":"array","items":{"type":"string","enum":` + string(names) + `}},` +
		`"person":{"type":"string","description":"a name in whole words, a number or an address"},` +
		`"direction":{"type":"string","enum":["in","out","unknown"],"description":"in: received by the device, with a person: from them; out: sent or dialled by it, with a person: to them"},` +
		`"from":{"type":"string","description":"first day, YYYY-MM-DD, or a time"},` +
		`"to":{"type":"string","description":"last day, YYYY-MM-DD, or last time; it is included"},` +
		`"state":{"type":"string","enum":["live","deleted","recovered"]}`
	limit := `"limit":{"type":"integer","minimum":1,"maximum":` + strconv.Itoa(maxListed) + `}`
	tool := func(name, description, properties string) llm.Tool {
		return llm.Tool{Name: name, Description: description, Parameters: json.RawMessage(`{"type":"object","properties":{` + properties + `},"additionalProperties":false}`)}
	}
	return []llm.Tool{
		tool("search_records", "Find records and read them, oldest first. total is the exact number that match.", filter+`,"newest_first":{"type":"boolean"},`+limit),
		tool("count_records", "Count records exactly, in all or by group. For calls it also gives the total and the longest duration.", filter+`,"by":{"type":"string","enum":["type","person","direction","day"]}`),
		tool("get_record", "Read one record with a longer text and its stored fields.", `"id":{"type":"integer"}`),
		tool("list_people", "List the addresses of the case with their names, exact numbers of messages and calls, first and last time. Busiest first. only_in_conversation counts messages of a conversation they are in that name them neither as sender nor as recipient.", `"person":{"type":"string"},`+limit),
	}
}

// Run runs a tool. What goes wrong is in the result, since the model must be told; only the end of ctx is not.
func (t *Tools) Run(ctx context.Context, name string, args json.RawMessage) Result {
	var res Result
	var err error
	switch name {
	case "search_records":
		res, err = t.search(ctx, args)
	case "count_records":
		res, err = t.count(ctx, args)
	case "get_record":
		res, err = t.get(ctx, args)
	case "list_people":
		res, err = t.listPeople(ctx, args)
	default:
		err = wrong("there is no tool %s", quoted(name))
	}
	if err == nil {
		return res
	}
	bad := errors.Is(err, errArguments) || errors.Is(err, records.ErrInvalidQuery) || errors.Is(err, records.ErrNotIndexable)
	res = Result{Err: short(err.Error(), 400), Incomplete: !bad, cause: err}
	res.JSON, _ = json.Marshal(object{"error": res.Err})
	return res
}

type arguments struct {
	Text      string   `json:"text"`
	Types     []string `json:"types"`
	Person    string   `json:"person"`
	Direction string   `json:"direction"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	State     string   `json:"state"`
}

// strict reads arguments and refuses what it does not know: a filter that is ignored would give a wrong answer.
func strict(raw json.RawMessage, into any) error {
	if t := bytes.TrimSpace(raw); len(t) == 0 || t[0] != '{' {
		return wrong("they must be a JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return wrong("%v", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return wrong("more than one object")
	}
	return nil
}

func limitOf(n *int) (int, error) {
	if n == nil {
		return listed, nil
	}
	if *n < 1 || *n > maxListed {
		return 0, wrong("limit must be 1 to %d", maxListed)
	}
	return *n, nil
}

// moment reads a day or a time. The end of a period belongs to it: all of that day, second or smaller part.
func moment(s string, end bool) (*time.Time, error) {
	if s == "" {
		return nil, nil //nolint:nilnil // no bound was asked for
	}
	if d, err := time.Parse(time.DateOnly, s); err == nil {
		if end {
			d = d.AddDate(0, 0, 1)
		}
		return &d, nil
	}
	d, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, wrong("%s is neither a day as 2026-03-31 nor a time as 2026-03-31T18:00:00Z", quoted(s))
	}
	if end {
		last := time.Second
		if _, fraction, ok := strings.Cut(s, "."); ok {
			for _, r := range fraction {
				if r < '0' || r > '9' || last <= time.Microsecond { // the records know no smaller part
					break
				}
				last /= 10
			}
		}
		d = d.Add(last)
	}
	return &d, nil
}

// selection is a checked set of arguments.
type selection struct {
	f         records.Filter
	from, to  *time.Time
	direction string
	live      bool
	who       *person
	what      string // in words, for the examiner
}

func (t *Tools) selected(ctx context.Context, a arguments) (*selection, error) {
	s := &selection{direction: a.Direction}
	var words []string
	for _, name := range a.Types {
		if _, ok := records.LookupType(name); !ok {
			return nil, wrong("there is no type %s", quoted(name))
		}
	}
	s.f.Types = a.Types
	if len(a.Types) > 0 {
		words = append(words, strings.Join(a.Types, " or "))
	} else {
		words = append(words, "records")
	}
	var err error
	if s.from, err = moment(a.From, false); err != nil {
		return nil, err
	}
	if s.to, err = moment(a.To, true); err != nil {
		return nil, err
	}
	if s.from != nil && s.to != nil && !s.from.Before(*s.to) {
		return nil, wrong("the period ends before it begins")
	}
	for _, x := range []struct{ name, value string }{{"from", a.From}, {"to", a.To}, {"direction", a.Direction}, {"state", a.State}} {
		if x.value != "" {
			words = append(words, x.name+" "+x.value)
		}
	}
	switch a.Direction {
	case "", "in", "out", "unknown":
	default:
		return nil, wrong("direction must be in, out or unknown")
	}
	switch a.State {
	case "":
	case "live":
		s.live = true
	case "deleted":
		s.f.Deleted = records.Only
	case "recovered":
		s.f.Recovered = records.Only
	default:
		return nil, wrong("state must be live, deleted or recovered")
	}
	if strings.TrimSpace(a.Text) != "" {
		if s.f.Text, err = records.CompileQuery(a.Text, records.TextOptions{}); err != nil {
			return nil, err
		}
		words = append(words, "text "+quoted(a.Text))
	}
	if strings.TrimSpace(a.Person) != "" {
		if s.who, err = t.find(ctx, a.Person); err != nil {
			return nil, err
		}
		words = append(words, "person "+quoted(a.Person)+s.who.only(a.Person))
	}
	s.what = strings.Join(words, ", ")
	return s, nil
}

// unknownZone is how far a local time can be from UTC.
const unknownZone = 14 * time.Hour

// walked is what a walk counted. What is not known of a record is never taken for a no: such a record is left out and told.
type walked struct {
	total int64
	// of the total
	notLive, zoneless int64
	apart             map[string]int64 // by the address of the person meant
	// in the total where no direction was asked for, else left out
	bystander int64
	// left out
	undirected, unnamed, untimed, unplaced int64
}

// match is whether a record fits a condition.
type match int

const (
	no match = iota
	yes
	unknown
)

func (s *selection) directed(x facts) match {
	switch {
	case s.direction == "" || x.direction == s.direction:
		return yes
	case x.direction == "unknown":
		return unknown
	}
	return no
}

func (s *selection) timed(at *records.Time) match {
	if s.from == nil && s.to == nil {
		return yes
	}
	if at == nil {
		return unknown
	}
	within := func(more time.Duration) bool {
		return (s.from == nil || !at.T.Before(s.from.Add(-more))) && (s.to == nil || at.T.Before(s.to.Add(more)))
	}
	switch {
	case within(0):
		return yes
	case at.Basis == records.BasisLocalUnknown && within(unknownZone):
		return unknown
	}
	return no
}

// walk calls fn for every record of the selection, in the order of time, those without one at their place in the list.
func (t *Tools) walk(ctx context.Context, s *selection, fn func(records.Full, facts)) (walked, error) {
	w := walked{apart: map[string]int64{}}
	f := s.f
	f.IncludeUntimed = true
	if s.from != nil {
		from := s.from.Add(-unknownZone)
		f.From = &from
	}
	if s.to != nil {
		to := s.to.Add(unknownZone)
		f.To = &to
	}
	err := t.r.EachFull(ctx, f, func(r records.Full) error {
		x, err := factsOf(r)
		if err != nil {
			return err
		}
		if s.live && r.State() != "live" {
			return nil
		}
		who := meant{match: yes}
		if s.who != nil {
			who = s.who.in(x, s.direction)
		}
		direction, when := s.directed(x), s.timed(r.TS)
		if who.match == no || direction == no || when == no {
			if who.bystander && direction == yes && when == yes {
				w.bystander++
			}
			return nil
		}
		switch {
		case direction == unknown:
			w.undirected++
			return nil
		case who.match == unknown:
			w.unnamed++
			return nil
		case when == unknown && r.TS == nil:
			w.untimed++
			return nil
		case when == unknown:
			w.unplaced++
			return nil
		}
		w.total++
		if r.State() != "live" {
			w.notLive++
		}
		if r.TS != nil && r.TS.Basis == records.BasisLocalUnknown {
			w.zoneless++
		}
		if who.bystander {
			w.bystander++
		}
		for _, a := range who.addresses {
			w.apart[a]++
		}
		fn(r, x)
		return nil
	})
	return w, err
}

// said puts into out what the model must know of a walk, and into res what the examiner must.
func (w walked) said(s *selection, out object, res *Result) {
	out["total"], out["not_live"] = w.total, w.notLive
	res.Zero = w.total == 0 && w.undirected+w.unnamed+w.untimed+w.unplaced == 0
	counts := []Count{{s.what, w.total}}
	also := func(name, what string, n int64) {
		if n > 0 {
			out[name] = n
			counts = append(counts, Count{what, n})
		}
	}
	if w.notLive > 0 {
		counts = append(counts, Count{"of these, not live but deleted or recovered", w.notLive})
	}
	also("zone_unknown", "of these, with a local time whose zone is not known", w.zoneless)
	if s.who != nil {
		if s.direction == "" {
			also("only_in_conversation", "of these, the person is only in the conversation, neither sender nor recipient", w.bystander)
		}
		for i, a := range s.who.list {
			if i == maxParties {
				out["person_is_more"] = len(s.who.list) - i
				counts = append(counts, Count{"further addresses that fit the person, not listed here", int64(len(s.who.list) - i)})
				break
			}
			out.push("person_is", object{"address": short(a.Address, maxName), "name": nameOf(a), "count": w.apart[a.Address]})
			if len(s.who.list) > 1 {
				counts = append(counts, Count{"of these, " + strings.TrimSpace(short(a.Address, maxName)+" "+nameOf(a)), w.apart[a.Address]})
			}
		}
		if w.total == 0 {
			s.who.nobody(out, res)
		}
	}
	counts, res.Counts = append(counts, res.Counts...), nil
	also("left_out_direction_unknown", "left out: the direction is not known", w.undirected)
	also("left_out_people_unknown", "left out: who it was is not known", w.unnamed)
	also("left_out_without_time", "left out: without a time", w.untimed)
	also("left_out_zone_unknown", "left out: near the period, but the time is local and its zone is not known", w.unplaced)
	if s.who != nil && s.direction != "" {
		also("left_out_only_in_conversation", "left out: the person is only in the conversation, somebody else wrote or received it", w.bystander)
	}
	res.Counts = counts
}

// finish closes a result: it says when the case is not whole and writes the JSON.
func (t *Tools) finish(ctx context.Context, res *Result, out object) error {
	if t.gaps == nil {
		o, err := t.r.Overview(ctx, records.Filter{})
		if err != nil {
			return err
		}
		gaps := ""
		unfinished := int64(len(o.Gaps))
		for outcome, n := range o.Runs {
			if outcome != records.RunComplete {
				unfinished += n
			}
		}
		if unfinished > 0 {
			gaps = "some data of this case was not read to its end, so records can be missing"
		}
		t.gaps = &gaps
	}
	if *t.gaps != "" {
		res.Incomplete, res.Zero = true, false
		out["incomplete"] = *t.gaps
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	res.JSON = b
	return nil
}

func (t *Tools) search(ctx context.Context, raw json.RawMessage) (Result, error) {
	var a struct {
		arguments
		Newest bool `json:"newest_first"`
		Limit  *int `json:"limit"`
	}
	if err := strict(raw, &a); err != nil {
		return Result{}, err
	}
	limit, err := limitOf(a.Limit)
	if err != nil {
		return Result{}, err
	}
	s, err := t.selected(ctx, a.arguments)
	if err != nil {
		return Result{}, err
	}
	var keep []recordJSON
	w, err := t.walk(ctx, s, func(r records.Full, x facts) {
		if a.Newest && r.TS == nil {
			return // what has no time is not the newest
		}
		if len(keep) == limit {
			if !a.Newest {
				return
			}
			keep = slices.Delete(keep, 0, 1)
		}
		keep = append(keep, viewOf(r, x, maxText))
	})
	if err != nil {
		return Result{}, err
	}
	if a.Newest {
		slices.Reverse(keep)
	}
	var res Result
	out := object{}
	w.said(s, out, &res)
	for _, r := range keep {
		if !out.push("records", r) {
			break
		}
		res.Given = append(res.Given, r.ID)
	}
	out["shown"] = len(res.Given)
	res.Cut = int64(len(res.Given)) < w.total
	err = t.finish(ctx, &res, out)
	return res, err
}

type group struct {
	Key   string `json:"key"`
	Name  string `json:"name,omitempty"`
	Count int64  `json:"count"`
}

func (t *Tools) count(ctx context.Context, raw json.RawMessage) (Result, error) {
	var a struct {
		arguments
		By string `json:"by"`
	}
	if err := strict(raw, &a); err != nil {
		return Result{}, err
	}
	keys, ok := map[string]func(records.Full, facts) []party{
		"":     func(records.Full, facts) []party { return nil },
		"type": func(r records.Full, _ facts) []party { return []party{{address: r.Type}} },
		"person": func(r records.Full, x facts) []party {
			if r.Type == "contact" { // a card says who somebody is, not that there was contact
				return nil
			}
			return slices.DeleteFunc(slices.Clone(x.parties), func(p party) bool { return p.address == "" || p.role == "" })
		},
		"direction": func(_ records.Full, x facts) []party { return []party{{address: cmp.Or(x.direction, "none")}} },
		"day": func(r records.Full, _ facts) []party {
			if r.TS == nil {
				return []party{{address: "no time"}}
			}
			key := r.TS.T.UTC().Format(time.DateOnly)
			if r.TS.Basis == records.BasisLocalUnknown {
				key += " local, zone unknown"
			}
			return []party{{address: key}}
		},
	}[a.By]
	if !ok {
		return Result{}, wrong("by must be type, person, direction or day")
	}
	s, err := t.selected(ctx, a.arguments)
	if err != nil {
		return Result{}, err
	}
	groups := map[string]*group{}
	var calls, noDuration, longestID int64
	var seconds, longest float64
	w, err := t.walk(ctx, s, func(r records.Full, x facts) {
		for _, k := range keys(r, x) {
			g := groups[k.address]
			if g == nil {
				g = &group{Key: k.address}
				groups[k.address] = g
			}
			g.Name = cmp.Or(g.Name, k.name)
			g.Count++
		}
		if r.Type != "call" {
			return
		}
		calls++
		if x.seconds == nil {
			noDuration++
			return
		}
		seconds += *x.seconds
		if longestID == 0 || *x.seconds > longest {
			longest, longestID = *x.seconds, r.ID
		}
	})
	if err != nil {
		return Result{}, err
	}
	var res Result
	out := object{}
	if longestID != 0 {
		out["call_seconds"], out["longest_call_seconds"], out["longest_call_id"] = seconds, longest, longestID
		res.Given = []int64{longestID}
		if calls > 1 {
			res.Counts = append(res.Counts, Count{"seconds of these calls together", int64(seconds)}, Count{"seconds of the longest, record " + strconv.FormatInt(longestID, 10), int64(longest)})
		}
	}
	if noDuration > 0 {
		out["calls_without_duration"] = noDuration
	}
	w.said(s, out, &res)
	if a.By != "" {
		order := make([]*group, 0, len(groups))
		for _, g := range groups {
			order = append(order, g)
		}
		slices.SortFunc(order, func(x, y *group) int {
			if a.By == "day" {
				return cmp.Compare(x.Key, y.Key)
			}
			return cmp.Or(cmp.Compare(y.Count, x.Count), cmp.Compare(x.Key, y.Key))
		})
		shown := 0
		for _, g := range order[:min(maxListed, len(order))] {
			if !out.push("groups", group{short(g.Key, maxName), short(g.Name, maxName), g.Count}) {
				break
			}
			res.Counts = append(res.Counts, Count{s.what + ", " + a.By + " " + strings.TrimSpace(short(g.Key, maxName)+" "+short(g.Name, maxName)), g.Count})
			shown++
		}
		if shown < len(order) {
			out["groups_not_shown"] = len(order) - shown
			res.Cut = true
		}
		if a.By == "person" {
			out["note"] = "a record with several people counts for each of them; contact cards and those who are only in the conversation count for none"
		}
	}
	err = t.finish(ctx, &res, out)
	return res, err
}

func (t *Tools) get(ctx context.Context, raw json.RawMessage) (Result, error) {
	var a struct {
		ID *int64 `json:"id"`
	}
	if err := strict(raw, &a); err != nil {
		return Result{}, err
	}
	if a.ID == nil {
		return Result{}, wrong("id is missing")
	}
	r, err := t.r.Get(ctx, *a.ID)
	if errors.Is(err, records.ErrNotFound) {
		return Result{}, wrong("there is no record %d", *a.ID)
	}
	if err != nil {
		return Result{}, err
	}
	x, err := factsOf(r)
	if err != nil {
		return Result{}, err
	}
	res := Result{Given: []int64{r.ID}}
	v := viewOf(r, x, maxOneText)
	v.Artifact = r.ArtifactID
	v.Fields = short(string(r.Payload), maxOneText)
	v.FieldsCut = len(r.Payload) > len(v.Fields)
	if b, err := json.Marshal(v); err != nil {
		return Result{}, err
	} else if len(b) > maxResult { // each character of a hostile text can take twelve
		v.Fields, v.FieldsCut = "", true
		v.Text, v.TextCut = short(v.Text, maxText), true
	}
	res.JSON, err = json.Marshal(v)
	return res, err
}

type recordJSON struct {
	ID        int64    `json:"id"`
	Type      string   `json:"type"`
	State     string   `json:"state"`
	Time      string   `json:"time,omitempty"`                    // UTC
	Local     string   `json:"local_time,omitempty"`              // the same time as the device had it
	Zoneless  string   `json:"local_time_zone_unknown,omitempty"` // instead of Time
	Direction string   `json:"direction,omitempty"`
	People    []string `json:"people,omitempty"`
	More      int      `json:"people_not_shown,omitempty"`
	Seconds   *float64 `json:"seconds,omitempty"`
	Text      string   `json:"text,omitempty"`
	TextCut   bool     `json:"text_cut,omitempty"`
	Artifact  string   `json:"artifact,omitempty"`
	Fields    string   `json:"stored_fields,omitempty"`
	FieldsCut bool     `json:"stored_fields_cut,omitempty"`
}

func viewOf(r records.Full, x facts, width int) recordJSON {
	v := recordJSON{ID: r.ID, Type: r.Type, State: r.State(), Direction: x.direction, Seconds: x.seconds}
	switch {
	case r.TS == nil:
	case r.TS.Basis == records.BasisLocalUnknown:
		v.Zoneless = strings.TrimSuffix(records.Time{T: r.TS.T}.Display(), "Z")
	default:
		v.Time = records.Time{T: r.TS.T}.Display()
		if r.TS.Basis == records.BasisLocalOffset {
			v.Local = r.TS.Display()
		}
	}
	for i, p := range x.parties {
		if i == maxParties {
			v.More = len(x.parties) - i
			break
		}
		v.People = append(v.People, strings.TrimSpace(short(p.name, maxName)+" "+short(p.address, maxName)))
	}
	text := cmp.Or(r.Body, r.Summary)
	v.Text = short(text, width)
	v.TextCut = utf8.RuneCountInString(text) > width
	return v
}

// short makes a text of the case safe to show and cuts it to n characters, the last then "…".
func short(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		i, left := 0, n-1
		for i = range s {
			if left == 0 {
				break
			}
			left--
		}
		s = s[:i] + "…"
	}
	return safetext.Line(s)
}

func quoted(s string) string { return strconv.Quote(short(s, maxName)) }

// object is a JSON object that is filled within a bound.
type object map[string]any

// push adds v to the list called name unless the object would get too long; the rest of the room is for the numbers.
func (o object) push(name string, v any) bool {
	list, _ := o[name].([]any)
	o[name] = append(list, v)
	if b, err := json.Marshal(o); err != nil || len(b) > maxResult-600 {
		o[name] = list
		return false
	}
	return true
}
