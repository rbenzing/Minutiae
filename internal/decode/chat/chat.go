// Package chat turns what a messaging application's parser decoded (a message, one event of a call, a person) into
// records, with one set of rules for every application.
package chat

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// maxPeople bounds the people one record lists; the total is stated.
const maxPeople = 64

// Person is an account of the application. ID is its stable identifier: a user name can be changed and given away.
type Person struct {
	ID, Name, Username string
	IsOwner            bool           // the owner of the database
	Raw                map[string]any // further values, as stored
}

// Address is the address of a person in records: "<app>:<id>", because the bare numbers of two applications, or a
// number and a phone number, can be equal. It is "" without a usable id.
func (p Person) Address(app string) string {
	id, ok := rowcell.Ident([]byte(p.ID))
	if id == "" || !ok || len(app)+1+len(id) > rowcell.MaxAddr {
		return ""
	}
	return app + ":" + id
}

func (p Person) clean(raw map[string]any, field string) Person {
	if id, ok := rowcell.Ident([]byte(p.ID)); ok {
		p.ID = id
	}
	p.Name, p.Username = rowcell.CleanField(raw, field, []byte(p.Name)), rowcell.CleanField(raw, field, []byte(p.Username))
	return p
}

// Shown is the name of a person: the one they gave, else the user name.
func (p Person) Shown() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Username
}

func (p Person) raw() map[string]any {
	out := map[string]any{}
	for k, v := range p.Raw {
		out[k] = v
	}
	id, ok := rowcell.Ident([]byte(p.ID))
	rowcell.PutText(out, "id", id)
	if !ok {
		out["id_state"] = rowcell.StateTooLong
	}
	rowcell.PutText(out, "name", p.Name)
	rowcell.PutText(out, "username", p.Username)
	if p.IsOwner {
		out["local_user"] = true
	}
	return out
}

// Thread is a conversation. Known says that People are all other members; without it the list is not stated as complete.
type Thread struct {
	ID, Title string
	Group     *bool
	People    []Person
	Known     bool
}

// Base is what every record of a row has.
type Base struct {
	App          string // the channel, and the prefix of addresses
	Place        rowrun.Place
	Row          parse.Row
	Time         *records.Time
	Times        []records.NamedTime
	Raw, Unknown map[string]any
}

func (b Base) record(typ string) records.Record {
	if len(b.Unknown) > 0 {
		b.Raw["unknown_columns"] = b.Unknown
	}
	if f := rowrun.DamageFlags(b.Row); f != nil {
		b.Raw["row_flags"] = f
	}
	return records.Record{
		Type: typ, ArtifactID: b.Place.ArtifactID, SourcePath: b.Place.SourcePath, Locator: b.Place.Locator, Range: &b.Place.Range,
		Time: b.Time, Times: b.Times,
	}
}

// Message is one message of a conversation. A nil From is a sender the store does not state or that cannot be read; then
// the direction is unknown.
type Message struct {
	Base
	Kind, Status, GUID, TargetGUID string
	From                           *Person
	Owner                          Person // the owner; without an id the direction is unknown
	Thread                         Thread
	Text                           []byte
	Read                           *bool
	Attachments                    []message.Attachment
	Locations                      []message.Location
	Deleted                        map[string]any
}

func direction(from *Person, local Person) string {
	switch {
	case from == nil || from.ID == "" || local.ID == "":
		return message.DirUnknown
	case from.ID == local.ID:
		return message.DirOut
	}
	return message.DirIn
}

// Record is the record of m.
func (m Message) Record() records.Record {
	msg := message.Message{
		Channel: m.App, Service: m.App, Kind: m.Kind, Status: m.Status, Direction: direction(m.From, m.Owner), TargetGUID: m.TargetGUID,
		Read: m.Read, Attachments: m.Attachments, Locations: m.Locations, Deleted: m.Deleted, Raw: m.Raw,
	}
	id, ok := rowcell.Ident([]byte(m.GUID))
	if !ok {
		m.Raw["guid_state"] = rowcell.StateTooLong
	}
	msg.GUID = id
	add := func(role string, p Person) {
		p = p.clean(m.Raw, role)
		if a := p.Address(m.App); a != "" {
			msg.Participants = append(msg.Participants, message.Participant{Role: role, Address: a, Name: p.Shown(), Kind: common.AddressUnknown})
			return
		}
		msg.ParticipantsUnknown = true
	}
	other := ""
	if m.From != nil {
		from := m.From.clean(m.Raw, "from")
		m.Raw["from"], other = from.raw(), from.Shown()
		add(message.RoleFrom, from)
	} else {
		msg.ParticipantsUnknown = true
	}
	people := m.Thread.clean(m.App, m.Raw)
	switch msg.Direction {
	case message.DirIn:
		add(message.RoleTo, m.Owner)
	case message.DirOut:
		other = m.Thread.other()
		for _, p := range people {
			add(message.RoleTo, p)
		}
		msg.ParticipantsUnknown = msg.ParticipantsUnknown || !m.Thread.Known || len(people) < len(m.Thread.People)
	default:
		msg.ParticipantsUnknown = true
	}
	msg.Thread = m.Thread.typed(m.App, m.Raw, people)
	rec := m.record(message.Type)
	if len(m.Text) > 0 {
		cl := common.CleanText(m.Text, rowcell.MaxText)
		rowcell.SetBody(&msg, cl)
		rec.Body = cl.Text
	}
	rec.Deleted = m.Deleted != nil
	rec.Summary, rec.Payload = message.Summary(msg.Channel, msg.Direction, other, rec.Body), msg.Payload()
	return rec
}

func (t Thread) clean(app string, raw map[string]any) []Person {
	out := make([]Person, 0, min(len(t.People), maxPeople))
	for _, p := range t.People {
		if len(out) == maxPeople {
			raw["thread_people_total"] = int64(len(t.People))
			break
		}
		if p.Address(app) != "" {
			out = append(out, p.clean(raw, "thread"))
		}
	}
	return out
}

func (t Thread) other() string {
	if t.Title != "" {
		return common.CleanText([]byte(t.Title), rowcell.MaxText).Text
	}
	if len(t.People) == 1 {
		return common.CleanText([]byte(t.People[0].Shown()), rowcell.MaxText).Text
	}
	return ""
}

func (t Thread) typed(app string, raw map[string]any, people []Person) *message.Thread {
	id, ok := rowcell.Ident([]byte(t.ID))
	if !ok {
		raw["thread_id_state"] = rowcell.StateTooLong
	}
	out := &message.Thread{ID: id, Title: rowcell.CleanField(raw, "thread", []byte(t.Title)), Group: t.Group}
	for _, p := range people {
		out.Members = append(out.Members, p.Address(app))
	}
	return out
}

// The events of a call, in Base.Raw["event"].
const (
	EventStart = "started"
	EventEnd   = "ended"
	EventCall  = "call" // the row tells the whole call
)

// Call is a call, or one event of it at Base.Time. ID joins the events of one call; an Emitter does it.
type Call struct {
	Base
	ID, Event, Kind, Outcome string
	From                     *Person
	Owner                    Person
	Thread                   Thread
	End                      *records.Time // of a whole call
	DurationS                *float64
	Deleted                  map[string]any
}

// Record is the record of c. The end of a call alone does not say who called.
func (c Call) Record() records.Record {
	cl := call.Call{Direction: call.DirUnknown, Outcome: c.Outcome, Kind: c.Kind, Service: c.App, DurationS: c.DurationS, Deleted: c.Deleted, Raw: c.Raw}
	id, ok := rowcell.Ident([]byte(c.ID))
	rowcell.PutText(c.Raw, "call_id", id)
	if !ok {
		c.Raw["call_id_state"] = rowcell.StateTooLong
	}
	c.Raw["event"] = c.Event
	people := c.Thread.clean(c.App, c.Raw)
	if c.Event == EventEnd {
		c.Raw["time_of"] = "end" // a record has no end without a start
	} else {
		cl.Direction = direction(c.From, c.Owner)
	}
	if c.From != nil {
		from := c.From.clean(c.Raw, "from")
		c.Raw["from"] = from.raw()
		if cl.Direction == call.DirIn {
			cl.Address, cl.NameCached = from.Address(c.App), from.Shown()
		}
	}
	if cl.Direction != call.DirIn && c.Thread.Known && len(c.Thread.People) == 1 && len(people) == 1 {
		cl.Address, cl.NameCached = people[0].Address(c.App), people[0].Shown()
	}
	th := map[string]any{}
	t := c.Thread.typed(c.App, c.Raw, people)
	rowcell.PutText(th, "id", t.ID)
	rowcell.PutText(th, "title", t.Title)
	if t.Group != nil {
		th["group"] = *t.Group
	}
	if len(t.Members) > 0 {
		members := make([]any, len(t.Members))
		for i, m := range t.Members {
			members[i] = m
		}
		th["members"] = members
	}
	if len(th) > 0 {
		c.Raw["thread"] = th
	}
	rec := c.record(call.Type)
	rec.TimeEnd, rec.Deleted = c.End, c.Deleted != nil
	rec.Summary, rec.Payload = call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return rec
}

// Contact is the record of a person; ok is false for one without a usable id.
func Contact(b Base, p Person) (rec records.Record, ok bool) {
	addr := p.Address(b.App)
	if addr == "" {
		return records.Record{}, false
	}
	p = p.clean(b.Raw, "contact")
	for k, v := range p.raw() {
		b.Raw[k] = v
	}
	ct := contact.Contact{DisplayName: p.Shown(), SourceID: p.ID, IMs: []contact.Value{{Value: addr, Kind: b.App}}, Raw: b.Raw}
	lines := []string{addr}
	if p.Username != "" {
		ct.IMs = append(ct.IMs, contact.Value{Value: p.Username, Kind: b.App + "_username"})
		lines = append([]string{p.Username}, lines...)
	}
	if p.Name != "" && p.Name != p.Username {
		lines = append([]string{p.Name}, lines...)
	}
	rec = b.record(contact.Type)
	rec.Body, rec.Summary, rec.Payload = strings.Join(lines, "\n"), contact.Summary(ct), ct.Payload()
	return rec, true
}
