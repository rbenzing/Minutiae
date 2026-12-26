package androidsignal

import (
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const tblReaction = "reaction"

func reactionSpecs() []parse.ColumnSpec {
	return slices.Concat(
		rowcell.Columns("integer", true, "message_id", "author_id"),
		rowcell.Columns("text", true, "emoji"),
		rowcell.Columns("integer", false, "date_sent", "date_received"),
	)
}

func reactionMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblReaction, Columns: reactionSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapReaction(m, row, e)
	}}
}

// mapReaction maps one reaction (R13). The database does not say who the local user is, so the direction is unknown;
// the author is stated.
func mapReaction(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": tblReaction}, map[string]any{}
	c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblReaction, rowcell.Names(reactionSpecs())...), Raw: raw, Unknown: unknown}
	rec := records.Record{Type: message.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	msg := message.Message{Channel: appSignal, Service: appSignal, Kind: message.KindReaction, Direction: message.DirUnknown, Raw: raw}
	if id, ok := row.Rowid(); ok {
		msg.GUID = "reaction:" + strconv.FormatInt(id, 10) // a guid of a message is a bare number
	}
	id, ok := c.Int("author_id")
	author, err := e.person(m, id, ok)
	if err != nil {
		return nil, err
	}
	raw["from"] = author.Raw
	if author.Addr != "" {
		msg.Participants = []message.Participant{participant(message.RoleFrom, author)}
	} else {
		msg.ParticipantsUnknown = true
	}
	rec.Time = c.Time("date_sent")
	if t := c.Time("date_received"); t != nil {
		rec.Times = []records.NamedTime{{Kind: "received", Time: *t}}
	}
	if mid, ok := c.Int("message_id"); ok {
		msg.TargetGUID = strconv.FormatInt(mid, 10)
		target, st, err := rowcell.GetRow(m, tblMessage, mid)
		switch {
		case err != nil:
			return nil, err
		case st == rowcell.Undecided:
			rowcell.UndecidedJoin(raw, tblMessage)
		case target == nil:
			raw["target_state"] = "no-message-row"
		default:
			tid, k := rowrun.IntCell(target, m.Column(tblMessage, "thread_id"))
			if k == rowrun.CellOther || k == rowrun.CellUnknown {
				raw["thread_state"] = stateUnreadableID
			}
			if msg.Thread, _, err = e.thread(m, tid, k == rowrun.CellValue, raw); err != nil {
				return nil, err
			}
		}
	}
	if b := c.Bytes("emoji"); len(b) > 0 {
		cl := common.CleanText(b, rowcell.MaxText)
		rowcell.SetBody(&msg, cl)
		rec.Body = cl.Text
	}
	finishRaw(raw, unknown, row)
	name := author.Name
	if name == "" {
		name = author.Addr
	}
	rec.Summary = message.Summary(msg.Channel, message.KindReaction, name, rec.Body)
	rec.Payload = msg.Payload()
	return []records.Record{rec}, nil
}
