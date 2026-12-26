package iossignal

import (
	"maps"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblMessage = "model_TSInteraction"
	appSignal  = "signal"

	reasonScreen = "row is a marker of the app, not a message (%s)"
)

func messageKept() []string {
	return []string{
		"editState", "expireStartedAt", "expiresAt", "expiresInSeconds", "hasSyncedTranscript", "isGroupStoryReply", "isPoll",
		"isSmsMessageRestoredFromBackup", "isViewOnceComplete", "isViewOnceMessage", "isVoiceMessage", "viewed", "wasNotCreatedLocally",
		"isFromLinkedDevice", "wasRemotelyDeleted", "legacyMessageState", "legacyWasDelivered",
	}
}

// messageEvent are the numbers of an event that mean something at 0 too: a timer that is off, a person no longer verified.
func messageEvent() []string {
	return []string{"configurationIsEnabled", "configurationDurationSeconds", "verificationState"}
}

func messageTexts() []string {
	return []string{"createdByRemoteName", "customMessage", "mostRecentFailureText", "serverGuid"}
}

func messageRequired() []string {
	return []string{"recordType", "uniqueId", "timestamp", "uniqueThreadId"}
}

// messageSpecs are the columns read of model_TSInteraction. The archives of payments and gift badges are not read: they
// hold receipts and credentials (R9).
func messageSpecs() []parse.ColumnSpec {
	return slices.Concat(
		[]parse.ColumnSpec{rowcell.Column("recordType", "integer", true), rowcell.Column("uniqueId", "text", true), rowcell.Column("timestamp", "integer", true), rowcell.Column("uniqueThreadId", "text", true)},
		rowcell.Columns("text", false, "body", "authorUUID", "authorPhoneNumber"),
		rowcell.Columns("integer", false, "receivedAtTimestamp", "serverTimestamp", "serverDeliveryTimestamp"),
		rowcell.Columns("integer", false, messageKept()...),
		rowcell.Columns("text", false, messageTexts()...),
		rowcell.Columns("integer", false, "read", "storedMessageState", "messageType", "errorType", "callType", "offerType"),
		rowcell.Columns("text", false, "eraId"),
		rowcell.Columns("integer", false, "hasEnded"),
		rowcell.Columns("text", false, "creatorUuid", "storyAuthorUuidString"),
		rowcell.Columns("integer", false, "storyTimestamp"),
		rowcell.Columns("text", false, "storyReactionEmoji"),
		rowcell.Columns("blob", false, "recipientAddressStates", "infoMessageUserInfo", "quotedMessage", "bodyRanges", "contactShare", "linkPreview",
			"messageSticker", "giftBadge", "deprecated_attachmentIds", "attachmentIds", "joinedMemberUuids"),
		rowcell.Columns("integer", false, messageEvent()...),
	)
}

func messageMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblMessage, Columns: messageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapMessage(m, row, e)
	}}
}

// messageRow is what every reader of one row of model_TSInteraction needs.
type messageRow struct {
	rowcell.Cells
	m     parse.MapContext
	e     *memo
	id    int64
	hasID bool // false for a recovered row that lost its id: nothing that names a message by its id is joined
	typ   rowType
	num   int64 // recordType
	conv  conversation
	from  who
	rec   records.Record
}

func (r *messageRow) budget() *parse.BudgetView { return r.m.Input().Budget }

// mapMessage maps one row: a message, or the call of a row that no CallRecord names (R14). A row whose call is stored
// gives nothing: the record of the call names it. A marker the app draws is counted, not recorded.
func mapMessage(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{"source_table": tblMessage}
	r := &messageRow{
		Cells: rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblMessage, rowcell.Names(messageSpecs())...), Raw: raw, Unknown: map[string]any{}},
		m:     m, e: e, typ: rowType{Direction: message.DirUnknown},
	}
	if r.id, r.hasID = row.Rowid(); r.hasID {
		raw["row_id"] = r.id
	} else {
		raw["rowid_state"] = "lost"
	}
	if v, ok := r.Int("recordType"); ok {
		r.num, r.typ, raw["type"] = v, decodeRow(v), v
	}
	if r.typ.Class == classScreen {
		return nil, rowrun.Unmappable(reasonScreen, r.typ.Label)
	}
	rowcell.PutText(raw, "type_label", r.typ.Label)
	if r.typ.Class == classCall && r.hasID {
		rows, st, err := rowcell.MatchInt(m, tblCall, "interactionRowId", r.id)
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
	r.rec.Time = r.Time("timestamp")
	for _, t := range [][2]string{{"received", "receivedAtTimestamp"}, {"server", "serverTimestamp"}, {"server_delivery", "serverDeliveryTimestamp"}} {
		if v, ok := r.Int(t[1]); !ok || v == 0 {
			continue
		}
		// for a row that did not come in, the first one is when the app stored it
		if at := r.Time(t[1]); at != nil && (t[0] != "received" || r.typ.Direction == message.DirIn) {
			r.rec.Times = append(r.rec.Times, records.NamedTime{Kind: t[0], Time: *at})
		}
	}
	r.Kept(messageKept()...)
	for _, col := range messageTexts() {
		rowcell.PutText(raw, col, r.Text(col))
	}
	if r.conv, err = e.threadByID(m, string(r.Bytes("uniqueThreadId")), raw, r.Unknown); err != nil {
		return nil, err
	}
	if r.typ.Class == classCall {
		return r.rowCall()
	}
	return r.build()
}

// flag is the value of a column kept in raw, 0 when it was idle or not read.
func (r *messageRow) flag(name string) int64 {
	v, _ := r.Raw[name].(int64)
	return v
}

func (r *messageRow) build() ([]records.Record, error) {
	raw := r.Raw
	msg := message.Message{Channel: appSignal, Service: appSignal, Direction: r.typ.Direction, GUID: r.IDText("uniqueId", "guid"), Raw: raw}
	if r.conv.Thread.ID != "" {
		th := r.conv.Thread
		msg.Thread = &th
	}
	if err := r.readParties(&msg); err != nil {
		return nil, err
	}
	msg.ParticipantsUnknown = len(msg.Participants) == 0
	switch v, ok := r.Int("read"); {
	case !ok || msg.Direction == message.DirOut:
	case r.typ.Class == classMessage && (v == 0 || v == 1):
		b := v == 1
		msg.Read = &b
	default:
		raw["read"] = v
	}
	event := r.readEvent()
	story, err := r.readStory()
	if err != nil {
		return nil, err
	}
	if err := r.readDeleted(&msg); err != nil {
		return nil, err
	}
	if err := r.readQuote(); err != nil {
		return nil, err
	}
	media, err := r.readAttachments(&msg)
	if err != nil {
		return nil, err
	}
	if err := r.readMentions(); err != nil {
		return nil, err
	}
	card := r.readParts()
	if err := r.readPoll(); err != nil {
		return nil, err
	}
	r.readBody(&msg, story, event, card)
	switch {
	case r.typ.Class == classUnknown:
		msg.Kind = message.KindUnknown
	case r.typ.Class == classSystem, r.typ.Label != "": // a payment is an event between two people
		msg.Kind = message.KindSystem
	case len(story) > 0:
		msg.Kind = message.KindReaction
	case media:
		msg.Kind = message.KindMedia
	case r.rec.Body != "":
		msg.Kind = message.KindText
	default:
		msg.Kind = message.KindUnknown
	}
	finishRaw(raw, r.Unknown, r.Row)
	r.rec.Type, r.rec.Deleted = message.Type, msg.Deleted != nil
	r.rec.Summary = message.Summary(msg.Channel, msg.Direction, r.counterparty(&msg), r.rec.Body)
	r.rec.Payload = msg.Payload()
	return []records.Record{r.rec}, nil
}

// readParties states who wrote the message or to whom it went, and its status.
func (r *messageRow) readParties(msg *message.Message) (err error) {
	switch msg.Direction {
	case message.DirIn:
		msg.Status = message.StatusReceived
		if r.from, err = r.e.person(r.m, address{r.Text("authorUUID"), r.Text("authorPhoneNumber")}); err != nil {
			return err
		}
		r.Raw["from"] = r.from.Raw
		if r.from.Addr != "" {
			msg.Participants = []message.Participant{participant(message.RoleFrom, r.from)}
		}
	case message.DirOut:
		msg.Status = message.StatusUnknown
		if v, ok := r.Int("storedMessageState"); ok {
			var label string
			msg.Status, label = outgoingState(v)
			r.Raw["state"] = v
			rowcell.PutText(r.Raw, "state_label", label)
		}
		to, delivered, err := r.readRecipients()
		if err != nil {
			return err
		}
		if msg.Status == message.StatusSent && delivered {
			msg.Status = message.StatusDelivered
		}
		if r.conv.Kind == threadContact {
			to = nil
			if r.conv.Who.Addr != "" {
				to = []message.Participant{participant(message.RoleTo, r.conv.Who)}
			}
		}
		msg.Participants = to
	}
	return nil
}

// readRecipients states each recipient and how far the message got (P4). The time of a receipt is the recipient's claim.
func (r *messageRow) readRecipients() (to []message.Participant, delivered bool, err error) {
	b := r.Blob("recipientAddressStates")
	if len(b) == 0 {
		return nil, false, nil
	}
	list, total, state := readRecipients(b, r.budget())
	rowcell.PutText(r.Raw, "recipients_state", state)
	if state != "" && state != keyed.StateDamaged {
		return nil, false, nil
	}
	r.Raw["recipients_total"] = total
	var out []any
	for i, x := range list {
		delivered = delivered || (x.State >= 5 && x.State <= 7)
		if i >= maxMembers {
			continue
		}
		w, err := r.e.person(r.m, x.Who.clean())
		if err != nil {
			return nil, false, err
		}
		d := maps.Clone(w.Raw)
		d["delivery"] = x.State
		if l := recipientState(x.State); l != "" {
			d["delivery"] = l
		}
		if x.At != 0 {
			d["delivery_time"] = x.At
		}
		if x.Error != 0 {
			d["delivery_error"] = x.Error
		}
		out = append(out, d)
		if w.Addr != "" {
			to = append(to, participant(message.RoleTo, w))
		}
	}
	if len(out) > 0 {
		r.Raw["recipients"] = out
	}
	return to, delivered, nil
}

// counterparty is whom the summary names: the group, else the other person.
func (r *messageRow) counterparty(msg *message.Message) string {
	switch {
	case r.conv.Kind == threadGroup && r.conv.Thread.Title != "":
		return r.conv.Thread.Title
	case msg.Direction != message.DirIn && r.conv.Kind == threadContact:
		return r.conv.Who.shown()
	}
	return r.from.shown()
}

func (w who) shown() string {
	if w.Name != "" {
		return w.Name
	}
	return w.Addr
}

// readEvent names what a system row tells, with the phone numbers and names it holds.
func (r *messageRow) readEvent() string {
	if r.typ.Class == classSystem {
		for _, c := range []struct {
			col, key string
			label    func(int64) string
		}{{"messageType", "event", infoLabel}, {"errorType", "error", errorLabel}} {
			if v, ok := r.Int(c.col); ok {
				r.Raw[c.key] = v
				rowcell.PutText(r.Raw, c.key+"_label", c.label(v))
			}
		}
		for _, col := range messageEvent() {
			if v, ok := r.Int(col); ok {
				r.Raw[col] = v
			}
		}
	}
	b := r.Blob("infoMessageUserInfo")
	if len(b) == 0 {
		return textOf(r.Raw, "customMessage")
	}
	list, state := readDetails(b, r.budget())
	rowcell.PutText(r.Raw, "details_state", state)
	d, lines := map[string]any{}, []string{}
	for _, x := range list {
		v := rowcell.CleanField(r.Raw, "details."+x.Key, []byte(x.Text))
		d[x.Key] = v
		lines = append(lines, v)
	}
	if len(d) == 0 {
		return textOf(r.Raw, "customMessage")
	}
	r.Raw["details"] = d
	return strings.Join(lines, "\n")
}

// readStory states the story a message answers; emoji is the reaction to it.
func (r *messageRow) readStory() (emoji []byte, err error) {
	id := r.Text("storyAuthorUuidString")
	sent, _ := r.Int("storyTimestamp")
	emoji = r.Bytes("storyReactionEmoji")
	if id == "" && sent == 0 {
		return emoji, nil
	}
	d := map[string]any{}
	r.Raw["story"] = d
	if id != "" {
		w, err := r.e.person(r.m, address{ID: id})
		if err != nil {
			return nil, err
		}
		d["author"] = w.Raw
	}
	if sent != 0 {
		d["sent"] = sent
	}
	return emoji, nil
}

// readDeleted says why the row is not a live message (R5): an older version of an edit, deleted for everyone by its
// sender, or deleted by an administrator. The last one that applies decides; an older version says so in any case.
func (r *messageRow) readDeleted(msg *message.Message) error {
	if r.flag("isViewOnceComplete") > 0 {
		r.Raw["view_once_state"] = "viewed"
	}
	if r.flag("editState") == 2 {
		r.Raw["revision_state"], msg.Deleted = "superseded", map[string]any{"source": tblMessage + ".editState"}
		if err := r.readLatest(); err != nil {
			return err
		}
	}
	if r.flag("wasRemotelyDeleted") > 0 {
		msg.Deleted = map[string]any{"source": tblMessage + ".wasRemotelyDeleted"}
	}
	if !r.hasID {
		return nil
	}
	row, st, err := rowcell.GetRow(r.m, "AdminDelete", r.id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, "AdminDelete")
	}
	if row == nil {
		return nil
	}
	w, err := r.e.personAt(r.m, row, r.m.Column("AdminDelete", "deleteAuthorId"))
	r.Raw["deleted_by"], msg.Deleted = w.Raw, map[string]any{"source": "AdminDelete.interactionId"}
	return err
}

// readLatest names the message that took the place of this older version.
func (r *messageRow) readLatest() error {
	r.Raw["latest_revision_state"] = stateUndecided
	if !r.hasID {
		return nil
	}
	rows, st, err := rowcell.MatchInt(r.m, "EditRecord", "pastRevisionId", r.id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided || len(rows) > 1 {
		return nil
	}
	r.Raw["latest_revision_state"] = "not-stored"
	if len(rows) == 0 {
		return nil
	}
	id, k := rowrun.IntCell(rows[0], r.m.Column("EditRecord", "latestRevisionId"))
	if k != rowrun.CellValue {
		r.Raw["latest_revision_state"] = stateUnreadableID
		return nil
	}
	guid, state, err := guidOf(r.m, id)
	if err != nil {
		return err
	}
	delete(r.Raw, "latest_revision_state")
	rowcell.PutText(r.Raw, "latest_revision", guid)
	rowcell.PutText(r.Raw, "latest_revision_state", state)
	return nil
}

// guidOf is the text id of the message in row id, or why there is none.
func guidOf(m parse.MapContext, id int64) (guid, state string, err error) {
	row, st, err := rowcell.GetRow(m, tblMessage, id)
	switch {
	case err != nil:
		return "", "", err
	case st == rowcell.Undecided:
		return "", stateUndecided, nil
	case row == nil:
		return "", "not-stored", nil
	}
	b, k := rowrun.TextCell(row, m.Column(tblMessage, "uniqueId"))
	if k != rowrun.CellValue || len(b) == 0 {
		return "", stateUnreadableID, nil
	}
	if guid, ok := rowcell.Ident(b); ok {
		return guid, "", nil
	}
	return "", rowcell.StateTooLong, nil
}

// readMentions lists who is named in the text, and where: the places count UTF-16 units.
func (r *messageRow) readMentions() error {
	b := r.Blob("bodyRanges")
	if len(b) == 0 {
		return nil
	}
	ms, total, state := readMentions(b, r.budget())
	rowcell.PutText(r.Raw, "mentions_state", state)
	if total > int64(len(ms)) && total > rowcell.MaxList {
		r.Raw["mentions_total"] = total
	}
	list, size := make([]any, 0, len(ms)), 0
	for i, x := range ms {
		w, err := r.e.person(r.m, address{ID: x.ID})
		if err != nil {
			return err
		}
		d := maps.Clone(w.Raw)
		if x.Placed {
			d["start"], d["length"] = x.Start, x.Length
		}
		if size += rowcell.TextLen(d); size > rowcell.MaxListText {
			r.Raw["mentions_unlisted"] = int64(len(ms) - i)
			break
		}
		list = append(list, d)
	}
	if len(list) > 0 {
		r.Raw["mentions"] = list
	}
	return nil
}

// readParts states a shared contact, the preview of a link, a sticker and a gift badge; name is the name on the contact.
func (r *messageRow) readParts() (name string) {
	put := func(d map[string]any, part, key, v string) {
		rowcell.PutText(d, key, rowcell.CleanField(r.Raw, part+"."+key, []byte(v)))
	}
	if b := r.Blob("contactShare"); len(b) > 0 {
		const part = "shared_contact"
		c, state := readShared(b, r.budget())
		d := map[string]any{}
		r.Raw[part] = d
		rowcell.PutText(d, "state", state)
		put(d, part, "name", c.Name)
		put(d, part, "organization", c.Org)
		put(d, part, "note", c.Note)
		put(d, part, "service_id", c.ID)
		for key, list := range map[string][]string{"phones": c.Phones, "emails": c.Emails} {
			var out []any
			for _, v := range list {
				out = append(out, rowcell.CleanField(r.Raw, part+"."+key, []byte(v)))
			}
			if len(out) > 0 {
				d[key] = out
			}
		}
		if c.Cut > 0 {
			d["values_unlisted"] = c.Cut
		}
		name = textOf(d, "name")
	}
	if b := r.Blob("linkPreview"); len(b) > 0 {
		const part = "link_preview"
		p, state := readPreview(b, r.budget())
		d := map[string]any{}
		r.Raw[part] = d
		rowcell.PutText(d, "state", state)
		put(d, part, "url", p.URL)
		put(d, part, "title", p.Title)
		put(d, part, "about", p.About)
	}
	if b := r.Blob("messageSticker"); len(b) > 0 {
		emoji, state := readSticker(b, r.budget())
		d := map[string]any{}
		r.Raw["sticker"] = d
		rowcell.PutText(d, "state", state)
		put(d, "sticker", "emoji", emoji)
	}
	if len(r.Blob("giftBadge")) > 0 {
		r.Raw["gift_badge"] = true
	}
	return name
}

// readPoll states the poll of a message; its question is the text of the message.
func (r *messageRow) readPoll() error {
	if !r.hasID {
		return nil
	}
	rows, st, err := rowcell.MatchInt(r.m, "Poll", "interactionId", r.id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, "Poll")
	}
	if len(rows) == 0 {
		return nil
	}
	d := map[string]any{}
	r.Raw["poll"] = d
	c := rowcell.Cells{Row: rows[0], Cols: rowrun.Resolve(r.m, "Poll", "isEnded", "allowsMultiSelect"), Raw: r.Raw, Unknown: r.Unknown, Prefix: "Poll."}
	for key, col := range map[string]string{"ended": "isEnded", "multiple": "allowsMultiSelect"} {
		if v, ok := c.Int(col); ok {
			d[key] = v
		}
	}
	id, ok := rows[0].Rowid()
	if !ok {
		return nil
	}
	opts, st, err := rowcell.MatchInt(r.m, "PollOption", "pollId", id)
	if err != nil {
		return err
	}
	if st == rowcell.Undecided {
		rowcell.UndecidedJoin(r.Raw, "PollOption")
		return nil
	}
	type option struct {
		order int64
		text  string
	}
	var list []option
	size := 0
	cols := rowrun.Resolve(r.m, "PollOption", "option", "optionIndex")
	for i, row := range opts[:min(len(opts), rowcell.MaxList)] {
		o := rowcell.Cells{Row: row, Cols: cols, Raw: r.Raw, Unknown: r.Unknown, Prefix: "PollOption."}
		n, _ := o.Int("optionIndex")
		text := o.TextAs("option", "poll.option")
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

// readBody decides what the text of the record is (R4): the body, the reaction to a story, what an event tells, or the
// name on a shared contact.
func (r *messageRow) readBody(msg *message.Message, story []byte, event, card string) {
	text := r.Bytes("body")
	if r.typ.Class == classUnknown && len(text) > 0 {
		r.Raw["body_state"], r.Raw["body_len"] = "not-shown-unknown-type", int64(len(text))
		text = nil
	} else if len(text) == 0 {
		text = story
	}
	switch {
	case len(text) > 0:
		cl := common.CleanText(text, rowcell.MaxText)
		rowcell.SetBody(msg, cl)
		r.rec.Body = cl.Text
	case event != "":
		r.rec.Body = event
	default:
		r.rec.Body = card
	}
}

// finishRaw states what could not be read of the row.
func finishRaw(raw, unknown map[string]any, row parse.Row) {
	if len(unknown) > 0 {
		raw["unknown_columns"] = unknown
	}
	if f := rowrun.DamageFlags(row); f != nil {
		raw["row_flags"] = f
	}
}
