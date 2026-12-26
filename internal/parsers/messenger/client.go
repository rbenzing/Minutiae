package messenger

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The tables of the encrypted conversations. They name people and messages by numbers of this phone.
const (
	tblClient            = "client_messages"
	tblClientThreads     = "client_threads"
	tblClientMembers     = "client_participants"
	tblClientAccounts    = "fb_transport_contacts"
	tblClientAttachments = "client_attachments"
	tblClientCards       = "client_xmas"
	tblClientReactions   = "client_reactions" // iOS 15
	tblClientReactions2  = "client_reactions_v2"
)

// The types of an encrypted message.
const (
	clientText   = 0
	clientLine   = 1 // a line of the app
	clientMedia  = 2
	clientCard   = 3
	clientMarker = 4 // the first row of a conversation, without time and text
	clientUnsent = 5
)

const (
	cardPlace     = 3003
	cardAudioCall = 4000
	cardVideoCall = 4001
)

func clientSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("thread_pk", "integer", true), rowcell.Column("authoritative_ts_ms", "integer", true), rowcell.Column("display_ts_ms", "integer", true),
		rowcell.Column("text", "text", true), rowcell.Column("sender_contact_pk", "integer", true), rowcell.Column("persistent_id", "text", true),
		rowcell.Column("message_content_type", "integer", true), rowcell.Column("message_content_subtype", "integer", false), rowcell.Column("send_status", "integer", false),
		rowcell.Column("reply_message_pk", "integer", false), rowcell.Column("reply_message_text", "text", false), rowcell.Column("is_hidden", "integer", false),
		rowcell.Column("is_tombstoned", "integer", false), rowcell.Column("is_edited", "integer", false), rowcell.Column("edit_count", "integer", false),
		rowcell.Column("is_forwarded", "integer", false), rowcell.Column("is_reply_only", "integer", false), rowcell.Column("message_expire_authoritative_ts_ms", "integer", false),
	}
}

// contact is the account of a contact number of this phone.
func (e *store) contact(m parse.MapContext, pk int64) (answer, error) {
	key := "c" + strconv.FormatInt(pk, 10)
	if a, ok := e.people.Get(m.Input(), key); ok {
		return a, nil
	}
	a := answer{Unknown: map[string]any{}}
	rows, st, err := rowcell.MatchInt(m, tblClientAccounts, "client_contact_pk", pk)
	if err != nil {
		return a, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		a.Undecided = tblClientAccounts
	case len(rows) == 0:
		a.NoRow = true
	default:
		if id, ok := chat.JoinedCells(m, rows[0], a.Unknown, "server_contact_id").Int("server_contact_id"); ok {
			unknown := a.Unknown
			if a, err = e.person(m, id); err != nil {
				return a, err
			}
			rowcell.Merge(nil, unknown, nil, a.Unknown)
			a.Unknown = unknown
		}
	}
	e.people.Put(key, a, 256+len(a.Person.Name)+len(a.Person.Username))
	return a, nil
}

// encrypted is the conversation with the number pk.
func (e *store) encrypted(m parse.MapContext, pk int64) (conversation, error) {
	key := "e" + strconv.FormatInt(pk, 10)
	if cv, ok := e.conversations.Get(m.Input(), key); ok {
		return cv, nil
	}
	cv, err := e.start(m)
	if err != nil {
		return cv, err
	}
	row, st, err := rowcell.GetRow(m, tblClientThreads, pk)
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided:
		cv.Undecided = append(cv.Undecided, tblClientThreads)
	case row == nil:
		cv.State = stateNoThread
	default:
		t := chat.JoinedCells(m, row, cv.Unknown, "persistent_id", "thread_name", "default_thread_name", "is_group_thread")
		cv.Thread.ID, cv.Thread.Title = string(t.Bytes("persistent_id")), string(t.Bytes("thread_name"))
		if name := t.Bytes("default_thread_name"); cv.Thread.Title == "" {
			cv.Thread.Title = string(name)
		}
		if v, ok := t.Int("is_group_thread"); ok {
			group := v != 0
			cv.Thread.Group = &group
		}
	}
	rows, st, err := rowcell.MatchInt(m, tblClientMembers, "thread_pk", pk)
	if err != nil {
		return cv, err
	}
	if st == rowcell.Undecided {
		cv.Undecided = append(cv.Undecided, tblClientMembers)
	}
	if err := e.roster(&cv, rows, func(row parse.Row) (answer, bool, error) {
		who, ok := chat.JoinedCells(m, row, cv.Unknown, "contact_pk").Int("contact_pk")
		if !ok {
			return answer{}, false, nil
		}
		a, err := e.contact(m, who)
		return a, true, err
	}); err != nil {
		return cv, err
	}
	cv.Thread = cv.Thread.Clean()
	cv.Raw["encrypted"] = true
	e.conversations.Put(key, cv, cv.Thread.Size())
	return cv, nil
}

// inThread is the conversation and the sender of an encrypted row: contact is the column with the number of the person,
// and thread is the conversation when the row does not name it itself.
func (e *store) inThread(m parse.MapContext, c rowcell.Cells, base chat.Base, thread *int64, contact string) (cv conversation, from *chat.Person, err error) {
	if v, ok := c.Int("thread_pk"); ok {
		thread = &v
	}
	if thread != nil {
		base.Raw["thread_pk"] = *thread // without the row of the conversation it is all that groups its messages
		cv, err = e.encrypted(m, *thread)
	} else {
		cv, err = e.start(m)
	}
	if err != nil {
		return cv, nil, err
	}
	if thread == nil && base.Unknown["thread_pk"] != nil {
		cv.Undecided = append(cv.Undecided[:len(cv.Undecided):len(cv.Undecided)], tblClientThreads)
	}
	pk, ok := c.Int(contact)
	if !ok {
		return cv, nil, nil
	}
	a, err := e.contact(m, pk)
	if err != nil {
		return cv, nil, err
	}
	a.state(base)
	if a.Person.ID == "" {
		base.Raw[contact] = pk
		return cv, nil, nil
	}
	return cv, cv.from(a.Person), nil
}

// sentAt is the time of an encrypted row: the one of the sender, else the one the phone shows.
func sentAt(base *chat.Base, c rowcell.Cells) {
	base.Time = c.Time("authoritative_ts_ms")
	if shown := c.Time("display_ts_ms"); base.Time == nil && shown != nil {
		base.Time, base.Raw["time_from"] = shown, "display_ts_ms"
	}
}

func clientMapping() parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: tblClient, Columns: clientSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := base.CellsOf(m, clientSpecs())
		sentAt(&base, c)
		stamp(&base, c, "message_expire_authoritative_ts_ms", "expires")
		c.Kept("message_content_subtype", "is_hidden", "is_tombstoned", "is_edited", "edit_count", "is_forwarded", "is_reply_only")
		rowcell.PutText(raw, "reply_message_text", c.Text("reply_message_text"))
		cv, from, err := e.inThread(m, c, base, nil, "sender_contact_pk")
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		msg := chat.Message{Base: base, Kind: message.KindUnknown, GUID: string(c.Bytes("persistent_id")), Thread: cv.Thread, From: from, Text: c.Bytes("text")}
		msg.Status = status(c, "send_status", from, cv.Owner)
		if pk, ok := c.Int("reply_message_pk"); ok {
			raw["reply_message_pk"] = pk
			target, _, err := clientTarget(m, pk, &base)
			if err != nil {
				return nil, err
			}
			msg.TargetGUID = target
		}
		var ct content
		if err := clientFiles(m, &base, &ct); err != nil {
			return nil, err
		}
		typ, ok := c.Int("message_content_type")
		if ok {
			raw["message_content_type"] = typ
		}
		special := true
		switch {
		case ok && typ == clientUnsent:
			msg.Deleted = map[string]any{"source": tblClient + ".message_content_type"}
			rowcell.PutText(raw, "app_text", c.Text("text")) // "You unsent a message": words of the app
			msg.Text = nil
		case raw["is_tombstoned"] != nil:
			msg.Deleted = map[string]any{"source": tblClient + ".is_tombstoned"}
		case ok && typ == clientLine:
			msg.Kind = message.KindSystem
		case ok && typ == clientMarker:
			msg.Kind = message.KindSystem
			raw["item_type"] = "conversation-start"
		default:
			special = false
			missing := (typ == clientMedia || typ == clientCard) && !ct.media && !ct.calls && len(ct.places) == 0
			ct.other = ct.other || missing || ok && (typ < clientText || typ > clientUnsent)
		}
		ct.fill(&msg, special)
		return []records.Record{msg.Record()}, nil
	}}
}

// clientTarget is the id of the message with the number pk, and the number of its conversation.
func clientTarget(m parse.MapContext, pk int64, base *chat.Base) (guid string, thread *int64, err error) {
	row, st, err := rowcell.GetRow(m, tblClient, pk)
	switch {
	case err != nil:
		return "", nil, err
	case st == rowcell.Undecided:
		rowcell.UndecidedJoin(base.Raw, tblClient)
		return "", nil, nil
	case row == nil:
		base.Raw["target_state"] = stateNoTarget
		return "", nil, nil
	}
	c := chat.JoinedCells(m, row, base.Unknown, "persistent_id", "thread_pk")
	if v, ok := c.Int("thread_pk"); ok {
		thread = &v
	}
	id, ok := rowcell.Ident(c.Bytes("persistent_id"))
	if !ok {
		base.Raw["target_state"] = rowcell.StateTooLong
	}
	return id, thread, nil
}

// clientFiles reads the attachments of the row. The tokens beside them, which open the files, are not read.
func clientFiles(m parse.MapContext, base *chat.Base, ct *content) error {
	pk, ok := base.Row.Rowid()
	if !ok {
		rowcell.UndecidedJoin(base.Raw, tblClientAttachments) // they are found by the number the row has lost
		return nil
	}
	rows, st, err := rowcell.MatchInt(m, tblClientAttachments, "message_pk", pk)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(base.Raw, tblClientAttachments)
	}
	for i, row := range rows {
		if i == maxFiles {
			ct.cards.Total += len(rows) - i
			break
		}
		c := chat.JoinedCells(m, row, base.Unknown, "attachment_type", "persistent_id", "filename", "mime_type", "filesize", "width", "height", "playable_duration_ms")
		d := map[string]any{}
		typ, _ := card(base.Raw, c, d, "attachment_type")
		if typ == attachmentCard {
			if err := clientCards(m, base, row, d, ct); err != nil {
				return err
			}
		} else {
			ct.file(base.Raw, c.Bytes("persistent_id"), c.Bytes("filename"), c.Bytes("mime_type"), size(c))
			numbers(c, d, "width", "height", "playable_duration_ms")
		}
		ct.cards.Add(d)
	}
	return nil
}

// clientCards reads the card of the attachment in row into d.
func clientCards(m parse.MapContext, base *chat.Base, row parse.Row, d map[string]any, ct *content) error {
	pk, ok := row.Rowid()
	if !ok {
		ct.other = true
		return nil
	}
	rows, st, err := rowcell.MatchInt(m, tblClientCards, "attachment_pk", pk)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(base.Raw, tblClientCards)
	}
	if len(rows) != 1 {
		ct.other = true
		return nil
	}
	c := chat.JoinedCells(m, rows[0], base.Unknown, "target_type", "default_cta", "title_text", "subtitle_text")
	target, ok := c.Int("target_type")
	if ok {
		d["target_type"] = target
	}
	for _, col := range []string{"title_text", "subtitle_text"} {
		rowcell.PutText(d, col, chat.Short(base.Raw, "attachments", c.Bytes(col), maxField))
	}
	switch target {
	case cardAudioCall, cardVideoCall:
		ct.calls = true
	case cardPlace:
		link := string(c.Bytes("default_cta"))
		var lat, lon any
		if v := query(link, "lat"); v != "" {
			lat = degrees(v)
		}
		if v := query(link, "long"); v != "" {
			lon = degrees(v)
		}
		address, _ := d["subtitle_text"].(string)
		ct.place(message.LocationShared, lat, lon, address)
	default:
		ct.other = true
	}
	return nil
}

func clientReactionSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("message_pk", "integer", true), rowcell.Column("reactor_contact_pk", "integer", true), rowcell.Column("reaction", "text", true),
		rowcell.Column("authoritative_ts_ms", "integer", false), rowcell.Column("display_ts_ms", "integer", false), rowcell.Column("thread_pk", "integer", false),
		rowcell.Column("authoritative_reaction", "text", false), rowcell.Column("has_pending_optimistic_reaction", "integer", false),
	}
}

func clientReactionMapping(table string) parse.TableMapping {
	e := &store{}
	return parse.TableMapping{Table: table, Columns: clientReactionSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		c := base.CellsOf(m, clientReactionSpecs())
		sentAt(&base, c)
		var target string
		var thread *int64
		if pk, ok := c.Int("message_pk"); ok {
			base.Raw["message_pk"] = pk
			if target, thread, err = clientTarget(m, pk, &base); err != nil {
				return nil, err
			}
		}
		cv, from, err := e.inThread(m, c, base, thread, "reactor_contact_pk")
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		c.Kept("has_pending_optimistic_reaction")
		if server := c.Text("authoritative_reaction"); server != c.Text("reaction") {
			rowcell.PutText(base.Raw, "authoritative_reaction", server)
		}
		msg := chat.Message{Base: base, Kind: message.KindReaction, TargetGUID: target, Thread: cv.Thread, From: from, Text: c.Bytes("reaction")}
		if len(msg.Text) == 0 {
			base.Raw["content_state"] = stateNotRead // perhaps a reaction that was taken back
		}
		return []records.Record{msg.Record()}, nil
	}}
}
