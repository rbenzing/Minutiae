package iossignal

import (
	"slices"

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
		columns("integer", true, "messageId", "reactorId"), columns("text", true, "emoji"), columns("integer", true, "sentTimestamp"),
		columns("integer", false, "threadId", "isRead"),
	)
}

func oldReactionSpecs() []parse.ColumnSpec {
	return slices.Concat(
		columns("text", true, "uniqueId", "uniqueMessageId", "emoji"), columns("text", false, "reactorUUID", "reactorE164"),
		columns("integer", false, "sentAtTimestamp", "receivedAtTimestamp", "read"),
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
	links func(parse.MapContext, *memo, cells, *message.Message) (who, parse.Row, error),
) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": table}, map[string]any{}
	c := cells{row: row, cols: rowrun.Resolve(m, table, names(specs)...), raw: raw, unknown: unknown}
	rec := records.Record{Type: message.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	msg := message.Message{Channel: appSignal, Service: appSignal, Kind: message.KindReaction, Direction: message.DirUnknown, Raw: raw}
	author, target, err := links(m, e, c, &msg)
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
	rec.Time = c.time(sent)
	if t := c.time("receivedAtTimestamp"); t != nil {
		rec.Times = []records.NamedTime{{Kind: "received", Time: *t}}
	}
	if v, ok := c.int(read); ok {
		raw["read"] = v
	}
	var cv conversation
	if target != nil {
		t := cells{row: target, cols: rowrun.Resolve(m, tblMessage, "uniqueThreadId"), raw: raw, unknown: unknown, prefix: tblMessage + "."}
		cv, err = e.threadByID(m, string(t.bytes("uniqueThreadId")), raw, unknown)
	} else if id, ok := c.int("threadId"); ok {
		cv, err = e.threadAt(m, id, raw, unknown)
	}
	if err != nil {
		return nil, err
	}
	if cv.Thread.ID != "" {
		msg.Thread = &cv.Thread
	}
	if b := c.bytes("emoji"); len(b) > 0 {
		cl := common.CleanText(b, maxText)
		setBody(&msg, cl)
		rec.Body = cl.Text
	}
	finishRaw(raw, unknown, row)
	rec.Summary, rec.Payload = message.Summary(msg.Channel, message.KindReaction, author.shown(), rec.Body), msg.Payload()
	return []records.Record{rec}, nil
}

const stateNoMessage = "no-message-row"

func readNewReaction(m parse.MapContext, e *memo, c cells, msg *message.Message) (author who, target parse.Row, err error) {
	if id, ok := c.row.Rowid(); ok {
		msg.GUID = reactionGUID + rowText(id)
	}
	if author, err = e.personAt(m, c.row, c.cols.At("reactorId")); err != nil {
		return author, nil, err
	}
	id, ok := c.int("messageId")
	if !ok {
		c.raw["target_state"] = stateUnreadableID
		return author, nil, nil
	}
	c.raw["message_row_id"] = id
	target, st, err := getRow(m, tblMessage, id)
	switch {
	case err != nil:
		return author, nil, err
	case st == undecided:
		undecidedJoin(c.raw, tblMessage)
		c.raw["target_state"] = stateUndecided
	case target == nil:
		c.raw["target_state"] = stateNoMessage
	default:
		t := cells{row: target, cols: rowrun.Resolve(m, tblMessage, "uniqueId"), raw: c.raw, unknown: c.unknown, prefix: tblMessage + "."}
		if msg.TargetGUID = t.idText("uniqueId", "target"); msg.TargetGUID == "" && c.raw["target_state"] == nil {
			c.raw["target_state"] = stateUnreadableID
		}
	}
	return author, target, nil
}

func readOldReaction(m parse.MapContext, e *memo, c cells, msg *message.Message) (author who, target parse.Row, err error) {
	if id := c.idText("uniqueId", "guid"); id != "" && len(reactionGUID+id) <= maxAddr {
		msg.GUID = reactionGUID + id
	}
	if author, err = e.person(m, address{c.text("reactorUUID"), c.text("reactorE164")}); err != nil {
		return author, nil, err
	}
	msg.TargetGUID = c.idText("uniqueMessageId", "target_guid")
	id := c.bytes("uniqueMessageId")
	if len(id) == 0 {
		c.raw["target_state"] = stateUnreadableID
		return author, nil, nil
	}
	rows, st, err := matchText(m, tblMessage, "uniqueId", id)
	switch {
	case err != nil:
		return author, nil, err
	case st == undecided || len(rows) > 1:
		undecidedJoin(c.raw, tblMessage)
		c.raw["target_state"] = stateUndecided
	case len(rows) == 0:
		c.raw["target_state"] = stateNoMessage
	default:
		target = rows[0]
	}
	return author, target, nil
}
