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
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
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
	maxBrief   = 700 // bytes of a record without its text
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

// give notes a record the model was shown; 0 is none.
func (r *Result) give(id int64) {
	if id != 0 && !slices.Contains(r.Given, id) {
		r.Given = append(r.Given, id)
	}
}

// Tools are the searches of one case. They are not for use by several goroutines at once.
type Tools struct {
	r      *records.Reader
	comms  *comms.Summary
	cards  []contactCard   // nil until they are read
	sender map[string]bool // the addresses the device sends as, nil until they are read
	gaps   *string         // what is not whole about the case, "" when nothing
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
	filter := `"text":{"type":"string","description":"words the record must hold; for a phone number or the name of a person use person"},` +
		`"types":{"type":"array","items":{"type":"string","enum":` + string(names) + `}},` +
		`"person":{"type":"string","description":"who the record is with, in either direction: a name in whole words, a number or an address"},` +
		`"sender":{"type":"string","description":"who sent it to the phone or called the phone, instead of person"},` +
		`"recipient":{"type":"string","description":"to whom the phone sent it or whom it called, instead of person"},` +
		`"direction":{"type":"string","enum":["in","out","unknown"],"description":"only without a person, else use sender or recipient. in is received by the phone, out is sent or dialled by it"},` +
		`"from":{"type":"string","description":"first day, YYYY-MM-DD, or a time"},` +
		`"to":{"type":"string","description":"last day, YYYY-MM-DD, or last time; it is included"},` +
		`"state":{"type":"string","enum":["live","deleted","recovered"]}`
	limit := `"limit":{"type":"integer","minimum":1,"maximum":` + strconv.Itoa(maxListed) + `}`
	tool := func(name, description, properties string) llm.Tool {
		return llm.Tool{Name: name, Description: description, Parameters: json.RawMessage(`{"type":"object","properties":{` + properties + `},"additionalProperties":false}`)}
	}
	return []llm.Tool{
		tool("search_records", "Find records and read them, oldest first. total is the exact number that match. from is who sent a message or called, to is who got it.", filter+`,"newest_first":{"type":"boolean"},`+limit),
		tool("count_records", "Count records exactly, in all or by group, with the first, the last and for calls the longest one. searched says what was counted: compare it with the question. With a person sent_by_them and sent_to_them split the total. By outcome counts missed calls.", filter+`,"by":{"type":"string","enum":["type","person","direction","outcome","day"]}`),
		tool("get_record", "Read one record with a longer text and its stored fields.", `"id":{"type":"integer"}`),
		tool("list_people", "List the addresses that messages and calls name, with their names, exact numbers of messages and calls, first and last time. Busiest first. only_in_conversation counts messages of a conversation they are in that name them neither as sender nor as recipient. own_addresses are those of the phone itself, not of somebody it talks to. The contacts are not listed here: search for the type contact.", `"person":{"type":"string"},`+limit),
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
	Sender    string   `json:"sender"`
	Recipient string   `json:"recipient"`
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
	named     bool   // the text was taken for the person
	what      string // in words, for the examiner
}

// between turns a sender or recipient into the person and the direction, which is seen from the device.
func (t *Tools) between(ctx context.Context, a *arguments) error {
	for _, s := range []*string{&a.Person, &a.Sender, &a.Recipient} {
		*s = strings.TrimSpace(*s)
	}
	if a.Sender == "" && a.Recipient == "" {
		return nil
	}
	if a.Person != "" && a.Person != a.Sender && a.Person != a.Recipient {
		return wrong("give only one of person, sender and recipient")
	}
	asked := a.Direction
	own, err := t.own(ctx)
	if err != nil {
		return err
	}
	device := func(said string) (bool, error) {
		if said == "" {
			return false, nil
		}
		p, err := t.find(ctx, said)
		return err == nil && len(p.list) > 0 && !slices.ContainsFunc(p.list, func(x comms.Address) bool { return !own[x.Address] }), err
	}
	from, err := device(a.Sender)
	if err != nil {
		return err
	}
	to, err := device(a.Recipient)
	if err != nil {
		return err
	}
	switch {
	case from && !to:
		a.Direction, a.Person = "out", a.Recipient
	case to && !from:
		a.Direction, a.Person = "in", a.Sender
	case a.Recipient == "":
		a.Direction, a.Person = "in", a.Sender
	case a.Sender == "":
		a.Direction, a.Person = "out", a.Recipient
	default:
		return wrong("give only one of sender and recipient: the other is always the phone, which needs no name")
	}
	if asked != "" && asked != a.Direction {
		return wrong("direction %s does not fit the sender or recipient: leave it out", asked)
	}
	return nil
}

func (t *Tools) selected(ctx context.Context, a arguments) (*selection, error) {
	named, err := t.asPerson(ctx, &a)
	if err != nil {
		return nil, err
	}
	if err := t.between(ctx, &a); err != nil {
		return nil, err
	}
	s := &selection{direction: a.Direction, named: named}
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
	if s.from, err = moment(a.From, false); err != nil {
		return nil, err
	}
	if s.to, err = moment(a.To, true); err != nil {
		return nil, err
	}
	if s.from != nil && s.to != nil && !s.from.Before(*s.to) {
		return nil, wrong("the period ends before it begins")
	}
	direction := a.Direction
	if a.Person != "" && direction != "unknown" {
		direction = "" // said with the person
	}
	for _, x := range []struct{ name, value string }{{"from", a.From}, {"to", a.To}, {"direction", direction}, {"state", a.State}} {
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
		role := map[string]string{"in": "sender ", "out": "recipient "}[a.Direction]
		words = append(words, cmp.Or(role, "person ")+quoted(a.Person)+s.who.only(a.Person))
	}
	s.what = strings.Join(words, ", ")
	return s, nil
}

// asPerson takes a text that is nothing but a known number or the whole name of somebody for the person: what is with them
// need not hold these words, so a search for the words would find too little and pass for all. In quotation marks, or beside
// another person, it is meant as words. It tells whether it did.
func (t *Tools) asPerson(ctx context.Context, a *arguments) (bool, error) {
	number := len(numberOf(a.Text)) >= minPhone
	if !number && len(wordsOf(a.Text)) < 2 || strings.Contains(a.Text, `"`) {
		return false, nil
	}
	for _, name := range a.Types {
		if name != message.Type && name != call.Type && name != contact.Type { // these name nobody
			return false, nil
		}
	}
	said := cmp.Or(a.Person, a.Sender, a.Recipient)
	if said != "" && !slices.Equal(wordsOf(said), wordsOf(a.Text)) {
		return false, nil
	}
	p, err := t.find(ctx, a.Text)
	if err != nil {
		return false, err
	}
	same := func(name string) bool { return slices.Equal(wordsOf(name), p.words) }
	if (!number || len(p.list)+len(p.cards) == 0) &&
		!slices.ContainsFunc(p.cards, func(c contactCard) bool { return same(c.name) }) &&
		!slices.ContainsFunc(p.list, func(x comms.Address) bool {
			return slices.ContainsFunc(x.Names, func(n comms.Name) bool { return same(n.Text) })
		}) {
		return false, nil
	}
	if said == "" {
		a.Person = a.Text
	}
	a.Text = ""
	return true, nil
}

// unknownZone is how far a local time can be from UTC.
const unknownZone = 14 * time.Hour

// walked is what a walk counted. What is not known of a record is never taken for a no: such a record is left out and told.
type walked struct {
	total int64
	// of the total
	notLive, zoneless int64
	byThem, toThem    int64            // those the person sent the device or got from it, where no direction was asked for
	apart             map[string]int64 // by the address of the person meant
	// in the total where no direction was asked for, else left out
	bystander int64
	// left out
	undirected, unnamed, untimed, unplaced int64
	// where nothing matched the words: how many records of other types do
	elsewhere int64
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
		if s.who != nil && s.direction == "" && s.who.in(x, x.direction).match == yes {
			switch x.direction {
			case "in":
				w.byThem++
			case "out":
				w.toThem++
			}
		}
		fn(r, x)
		return nil
	})
	if err == nil && w.total == 0 && s.f.Text != nil && len(s.f.Types) > 0 {
		wider := *s
		wider.f.Types = nil
		x, err := t.walk(ctx, &wider, func(records.Full, facts) {})
		w.elsewhere = x.total
		return w, err
	}
	return w, err
}

// said puts into out what the model must know of a walk, and into res what the examiner must.
func (w walked) said(s *selection, out object, res *Result) {
	out["searched"], out["total"], out["not_live"] = s.what, w.total, w.notLive
	if s.named {
		out["note"] = "these are the records with this person or number; to find records that hold the words, put them in quotation marks"
	}
	res.Zero = w.total == 0 && w.undirected+w.unnamed+w.untimed+w.unplaced+w.elsewhere == 0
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
			also("sent_by_them", "of these, sent by them to the device or calls from them", w.byThem)
			also("sent_to_them", "of these, sent to them by the device or calls to them", w.toThem)
			also("only_in_conversation", "of these, the person is only in the conversation, neither sender nor recipient", w.bystander)
		}
		for i, a := range s.who.list {
			if i == maxParties {
				out["person_is_more"] = len(s.who.list) - i
				counts = append(counts, Count{"further addresses that fit the person, not listed here", int64(len(s.who.list) - i)})
				break
			}
			is := object{"address": short(a.Address, maxName), "name": nameOf(a)}
			if len(s.who.list) > 1 {
				is["matching_records"] = w.apart[a.Address]
			}
			out.push("person_is", is)
			if len(s.who.list) > 1 {
				counts = append(counts, Count{"of these, " + strings.TrimSpace(short(a.Address, maxName)+" "+nameOf(a)), w.apart[a.Address]})
			}
		}
		if w.total == 0 {
			s.who.nobody(out, res)
		}
	}
	counts, res.Counts = append(counts, res.Counts...), nil
	also("found_in_other_types", "with the same words in records of other types", w.elsewhere)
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
	var first, last *recordJSON
	w, err := t.walk(ctx, s, func(r records.Full, x facts) {
		if r.TS != nil {
			last = briefOf(r, x)
			first = cmp.Or(first, last)
		}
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
	if w.elsewhere > 0 { // the model takes nothing in one type for nothing at all, so it is shown the others
		types := strings.Join(a.Types, " or ")
		a.Types = nil
		if raw, err = json.Marshal(a); err != nil {
			return Result{}, err
		}
		res, err := t.search(ctx, raw)
		if err != nil {
			return res, err
		}
		var out object
		if err := json.Unmarshal(res.JSON, &out); err != nil {
			return Result{}, err
		}
		out["note"] = "there is nothing in " + types + "; these are records of other types"
		res.Counts = append([]Count{{s.what, 0}}, res.Counts...)
		res.JSON, err = json.Marshal(out)
		return res, err
	}
	if a.Newest {
		slices.Reverse(keep)
	}
	var res Result
	out := object{}
	other, name := last, "last" // else the end of what is shown passes for that of all
	if a.Newest {
		other, name = first, "first"
	}
	if other != nil {
		out[name] = other // before the lists, which take what room is left
	}
	w.said(s, out, &res)
	shown := int64(0)
	for _, r := range keep {
		if !out.push("records", r) {
			break
		}
		res.give(r.ID)
		shown++
	}
	out["shown"] = shown
	res.Cut = shown < w.total
	if !res.Cut {
		delete(out, name)
	} else if other != nil {
		res.give(other.ID)
	}
	err = t.finish(ctx, &res, out)
	return res, err
}

type group struct {
	Key   string `json:"key"`
	Name  string `json:"name,omitempty"`
	Count int64  `json:"count"`
	By    int64  `json:"sent_by_them,omitempty"` // of a person, as in walked
	To    int64  `json:"sent_to_them,omitempty"`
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
		"outcome":   func(_ records.Full, x facts) []party { return []party{{address: cmp.Or(x.outcome, "none")}} },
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
		return Result{}, wrong("by must be type, person, direction, outcome or day")
	}
	s, err := t.selected(ctx, a.arguments)
	if err != nil {
		return Result{}, err
	}
	var own map[string]bool
	if a.By == "person" {
		if own, err = t.own(ctx); err != nil {
			return Result{}, err
		}
	}
	groups := map[string]*group{}
	var first, last, longestCall *recordJSON
	var calls, noDuration int64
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
			switch {
			case a.By != "person":
			case x.direction == "in" && k.sent():
				g.By++
			case x.direction == "out" && k.got():
				g.To++
			}
		}
		if r.TS != nil {
			last = briefOf(r, x)
			first = cmp.Or(first, last)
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
		if longestCall == nil || *x.seconds > longest {
			longest, longestCall = *x.seconds, briefOf(r, x)
		}
	})
	if err != nil {
		return Result{}, err
	}
	var res Result
	out := object{}
	for name, v := range map[string]*recordJSON{"first": first, "last": last, "longest_call": longestCall} {
		if v != nil {
			out[name] = v
			res.give(v.ID)
		}
	}
	if longestCall != nil {
		out["call_seconds"], out["longest_call_seconds"] = seconds, longest
		if calls > 1 {
			res.Counts = append(res.Counts, Count{"seconds of these calls together", int64(seconds)}, Count{"seconds of the longest, record " + strconv.FormatInt(longestCall.ID, 10), int64(longest)})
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
		tell := func(list string, g *group) bool {
			if !out.push(list, group{short(g.Key, maxName), short(g.Name, maxName), g.Count, g.By, g.To}) {
				return false
			}
			res.Counts = append(res.Counts, Count{s.what + ", " + a.By + " " + strings.TrimSpace(short(g.Key, maxName)+" "+short(g.Name, maxName)), g.Count})
			return true
		}
		order = slices.DeleteFunc(order, func(g *group) bool { return own[g.Key] && tell("own_addresses", g) })
		if len(order) > 1 {
			out["largest"] = largestOf(order)
			if b, err := json.Marshal(out); err != nil || len(b) > maxResult/2 { // hostile names
				delete(out["largest"].(object), "keys")
			}
		}
		shown := 0
		for _, g := range order[:min(maxListed, len(order))] {
			if !tell("groups", g) {
				break
			}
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

// largestOf tells the greatest count and how many groups share it: the list of the groups can be cut, and one of many equal
// ones is not "the most".
func largestOf(groups []*group) object {
	most, n, keys := int64(0), 0, []string(nil)
	for _, g := range groups {
		if g.Count > most {
			most, n, keys = g.Count, 0, nil
		}
		if g.Count == most {
			if n++; n <= 3 {
				keys = append(keys, short(g.Key, maxName))
			}
		}
	}
	return object{"count": most, "groups": n, "keys": keys}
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
	Outcome   string   `json:"outcome,omitempty"`
	Unsent    bool     `json:"sender_unknown,omitempty"`
	From      []string `json:"from,omitempty"`
	To        []string `json:"to,omitempty"`
	CopiedTo  []string `json:"copied_to,omitempty"`
	Bystander []string `json:"only_in_conversation,omitempty"`
	People    []string `json:"people,omitempty"` // of a call without a direction, or of a contact card
	More      int      `json:"people_not_shown,omitempty"`
	Seconds   *float64 `json:"seconds,omitempty"`
	Text      string   `json:"text,omitempty"`
	TextCut   bool     `json:"text_cut,omitempty"`
	Artifact  string   `json:"artifact,omitempty"`
	Fields    string   `json:"stored_fields,omitempty"`
	FieldsCut bool     `json:"stored_fields_cut,omitempty"`
}

func viewOf(r records.Full, x facts, width int) recordJSON {
	v := recordJSON{ID: r.ID, Type: r.Type, State: r.State(), Direction: x.direction, Outcome: x.outcome, Seconds: x.seconds}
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
	sender := func(p party) bool { return p.role == message.RoleFrom }
	v.Unsent = r.Type == message.Type && !slices.ContainsFunc(x.parties, sender)
	parties := slices.Clone(x.parties)
	slices.SortStableFunc(parties, func(a, b party) int { // who sent it is never among those not shown
		switch {
		case sender(a) == sender(b):
			return 0
		case sender(a):
			return -1
		}
		return 1
	})
	for i, p := range parties {
		if i == maxParties {
			v.More = len(parties) - i
			break
		}
		list := &v.People
		switch {
		case p.role == message.RoleFrom, p.role == call.Type && x.direction == call.DirIn:
			list = &v.From
		case p.role == message.RoleTo, p.role == call.Type && x.direction == call.DirOut:
			list = &v.To
		case p.role == message.RoleCC, p.role == message.RoleBCC:
			list = &v.CopiedTo
		case r.Type == message.Type:
			list = &v.Bystander
		}
		*list = append(*list, strings.TrimSpace(short(p.name, maxName)+" "+short(p.address, maxName)))
	}
	text := cmp.Or(r.Body, r.Summary)
	v.Text = short(text, width)
	v.TextCut = utf8.RuneCountInString(text) > width
	return v
}

// briefOf is a record without its text, and without its people when their names are too long to stand beside a list.
func briefOf(r records.Full, x facts) *recordJSON {
	v := viewOf(r, x, maxText)
	v.Text, v.TextCut = "", false
	if b, err := json.Marshal(v); err != nil || len(b) > maxBrief {
		v.From, v.To, v.CopiedTo, v.Bystander, v.People, v.More = nil, nil, nil, nil, nil, len(x.parties)
	}
	return &v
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
