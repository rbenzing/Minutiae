package androidsignal

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblMessage = "message"
	appSignal  = "signal"
)

func messageKept() []string {
	return []string{
		"from_device_id", "receipt_timestamp", "has_delivery_receipt", "has_read_receipt", "viewed", "expires_in", "expire_started",
		"view_once", "remote_deleted", "scheduled_date", "latest_revision_id", "original_message_id", "revision_number",
		"story_type", "parent_story_id", "story_archived", "starred", "pinned_at", "pinned_until",
	}
}

func messageTexts() []string { return []string{"server_guid", "shared_contacts", "link_previews"} }

func messageRequired() []string {
	return []string{"type", "date_sent", "from_recipient_id", "to_recipient_id", "thread_id"}
}

func messageSpecs() []parse.ColumnSpec {
	return slices.Concat(
		rowcell.Columns("integer", true, messageRequired()...),
		rowcell.Columns("text", false, "body"),
		rowcell.Columns("integer", false, "read", "deleted_by", "date_received", "date_server"),
		rowcell.Columns("integer", false, messageKept()...),
		rowcell.Columns("integer", false, "quote_id", "quote_author"),
		rowcell.Columns("text", false, "quote_body"),
		rowcell.Columns("integer", false, "quote_type", "quote_missing"),
		rowcell.Columns("text", false, messageTexts()...),
		rowcell.Columns("blob", false, "message_extras"),
	)
}

func messageMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblMessage, Columns: messageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapMessage(m, row, e)
	}}
}

// messageRow is what every reader of one message row needs.
type messageRow struct {
	rowcell.Cells
	m      parse.MapContext
	e      *memo
	place  rowrun.Place
	id     int64
	hasID  bool // false for a recovered row that lost its id: nothing that names a message by its id is joined
	typ    msgType
	num    int64 // message.type
	from   who
	to     who
	thread *message.Thread
	peer   who // the recipient of the conversation
	rec    records.Record
}

// mapMessage maps one message row: a message, or the call of an event row that no row of the call table names (R14).
// An event row whose call is stored gives nothing: the record of the call names it.
func mapMessage(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{"source_table": tblMessage}
	r := &messageRow{
		Cells: rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblMessage, rowcell.Names(messageSpecs())...), Raw: raw, Unknown: map[string]any{}},
		m:     m, e: e, place: place, typ: msgType{Direction: message.DirUnknown},
	}
	if r.id, r.hasID = row.Rowid(); !r.hasID {
		raw["rowid_state"] = "lost"
	}
	if v, ok := r.Int("type"); ok {
		r.num, r.typ, raw["type"] = v, decodeType(v), v
	}
	rowcell.PutText(raw, "type_label", r.typ.Label)
	if r.typ.Extra != 0 && r.typ.Class != classUnknown {
		raw["type_unknown_bits"] = r.typ.Extra
	}
	if r.typ.Class == classCall && r.hasID {
		rows, st, err := rowcell.MatchInt(m, tblCall, "message_id", r.id)
		if err != nil {
			return nil, err
		}
		if st == rowcell.Undecided { // it may be told twice, never lost
			rowcell.UndecidedJoin(raw, tblCall)
		}
		if len(rows) > 0 {
			return nil, nil
		}
	}
	r.rec = records.Record{ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	r.rec.Time = r.Time("date_sent")
	r.addTime("received", "date_received")
	r.addTime("server", "date_server")
	r.Kept(messageKept()...)
	if v, ok := r.Int("parent_story_id"); ok && v == -1 { // the reply to the story in row 1: only 0 is idle here
		raw["parent_story_id"] = v
	}
	for _, col := range messageTexts() {
		rowcell.PutText(raw, col, r.Text(col))
	}
	if err := r.readPeople(); err != nil {
		return nil, err
	}
	if r.typ.Class == classCall {
		return r.eventCall(), nil
	}
	return r.build()
}

func (r *messageRow) addTime(kind, col string) {
	if t := r.Time(col); t != nil {
		r.rec.Times = append(r.rec.Times, records.NamedTime{Kind: kind, Time: *t})
	}
}

func (r *messageRow) readPeople() error {
	id, ok := r.Int("from_recipient_id")
	var err error
	if r.from, err = r.e.person(r.m, id, ok); err != nil {
		return err
	}
	id, ok = r.Int("to_recipient_id")
	if r.to, err = r.e.person(r.m, id, ok); err != nil {
		return err
	}
	r.Raw["from"], r.Raw["to"] = r.from.Raw, r.to.Raw
	id, ok = r.Int("thread_id")
	r.thread, r.peer, err = r.e.thread(r.m, id, ok, r.Raw)
	return err
}

// flag is the value of a column kept in raw, 0 when it was idle or not read.
func (r *messageRow) flag(name string) int64 {
	v, _ := r.Raw[name].(int64)
	return v
}

func (r *messageRow) build() ([]records.Record, error) {
	raw := r.Raw
	msg := message.Message{Channel: appSignal, Service: appSignal, Direction: r.typ.Direction, Status: r.typ.Status, Thread: r.thread, Raw: raw}
	if r.hasID {
		msg.GUID = strconv.FormatInt(r.id, 10)
	}
	if from, to := r.from.Raw["recipient_id"], r.to.Raw["recipient_id"]; msg.Direction == message.DirOut && from != nil && from == to {
		raw["sender_state"] = stateSameSender
	}
	if story := r.flag("parent_story_id"); r.typ.Class == classStoryReaction && story != 0 {
		msg.TargetGUID = strings.TrimPrefix(strconv.FormatInt(story, 10), "-") // the sign says where the app shows it
	}
	switch {
	case msg.Direction == message.DirIn && r.from.Addr != "":
		msg.Participants = []message.Participant{participant(message.RoleFrom, r.from)}
	case msg.Direction == message.DirOut && r.to.Addr != "":
		msg.Participants = []message.Participant{participant(message.RoleTo, r.to)}
	default:
		msg.ParticipantsUnknown = true
	}
	if msg.Status == message.StatusSent && (r.flag("has_delivery_receipt") > 0 || r.flag("has_read_receipt") > 0) {
		msg.Status = message.StatusDelivered
	}
	if at, ok := raw["scheduled_date"].(int64); ok { // planned: it was not sent, so it has no sent time
		msg.Status, r.rec.Time, raw["time_state"] = message.StatusQueued, nil, "not-sent"
		if in := rowrun.MillisFrom1973(at); in.Valid() {
			r.rec.Times = append(r.rec.Times, records.NamedTime{Kind: "scheduled", Time: records.Time{T: in.T}})
		}
	}
	switch r.typ.Class {
	case classMessage, classStoryReaction:
		msg.Read = r.read(msg.Direction)
	default:
		r.keepRead()
	}
	if err := r.readDeleted(&msg); err != nil {
		return nil, err
	}
	if err := r.readQuote(); err != nil {
		return nil, err
	}
	files, err := r.readAttachments(&msg)
	if err != nil {
		return nil, err
	}
	if err := r.readMentions(); err != nil {
		return nil, err
	}
	r.readBody(&msg, files.LongText)
	if err := r.readPoll(); err != nil {
		return nil, err
	}
	switch {
	case r.typ.Class == classSystem:
		msg.Kind = message.KindSystem
	case r.typ.Class == classStoryReaction:
		msg.Kind = message.KindReaction
	case r.typ.Class == classUnknown:
		msg.Kind = message.KindUnknown
	case files.Media:
		msg.Kind = message.KindMedia
	case r.rec.Body != "":
		msg.Kind = message.KindText
	default:
		msg.Kind = message.KindUnknown
	}
	finishRaw(raw, r.Unknown, r.Row)
	r.rec.Type, r.rec.Deleted = message.Type, msg.Deleted != nil
	r.rec.Summary = message.Summary(msg.Channel, msg.Direction, r.counterparty(), r.rec.Body)
	r.rec.Payload = msg.Payload()
	return []records.Record{r.rec}, nil
}

// read says whether a received row was read; the column means nothing for another row.
func (r *messageRow) read(direction string) *bool {
	v, ok := r.Int("read")
	if direction != message.DirIn || !ok || (v != 0 && v != 1) {
		return nil
	}
	b := v == 1
	return &b
}

// keepRead keeps the column read of an event as stored: the app writes 1 there for events nobody has looked at.
func (r *messageRow) keepRead() {
	if v, ok := r.Int("read"); ok {
		r.Raw["read"] = v
	}
}

// counterparty is whom the summary names: the group, else the other person.
func (r *messageRow) counterparty() string {
	w := r.from
	switch {
	case r.peer.Group != nil && *r.peer.Group:
		w = r.peer
	case r.typ.Direction == message.DirOut:
		w = r.to
	}
	if w.Name != "" {
		return w.Name
	}
	return w.Addr
}

// readDeleted says why the row is not a live message (R5): deleted for everyone, or an older version of an edit.
func (r *messageRow) readDeleted(msg *message.Message) error {
	by, ok := r.Int("deleted_by")
	switch {
	case ok:
		w, err := r.e.person(r.m, by, true)
		if err != nil {
			return err
		}
		r.Raw["deleted_by"], msg.Deleted = w.Raw, map[string]any{"source": "message.deleted_by"}
	case r.flag("remote_deleted") > 0:
		msg.Deleted = map[string]any{"source": "message.remote_deleted"}
	case r.Raw["latest_revision_id"] != nil:
		r.Raw["revision_state"], msg.Deleted = "superseded", map[string]any{"source": "message.latest_revision_id"}
	}
	return nil
}

// readQuote states the quote a message carries. quote_id is the sent time of the quoted message, not an id: the target
// is named only when exactly one stored message has that time and author.
func (r *messageRow) readQuote() error {
	sent, ok := r.Int("quote_id")
	if !ok || sent == 0 {
		return nil
	}
	q := map[string]any{"quoted_sent": sent}
	r.Raw["quote"] = q
	aid, aok := r.Int("quote_author")
	author, err := r.e.person(r.m, aid, aok)
	if err != nil {
		return err
	}
	q["author"] = author.Raw
	rowcell.PutText(q, "body", r.TextAs("quote_body", "quote.body"))
	if t, ok := r.Int("quote_type"); ok && t != 0 {
		switch t {
		case 1:
			q["type"] = "gift_badge"
		case 2:
			q["type"] = "poll"
		default:
			q["type"] = t
		}
	}
	if v, ok := r.Int("quote_missing"); ok && v != 0 {
		q["missing"] = v
	}
	t := quoteTarget{State: "undecided"} // without the author
	if aok {
		if t, err = r.e.quoted(r.m, quoteKey{sent, aid}); err != nil {
			return err
		}
	}
	rowcell.PutText(q, "target_guid", t.GUID)
	rowcell.PutText(q, "target_state", t.State)
	return nil
}

type quoteKey struct{ Sent, Author int64 }

// quoteTarget is the message a quote names, or why none is named.
type quoteTarget struct{ GUID, State string }

// quoted finds the message with that sent time and author. A sender that cannot be read could be the author.
func (e *memo) quoted(m parse.MapContext, k quoteKey) (quoteTarget, error) {
	const crowded = "too-many-candidates"
	e.of(m)
	if e.crowded[k.Sent] {
		return quoteTarget{State: crowded}, nil
	}
	if t, hit := e.quotes[k]; hit {
		return t, nil
	}
	rows, st, err := rowcell.MatchInt(m, tblMessage, "date_sent", k.Sent)
	if err != nil {
		return quoteTarget{}, err
	}
	if len(rows) > rowcell.MaxList {
		e.crowded[k.Sent] = true
		return quoteTarget{State: crowded}, nil
	}
	col, n := m.Column(tblMessage, "from_recipient_id"), 0
	var t quoteTarget
	for _, row := range rows {
		switch v, c := rowrun.IntCell(row, col); c {
		case rowrun.CellOther, rowrun.CellUnknown:
			st = rowcell.Undecided
		case rowrun.CellValue:
			if id, ok := row.Rowid(); ok && v == k.Author {
				n, t.GUID = n+1, strconv.FormatInt(id, 10)
			}
		}
	}
	switch {
	case st == rowcell.Undecided:
		t = quoteTarget{State: "undecided"}
	case n == 0:
		t.State = "not-stored"
	case n > 1:
		t = quoteTarget{State: "several"}
	}
	e.quotes[k] = t
	return t, nil
}

// related returns the rows of table that name this message; at most maxList, with the total stated under key.
func (r *messageRow) related(table, key string) ([]parse.Row, error) {
	if !r.hasID {
		return nil, nil
	}
	rows, st, err := rowcell.MatchInt(r.m, table, "message_id", r.id)
	if err != nil {
		return nil, err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, table)
		return nil, nil
	}
	if len(rows) > rowcell.MaxList {
		r.Raw[key+"_total"] = int64(len(rows))
		rows = rows[:rowcell.MaxList]
	}
	return rows, nil
}

// readMentions lists who is named in the text, and where.
func (r *messageRow) readMentions() error {
	rows, err := r.related("mention", "mentions")
	if err != nil || len(rows) == 0 {
		return err
	}
	list, size := make([]any, 0, len(rows)), 0
	for i, row := range rows {
		c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(r.m, "mention", "recipient_id", "range_start", "range_length"), Raw: r.Raw, Unknown: r.Unknown, Prefix: "mention."}
		id, ok := c.Int("recipient_id")
		w, err := r.e.person(r.m, id, ok)
		if err != nil {
			return err
		}
		d := maps.Clone(w.Raw) // beside the place, not under a key of its own: raw holds four levels
		for key, col := range map[string]string{"start": "range_start", "length": "range_length"} {
			if v, ok := c.Int(col); ok {
				d[key] = v
			}
		}
		if size += rowcell.TextLen(d); size > rowcell.MaxListText {
			r.Raw["mentions_unlisted"] = int64(len(rows) - i)
			break
		}
		list = append(list, d)
	}
	r.Raw["mentions"] = list
	return nil
}

// readPoll states the poll of a message; its question is the body of a message that has none.
func (r *messageRow) readPoll() error {
	rows, err := r.related("poll", "polls")
	if err != nil || len(rows) == 0 {
		return err
	}
	c := rowcell.Cells{Row: rows[0], Cols: rowrun.Resolve(r.m, "poll", "question", "allow_multiple_votes"), Raw: r.Raw, Unknown: r.Unknown, Prefix: "poll."}
	d := map[string]any{"question": c.Text("question")}
	if v, ok := c.Int("allow_multiple_votes"); ok {
		d["multiple"] = v
	}
	r.Raw["poll"] = d
	if r.rec.Body == "" {
		r.rec.Body = c.Text("question")
	}
	id, ok := rows[0].Rowid()
	if !ok {
		return nil
	}
	opts, st, err := rowcell.MatchInt(r.m, "poll_option", "poll_id", id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, "poll_option")
		return nil
	}
	type option struct {
		order int64
		text  string
	}
	var list []option
	size := 0
	for i, row := range opts[:min(len(opts), rowcell.MaxList)] {
		o := rowcell.Cells{Row: row, Cols: rowrun.Resolve(r.m, "poll_option", "option_text", "option_order"), Raw: r.Raw, Unknown: r.Unknown, Prefix: "poll_option."}
		n, _ := o.Int("option_order")
		text := o.TextAs("option_text", "poll.option")
		if size += len(text); size > rowcell.MaxListText {
			d["options_unlisted"] = int64(len(opts) - i)
			break
		}
		list = append(list, option{n, text})
	}
	if len(opts) > rowcell.MaxList {
		d["options_total"] = int64(len(opts))
	}
	slices.SortStableFunc(list, func(a, b option) int { return rowcell.Compare(a.order, b.order) })
	texts := make([]any, len(list))
	for i, o := range list {
		texts[i] = o.text
	}
	d["options"] = texts
	return nil
}

// readBody decides what the column body is (R4). Only a value that is text becomes the text of the message; an encoded
// one gives facts or a state, never its encoded form.
func (r *messageRow) readBody(msg *message.Message, longText bool) {
	raw, body := r.Raw, r.Bytes("body")
	state := func(s string) { raw["body_state"], raw["body_len"] = s, int64(len(body)) }
	var text []byte
	facts := r.extras()
	format := r.typ.Body
	switch story := r.flag("story_type"); {
	case len(body) == 0:
	case r.typ.Class == classUnknown:
		state("not-shown-unknown-type")
	case format == bodyOpaque:
		state("encoded-not-decoded")
	case format == bodyPayment:
		raw["payment_id"] = rowcell.CleanField(raw, "payment_id", body)
	case format == bodyProfileChange, format == bodyThreadMerge, format == bodySessionSwitchover:
		fs, ok := encodedBody(body)
		var got []fact
		switch format {
		case bodyProfileChange:
			got = profileFacts(fs)
		case bodyThreadMerge:
			got = firstText(fs, "previous_e164")
		default:
			got = firstText(fs, "e164")
		}
		if len(got) == 0 {
			state(emptyState(ok))
		} else if len(facts) == 0 {
			facts = got
		}
	case r.typ.Class == classMessage && r.Unknown["story_type"] != nil:
		state("not-shown-story-type-unreadable") // it may be the encoded text of a story
	case r.typ.Class == classMessage && (story == 3 || story == 4): // a text story: StoryTextPost, whose field 1 is the text
		fs, ok := encodedBody(body)
		for _, f := range fs {
			if f.Num == 1 && f.Data != nil {
				text, raw["body_format"] = f.Data, "story-text"
			}
		}
		if raw["body_format"] == nil {
			state(emptyState(ok))
		}
	default:
		text = body
	}
	if longText {
		raw["body_state"] = "the full text is in an attachment"
	}
	if len(facts) > 0 {
		ev, lines := map[string]any{}, []string{}
		for _, f := range facts {
			v := rowcell.CleanField(raw, "event."+f.Key, f.Val)
			ev[f.Key] = v
			lines = append(lines, v)
		}
		raw["event"], r.rec.Body = ev, strings.Join(lines, "\n")
	}
	if len(text) > 0 {
		cl := common.CleanText(text, rowcell.MaxText)
		rowcell.SetBody(msg, cl)
		r.rec.Body = cl.Text
	}
}

// extras reads message_extras: which kinds of details it holds, and a profile change.
func (r *messageRow) extras() []fact {
	b := r.Blob("message_extras")
	if len(b) == 0 {
		return nil
	}
	fs, ok := readFields(b)
	if !ok {
		r.Raw["message_extras_state"] = stateUndecodable
		return nil
	}
	var facts []fact
	seen := map[uint64]bool{}
	for _, f := range fs {
		if f.Num <= 64 { // the format has seven; a hostile value cannot grow the list
			seen[f.Num] = true
		}
		if sub, ok := readFields(f.Data); ok && f.Num == 3 && f.Data != nil {
			facts = profileFacts(sub)
		}
	}
	var list []any
	for n := range uint64(65) {
		if seen[n] {
			list = append(list, int64(n)) //nolint:gosec // at most 64
		}
	}
	r.Raw["message_extras_fields"] = list
	return facts
}
