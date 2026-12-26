package instagram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
)

func androidMessageSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("user_id", "text", true), rowcell.Column("server_item_id", "text", true), rowcell.Column("client_item_id", "text", false),
		rowcell.Column("thread_id", "text", true), rowcell.Column("recipient_ids", "text", false), rowcell.Column("timestamp", "integer", true),
		rowcell.Column("message_type", "text", true), rowcell.Column("text", "text", false), rowcell.Column("message", "text", true),
	}
}

func androidThreadSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("user_id", "text", true), rowcell.Column("thread_id", "text", true), rowcell.Column("thread_info", "text", true),
	}
}

// androidPerson reads a user object; without an id it names nobody.
func androidPerson(v any) (p chat.Person) {
	o, _ := v.(map[string]any)
	for _, key := range []string{"id", "pk"} {
		if p.ID == "" {
			p.ID = chat.Str(o, key)
		}
	}
	p.Username, p.Name = chat.Str(o, "username"), chat.Str(o, "full_name")
	putInterop(&p, chat.Str(o, "interop_messaging_user_fbid"))
	return p.Clean()
}

func androidThreadCells(m parse.MapContext, row parse.Row, prefix string) rowcell.Cells {
	return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblThreads, rowcell.Names(androidThreadSpecs())...), Raw: map[string]any{}, Unknown: map[string]any{}, Prefix: prefix}
}

// androidConversation reads thread_info.
func androidConversation(m parse.MapContext, c rowcell.Cells) conversation {
	cv := conversation{Owner: string(c.Bytes("user_id")), Thread: chat.Thread{ID: string(c.Bytes("thread_id"))}, Unknown: c.Unknown}
	o, state := chat.Document(m, c, "thread_info")
	cv.State = state
	if o == nil {
		return cv
	}
	cv.Thread.Title, cv.Thread.Group = chat.Str(o, "thread_title"), chat.Flag(o, "is_group")
	if canonical := chat.Flag(o, "canonical"); cv.Thread.Group == nil && canonical != nil && *canonical { // version 10 has no is_group
		no := false
		cv.Thread.Group = &no
	}
	var n named
	members, listed := o["recipients"].([]any)
	for _, v := range members {
		p := androidPerson(v)
		n.members.Add(p)
		n.all.Add(p)
	}
	left, ok := o["left_users"].([]any)
	for _, v := range left {
		n.all.Add(androidPerson(v))
	}
	if v := o["inviter"]; v != nil {
		n.all.Add(androidPerson(v))
	}
	n.finish(&cv, listed, ok || o["left_users"] == nil)
	return cv
}

// androidThread is the conversation of a message: two accounts of one phone can have the same thread id.
func (e *memo) androidThread(m parse.MapContext, owner, id string) (conversation, error) {
	key := owner + "\x00" + id
	if cv, ok := e.Get(m.Input(), key); ok {
		return cv, nil
	}
	cv := conversation{Owner: owner, Thread: chat.Thread{ID: id}}
	rows, st, err := rowcell.MatchText(m, tblThreads, "thread_id", []byte(id))
	if err != nil {
		return cv, err
	}
	var own []rowcell.Cells
	cv.Undecided = st == rowcell.Undecided || len(rows) > rowcell.MaxList
	for _, row := range rows[:min(len(rows), rowcell.MaxList)] {
		c := androidThreadCells(m, row, tblThreads+".")
		switch b := c.Bytes("user_id"); {
		case b == nil:
			cv.Undecided = true // whose row this is cannot be read
		case string(b) == owner:
			own = append(own, c)
		}
	}
	switch {
	case cv.Undecided || len(own) > 1:
		cv.Undecided = true
	case len(own) == 0:
		cv.NoRow = true
	default:
		cv = androidConversation(m, own[0])
	}
	return e.keep(key, cv), nil
}

func androidMessages(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblMessages, Columns: androidMessageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblMessages, rowcell.Names(androidMessageSpecs())...), Raw: raw, Unknown: base.Unknown}
		if v, ok := c.Int("timestamp"); ok {
			base.Time = micros(raw, "timestamp", v)
		}
		base.Owner = string(c.Bytes("user_id"))
		o, state := chat.Document(m, c, "message")
		rowcell.PutText(raw, chat.RawState, state)
		it := androidItem(o, raw)
		if t := c.Bytes("message_type"); len(t) > 0 {
			it.Type = column(raw, "json_item_type", it.Type, t)
		}
		if t := c.Bytes("text"); len(t) > 0 {
			it.Text = column(raw, "json_text", it.Text, t)
		}
		it.ContentOff = o != nil && it.Type != typeText && (it.Media == nil || it.Media.Kind != mediaPhoto) && it.Call == nil
		rowcell.PutText(raw, "client_item_id", cleanID(string(c.Bytes("client_item_id"))))
		id := string(c.Bytes("thread_id"))
		cv := conversation{Thread: chat.Thread{ID: id}}
		switch {
		case lost(base.Unknown, "thread_id") || base.Owner == "": // whose conversation it is cannot be read
			cv.Undecided = true
		case id == "":
			cv.NoRow = true
		default:
			if cv, err = e.androidThread(m, base.Owner, id); err != nil {
				return nil, err
			}
		}
		cv.state(base)
		if ids := string(c.Bytes("recipient_ids")); ids != "" {
			raw["recipient_ids"] = rowcell.CleanField(raw, "recipient_ids", []byte(ids))
			if len(cv.Thread.People) == 0 && chat.Digits(ids) { // one number names one person; no other form was seen
				cv.Thread.People, cv.Thread.Known = []chat.Person{{ID: ids}}, true
			}
		}
		return []records.Record{it.build(base, string(c.Bytes("server_item_id")), cv.Thread)}, nil
	}}
}

// column is the value of a column that repeats one of the JSON text; raw states the other when they differ.
func column(raw map[string]any, key, inJSON string, col []byte) string {
	if inJSON != "" && inJSON != string(col) {
		raw[key] = rowcell.CleanField(raw, key, []byte(inJSON))
	}
	return string(col)
}

// androidItem reads the JSON of a message; o is nil when it cannot be read.
func androidItem(o map[string]any, raw map[string]any) item {
	it := item{Sender: chat.Str(o, "user_id"), Type: chat.Str(o, "item_type"), Text: chat.Str(o, "text")}
	for key, name := range map[string]string{"hide_in_thread": "hidden_in_thread", "is_shh_mode": "vanish_mode", "is_sent_by_viewer": "sent_by_viewer"} {
		if v := chat.Flag(o, key); v != nil && (*v || name == "sent_by_viewer") {
			raw[name] = *v
		}
	}
	if n := chat.Integer(o, "edit_count"); n > 0 {
		raw["edit_count"] = n
	}
	if s := chat.Str(o, "status"); s != "" {
		raw["status"] = rowcell.CleanField(raw, "status", []byte(s))
	}
	if r := chat.Obj(o, "user_based_emoji_reactions"); len(r) > 0 {
		raw["reactions_state"] = stateNotRead // no message with a reaction was seen
	}
	if v := chat.Obj(o, "video_call_event"); v != nil && it.Type == typeCall {
		it.Call = androidCall(v, raw)
	}
	if v := chat.Obj(o, "media"); v != nil && it.Type == typeMedia {
		it.Media = androidMedia(v)
	}
	return it
}

// androidCall reads an event of a call; one of another name is only stated. Only voice calls say what they are.
func androidCall(v, raw map[string]any) *event {
	ev := &event{
		ID: chat.Str(v, "vc_id"), Description: chat.Str(v, "description"), AudioOnly: chat.Flag(v, "thread_has_audio_only_call"), DidJoin: chat.Flag(v, "did_join"),
		EndTime: chat.Integer(v, "call_end_time"), Kind: call.KindVideo,
	}
	if ev.AudioOnly != nil && *ev.AudioOnly {
		ev.Kind = call.KindVoice
	}
	switch action := chat.Str(v, "action"); action {
	case "video_call_started":
		ev.Event = chat.EventStart
	case "video_call_ended":
		ev.Event = chat.EventEnd
	default:
		rowcell.PutText(raw, "call_action", rowcell.CleanField(raw, "call_action", []byte(action)))
		rowcell.PutText(raw, "call_id", cleanID(ev.ID))
		return nil
	}
	return ev
}

// mediaPhoto is the media_type of a photo. Others were not seen: only their type and id are stated.
const mediaPhoto = "1"

func androidMedia(v map[string]any) *media {
	md := &media{ID: chat.Str(v, "id"), Width: chat.Integer(v, "original_width"), Height: chat.Integer(v, "original_height")}
	if n, ok := v["media_type"].(int64); ok {
		md.Kind = strconv.FormatInt(n, 10)
	}
	if md.Kind != mediaPhoto {
		return &media{ID: md.ID, Kind: md.Kind}
	}
	list, _ := chat.Obj(v, "image_versions2")["candidates"].([]any)
	best := int64(-1)
	for _, e := range list {
		c, _ := e.(map[string]any)
		if area := area(chat.Integer(c, "width"), chat.Integer(c, "height")); area > best && chat.Str(c, "url") != "" {
			best, md.URL = area, chat.Str(c, "url")
		}
	}
	return md
}

// area orders the sizes of a picture; a size that is none counts as 0.
func area(w, h int64) int64 {
	if w <= 0 || h <= 0 || w > 1<<20 || h > 1<<20 {
		return 0
	}
	return w * h
}

func androidThreads() parse.TableMapping {
	return parse.TableMapping{Table: tblThreads, Columns: androidThreadSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return androidConversation(m, androidThreadCells(m, row, "")).contacts(m, row)
	}}
}
