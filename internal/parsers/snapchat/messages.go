package snapchat

import (
	"bytes"
	"maps"
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/protomsg"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblMessage = "conversation_message"
	tblMembers = "user_conversation"
	tblFeed    = "feed_entry"
	tblValues  = "required_values"
)

// The types of a message, in content_type and in the content. Others were not seen.
const (
	typeSnap    = 0
	typeText    = 1
	typeMedia   = 2
	typeDeleted = 6
	typeSaved   = 9
)

func typeNames() map[int64]string {
	return map[int64]string{typeSnap: "snap", typeText: "text", typeMedia: "chat_media", typeDeleted: "deleted", typeSaved: "saved_a_message"}
}

func messageSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("client_conversation_id", "text", true), rowcell.Column("client_message_id", "integer", true), rowcell.Column("message_content", "blob", true),
		rowcell.Column("message_state_type", "text", true), rowcell.Column("creation_timestamp", "integer", true), rowcell.Column("server_message_id", "integer", false),
		rowcell.Column("read_timestamp", "integer", false), rowcell.Column("sender_id", "text", false), rowcell.Column("content_type", "integer", false),
		rowcell.Column("quoted_server_message_id", "integer", false), rowcell.Column("quoted_message_status", "integer", false),
		rowcell.Column("is_saved", "integer", false), rowcell.Column("is_viewed_by_user", "integer", false), rowcell.Column("remote_media_count", "integer", false),
		rowcell.Column("hidden_from_platform", "integer", false), rowcell.Column("last_decryption_failure", "integer", false),
	}
}

// conversation is what the database says of a conversation, and of the account it belongs to.
type conversation struct {
	Thread    chat.Thread
	Owner     string
	State     string
	Undecided []string // the tables whose join has no answer
	Unknown   map[string]any
	Kinds     map[int64]bool // what the rows say of its type
}

func (cv *conversation) kind(c rowcell.Cells, col string) {
	if v, ok := c.Int(col); ok {
		cv.Kinds[v] = true
		cv.Thread.Group = nil
		if len(cv.Kinds) == 1 && (v == 0 || v == 1) {
			group := v == 1
			cv.Thread.Group = &group
		}
	}
}

func (cv conversation) state(base *chat.Base) {
	base.Owner = cv.Owner
	rowcell.PutText(base.Raw, "thread_state", cv.State)
	for _, t := range cv.Undecided {
		rowcell.UndecidedJoin(base.Raw, t)
	}
	maps.Copy(base.Unknown, cv.Unknown)
	if len(cv.Kinds) > 0 && cv.Thread.Group == nil { // a type that is not known, or rows that contradict each other
		kinds := []any{}
		for _, k := range slices.Sorted(maps.Keys(cv.Kinds)) {
			kinds = append(kinds, k)
		}
		base.Raw["conversation_types"] = kinds
	}
}

type arroyo struct {
	owners        chat.Cache[conversation] // the one entry: Owner, and why it is not known
	conversations chat.Cache[conversation]
}

// owner is the account of the database.
func (e *arroyo) owner(m parse.MapContext) (conversation, error) {
	if cv, ok := e.owners.Get(m.Input(), tblValues); ok {
		return cv, nil
	}
	cv := conversation{Unknown: map[string]any{}}
	rows, st, err := rowcell.MatchText(m, tblValues, "key", []byte("USERID"))
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		cv.Undecided = []string{tblValues}
	case len(rows) == 1:
		cv.Owner = string(chat.JoinedCells(m, rows[0], cv.Unknown, "value").Bytes("value"))
	}
	e.owners.Put(tblValues, cv, 0)
	return cv, nil
}

func (e *arroyo) conversation(m parse.MapContext, id string) (conversation, error) {
	if cv, ok := e.conversations.Get(m.Input(), id); ok {
		return cv, nil
	}
	cv, err := e.owner(m)
	if err != nil {
		return cv, err
	}
	unknown := map[string]any{}
	maps.Copy(unknown, cv.Unknown)
	cv.Unknown, cv.Thread.ID, cv.Kinds = unknown, id, map[int64]bool{}
	members, st, err := rowcell.MatchText(m, tblMembers, "client_conversation_id", []byte(id))
	if err != nil {
		return cv, err
	}
	var people chat.Roster
	own := false
	for _, row := range members {
		c := chat.JoinedCells(m, row, unknown, "user_id", "conversation_type")
		user := string(c.Bytes("user_id"))
		cv.kind(c, "conversation_type")
		if user != "" && user == cv.Owner {
			own = true
			continue
		}
		people.Add(chat.Person{ID: user})
	}
	cv.Thread.People, cv.Thread.Total = people.People, people.Total+people.Unnamed
	cv.Thread.Known = own && people.Unnamed == 0 && people.Total > 0
	if st == rowcell.Undecided {
		cv.Undecided = append(slices.Clone(cv.Undecided), tblMembers)
	}
	feed, st, err := rowcell.MatchText(m, tblFeed, "client_conversation_id", []byte(id))
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided || len(feed) > 1:
		cv.Undecided = append(slices.Clone(cv.Undecided), tblFeed)
	case len(feed) == 1:
		c := chat.JoinedCells(m, feed[0], unknown, "conversation_title", "conversation_type")
		cv.Thread.Title = string(c.Bytes("conversation_title"))
		cv.kind(c, "conversation_type")
	case len(members) == 0 && !slices.Contains(cv.Undecided, tblMembers):
		cv.State = stateNoThread
	}
	cv.Thread = cv.Thread.Clean()
	e.conversations.Put(id, cv, cv.Thread.Size()+len(cv.Owner))
	return cv, nil
}

func messageMapping() parse.TableMapping {
	e := &arroyo{}
	return parse.TableMapping{Table: tblMessage, Columns: messageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := base.CellsOf(m, messageSpecs())
		base.Time = c.Time("creation_timestamp")
		if v, ok := c.Int("read_timestamp"); ok && v != 0 { // the first time any participant read it
			base.Named("read", c.Time("read_timestamp"))
		}
		c.Kept("quoted_message_status", "is_saved", "is_viewed_by_user", "remote_media_count", "hidden_from_platform", "last_decryption_failure")
		conv := string(c.Bytes("client_conversation_id"))
		cv, err := e.owner(m)
		switch {
		case err != nil:
		case base.Unknown["client_conversation_id"] != nil:
			cv.Undecided = append(slices.Clone(cv.Undecided), tblMembers)
		case conv == "":
			cv.State = stateNoThread
		default:
			cv, err = e.conversation(m, conv)
		}
		if err != nil {
			return nil, err
		}
		cv.state(&base)
		msg := chat.Message{Base: base, Kind: message.KindUnknown, GUID: guid(c, conv, base), Thread: cv.Thread}
		if q, ok := c.Int("quoted_server_message_id"); ok && conv != "" {
			msg.TargetGUID, _ = rowcell.Ident([]byte(conv + ":" + strconv.FormatInt(q, 10)))
			raw["quoted_server_message_id"] = q
		}
		sender := string(c.Bytes("sender_id"))
		typ, typed := c.Int("content_type")
		blob := c.Blob("message_content")
		it, state := readContent(blob)
		if state == stateUndecodable {
			state = noContent(blob, base.Unknown["message_content"])
		}
		rowcell.PutText(raw, chat.RawState, state)
		decoded := state == "" || state == chat.StatePartly
		if decoded {
			if !typed {
				typ, typed = it.typ, it.typed
			} else if it.typed && typ != it.typ {
				raw["content_type_in_content"] = it.typ
			}
			if sender == "" {
				sender = it.sender
			} else if it.sender != "" && it.sender != sender {
				raw["sender_id_in_content"] = it.sender
			}
		}
		msg.From = cv.Thread.Sender(sender)
		member := func(p chat.Person) bool { return p.ID == msg.From.Clean().ID }
		if sender != "" && direction(sender, cv.Owner) != message.DirOut && !slices.ContainsFunc(cv.Thread.People, member) {
			msg.Thread.Known = false // the present members are not all there were
		}
		if typed {
			raw["content_type"] = typ
			rowcell.PutText(raw, "item_type", typeNames()[typ])
		}
		it.fill(&msg, typ, typed, decoded)
		st := c.Text("message_state_type")
		rowcell.PutText(raw, "message_state_type", st)
		msg.Status = status(direction(sender, cv.Owner), st)
		return []records.Record{msg.Record()}, nil
	}}
}

// guid is the identifier both ends of a conversation have for a message, or else one of this database.
func guid(c rowcell.Cells, conv string, base chat.Base) string {
	client, isClient := c.Int("client_message_id")
	if isClient {
		base.Raw["client_message_id"] = client
	}
	server, isServer := c.Int("server_message_id")
	switch {
	case conv == "" || base.Unknown["server_message_id"] != nil:
	case isServer:
		return conv + ":" + strconv.FormatInt(server, 10)
	case isClient:
		return conv + ":local:" + strconv.FormatInt(client, 10)
	}
	return ""
}

const maxCaptions = 64

// content is what message_content says.
type content struct {
	typ      int64
	typed    bool // the type was read
	sender   string
	text     []byte
	noText   bool // the text was looked for, and nothing on the way to it is damaged
	captions [][]byte
	seen     map[string]bool // every different caption
	media    chat.List
	mediaIDs refs
	lists    map[string]*chat.List // who opened, saved or took a screenshot, and the reactions
	facts    map[string]any
}

// uuid is the text form of an account id, "" for bytes that are none.
func uuid(b []byte) string {
	const hex = "0123456789abcdef"
	if len(b) != 16 {
		return ""
	}
	out := make([]byte, 0, 36)
	for i, c := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hex[c>>4], hex[c&15])
	}
	return string(out)
}

// readContent reads a message. The keys of the media and of the message lie in the same bytes; none is ever taken.
func readContent(b []byte) (it content, state string) {
	it.lists, it.facts, it.seen = map[string]*chat.List{}, map[string]any{}, map[string]bool{}
	top, ok := protomsg.Read(b)
	if !ok || top.Empty() {
		return it, stateUndecodable
	}
	r := &protomsg.Reader{}
	id := func(m protomsg.Message, path ...uint64) string {
		b, ok := r.Bytes(r.Sub(m, path...), 1)
		s := uuid(b)
		r.Damaged = r.Damaged || ok && s == ""
		return s
	}
	it.sender = id(top, 2)
	spine := &protomsg.Reader{} // to the type and the text: what is damaged there is not absent
	body := spine.Sub(top, 4)
	it.typ, it.typed = spine.Int(body, 2)
	it.typed = it.typed || !body.Empty() && !spine.Damaged // a type of 0 is not written
	for ref := range r.Subs(body, 5) {
		if s, ok := r.Bytes(r.Sub(ref, 1, 3, 2), 2); ok && len(s) > 0 {
			it.mediaIDs.add(s)
		}
	}
	item := spine.Sub(body, 4)
	it.text, _ = spine.Bytes(spine.Sub(item, 2), 1)
	it.noText = len(it.text) == 0 && !spine.Damaged
	r.Damaged = r.Damaged || spine.Damaged
	for _, layers := range []protomsg.Message{r.Sub(item, 3, 3, 5), r.Sub(item, 11, 5)} {
		for layer := range r.Subs(layers, 1) {
			it.layer(r, layer)
		}
	}
	rowcell.PutText(it.facts, "deleted_by", id(item, 8, 5, 1))
	if saved := r.Sub(item, 8, 7); !saved.Empty() {
		d := map[string]any{}
		rowcell.PutText(d, "author_id", id(saved, 1))
		if n, ok := r.Int(saved, 2); ok {
			d["message_number"] = n
		}
		it.facts["saved_message"] = d
	}
	meta := r.Sub(top, 6)
	for num, key := range map[uint64]string{4: "opened_by", 6: "saved_by", 8: "screenshot_by"} {
		l := &chat.List{}
		for who := range r.Subs(meta, num) {
			l.Add(id(who))
		}
		it.lists[key] = l
	}
	l := &chat.List{}
	for re := range r.Subs(meta, 14) {
		d := map[string]any{}
		rowcell.PutText(d, "user_id", id(re, 1))
		if code, ok := r.Int(r.Sub(re, 2), 1); ok {
			d["code"] = code
		}
		l.Add(d)
	}
	it.lists["reactions"] = l
	if r.Damaged {
		state = chat.StatePartly
	}
	return it, state
}

// layer reads one layer of a picture or video: the media itself, or a text the sender wrote on it.
func (it *content) layer(r *protomsg.Reader, layer protomsg.Message) {
	if md := r.Sub(layer, 1); it.media.Full() && !md.Empty() {
		it.media.Add(nil)
	} else if !md.Empty() {
		d := map[string]any{}
		size := r.Sub(md, 5)
		w, okW := r.Int(size, 1)
		h, okH := r.Int(size, 2)
		if okW && okH && w > 0 && h > 0 {
			d["width"], d["height"] = w, h
		}
		if v, ok := r.Int(md, 15); ok && v > 0 {
			d["timer_ms"] = v
		}
		if u, ok := r.Bytes(r.Sub(md, 6, 2), 1); ok {
			rowcell.PutText(d, "url", chat.Short(it.facts, "media", u, maxURL))
		}
		it.media.Add(d)
	}
	caption, ok := r.Bytes(r.Sub(layer, 3, 2), 1)
	if !ok {
		caption, ok = r.Bytes(r.Sub(layer, 2), 1)
	}
	if !ok || len(caption) == 0 || it.seen[string(caption)] {
		return
	}
	if it.seen[string(caption)] = true; len(it.captions) < maxCaptions {
		it.captions = append(it.captions, caption)
	}
}

// fill states the content in the message, as far as its type is one that is read. A text that is not the body, because the
// type of the row says that there is none, is stated beside it.
func (it *content) fill(m *chat.Message, typ int64, typed, decoded bool) {
	raw := m.Raw
	rowcell.Merge(raw, m.Unknown, it.facts, nil)
	for key, l := range it.lists {
		l.Put(raw, key)
	}
	it.media.Put(raw, "media")
	it.mediaIDs.put(m)
	if it.mediaIDs.total > 0 {
		raw["media_state"] = "on-server" // the names are the server's, not those of files on the phone
	}
	if len(it.seen) > len(it.captions) {
		raw["captions_total"] = int64(len(it.seen))
	}
	captions := bytes.Join(it.captions, []byte("\n"))
	isText, isMedia := typed && decoded && typ == typeText, typed && decoded && (typ == typeSnap || typ == typeMedia)
	if !isText {
		rowcell.PutText(raw, "text_in_content", rowcell.CleanField(raw, "text_in_content", it.text))
	}
	if !isMedia {
		rowcell.PutText(raw, "captions_in_content", rowcell.CleanField(raw, "captions_in_content", captions))
	}
	switch {
	case isText:
		m.Kind, m.Text = message.KindText, it.text
		if it.noText {
			raw["content_state"] = stateNoText
		}
	case isMedia:
		m.Kind = message.KindMedia
		if len(captions) > 0 {
			m.Text, raw["text_from"] = captions, "caption"
		}
		if it.media.Total == 0 && it.mediaIDs.total == 0 {
			raw["content_state"] = stateNotRead
		}
	case typed && typ == typeDeleted:
		m.Deleted = map[string]any{"source": tblMessage + ".content_type"}
	case typed && typ == typeSaved:
		m.Kind = message.KindSystem
	case decoded:
		raw["content_state"] = stateNotRead
	}
}
