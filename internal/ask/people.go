package ask

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// party is someone a record names.
type party struct{ address, name string }

// facts are what the tools read of a payload.
type facts struct {
	parties   []party // each address once
	direction string  // "" where the type has none
	seconds   *float64
}

func (f *facts) add(address, name string) {
	if address == "" && name == "" {
		return
	}
	i := slices.IndexFunc(f.parties, func(p party) bool { return p.address == address && (address != "" || p.name == name) })
	if i < 0 {
		f.parties = append(f.parties, party{address, name})
	} else if f.parties[i].name == "" {
		f.parties[i].name = name
	}
}

// factsOf reads the payload of the types that name people. An error is a payload that cannot be read.
func factsOf(r records.Full) (facts, error) {
	var f facts
	switch r.Type {
	case message.Type:
		m, err := message.Decode(r.PayloadV, r.Payload)
		if err != nil {
			return f, err
		}
		f.direction = m.Direction
		for _, p := range m.Participants {
			f.add(p.Address, p.Name)
		}
		if m.Thread != nil {
			for _, a := range m.Thread.Members {
				f.add(a, "")
			}
		}
	case call.Type:
		c, err := call.Decode(r.PayloadV, r.Payload)
		if err != nil {
			return f, err
		}
		f.direction, f.seconds = c.Direction, c.DurationS
		f.add(c.Address, c.NameCached)
	case contact.Type:
		c, err := contact.Decode(r.PayloadV, r.Payload)
		if err != nil {
			return f, err
		}
		f.add("", c.DisplayName)
		for _, v := range slices.Concat(c.Phones, c.Emails, c.IMs) {
			f.add(v.Value, c.DisplayName)
		}
	}
	return f, nil
}

// person is what the examiner or the model calls somebody: words of a name, an address, or the digits of a number.
type person struct {
	words  []string
	digits string
	is     map[string]bool // the addresses the case gives such a name
	list   []comms.Address
}

func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

func (p *person) named(text string) bool {
	low := strings.ToLower(text)
	for _, w := range p.words {
		if !strings.Contains(low, w) {
			return false
		}
	}
	return len(p.words) > 0
}

func (p *person) addressed(address string) bool {
	return p.named(address) || p.digits != "" && strings.Contains(digitsOf(address), p.digits)
}

func (p *person) in(f facts) bool {
	return slices.ContainsFunc(f.parties, func(x party) bool {
		return x.address != "" && (p.is[x.address] || p.addressed(x.address)) || p.named(x.name)
	})
}

// summary is the communication summary of the case, made once: the case is held and does not change.
func (t *Tools) summary(ctx context.Context) (comms.Summary, error) {
	if t.comms == nil {
		s, err := comms.Build(ctx, t.r, records.Filter{}, comms.Options{})
		if err != nil {
			return s, err
		}
		t.comms = &s
	}
	return *t.comms, nil
}

// find looks up who is meant. It never picks one of several: all are meant, and the result says who they are.
func (t *Tools) find(ctx context.Context, said string) (*person, error) {
	p := &person{words: strings.Fields(strings.ToLower(said)), is: map[string]bool{}}
	if d := digitsOf(said); len(d) >= 5 && !strings.ContainsFunc(said, func(r rune) bool { return !strings.ContainsRune("0123456789+-(). /", r) }) {
		p.digits = d
	}
	s, err := t.summary(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range s.Addresses {
		if p.addressed(a.Address) || slices.ContainsFunc(a.Names, func(n comms.Name) bool { return p.named(n.Text) }) {
			p.is[a.Address] = true
			p.list = append(p.list, a)
		}
	}
	return p, nil
}

func nameOf(a comms.Address) string {
	if len(a.Names) == 0 {
		return ""
	}
	return short(a.Names[0].Text, maxName)
}

type personJSON struct {
	Address     string `json:"address"`
	Name        string `json:"name,omitempty"`
	MoreNames   int64  `json:"more_names,omitempty"`
	Messages    int64  `json:"messages"`
	MessagesIn  int64  `json:"messages_in"`
	MessagesOut int64  `json:"messages_out"`
	Calls       int64  `json:"calls"`
	CallsIn     int64  `json:"calls_in"`
	CallsOut    int64  `json:"calls_out"`
	CallsMissed int64  `json:"calls_missed"`
	First       string `json:"first,omitempty"`
	Last        string `json:"last,omitempty"`
	NotLive     int64  `json:"not_live_records,omitempty"`
}

func (t *Tools) listPeople(ctx context.Context, raw json.RawMessage) (Result, error) {
	var a struct {
		Person string `json:"person"`
		Limit  *int   `json:"limit"`
	}
	if err := strict(raw, &a); err != nil {
		return Result{}, err
	}
	limit, err := limitOf(a.Limit)
	if err != nil {
		return Result{}, err
	}
	s, err := t.summary(ctx)
	if err != nil {
		return Result{}, err
	}
	list, what := s.Addresses, "addresses with messages or calls"
	if strings.TrimSpace(a.Person) != "" {
		p, err := t.find(ctx, a.Person)
		if err != nil {
			return Result{}, err
		}
		list = p.list
		what += ", person " + quoted(a.Person)
	}
	out := object{"total": len(list), "note": "each address stands for itself: two of them can be one person"}
	res := Result{Counts: []Count{{what, int64(len(list))}}, Zero: len(list) == 0}
	shown := 0
	for _, x := range list[:min(limit, len(list))] {
		p := personJSON{
			Address: short(x.Address, maxName), Name: nameOf(x), MoreNames: int64(max(0, len(x.Names)-1)) + x.NamesMore, Messages: x.Messages, MessagesIn: x.MessagesIn,
			MessagesOut: x.MessagesOut, Calls: x.Calls, CallsIn: x.CallsIn, CallsOut: x.CallsOut, CallsMissed: x.CallsMissed, NotLive: x.NotLive,
		}
		if x.First != nil && x.Last != nil {
			p.First, p.Last = x.First.UTC().Format(timeForm), x.Last.UTC().Format(timeForm)
		}
		if !out.push("people", p) {
			break
		}
		shown++
	}
	out["shown"] = shown
	res.Cut = shown < len(list)
	return res, t.finish(ctx, &res, out)
}
