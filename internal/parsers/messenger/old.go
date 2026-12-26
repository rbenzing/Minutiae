package messenger

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The tables of threads_db2; messages, threads and the members have other columns than in the newer database.
const (
	tblUsers      = "thread_users"
	tblOldMembers = "thread_participants"
)

// The types of an old message. A missing one is an ordinary message.
const (
	oldPlaceholder = -1
	oldOrdinary    = 0
	oldLine        = 8 // a line of the app
	oldEvent       = 9 // a line with an event, such as a call
)

func oldSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("msg_id", "text", true), rowcell.Column("thread_key", "text", true), rowcell.Column("text", "text", true),
		rowcell.Column("sender", "text", true), rowcell.Column("timestamp_ms", "integer", true), rowcell.Column("timestamp_sent_ms", "integer", false),
		rowcell.Column("attachments", "text", false), rowcell.Column("shares", "text", false), rowcell.Column("sticker_id", "text", false),
		rowcell.Column("msg_type", "integer", false), rowcell.Column("coordinates", "text", false), rowcell.Column("offline_threading_id", "text", false),
		rowcell.Column("send_error", "text", false), rowcell.Column("generic_admin_message_extensible_data", "text", false),
		rowcell.Column("unsent_timestamp_ms", "integer", false), rowcell.Column("message_replied_to_id", "text", false),
	}
}

func userSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("user_key", "text", true), rowcell.Column("name", "text", true), rowcell.Column("username", "text", false),
		rowcell.Column("first_name", "text", false), rowcell.Column("last_name", "text", false), rowcell.Column("is_friend", "integer", false),
		rowcell.Column("is_blocked_by_viewer", "integer", false), rowcell.Column("is_message_blocked_by_viewer", "integer", false),
	}
}

// account is the id in "FACEBOOK:<id>". Another kind of key, such as one of a phone contact, is no account.
func account(key string) string {
	id, ok := strings.CutPrefix(key, "FACEBOOK:")
	if !ok || !chat.Digits(id) {
		return ""
	}
	return id
}

// keyed is p with the account of the key it is stored under; a key that is no account is kept beside it.
func keyed(p chat.Person, key string) chat.Person {
	if p.ID = account(key); p.ID == "" && key != "" {
		raw := map[string]any{}
		rowcell.PutText(raw, "user_key", chat.Short(raw, "user_key", []byte(key), rowcell.MaxAddr))
		p.Raw = raw
	}
	return p
}

func userMapping() parse.TableMapping {
	return parse.TableMapping{Table: tblUsers, Columns: userSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		c := base.CellsOf(m, userSpecs())
		for _, col := range []string{"first_name", "last_name"} {
			rowcell.PutText(base.Raw, col, c.Text(col))
		}
		c.Kept("is_friend", "is_blocked_by_viewer", "is_message_blocked_by_viewer")
		return one(base, keyed(chat.Person{Name: string(c.Bytes("name")), Username: string(c.Bytes("username"))}, string(c.Bytes("user_key"))))
	}}
}

type oldStore struct{ conversations chat.Cache[conversation] }

// conversation reads the one with key. Whose the database is, is told only by the key of a conversation of two:
// ONE_TO_ONE:<other>:<owner>.
func (e *oldStore) conversation(m parse.MapContext, key string) (conversation, error) {
	if cv, ok := e.conversations.Get(m.Input(), key); ok {
		return cv, nil
	}
	cv := conversation{Thread: chat.Thread{ID: key}, Unknown: map[string]any{}, Raw: map[string]any{}}
	if two, ok := strings.CutPrefix(key, "ONE_TO_ONE:"); ok {
		no := false
		cv.Thread.Group = &no
		if other, owner, ok := strings.Cut(two, ":"); ok && chat.Digits(other) && chat.Digits(owner) {
			cv.Owner = owner
		}
	}
	rows, st, err := rowcell.MatchText(m, tblThreads, "thread_key", []byte(key))
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		cv.Undecided = append(cv.Undecided, tblThreads)
	case len(rows) == 0:
		cv.State = stateNoThread
	default:
		cv.Thread.Title = string(chat.JoinedCells(m, rows[0], cv.Unknown, "name").Bytes("name"))
	}
	rows, st, err = rowcell.MatchText(m, tblOldMembers, "thread_key", []byte(key))
	if err != nil {
		return cv, err
	}
	if st == rowcell.Undecided {
		cv.Undecided = append(cv.Undecided, tblOldMembers)
	}
	var people chat.Roster
	own, undecided, whole := false, false, true
	for _, row := range rows {
		c := chat.JoinedCells(m, row, cv.Unknown, "user_key", "type")
		if typ := c.Text("type"); typ != "PARTICIPANT" { // also people who asked to join, or who only gave a name
			whole = whole && typ != ""
			continue
		}
		user := c.Bytes("user_key")
		p := keyed(chat.Person{}, string(user))
		if p.ID != "" && p.ID == cv.Owner {
			own = true
			continue
		}
		if p.ID != "" {
			users, st, err := rowcell.MatchText(m, tblUsers, "user_key", user)
			if err != nil {
				return cv, err
			}
			if undecided = undecided || st == rowcell.Undecided || len(users) > 1; st == rowcell.Joined && len(users) == 1 {
				u := chat.JoinedCells(m, users[0], cv.Unknown, "name", "username")
				p.Name, p.Username = string(u.Bytes("name")), string(u.Bytes("username"))
			}
		}
		people.Add(p)
	}
	if undecided {
		cv.Undecided = append(cv.Undecided, tblUsers)
	}
	cv.members(people, own, whole)
	cv.Thread = cv.Thread.Clean()
	e.conversations.Put(key, cv, cv.Thread.Size()+len(cv.Owner))
	return cv, nil
}

// document reads a JSON cell that is there; raw states one that cannot be read under the name of its column.
func document(m parse.MapContext, c rowcell.Cells, col string) any {
	if i := c.Cols.At(col); i < 0 || c.Row.IsNull(i) {
		return nil
	}
	v, state := chat.JSON(m, c, col)
	rowcell.PutText(c.Raw, col+"_state", state)
	return v
}

// object is a document that is one; raw states a document of another form.
func object(m parse.MapContext, c rowcell.Cells, col string) map[string]any {
	v := document(m, c, col)
	o, ok := v.(map[string]any)
	if v != nil && !ok {
		c.Raw[col+"_state"] = stateNotRead
	}
	return o
}

func oldMapping() parse.TableMapping {
	e := &oldStore{}
	return parse.TableMapping{Table: tblMessages, Columns: oldSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := base.CellsOf(m, oldSpecs())
		base.Time = c.Time("timestamp_ms")
		stamp(&base, c, "timestamp_sent_ms", "sent")
		stamp(&base, c, "unsent_timestamp_ms", "unsent")
		for _, col := range []string{"offline_threading_id", "sticker_id", "send_error"} {
			rowcell.PutText(raw, col, c.Text(col))
		}
		cv := conversation{State: stateNoThread}
		if key := string(c.Bytes("thread_key")); key != "" {
			if cv, err = e.conversation(m, key); err != nil {
				return nil, err
			}
		} else if base.Unknown["thread_key"] != nil {
			cv = conversation{Undecided: []string{tblThreads}}
		}
		msg := chat.Message{Kind: message.KindUnknown, GUID: string(c.Bytes("msg_id")), Text: c.Bytes("text")}
		if sender := object(m, c, "sender"); sender != nil {
			msg.From = cv.from(keyed(chat.Person{Name: chat.Str(sender, "name")}, chat.Str(sender, "user_key")))
		}
		cv.state(&base)
		msg.Base, msg.Thread = base, cv.Thread
		msg.TargetGUID = c.IDText("message_replied_to_id", "message_replied_to_id")
		typ, typed := c.Int("msg_type")
		if typed {
			raw["msg_type"] = typ
		}
		if typed && typ == oldEvent {
			event := object(m, c, "generic_admin_message_extensible_data")
			if chat.Str(event, "event") == "one_on_one_call_ended" {
				return []records.Record{oldCall(msg, event).Record()}, nil
			}
			rowcell.PutText(raw, "app_event", chat.Short(raw, "app_event", []byte(chat.Str(event, "event")), maxField))
		}
		var ct content
		oldFiles(m, c, &ct)
		if raw["sticker_id"] != nil {
			ct.media = true
		}
		if i := c.Cols.At("coordinates"); i >= 0 && !c.Row.IsNull(i) && len(c.Bytes("coordinates")) > 0 {
			raw["coordinates_state"] = stateNotRead // no example was seen
		}
		special := true
		switch v, _ := c.Int("unsent_timestamp_ms"); {
		case v != 0:
			msg.Deleted = map[string]any{"source": tblMessages + ".unsent_timestamp_ms"}
		case typed && (typ == oldLine || typ == oldEvent):
			msg.Kind = message.KindSystem
		case typed && typ == oldPlaceholder:
			msg.Kind = message.KindSystem
			raw["item_type"] = "conversation-start"
		default:
			special = false
			ct.other = ct.other || typed && typ != oldOrdinary || base.Unknown["msg_type"] != nil
		}
		if msg.From != nil && msg.From.ID != "" && cv.Owner != "" && msg.From.ID != cv.Owner {
			msg.Status = message.StatusReceived
		}
		ct.fill(&msg, special)
		return []records.Record{msg.Record()}, nil
	}}
}

// oldCall is the call an event line tells. Its time is the end; both ids of the event name one person, and the sender of
// the line is the one who called.
func oldCall(m chat.Message, event map[string]any) chat.Call {
	raw := m.Raw
	rowcell.PutText(raw, "text", rowcell.CleanField(raw, "text", m.Text)) // the line of the app
	cl := chat.Call{Base: m.Base, ID: m.GUID, Event: chat.EventCall, Kind: call.KindUnknown, Outcome: call.OutcomeUnknown, From: m.From, Thread: m.Thread}
	for _, key := range []string{"caller_id", "callee_id"} {
		rowcell.PutText(raw, "event_"+key, chat.Short(raw, "event", []byte(chat.Str(event, key)), rowcell.MaxAddr))
	}
	if video := chat.Flag(event, "video"); video != nil {
		cl.Kind = call.KindVoice
		if *video {
			cl.Kind = call.KindVideo
		}
	}
	if v, ok := event["call_duration"].(int64); ok {
		raw["call_duration"] = v
	} else if event["call_duration"] != nil {
		raw["call_duration_state"] = stateNotRead
	}
	if cl.DurationS = ended(raw, chat.Integer(event, "call_duration")); cl.DurationS != nil {
		cl.Outcome = call.OutcomeAnswered
	}
	return cl
}

// oldFiles reads the lists of attachments and of shared links.
func oldFiles(m parse.MapContext, c rowcell.Cells, ct *content) {
	raw := c.Raw
	list := func(col string) []any {
		v := document(m, c, col)
		l, ok := v.([]any)
		if v != nil && !ok {
			raw[col+"_state"] = stateNotRead
		}
		if len(l) > maxFiles {
			ct.cards.Total += len(l) - maxFiles
			l = l[:maxFiles]
		}
		return l
	}
	for _, v := range list("attachments") {
		o, _ := v.(map[string]any)
		n, stated := o["file_size"].(int64)
		var size *int64
		if stated {
			size = &n
		}
		ct.file(raw, []byte(chat.Str(o, "id")), []byte(chat.Str(o, "filename")), []byte(chat.Str(o, "mime_type")), size)
		d := map[string]any{}
		for _, key := range []string{"image_data_width", "image_data_height"} {
			if v := chat.Integer(o, key); v > 0 {
				d[key] = v
			}
		}
		ct.cards.Add(d)
	}
	for _, v := range list("shares") {
		o, _ := v.(map[string]any)
		d := map[string]any{}
		for _, key := range []string{"name", "caption", "description"} {
			rowcell.PutText(d, key, chat.Short(raw, "attachments", []byte(chat.Str(o, key)), maxField))
		}
		ct.cards.Add(d)
		// The link goes over a page of the server and is signed: only the position in it is taken.
		if at, ok := onMap(query(chat.Str(o, "href"), "u")); ok {
			ct.place(message.LocationUnknown, at.lat, at.lon, "") // shared live or sent as a link: only words in the texts tell
			continue
		}
		ct.other = true
	}
}
