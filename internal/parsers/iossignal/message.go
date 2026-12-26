package iossignal

import (
	"maps"
	"slices"
	"strings"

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
		[]parse.ColumnSpec{column("recordType", "integer", true), column("uniqueId", "text", true), column("timestamp", "integer", true), column("uniqueThreadId", "text", true)},
		columns("text", false, "body", "authorUUID", "authorPhoneNumber"),
		columns("integer", false, "receivedAtTimestamp", "serverTimestamp", "serverDeliveryTimestamp"),
		columns("integer", false, messageKept()...),
		columns("text", false, messageTexts()...),
		columns("integer", false, "read", "storedMessageState", "messageType", "errorType", "callType", "offerType"),
		columns("text", false, "eraId"),
		columns("integer", false, "hasEnded"),
		columns("text", false, "creatorUuid", "storyAuthorUuidString"),
		columns("integer", false, "storyTimestamp"),
		columns("text", false, "storyReactionEmoji"),
		columns("blob", false, "recipientAddressStates", "infoMessageUserInfo", "quotedMessage", "bodyRanges", "contactShare", "linkPreview",
			"messageSticker", "giftBadge", "deprecated_attachmentIds", "attachmentIds", "joinedMemberUuids"),
		columns("integer", false, messageEvent()...),
	)
}

func messageMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblMessage, Columns: messageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapMessage(m, row, e)
	}}
}

// messageRow is what every reader of one row of model_TSInteraction needs.
type messageRow struct {
	cells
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
		cells: cells{row: row, cols: rowrun.Resolve(m, tblMessage, names(messageSpecs())...), raw: raw, unknown: map[string]any{}},
		m:     m, e: e, typ: rowType{Direction: message.DirUnknown},
	}
	if r.id, r.hasID = row.Rowid(); r.hasID {
		raw["row_id"] = r.id
	} else {
		raw["rowid_state"] = "lost"
	}
	if v, ok := r.int("recordType"); ok {
		r.num, r.typ, raw["type"] = v, decodeRow(v), v
	}
	if r.typ.Class == classScreen {
		return nil, rowrun.Unmappable(reasonScreen, r.typ.Label)
	}
	putText(raw, "type_label", r.typ.Label)
	if r.typ.Class == classCall && r.hasID {
		rows, st, err := matchInt(m, tblCall, "interactionRowId", r.id)
		if err != nil {
			return nil, err
		}
		if st == undecided { // it may be told twice, never lost
			undecidedJoin(raw, tblCall)
		}
		if len(rows) > 0 {
			return nil, nil
		}
	}
	r.rec = records.Record{ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	r.rec.Time = r.time("timestamp")
	for _, t := range [][2]string{{"received", "receivedAtTimestamp"}, {"server", "serverTimestamp"}, {"server_delivery", "serverDeliveryTimestamp"}} {
		if v, ok := r.int(t[1]); !ok || v == 0 {
			continue
		}
		// for a row that did not come in, the first one is when the app stored it
		if at := r.time(t[1]); at != nil && (t[0] != "received" || r.typ.Direction == message.DirIn) {
			r.rec.Times = append(r.rec.Times, records.NamedTime{Kind: t[0], Time: *at})
		}
	}
	r.kept(messageKept()...)
	for _, col := range messageTexts() {
		putText(raw, col, r.text(col))
	}
	if r.conv, err = e.threadByID(m, string(r.bytes("uniqueThreadId")), raw, r.unknown); err != nil {
		return nil, err
	}
	if r.typ.Class == classCall {
		return r.rowCall()
	}
	return r.build()
}

// flag is the value of a column kept in raw, 0 when it was idle or not read.
func (r *messageRow) flag(name string) int64 {
	v, _ := r.raw[name].(int64)
	return v
}

func (r *messageRow) build() ([]records.Record, error) {
	raw := r.raw
	msg := message.Message{Channel: appSignal, Service: appSignal, Direction: r.typ.Direction, GUID: r.idText("uniqueId", "guid"), Raw: raw}
	if r.conv.Thread.ID != "" {
		th := r.conv.Thread
		msg.Thread = &th
	}
	if err := r.readParties(&msg); err != nil {
		return nil, err
	}
	msg.ParticipantsUnknown = len(msg.Participants) == 0
	switch v, ok := r.int("read"); {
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
	finishRaw(raw, r.unknown, r.row)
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
		if r.from, err = r.e.person(r.m, address{r.text("authorUUID"), r.text("authorPhoneNumber")}); err != nil {
			return err
		}
		r.raw["from"] = r.from.Raw
		if r.from.Addr != "" {
			msg.Participants = []message.Participant{participant(message.RoleFrom, r.from)}
		}
	case message.DirOut:
		msg.Status = message.StatusUnknown
		if v, ok := r.int("storedMessageState"); ok {
			var label string
			msg.Status, label = outgoingState(v)
			r.raw["state"] = v
			putText(r.raw, "state_label", label)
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
	b := r.blob("recipientAddressStates")
	if len(b) == 0 {
		return nil, false, nil
	}
	list, total, state := readRecipients(b, r.budget())
	putText(r.raw, "recipients_state", state)
	if state != "" && state != stateDamaged {
		return nil, false, nil
	}
	r.raw["recipients_total"] = total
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
		r.raw["recipients"] = out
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
			if v, ok := r.int(c.col); ok {
				r.raw[c.key] = v
				putText(r.raw, c.key+"_label", c.label(v))
			}
		}
		for _, col := range messageEvent() {
			if v, ok := r.int(col); ok {
				r.raw[col] = v
			}
		}
	}
	b := r.blob("infoMessageUserInfo")
	if len(b) == 0 {
		return textOf(r.raw, "customMessage")
	}
	list, state := readDetails(b, r.budget())
	putText(r.raw, "details_state", state)
	d, lines := map[string]any{}, []string{}
	for _, x := range list {
		v := cleanField(r.raw, "details."+x.Key, []byte(x.Text))
		d[x.Key] = v
		lines = append(lines, v)
	}
	if len(d) == 0 {
		return textOf(r.raw, "customMessage")
	}
	r.raw["details"] = d
	return strings.Join(lines, "\n")
}

// readStory states the story a message answers; emoji is the reaction to it.
func (r *messageRow) readStory() (emoji []byte, err error) {
	id := r.text("storyAuthorUuidString")
	sent, _ := r.int("storyTimestamp")
	emoji = r.bytes("storyReactionEmoji")
	if id == "" && sent == 0 {
		return emoji, nil
	}
	d := map[string]any{}
	r.raw["story"] = d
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
		r.raw["view_once_state"] = "viewed"
	}
	if r.flag("editState") == 2 {
		r.raw["revision_state"], msg.Deleted = "superseded", map[string]any{"source": tblMessage + ".editState"}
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
	row, st, err := getRow(r.m, "AdminDelete", r.id)
	if err != nil {
		return err
	}
	if st == undecided {
		undecidedJoin(r.raw, "AdminDelete")
	}
	if row == nil {
		return nil
	}
	w, err := r.e.personAt(r.m, row, r.m.Column("AdminDelete", "deleteAuthorId"))
	r.raw["deleted_by"], msg.Deleted = w.Raw, map[string]any{"source": "AdminDelete.interactionId"}
	return err
}

// readLatest names the message that took the place of this older version.
func (r *messageRow) readLatest() error {
	r.raw["latest_revision_state"] = stateUndecided
	if !r.hasID {
		return nil
	}
	rows, st, err := matchInt(r.m, "EditRecord", "pastRevisionId", r.id)
	if err != nil {
		return err
	}
	if st == undecided || len(rows) > 1 {
		return nil
	}
	r.raw["latest_revision_state"] = "not-stored"
	if len(rows) == 0 {
		return nil
	}
	id, k := rowrun.IntCell(rows[0], r.m.Column("EditRecord", "latestRevisionId"))
	if k != rowrun.CellValue {
		r.raw["latest_revision_state"] = stateUnreadableID
		return nil
	}
	guid, state, err := guidOf(r.m, id)
	if err != nil {
		return err
	}
	delete(r.raw, "latest_revision_state")
	putText(r.raw, "latest_revision", guid)
	putText(r.raw, "latest_revision_state", state)
	return nil
}

// guidOf is the text id of the message in row id, or why there is none.
func guidOf(m parse.MapContext, id int64) (guid, state string, err error) {
	row, st, err := getRow(m, tblMessage, id)
	switch {
	case err != nil:
		return "", "", err
	case st == undecided:
		return "", stateUndecided, nil
	case row == nil:
		return "", "not-stored", nil
	}
	b, k := rowrun.TextCell(row, m.Column(tblMessage, "uniqueId"))
	if k != rowrun.CellValue || len(b) == 0 {
		return "", stateUnreadableID, nil
	}
	if guid, ok := ident(b); ok {
		return guid, "", nil
	}
	return "", stateTooLong, nil
}

// readMentions lists who is named in the text, and where: the places count UTF-16 units.
func (r *messageRow) readMentions() error {
	b := r.blob("bodyRanges")
	if len(b) == 0 {
		return nil
	}
	ms, total, state := readMentions(b, r.budget())
	putText(r.raw, "mentions_state", state)
	if total > int64(len(ms)) && total > maxList {
		r.raw["mentions_total"] = total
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
		if size += textLen(d); size > maxListText {
			r.raw["mentions_unlisted"] = int64(len(ms) - i)
			break
		}
		list = append(list, d)
	}
	if len(list) > 0 {
		r.raw["mentions"] = list
	}
	return nil
}

// readParts states a shared contact, the preview of a link, a sticker and a gift badge; name is the name on the contact.
func (r *messageRow) readParts() (name string) {
	put := func(d map[string]any, part, key, v string) {
		putText(d, key, cleanField(r.raw, part+"."+key, []byte(v)))
	}
	if b := r.blob("contactShare"); len(b) > 0 {
		const part = "shared_contact"
		c, state := readShared(b, r.budget())
		d := map[string]any{}
		r.raw[part] = d
		putText(d, "state", state)
		put(d, part, "name", c.Name)
		put(d, part, "organization", c.Org)
		put(d, part, "note", c.Note)
		put(d, part, "service_id", c.ID)
		for key, list := range map[string][]string{"phones": c.Phones, "emails": c.Emails} {
			var out []any
			for _, v := range list {
				out = append(out, cleanField(r.raw, part+"."+key, []byte(v)))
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
	if b := r.blob("linkPreview"); len(b) > 0 {
		const part = "link_preview"
		p, state := readPreview(b, r.budget())
		d := map[string]any{}
		r.raw[part] = d
		putText(d, "state", state)
		put(d, part, "url", p.URL)
		put(d, part, "title", p.Title)
		put(d, part, "about", p.About)
	}
	if b := r.blob("messageSticker"); len(b) > 0 {
		emoji, state := readSticker(b, r.budget())
		d := map[string]any{}
		r.raw["sticker"] = d
		putText(d, "state", state)
		put(d, "sticker", "emoji", emoji)
	}
	if len(r.blob("giftBadge")) > 0 {
		r.raw["gift_badge"] = true
	}
	return name
}

// readPoll states the poll of a message; its question is the text of the message.
func (r *messageRow) readPoll() error {
	if !r.hasID {
		return nil
	}
	rows, st, err := matchInt(r.m, "Poll", "interactionId", r.id)
	if err != nil {
		return err
	}
	if st == undecided {
		undecidedJoin(r.raw, "Poll")
	}
	if len(rows) == 0 {
		return nil
	}
	d := map[string]any{}
	r.raw["poll"] = d
	c := cells{row: rows[0], cols: rowrun.Resolve(r.m, "Poll", "isEnded", "allowsMultiSelect"), raw: r.raw, unknown: r.unknown, prefix: "Poll."}
	for key, col := range map[string]string{"ended": "isEnded", "multiple": "allowsMultiSelect"} {
		if v, ok := c.int(col); ok {
			d[key] = v
		}
	}
	id, ok := rows[0].Rowid()
	if !ok {
		return nil
	}
	opts, st, err := matchInt(r.m, "PollOption", "pollId", id)
	if err != nil {
		return err
	}
	if st == undecided {
		undecidedJoin(r.raw, "PollOption")
		return nil
	}
	type option struct {
		order int64
		text  string
	}
	var list []option
	size := 0
	cols := rowrun.Resolve(r.m, "PollOption", "option", "optionIndex")
	for i, row := range opts[:min(len(opts), maxList)] {
		o := cells{row: row, cols: cols, raw: r.raw, unknown: r.unknown, prefix: "PollOption."}
		n, _ := o.int("optionIndex")
		text := o.textAs("option", "poll.option")
		if size += len(text); size > maxListText {
			d["options_unlisted"] = int64(len(opts) - i)
			break
		}
		list = append(list, option{n, text})
	}
	if len(opts) > maxList {
		d["options_total"] = int64(len(opts))
	}
	slices.SortStableFunc(list, func(a, b option) int { return compare(a.order, b.order) })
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
	text := r.bytes("body")
	if r.typ.Class == classUnknown && len(text) > 0 {
		r.raw["body_state"], r.raw["body_len"] = "not-shown-unknown-type", int64(len(text))
		text = nil
	} else if len(text) == 0 {
		text = story
	}
	switch {
	case len(text) > 0:
		cl := common.CleanText(text, maxText)
		setBody(msg, cl)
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
