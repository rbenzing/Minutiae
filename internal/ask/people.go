package ask

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// party is someone a record names.
type party struct {
	address, name string
	role          string // that of a message, "call" or "contact"; "" for one only the thread of a message names
}

// sent and got tell whether the party is at the other end of a record that the device got or sent.
func (p party) sent() bool { return p.role == message.RoleFrom || p.role == call.Type }

func (p party) got() bool {
	return p.role != "" && p.role != message.RoleMember && p.role != message.RoleFrom
}

// facts are what the tools read of a payload.
type facts struct {
	parties   []party // each address once
	unnamed   bool    // a message or call that does not say who its parties are
	direction string  // "" where the type has none
	outcome   string  // of a call
	seconds   *float64
}

func (f *facts) add(address, name, role string) {
	if address == "" && name == "" {
		return
	}
	i := slices.IndexFunc(f.parties, func(p party) bool { return p.address == address && (address != "" || p.name == name) })
	if i < 0 {
		f.parties = append(f.parties, party{address, name, role})
		return
	}
	p := &f.parties[i]
	p.name = cmp.Or(p.name, name)
	if role == message.RoleFrom || p.role == message.RoleMember && role != "" { // the strongest role counts
		p.role = role
	}
}

// factsOf reads the payload of the types that name people. It was valid when it was stored, so one that cannot be read is
// evidence.ErrIntegrity.
func factsOf(r records.Full) (facts, error) {
	var f facts
	var err error
	switch r.Type {
	case message.Type:
		var m message.Message
		if m, err = message.Decode(r.PayloadV, r.Payload); err != nil {
			break
		}
		f.direction = cmp.Or(m.Direction, message.DirUnknown)
		for _, p := range m.Participants {
			f.add(p.Address, p.Name, p.Role)
		}
		f.unnamed = m.ParticipantsUnknown || len(f.parties) == 0
		if m.Thread != nil {
			for _, a := range m.Thread.Members {
				f.add(a, "", "")
			}
		}
	case call.Type:
		var c call.Call
		if c, err = call.Decode(r.PayloadV, r.Payload); err != nil {
			break
		}
		f.direction, f.outcome, f.seconds = cmp.Or(c.Direction, call.DirUnknown), cmp.Or(c.Outcome, call.OutcomeUnknown), c.DurationS
		f.add(c.Address, c.NameCached, call.Type)
		f.unnamed = len(f.parties) == 0
	case contact.Type:
		var c contact.Contact
		if c, err = contact.Decode(r.PayloadV, r.Payload); err != nil {
			break
		}
		f.add("", c.DisplayName, contact.Type)
		for _, v := range slices.Concat(c.Phones, c.Emails, c.IMs) {
			f.add(v.Value, c.DisplayName, contact.Type)
		}
	}
	if err != nil {
		return f, fmt.Errorf("%w: record %d: the stored %s does not decode: %w", evidence.ErrIntegrity, r.ID, r.Type, err)
	}
	return f, nil
}

// contactCard is an address of a contact card.
type contactCard struct {
	party
	id int64
}

// person is what the examiner or the model calls somebody: whole words of a name or address, or a number.
type person struct {
	words   []string
	number  string
	is      map[string]bool // the addresses of messages and calls that are meant
	list    []comms.Address // the same, busiest first
	cards   []contactCard   // the contact cards with such a name or number
	similar []string        // names that nearly fit, when nothing does
}

// wordsOf are the words of a text in lower case; a text without any is one.
func wordsOf(s string) []string {
	s = strings.ToLower(s)
	if w := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }); len(w) > 0 {
		return w
	}
	return strings.Fields(s)
}

// numberOf is the number an address or a text is, without the zeros it is dialled with, or "".
func numberOf(s string) string {
	s, _, _ = strings.Cut(s, "@")
	if strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789+-(). /\u00a0\u202a\u202c", r) }) {
		return ""
	}
	return strings.TrimLeft(strings.Join(digits.FindAllString(s, -1), ""), "0")
}

// sameNumber compares numbers of numberOf. One can lack the codes of the country and the area.
func sameNumber(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a != "" && (a == b || len(a) >= minPhone && strings.HasSuffix(b, a))
}

func (p *person) named(text string) bool {
	has := wordsOf(text)
	return len(p.words) > 0 && !slices.ContainsFunc(p.words, func(w string) bool { return !slices.Contains(has, w) })
}

func (p *person) addressed(address string) bool {
	return p.named(address) || p.number != "" && sameNumber(p.number, numberOf(address))
}

// meant is how a record concerns a person.
type meant struct {
	match     match
	bystander bool     // the person is only in the conversation
	addresses []string // those of the person
}

// in tells whether the record is with the person. With a direction it must be from or to them, not only in a conversation
// they are in.
func (p *person) in(f facts, direction string) meant {
	var m meant
	part, sender := false, false
	for _, x := range f.parties {
		sender = sender || x.sent()
		if fits := x.address != "" && (p.is[x.address] || p.addressed(x.address)) || p.named(x.name); !fits {
			continue
		}
		m.match = yes
		if x.address != "" {
			m.addresses = append(m.addresses, x.address)
		}
		switch direction {
		case "in":
			part = part || x.sent()
		case "out":
			part = part || x.got()
		default:
			part = part || x.role != ""
		}
	}
	switch {
	case m.match == no && f.unnamed, m.match == yes && !part && direction == "in" && !sender:
		return meant{match: unknown}
	case m.match == yes && !part:
		m.bystander = true
		if direction == "in" || direction == "out" {
			m.match = no
		}
	}
	return m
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

// contacts are the names and addresses of the contact cards, read once.
func (t *Tools) contacts(ctx context.Context) ([]contactCard, error) {
	if t.cards == nil {
		cards := []contactCard{}
		err := t.r.EachFull(ctx, records.Filter{Types: []string{contact.Type}}, func(r records.Full) error {
			x, err := factsOf(r)
			for _, p := range x.parties {
				cards = append(cards, contactCard{p, r.ID})
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		t.cards = cards
	}
	return t.cards, nil
}

// cardOf is the first card with the address, or nil.
func cardOf(cards []contactCard, address string) *contactCard {
	number := numberOf(address)
	i := slices.IndexFunc(cards, func(c contactCard) bool {
		return c.address != "" && (strings.EqualFold(c.address, address) || sameNumber(numberOf(c.address), number))
	})
	if i < 0 {
		return nil
	}
	return &cards[i]
}

// own are the addresses the device sent messages as: those a message sent by it names as its sender.
func (t *Tools) own(ctx context.Context) (map[string]bool, error) {
	if t.sender == nil {
		sender := map[string]bool{}
		err := t.r.EachFull(ctx, records.Filter{Types: []string{message.Type}}, func(r records.Full) error {
			x, err := factsOf(r)
			for _, p := range x.parties {
				if x.direction == message.DirOut && p.role == message.RoleFrom && p.address != "" {
					sender[p.address] = true
				}
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		t.sender = sender
	}
	return t.sender, nil
}

// find looks up who is meant. It never picks one of several: all are meant, and the result says who they are. A card can
// write a number in another way than the messages and calls do.
func (t *Tools) find(ctx context.Context, said string) (*person, error) {
	p := &person{words: wordsOf(said), number: numberOf(said), is: map[string]bool{}}
	if len(p.number) < 5 {
		p.number = ""
	}
	s, err := t.summary(ctx)
	if err != nil {
		return nil, err
	}
	cards, err := t.contacts(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		if c.address != "" && (p.named(c.name) || p.number != "" && sameNumber(p.number, numberOf(c.address))) {
			p.cards = append(p.cards, c)
		}
	}
	for _, a := range s.Addresses {
		from := cardOf(p.cards, a.Address)
		if from == nil && !p.addressed(a.Address) && !slices.ContainsFunc(a.Names, func(n comms.Name) bool { return p.named(n.Text) }) {
			continue
		}
		if len(a.Names) == 0 && from != nil {
			a.Names = []comms.Name{{Text: from.name, Source: contact.Type}}
		}
		p.is[a.Address] = true
		p.list = append(p.list, a)
	}
	if len(p.list)+len(p.cards) == 0 && p.number == "" {
		near := func(name string) {
			low := strings.ToLower(name)
			if len(p.similar) < maxParties && !slices.Contains(p.similar, name) && slices.ContainsFunc(p.words, func(w string) bool { return strings.Contains(low, w) }) {
				p.similar = append(p.similar, name)
			}
		}
		for _, a := range s.Addresses {
			near(a.Address)
			for _, n := range a.Names {
				near(n.Text)
			}
		}
		for _, c := range cards {
			near(c.name)
		}
	}
	return p, nil
}

// only names the one address that is meant, where that is not what was said.
func (p *person) only(said string) string {
	if len(p.list) != 1 {
		return ""
	}
	if is := strings.TrimSpace(short(p.list[0].Address, maxName) + " " + nameOf(p.list[0])); is != said {
		return " (" + is + ")"
	}
	return ""
}

// nobody tells what is near when nothing was found for the person.
func (p *person) nobody(out object, res *Result) {
	if len(p.similar) > 0 {
		res.Zero = false
	}
	for _, n := range p.similar {
		out.push("similar_names", short(n, maxName))
	}
	if len(p.list) == 0 {
		p.identify(out, "on_contact_cards", res)
	}
}

// identify lists who is meant, with the contact cards that say so.
func (p *person) identify(out object, list string, res *Result) {
	n := 0
	put := func(name, address string, id int64) {
		o := object{"name": name, "address": short(address, maxName)}
		if id != 0 {
			o["contact_id"] = id
		}
		if n++; n <= maxParties && out.push(list, o) {
			res.give(id)
		} else {
			out[list+"_more"] = true
		}
	}
	for _, a := range p.list {
		var id int64
		if c := cardOf(p.cards, a.Address); c != nil {
			id = c.id
		}
		put(nameOf(a), a.Address, id)
	}
	for _, c := range p.cards {
		if !slices.ContainsFunc(p.list, func(a comms.Address) bool { return cardOf([]contactCard{c}, a.Address) != nil }) {
			put(short(c.name, maxName), c.address, c.id)
		}
	}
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
	From        int64  `json:"messages_from_them"`
	To          int64  `json:"messages_to_them"`
	Bystander   int64  `json:"only_in_conversation,omitempty"`
	Calls       int64  `json:"calls"`
	CallsIn     int64  `json:"calls_in"`
	CallsOut    int64  `json:"calls_out"`
	CallsOther  int64  `json:"calls_direction_unknown,omitempty"`
	CallsMissed int64  `json:"calls_missed"`
	First       string `json:"first,omitempty"`
	Last        string `json:"last,omitempty"`
	TimeUnknown int64  `json:"time_or_zone_unknown,omitempty"`
	NotLive     int64  `json:"not_live_records,omitempty"`
	Contact     int64  `json:"contact_id,omitempty"`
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
	own, err := t.own(ctx)
	if err != nil {
		return Result{}, err
	}
	cards, err := t.contacts(ctx)
	if err != nil {
		return Result{}, err
	}
	list, what := s.Addresses, "addresses with messages or calls"
	var p *person
	if strings.TrimSpace(a.Person) != "" {
		p, err = t.find(ctx, a.Person)
		if err != nil {
			return Result{}, err
		}
		list = p.list
		what += ", person " + quoted(a.Person)
	}
	fit := len(list)
	var ours []comms.Address
	list = slices.DeleteFunc(slices.Clone(list), func(a comms.Address) bool {
		if own[a.Address] {
			ours = append(ours, a)
		}
		return own[a.Address]
	})
	out := object{"total": len(list), "note": "each address stands for itself: two of them can be one person"}
	res := Result{Counts: []Count{{what, int64(len(list))}}, Zero: fit == 0}
	if p != nil && fit == 0 {
		p.nobody(out, &res)
	}
	view := func(x comms.Address) personJSON {
		p := personJSON{
			Address: short(x.Address, maxName), Name: nameOf(x), MoreNames: int64(max(0, len(x.Names)-1)) + x.NamesMore, Messages: x.Messages, From: x.From, To: x.To,
			Bystander: x.ThreadOnly, Calls: x.Calls, CallsIn: x.CallsIn, CallsOut: x.CallsOut, CallsOther: x.CallsUnknownDir, CallsMissed: x.CallsMissed,
			TimeUnknown: x.Untimed + x.UnplacedTimes, NotLive: x.NotLive,
		}
		if c := cardOf(cards, x.Address); c != nil {
			p.Contact = c.id
		}
		if x.First != nil && x.Last != nil {
			p.First, p.Last = x.First.UTC().Format(timeForm), x.Last.UTC().Format(timeForm)
		}
		return p
	}
	for _, x := range ours {
		res.Counts = append(res.Counts, Count{"messages of the device's own address " + short(x.Address, maxName), x.Messages})
		if !out.push("own_addresses", view(x)) {
			break
		}
	}
	shown := 0
	for _, x := range list[:min(limit, len(list))] {
		p := view(x)
		if !out.push("people", p) {
			break
		}
		res.give(p.Contact)
		shown++
	}
	out["shown"] = shown
	res.Cut = shown < len(list)
	err = t.finish(ctx, &res, out)
	return res, err
}
