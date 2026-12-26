// Package chat turns what a messaging application's parser decoded (a message, one event of a call, a person) into
// records, with one set of rules for every application.
package chat

import (
	"maps"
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

// The limits of what is kept of people: names are repeated in every record of a conversation.
const (
	maxPeople = 64      // people one message or call lists; the total is stated
	maxRoster = 1000    // people kept of one conversation; the total is stated
	maxName   = 4 << 10 // bytes of a name or title; a cut one is flagged
)

// Person is an account of the application. ID is its stable identifier: a user name can be changed and given away.
type Person struct {
	ID, Name, Username string
	Phones             []string       // as stored; only a contact record has them
	Raw                map[string]any // further values, as stored

	owner, clean, altered bool
	state                 string // why ID is empty although one is stored
}

// text is s as text of a record; altered says that it is not what was stored.
func text(s string) (out string, altered bool) {
	if len(s) > maxName+4 { // more than one character over the limit, so that the rest is not copied
		s = s[:maxName+4]
	}
	cl := common.CleanText([]byte(s), maxName)
	return cl.Text, len(cl.Flags) > 0
}

// StateAltered is the state of an identifier that is no text: without its bytes two of them could look like one.
const StateAltered = "altered"

// ident is s as an identifier of a record, "" with a state when it cannot be one.
func ident(s string) (id, state string) {
	if len(s) > rowcell.MaxAddr {
		return "", rowcell.StateTooLong
	}
	switch id, ok := rowcell.Ident([]byte(s)); {
	case !ok:
		return "", rowcell.StateTooLong
	case id != s:
		return "", StateAltered
	}
	return s, ""
}

// Clean is p with values a record can hold. An identifier over the contract's limit, or with bytes that are no text, is
// none: a cut or altered one names another.
func (p Person) Clean() Person {
	if p.clean {
		return p
	}
	id, state := ident(p.ID)
	name, a := text(p.Name)
	user, b := text(p.Username)
	return Person{ID: id, Name: name, Username: user, Phones: p.Phones, Raw: p.Raw, owner: p.owner, clean: true, altered: a || b, state: state}
}

// Address is the address of a person in records: "<app>:<id>", because the bare numbers of two applications, or a
// number and a phone number, can be equal. It is "" without a usable id.
func (p Person) Address(app string) string {
	id := p.Clean().ID
	if id == "" || len(app)+1+len(id) > rowcell.MaxAddr {
		return ""
	}
	return app + ":" + id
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
	maps.Copy(out, p.Raw)
	rowcell.PutText(out, "id", p.ID)
	rowcell.PutText(out, "id_state", p.state)
	rowcell.PutText(out, "name", p.Name)
	rowcell.PutText(out, "username", p.Username)
	if p.owner {
		out["local_user"] = true
	}
	return out
}

// Roster collects people, each once.
type Roster struct {
	People  []Person // the first of them, clean
	Total   int      // different people with an id
	Unnamed int      // entries without a usable id
	seen    map[string]bool
}

// Add adds p.
func (r *Roster) Add(p Person) {
	p = p.Clean()
	if p.ID == "" {
		r.Unnamed++
		return
	}
	if r.seen[p.ID] {
		return
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	r.seen[p.ID] = true
	r.Total++
	if len(r.People) < maxRoster {
		r.People = append(r.People, p)
	}
}

// Thread is a conversation. Known says that People are all other members; without it the list is not stated as complete.
type Thread struct {
	ID, Title string
	Group     *bool
	People    []Person
	Total     int // the members there are, when People are not all of them
	Known     bool

	clean, altered bool
	state          string
}

// Clean is t with values a record can hold: what a parser keeps between the messages of a conversation.
func (t Thread) Clean() Thread {
	if t.clean {
		return t
	}
	var r Roster
	for _, p := range t.People {
		r.Add(p)
	}
	id, state := ident(t.ID)
	title, altered := text(t.Title)
	return Thread{
		ID: id, Title: title, Group: t.Group, People: r.People, Total: max(t.Total, r.Total+r.Unnamed), Known: t.Known,
		clean: true, altered: altered, state: state,
	}
}

// Size estimates the bytes t holds.
func (t Thread) Size() int {
	n := 256 + len(t.ID) + len(t.Title)
	for _, p := range t.People {
		n += 512 + len(p.ID) + len(p.Name) + len(p.Username)
	}
	return n
}

// Sender is the person with id: the member of t, else one of whom nothing more is known. It is nil without an id.
func (t Thread) Sender(id string) *Person {
	if id == "" {
		return nil
	}
	p := Person{ID: id}.Clean()
	for _, q := range t.People {
		if q = q.Clean(); q.ID != "" && q.ID == p.ID {
			return &q
		}
	}
	return &p
}

// Base is what every record of a row has.
type Base struct {
	App          string // the channel, and the prefix of addresses
	Owner        string // the id of the account the row belongs to; without one the direction is unknown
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

// parties states the owner and the sender in raw, and returns them clean.
func (b Base) parties(from *Person) (owner Person, sender *Person) {
	owner = Person{ID: b.Owner, owner: true}.Clean()
	rowcell.PutText(b.Raw, "owner", owner.ID)
	rowcell.PutText(b.Raw, "owner_state", owner.state)
	if from != nil {
		p := from.Clean()
		p.owner = p.ID != "" && p.ID == owner.ID
		b.Raw["from"], sender = p.raw(), &p
		if p.altered {
			rowcell.ListIn(b.Raw, "text_flags", "from")
		}
	}
	return owner, sender
}

// Message is one message of a conversation. A nil From is a sender the store does not state or that cannot be read; then
// the direction is unknown.
type Message struct {
	Base
	Kind, Status, GUID, TargetGUID string
	From                           *Person
	Thread                         Thread
	Text                           []byte
	Read                           *bool
	Attachments                    []message.Attachment
	Locations                      []message.Location
	Deleted                        map[string]any
}

func direction(from *Person, owner Person) string {
	switch {
	case from == nil || from.ID == "" || owner.ID == "":
		return message.DirUnknown
	case from.ID == owner.ID:
		return message.DirOut
	}
	return message.DirIn
}

// Record is the record of m.
func (m Message) Record() records.Record {
	owner, from := m.parties(m.From)
	msg := message.Message{
		Channel: m.App, Service: m.App, Kind: m.Kind, Status: m.Status, Direction: direction(from, owner), TargetGUID: m.TargetGUID,
		Read: m.Read, Deleted: m.Deleted, Raw: m.Raw,
	}
	msg.Attachments = fit(m.Raw, "attachments_total", m.Attachments, func(a message.Attachment) int { return len(a.SourceRef) + len(a.Name) + len(a.Mime) })
	msg.Locations = fit(m.Raw, "locations_total", m.Locations, func(l message.Location) int { return len(l.Name) + len(l.Address) })
	id, state := ident(m.GUID)
	rowcell.PutText(m.Raw, "guid_state", state)
	msg.GUID = id
	add := func(role string, p Person) {
		if a := p.Address(m.App); a != "" {
			msg.Participants = append(msg.Participants, message.Participant{Role: role, Address: a, Name: p.Shown(), Kind: common.AddressUnknown})
			return
		}
		msg.ParticipantsUnknown = true
	}
	th, people := m.Thread.typed(m.App, m.Raw)
	msg.Thread = th
	msg.ParticipantsUnknown = from == nil || msg.Direction == message.DirUnknown || !m.Thread.Known || m.Raw["thread_people_total"] != nil
	other := ""
	if from != nil {
		other = from.Shown()
		add(message.RoleFrom, *from)
	}
	switch msg.Direction {
	case message.DirIn:
		add(message.RoleTo, owner)
	case message.DirOut:
		other = th.Title
		if other == "" && len(people) == 1 {
			other = people[0].Shown()
		}
		for _, p := range people {
			add(message.RoleTo, p)
		}
	}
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

// fit cuts list to what one record may hold; raw states the length of one that was cut under key.
func fit[T any](raw map[string]any, key string, list []T, size func(T) int) []T {
	n, bytes := 0, 0
	for ; n < min(len(list), rowcell.MaxList); n++ {
		if bytes += size(list[n]); bytes > rowcell.MaxListText {
			break
		}
	}
	if n < len(list) {
		raw[key] = int64(len(list))
	}
	return list[:n]
}

// typed is t as a record has it, and the people the record lists.
func (t Thread) typed(app string, raw map[string]any) (*message.Thread, []Person) {
	t = t.Clean()
	rowcell.PutText(raw, "thread_id_state", t.state)
	altered := t.altered
	out := &message.Thread{ID: t.ID, Title: t.Title, Group: t.Group}
	var people []Person
	for _, p := range t.People[:min(len(t.People), maxPeople)] {
		if a := p.Address(app); a != "" {
			people, out.Members, altered = append(people, p), append(out.Members, a), altered || p.altered
		}
	}
	if altered {
		rowcell.ListIn(raw, "text_flags", "thread")
	}
	if len(people) < t.Total {
		raw["thread_people_total"] = int64(t.Total)
	}
	return out, people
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
	Thread                   Thread
	End                      *records.Time // of a whole call
	DurationS                *float64
	Deleted                  map[string]any
}

// Record is the record of c. The end of a call alone does not say who called.
func (c Call) Record() records.Record {
	cl := call.Call{Direction: call.DirUnknown, Outcome: c.Outcome, Kind: c.Kind, Service: c.App, DurationS: c.DurationS, Deleted: c.Deleted, Raw: c.Raw}
	id, state := ident(c.ID)
	rowcell.PutText(c.Raw, "call_id", id)
	rowcell.PutText(c.Raw, "call_id_state", state)
	c.Raw["event"] = c.Event
	owner, from := c.parties(c.From)
	t, people := c.Thread.typed(c.App, c.Raw)
	if c.Event == EventEnd {
		c.Raw["time_of"] = "end" // a record has no end without a start
	} else {
		cl.Direction = direction(from, owner)
	}
	switch {
	case cl.Direction == call.DirIn:
		cl.Address, cl.NameCached = from.Address(c.App), from.Shown()
	case c.Thread.Known && len(people) == 1 && c.Raw["thread_people_total"] == nil:
		cl.Address, cl.NameCached = people[0].Address(c.App), people[0].Shown()
	}
	th := map[string]any{}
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
	p = p.Clean()
	addr := p.Address(b.App)
	if addr == "" {
		return records.Record{}, false
	}
	owner, _ := b.parties(nil)
	p.owner = p.ID == owner.ID
	maps.Copy(b.Raw, p.raw())
	if p.altered {
		rowcell.ListIn(b.Raw, "text_flags", "contact")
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
	for _, v := range p.Phones {
		if n, _ := ident(v); n != "" && len(ct.Phones) < maxPeople {
			ct.Phones, lines = append(ct.Phones, contact.Value{Value: n}), append(lines, n)
		}
	}
	if len(ct.Phones) < len(p.Phones) {
		b.Raw["phones_total"] = int64(len(p.Phones))
	}
	rec = b.record(contact.Type)
	rec.Body, rec.Summary, rec.Payload = strings.Join(lines, "\n"), contact.Summary(ct), ct.Payload()
	return rec, true
}
