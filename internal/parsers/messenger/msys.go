package messenger

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblUser        = "_user_info"
	tblContacts    = "contacts"
	tblThreads     = "threads"
	tblMembers     = "participants"
	tblMessages    = "messages"
	tblAttachments = "attachments"
	tblLinks       = "attachment_ctas"
	tblReactions   = "reactions"
	tblCalls       = "call_log"
)

// The types of a conversation that were seen, both of two people.
const (
	threadPair      = 1
	threadEncrypted = 15
)

// The types of an attachment, in both sets of tables.
const (
	attachmentImage = 2
	attachmentCard  = 7
)

func contactSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("id", "integer", true), rowcell.Column("name", "text", true), rowcell.Column("username", "text", false),
		rowcell.Column("phone_number", "text", false), rowcell.Column("email_address", "text", false), rowcell.Column("contact_type", "integer", false),
		rowcell.Column("blocked_by_viewer_status", "integer", false), rowcell.Column("blocked_since_timestamp_ms", "integer", false),
	}
}

func contactOf(c rowcell.Cells) (p chat.Person) {
	if id, ok := c.Int("id"); ok {
		p.ID = strconv.FormatInt(id, 10)
	}
	p.Name, p.Username = string(c.Bytes("name")), string(c.Bytes("username"))
	return p
}

// answer is a person or account, and what is not known of it.
type answer struct {
	Person    chat.Person
	Undecided string // the table whose join has no answer
	NoRow     bool
	Unknown   map[string]any
}

// state states what is not known of the one who wrote.
func (a answer) state(base chat.Base) {
	if a.Undecided != "" {
		rowcell.UndecidedJoin(base.Raw, a.Undecided)
	}
	if a.NoRow {
		base.Raw["sender_state"] = statePerson
	}
	rowcell.Merge(base.Raw, base.Unknown, nil, a.Unknown)
}

// store reads the joined tables of the newer database.
type store struct {
	people        chat.Cache[answer]
	conversations chat.Cache[conversation]
}

// owner is the account of the database.
func (e *store) owner(m parse.MapContext) (answer, error) {
	if a, ok := e.people.Get(m.Input(), tblUser); ok {
		return a, nil
	}
	a := answer{Unknown: map[string]any{}}
	row, st, err := rowcell.GetRow(m, tblUser, 1)
	if err != nil {
		return a, err
	}
	if st == rowcell.Undecided {
		a.Undecided = tblUser
	} else if row != nil {
		if id, ok := chat.JoinedCells(m, row, a.Unknown, "facebook_user_id").Int("facebook_user_id"); ok {
			a.Person.ID = strconv.FormatInt(id, 10)
		}
	}
	e.people.Put(tblUser, a, 64)
	return a, nil
}

// person is the account id with the names it has in contacts. An account that is not there is known by its id alone.
func (e *store) person(m parse.MapContext, id int64) (answer, error) {
	key := strconv.FormatInt(id, 10)
	if a, ok := e.people.Get(m.Input(), key); ok {
		return a, nil
	}
	a := answer{Person: chat.Person{ID: key}, Unknown: map[string]any{}}
	rows, st, err := rowcell.MatchInt(m, tblContacts, "id", id)
	if err != nil {
		return a, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		a.Undecided = tblContacts
	case len(rows) == 1:
		a.Person = contactOf(chat.JoinedCells(m, rows[0], a.Unknown, "id", "name", "username"))
		a.Person.ID = key
	}
	a.Person = a.Person.Clean()
	e.people.Put(key, a, 256+len(a.Person.Name)+len(a.Person.Username))
	return a, nil
}

// start is a conversation of which only the owner is known.
func (e *store) start(m parse.MapContext) (conversation, error) {
	own, err := e.owner(m)
	cv := conversation{Owner: own.Person.ID, Unknown: map[string]any{}, Raw: map[string]any{}}
	rowcell.Merge(cv.Raw, cv.Unknown, nil, own.Unknown)
	if own.Undecided != "" {
		cv.Undecided = []string{own.Undecided}
	}
	return cv, err
}

// roster reads the members, of which the column col gives the account.
func (e *store) roster(cv *conversation, rows []parse.Row, account func(parse.Row) (answer, bool, error)) error {
	var people chat.Roster
	own, whole := false, true
	for _, row := range rows {
		a, ok, err := account(row)
		if err != nil {
			return err
		}
		rowcell.Merge(cv.Raw, cv.Unknown, nil, a.Unknown)
		switch {
		case !ok:
			whole = false
		case a.Person.ID != "" && a.Person.ID == cv.Owner:
			own = true
		default:
			people.Add(a.Person)
		}
		if a.Undecided != "" && !slices.Contains(cv.Undecided, a.Undecided) {
			cv.Undecided = append(cv.Undecided, a.Undecided)
		}
	}
	cv.members(people, own, whole)
	return nil
}

// conversation is the one a row names with the key in its column thread_key.
func (e *store) conversation(m parse.MapContext, c rowcell.Cells) (conversation, error) {
	id, ok := c.Int("thread_key")
	if !ok {
		cv, err := e.start(m)
		if c.Unknown["thread_key"] != nil {
			cv.Undecided = append(cv.Undecided, tblThreads)
		} else {
			cv.State = stateNoThread
		}
		return cv, err
	}
	key := "t" + strconv.FormatInt(id, 10)
	if cv, ok := e.conversations.Get(m.Input(), key); ok {
		return cv, nil
	}
	cv, err := e.start(m)
	if err != nil {
		return cv, err
	}
	cv.Thread.ID = key[1:]
	rows, st, err := rowcell.MatchInt(m, tblThreads, "thread_key", id)
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		cv.Undecided = append(cv.Undecided, tblThreads)
	case len(rows) == 0:
		cv.State = stateNoThread
	default:
		t := chat.JoinedCells(m, rows[0], cv.Unknown, "thread_name", "thread_type")
		cv.Thread.Title = string(t.Bytes("thread_name"))
		if v, ok := t.Int("thread_type"); ok {
			cv.Raw["thread_type"] = v
			if v == threadPair || v == threadEncrypted {
				no := false
				cv.Thread.Group = &no
			}
		}
	}
	rows, st, err = rowcell.MatchInt(m, tblMembers, "thread_key", id)
	if err != nil {
		return cv, err
	}
	if st == rowcell.Undecided {
		cv.Undecided = append(cv.Undecided, tblMembers)
	}
	if err := e.roster(&cv, rows, func(row parse.Row) (answer, bool, error) {
		who, ok := chat.JoinedCells(m, row, cv.Unknown, "contact_id").Int("contact_id")
		if !ok {
			return answer{}, false, nil
		}
		a, err := e.person(m, who)
		return a, true, err
	}); err != nil {
		return cv, err
	}
	cv.Thread = cv.Thread.Clean()
	e.conversations.Put(key, cv, cv.Thread.Size())
	return cv, nil
}

// sender is the account in the column col of a row.
func (e *store) sender(m parse.MapContext, c rowcell.Cells, col string, base chat.Base, cv *conversation) (*chat.Person, error) {
	id, ok := c.Int(col)
	if !ok {
		return nil, nil
	}
	a, err := e.person(m, id)
	if err != nil {
		return nil, err
	}
	a.state(base)
	return cv.from(a.Person), nil
}

func contactMapping() parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: tblContacts, Columns: contactSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		own, err := e.owner(m)
		if err != nil {
			return nil, err
		}
		base.Owner = own.Person.ID
		own.state(base)
		c := base.CellsOf(m, contactSpecs())
		p := contactOf(c)
		if phone := string(c.Bytes("phone_number")); phone != "" {
			p.Phones = []string{phone}
		}
		rowcell.PutText(base.Raw, "email", c.TextAs("email_address", "email"))
		c.Kept("contact_type", "blocked_by_viewer_status")
		stamp(&base, c, "blocked_since_timestamp_ms", "blocked")
		return one(base, p)
	}}
}

// one is the contact of an account.
func one(base chat.Base, p chat.Person) ([]records.Record, error) {
	rec, ok := chat.Contact(base, p)
	if !ok {
		return nil, rowrun.Unmappable("the account has no usable id")
	}
	return []records.Record{rec}, nil
}

// stamp names the time in col, which is 0 when there is none.
func stamp(base *chat.Base, c rowcell.Cells, col, kind string) {
	if v, ok := c.Int(col); ok && v != 0 {
		base.Named(kind, c.Time(col))
	}
}

func messageSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("thread_key", "integer", true), rowcell.Column("timestamp_ms", "integer", true), rowcell.Column("message_id", "text", true),
		rowcell.Column("text", "text", true), rowcell.Column("sender_id", "integer", true), rowcell.Column("offline_threading_id", "text", false),
		rowcell.Column("sticker_id", "integer", false), rowcell.Column("is_admin_message", "integer", false), rowcell.Column("is_unsent", "integer", false),
		rowcell.Column("unsent_timestamp_ms", "integer", false), rowcell.Column("send_status_v2", "integer", false), rowcell.Column("reply_source_id", "text", false),
		rowcell.Column("reply_message_text", "text", false), rowcell.Column("edit_count", "integer", false), rowcell.Column("is_forwarded", "integer", false),
		rowcell.Column("device_received_timestamp_ms", "integer", false),
	}
}

const sentStatus = 2 // the only send_status that was seen

// status is what the state of a message says in the direction it has.
func status(c rowcell.Cells, col string, from *chat.Person, owner string) string {
	v, ok := c.Int(col)
	if !ok {
		return ""
	}
	c.Raw[col] = v
	switch {
	case v != sentStatus || from == nil || from.ID == "" || owner == "":
		return ""
	case from.ID == owner:
		return message.StatusSent
	}
	return message.StatusReceived
}

func messageMapping() parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: tblMessages, Columns: messageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := base.CellsOf(m, messageSpecs())
		base.Time = c.Time("timestamp_ms")
		stamp(&base, c, "device_received_timestamp_ms", "received")
		stamp(&base, c, "unsent_timestamp_ms", "unsent")
		c.Kept("sticker_id", "is_admin_message", "is_unsent", "edit_count", "is_forwarded")
		rowcell.PutText(raw, "offline_threading_id", c.Text("offline_threading_id"))
		rowcell.PutText(raw, "reply_message_text", c.Text("reply_message_text"))
		cv, err := e.conversation(m, c)
		if err != nil {
			return nil, err
		}
		from, err := e.sender(m, c, "sender_id", base, &cv)
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		msg := chat.Message{Base: base, Kind: message.KindUnknown, GUID: string(c.Bytes("message_id")), Thread: cv.Thread, From: from, Text: c.Bytes("text")}
		msg.TargetGUID = c.IDText("reply_source_id", "reply_source_id")
		msg.Status = status(c, "send_status_v2", from, cv.Owner)
		var ct content
		if err := attachments(m, &base, msg.GUID, &ct); err != nil {
			return nil, err
		}
		if raw["sticker_id"] != nil {
			ct.media = true
		}
		special := true
		switch {
		case raw["is_unsent"] != nil:
			msg.Deleted = map[string]any{"source": tblMessages + ".is_unsent"}
		case raw["is_admin_message"] != nil:
			msg.Kind = message.KindSystem
		default:
			special = false
		}
		ct.fill(&msg, special)
		return []records.Record{msg.Record()}, nil
	}}
}

// attachments reads what the message id has. The keys and the signed addresses beside them are not read.
func attachments(m parse.MapContext, base *chat.Base, id string, ct *content) error {
	if id == "" {
		return nil
	}
	rows, st, err := rowcell.MatchText(m, tblAttachments, "message_id", []byte(id))
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(base.Raw, tblAttachments)
	}
	var links map[string][]link
	for i, row := range rows {
		if i == maxFiles { // each message with this id reads them again
			ct.cards.Total += len(rows) - i
			break
		}
		c := chat.JoinedCells(m, row, base.Unknown, "attachment_type", "attachment_fbid", "filename", "filesize", "playable_url_mime_type", "preview_url_mime_type",
			"playable_duration_ms", "preview_width", "preview_height", "default_cta_type", "default_cta_id", "title_text", "subtitle_text", "description_text")
		d := map[string]any{}
		typ, _ := card(base.Raw, c, d, "attachment_type", "default_cta_type", "title_text", "subtitle_text", "description_text")
		if typ == attachmentCard {
			kind, _ := d["default_cta_type"].(string)
			switch {
			case strings.HasPrefix(kind, "xma_rtc_"):
				ct.calls = true
			case strings.Contains(kind, "location"):
				if links == nil {
					if links, err = linkedPlaces(m, base, id); err != nil {
						return err
					}
				}
				want, named := c.Int("default_cta_id")
				at, ok := positionOf(links[string(c.Bytes("attachment_fbid"))], want, named)
				if !ok {
					rowcell.UndecidedJoin(base.Raw, tblLinks)
				}
				address, _ := d["subtitle_text"].(string)
				ct.place(message.LocationUnknown, at.lat, at.lon, address) // the app calls a pinned place and a live one the same
			default: // also "Location sharing ended"
				ct.other = true
			}
		} else {
			mime := c.Bytes("playable_url_mime_type")
			if len(mime) == 0 && typ == attachmentImage {
				mime = c.Bytes("preview_url_mime_type")
			}
			ct.file(base.Raw, c.Bytes("attachment_fbid"), c.Bytes("filename"), mime, size(c))
		}
		numbers(c, d, "preview_width", "preview_height", "playable_duration_ms")
		ct.cards.Add(d)
	}
	return nil
}

// card reads the type and the texts of an attachment into d.
func card(raw map[string]any, c rowcell.Cells, d map[string]any, typeCol string, texts ...string) (typ int64, ok bool) {
	if typ, ok = c.Int(typeCol); ok {
		d["type"] = typ
	}
	for _, col := range texts {
		rowcell.PutText(d, col, chat.Short(raw, "attachments", c.Bytes(col), maxField))
	}
	return typ, ok
}

func size(c rowcell.Cells) *int64 {
	if v, ok := c.Int("filesize"); ok {
		return &v
	}
	return nil
}

func numbers(c rowcell.Cells, d map[string]any, cols ...string) {
	for _, col := range cols {
		if v, ok := c.Int(col); ok && v != 0 {
			d[col] = v
		}
	}
}

// position is a latitude and a longitude as the arguments of message.NewLocation.
type position struct{ lat, lon any }

// link is what the link with a number opens.
type link struct {
	id int64
	at position
}

// positionOf is the position the link want of a card opens. A card that names none of its links has a position when they
// do not differ in it; ok is false when they do.
func positionOf(links []link, want int64, named bool) (at position, ok bool) {
	for _, l := range links {
		if named && l.id == want {
			return l.at, true
		}
	}
	for _, l := range links {
		_, lat := l.at.lat.(float64)
		_, lon := l.at.lon.(float64)
		switch {
		case !lat || !lon:
			if at.lat == nil {
				at = l.at // no position, and said to be none
			}
		case isPosition(at) && at != l.at:
			return position{}, false
		default:
			at = l.at
		}
	}
	return at, true
}

// linkedPlaces reads the positions the links of the message id open, "<latitude>,<longitude>", by the id of their card.
func linkedPlaces(m parse.MapContext, base *chat.Base, id string) (map[string][]link, error) {
	rows, st, err := rowcell.MatchText(m, tblLinks, "message_id", []byte(id))
	if err != nil {
		return nil, err
	}
	if st == rowcell.Undecided || len(rows) > maxFiles {
		rowcell.UndecidedJoin(base.Raw, tblLinks)
	}
	out := map[string][]link{}
	for _, row := range rows[:min(len(rows), maxFiles)] {
		c := chat.JoinedCells(m, row, base.Unknown, "cta_id", "attachment_fbid", "native_url")
		card := string(c.Bytes("attachment_fbid"))
		lat, lon := pair(string(c.Bytes("native_url")))
		pk, _ := c.Int("cta_id")
		out[card] = append(out[card], link{pk, position{lat, lon}})
	}
	return out, nil
}

func reactionSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("thread_key", "integer", true), rowcell.Column("message_id", "text", true), rowcell.Column("actor_id", "integer", true),
		rowcell.Column("reaction", "text", true), rowcell.Column("timestamp_ms", "integer", false), rowcell.Column("reaction_creation_timestamp_ms", "integer", false),
	}
}

func reactionMapping() parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: tblReactions, Columns: reactionSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		c := base.CellsOf(m, reactionSpecs())
		base.Time = c.Time("reaction_creation_timestamp_ms")
		stamp(&base, c, "timestamp_ms", "message_sent") // the time of the message, not of the reaction
		cv, err := e.conversation(m, c)
		if err != nil {
			return nil, err
		}
		from, err := e.sender(m, c, "actor_id", base, &cv)
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		msg := chat.Message{
			Base: base, Kind: message.KindReaction, TargetGUID: c.IDText("message_id", "message_id"), Thread: cv.Thread, From: from, Text: c.Bytes("reaction"),
		}
		return []records.Record{msg.Record()}, nil
	}}
}

func callSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("thread_key", "integer", true), rowcell.Column("call_media_type", "integer", true), rowcell.Column("call_state", "integer", true),
		rowcell.Column("call_direction", "integer", true), rowcell.Column("call_timestamp_ms", "integer", true), rowcell.Column("call_duration", "integer", true),
		rowcell.Column("call_type", "integer", false), rowcell.Column("call_encryption_type", "integer", false), rowcell.Column("has_been_seen", "integer", false),
	}
}

// The values of call_log.
const (
	callAudio, callVideo                                         = 1, 2
	callOut, callIn                                              = 1, 2
	callConnected, callMissed, callUnanswered, callConnectedSafe = 1, 2, 3, 5
)

func callMapping() parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: tblCalls, Columns: callSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := base.CellsOf(m, callSpecs())
		base.Time = c.Time("call_timestamp_ms")
		cv, err := e.conversation(m, c)
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		two := cv.Thread.Group != nil && !*cv.Thread.Group
		cv.Thread.Known = cv.Thread.Known && two // the one other member of a group is not all who could call
		cl := chat.Call{Base: base, Event: chat.EventCall, Kind: call.KindUnknown, Outcome: call.OutcomeUnknown, Thread: cv.Thread}
		number := func(col string) int64 {
			v, ok := c.Int(col)
			if ok {
				raw[col] = v
			}
			return v
		}
		for _, col := range []string{"call_type", "call_encryption_type", "has_been_seen"} {
			number(col)
		}
		switch number("call_media_type") {
		case callAudio:
			cl.Kind = call.KindVoice
		case callVideo:
			cl.Kind = call.KindVideo
		}
		cl.DurationS = ended(raw, number("call_duration"))
		direction := number("call_direction")
		switch {
		case direction == callOut && cv.Owner != "":
			cl.From = &chat.Person{ID: cv.Owner}
		case direction == callIn && cv.Thread.Known && len(cv.Thread.People) == 1 && cv.Thread.Total == 1:
			cl.From = &cv.Thread.People[0]
		}
		switch st := number("call_state"); {
		case (st == callConnected || st == callConnectedSafe) && cl.DurationS != nil:
			cl.Outcome = call.OutcomeAnswered
		case st == callMissed && direction == callIn:
			cl.Outcome = call.OutcomeMissed
		}
		return []records.Record{cl.Record()}, nil
	}}
}

// ended is the duration of a call that has one: the stored time is then the end of the call.
func ended(raw map[string]any, seconds int64) *float64 {
	const most = 1 << 31 // no call takes that long
	if seconds <= 0 || seconds > most {
		return nil
	}
	raw["time_of"] = "end"
	d := float64(seconds)
	return &d
}
