package iossignal

import (
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The present table of reactions, and the one it replaced.
const (
	tblReaction    = "Reaction"
	tblOldReaction = "model_OWSReaction"

	reactionGUID = "reaction:" // a reaction is told apart from the message with the same id
)

func reactionSpecs() []parse.ColumnSpec {
	return slices.Concat(
		rowcell.Columns("integer", true, "messageId", "reactorId"), rowcell.Columns("text", true, "emoji"), rowcell.Columns("integer", true, "sentTimestamp"),
		rowcell.Columns("integer", false, "threadId", "isRead"),
	)
}

func oldReactionSpecs() []parse.ColumnSpec {
	return slices.Concat(
		rowcell.Columns("text", true, "uniqueId", "uniqueMessageId", "emoji"), rowcell.Columns("text", false, "reactorUUID", "reactorE164"),
		rowcell.Columns("integer", false, "sentAtTimestamp", "receivedAtTimestamp", "read"),
	)
}

func reactionMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblReaction, Columns: reactionSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapReaction(m, row, e, tblReaction, reactionSpecs(), "sentTimestamp", "isRead", readNewReaction)
	}}
}

func oldReactionMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblOldReaction, Columns: oldReactionSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapReaction(m, row, e, tblOldReaction, oldReactionSpecs(), "sentAtTimestamp", "read", readOldReaction)
	}}
}

// mapReaction maps one reaction (R13). It went out when its author is the local user, and came in when it is known not to be.
func mapReaction(m parse.MapContext, row parse.Row, e *memo, table string, specs []parse.ColumnSpec, sent, read string,
	links func(parse.MapContext, *memo, rowcell.Cells, *message.Message) (who, *target, error),
) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": table}, map[string]any{}
	c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, table, rowcell.Names(specs)...), Raw: raw, Unknown: unknown}
	rec := records.Record{Type: message.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	msg := message.Message{Channel: appSignal, Service: appSignal, Kind: message.KindReaction, Direction: message.DirUnknown, Raw: raw}
	author, to, err := links(m, e, c, &msg)
	if err != nil {
		return nil, err
	}
	raw["from"] = author.Raw
	if author.Addr != "" {
		msg.Participants = []message.Participant{participant(message.RoleFrom, author)}
	} else {
		msg.ParticipantsUnknown = true
	}
	switch {
	case author.Self:
		msg.Direction = message.DirOut
	case author.ID.ID != "" && e.local.ACI != "":
		msg.Direction = message.DirIn
	}
	rec.Time = c.Time(sent)
	if t := c.Time("receivedAtTimestamp"); t != nil {
		rec.Times = []records.NamedTime{{Kind: "received", Time: *t}}
	}
	if v, ok := c.Int(read); ok {
		raw["read"] = v
	}
	var cv conversation
	if to != nil {
		cv, err = e.threadByID(m, to.Thread, raw, unknown)
	} else if id, ok := c.Int("threadId"); ok {
		cv, err = e.threadAt(m, id, raw, unknown)
	}
	if err != nil {
		return nil, err
	}
	if cv.Thread.ID != "" {
		msg.Thread = &cv.Thread
	}
	if b := c.Bytes("emoji"); len(b) > 0 {
		cl := common.CleanText(b, rowcell.MaxText)
		rowcell.SetBody(&msg, cl)
		rec.Body = cl.Text
	}
	finishRaw(raw, unknown, row)
	rec.Summary, rec.Payload = message.Summary(msg.Channel, message.KindReaction, author.shown(), rec.Body), msg.Payload()
	return []records.Record{rec}, nil
}

const stateNoMessage = "no-message-row"

// target is the message a reaction belongs to: its id, and the id of its thread as stored.
type target struct {
	GUID, Thread string
	State        string // why there is none
	answer
}

// messageAt is the message in row id, kept: many reactions can name one message.
func (e *memo) messageAt(m parse.MapContext, id int64) (*target, error) {
	if _, err := e.of(m); err != nil {
		return nil, err
	}
	if t, hit := e.targets[id]; hit {
		return &t, nil
	}
	t := target{answer: answer{raw: map[string]any{}, unknown: map[string]any{}}}
	row, st, err := rowcell.GetRow(m, tblMessage, id)
	switch {
	case err != nil:
		return nil, err
	case st == rowcell.Undecided:
		t.State = stateUndecided
		rowcell.UndecidedJoin(t.raw, tblMessage)
	case row == nil:
		t.State = stateNoMessage
	default:
		c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblMessage, "uniqueId", "uniqueThreadId"), Raw: t.raw, Unknown: t.unknown, Prefix: tblMessage + "."}
		if t.GUID = c.IDText("uniqueId", "target"); t.GUID == "" && t.raw["target_state"] == nil {
			t.raw["target_state"] = stateUnreadableID
		}
		t.Thread = string(c.Bytes("uniqueThreadId"))
	}
	e.targets[id] = t
	return &t, nil
}

// tell states the target in the record; nil when there is none.
func (t *target) tell(c rowcell.Cells) *target {
	rowcell.Merge(c.Raw, c.Unknown, t.raw, t.unknown)
	if t.State != "" {
		c.Raw["target_state"] = t.State
		return nil
	}
	return t
}

func readNewReaction(m parse.MapContext, e *memo, c rowcell.Cells, msg *message.Message) (author who, to *target, err error) {
	if id, ok := c.Row.Rowid(); ok {
		msg.GUID = reactionGUID + rowText(id)
	}
	if author, err = e.personAt(m, c.Row, c.Cols.At("reactorId")); err != nil {
		return author, nil, err
	}
	id, ok := c.Int("messageId")
	if !ok {
		c.Raw["target_state"] = stateUnreadableID
		return author, nil, nil
	}
	c.Raw["message_row_id"] = id
	if to, err = e.messageAt(m, id); err != nil {
		return author, nil, err
	}
	msg.TargetGUID = to.GUID
	return author, to.tell(c), nil
}

func readOldReaction(m parse.MapContext, e *memo, c rowcell.Cells, msg *message.Message) (author who, to *target, err error) {
	if id := c.IDText("uniqueId", "guid"); id != "" && len(reactionGUID+id) <= rowcell.MaxAddr {
		msg.GUID = reactionGUID + id
	}
	if author, err = e.person(m, address{c.Text("reactorUUID"), c.Text("reactorE164")}); err != nil {
		return author, nil, err
	}
	msg.TargetGUID = c.IDText("uniqueMessageId", "target_guid")
	id := c.Bytes("uniqueMessageId")
	if len(id) == 0 {
		c.Raw["target_state"] = stateUnreadableID
		return author, nil, nil
	}
	if _, err := e.of(m); err != nil {
		return author, nil, err
	}
	h, hit := e.byGUID[string(id)]
	if !hit {
		rows, st, err := e.fewText(m, tblMessage, "uniqueId", id)
		if err != nil {
			return author, nil, err
		}
		switch {
		case st == rowcell.Undecided || len(rows) > 1:
			h = threadHit{State: stateUndecided, Join: true}
		case len(rows) == 0:
			h.State = stateNoMessage
		default:
			var ok bool
			if h.Row, ok = rows[0].Rowid(); !ok {
				h.State = stateUndecided
			}
		}
		e.byGUID[string(id)] = h
	}
	if h.State != "" {
		if h.Join {
			rowcell.UndecidedJoin(c.Raw, tblMessage)
		}
		c.Raw["target_state"] = h.State
		return author, nil, nil
	}
	if to, err = e.messageAt(m, h.Row); err != nil {
		return author, nil, err
	}
	return author, to.tell(c), nil
}
