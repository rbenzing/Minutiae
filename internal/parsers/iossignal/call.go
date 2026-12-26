package iossignal

import (
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
)

const (
	tblCall     = "CallRecord"
	tblCallLink = "CallLink"

	rowGroupCall = 65 // recordType
)

func callRequired() []string { return []string{"type", "direction", "status"} }

func callSpecs() []parse.ColumnSpec {
	return slices.Concat(
		rowcell.Columns("integer", true, callRequired()...),
		rowcell.Columns("text", false, "callId"),
		rowcell.Columns("integer", false, "interactionRowId", "threadRowId", "callLinkRowId", "unreadStatus", "callBeganTimestamp", "timestamp", "callEndedTimestamp"),
		rowcell.Columns("blob", false, "groupCallRingerAci"),
	)
}

func callMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblCall, Columns: callSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapCall(m, row, e)
	}}
}

func callKind(audio, video bool) string {
	switch {
	case audio:
		return call.KindVoice
	case video:
		return call.KindVideo
	}
	return call.KindUnknown
}

// mapCall maps one CallRecord. The end is the time the app stored; no duration is made of it, because the start is when
// the ringing began, and the times of a group call are those of the call, not of the local user's part in it.
func mapCall(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": tblCall}, map[string]any{}
	c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblCall, rowcell.Names(callSpecs())...), Raw: raw, Unknown: unknown}
	rec := records.Record{Type: call.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	cl := call.Call{Direction: call.DirUnknown, Outcome: call.OutcomeUnknown, Kind: call.KindUnknown, Service: appSignal, Raw: raw}
	if id, ok := row.Rowid(); ok {
		raw["row_id"] = id
	}
	rowcell.PutText(raw, "call_id", c.Text("callId"))
	if v, ok := c.Int("direction"); ok {
		raw["direction"] = v
		switch v {
		case 0:
			cl.Direction = call.DirIn
		case 1:
			cl.Direction = call.DirOut
		}
	}
	typ, tok := c.Int("type")
	if tok {
		raw["type"], cl.Kind = typ, callKind(typ == recordAudio, typ == recordVideo)
		rowcell.PutText(raw, "type_label", labelAt([]string{"audio", "video", "group", "call_link"}, typ))
	}
	if v, ok := c.Int("status"); ok {
		raw["status"] = v
		if tok {
			var label string
			cl.Outcome, label = recordStatus(typ, v, cl.Direction)
			rowcell.PutText(raw, "status_label", label)
		}
	}
	began := "callBeganTimestamp"
	if c.Cols.At(began) < 0 {
		began = "timestamp"
	}
	rec.Time = c.Time(began)
	if v, ok := c.Int("callEndedTimestamp"); ok && v != 0 {
		if end := c.Time("callEndedTimestamp"); end != nil && rec.Time != nil && !end.T.Before(rec.Time.T) {
			rec.TimeEnd = end
		}
	}
	if v, ok := c.Int("unreadStatus"); ok && cl.Direction == call.DirIn && (v == 0 || v == 1) {
		b := v == 0
		cl.Read = &b
	}
	if b := c.Blob("groupCallRingerAci"); len(b) > 0 {
		raw["ringer"] = map[string]any{"state": stateUnreadableID}
		if id := serviceID(b); len(b) == 16 && id != "" {
			w, err := e.person(m, address{ID: id})
			if err != nil {
				return nil, err
			}
			raw["ringer"] = w.Raw
		}
	}
	if id, ok := c.Int("threadRowId"); ok {
		cv, err := e.threadAt(m, id, raw, unknown)
		if err != nil {
			return nil, err
		}
		cl.Address = cv.Who.Addr
		rowcell.PutText(raw, "thread_id", cv.Thread.ID)
		rowcell.PutText(raw, "thread_title", cv.Thread.Title)
	}
	if err := e.readCallRow(m, c); err != nil {
		return nil, err
	}
	if err := readCallLink(m, c); err != nil {
		return nil, err
	}
	finishRaw(raw, unknown, row)
	rec.Summary, rec.Payload = call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return []records.Record{rec}, nil
}

// readCallRow states the row of the call in the conversation. Many calls can name one row; it is read once.
func (e *memo) readCallRow(m parse.MapContext, c rowcell.Cells) error {
	id, ok := c.Int("interactionRowId")
	if !ok {
		return nil
	}
	c.Raw["interaction_id"] = id
	if _, err := e.of(m); err != nil {
		return err
	}
	a, hit := e.calls[id]
	if !hit {
		a = answer{raw: map[string]any{}, unknown: map[string]any{}}
		if err := e.callRow(m, id, rowcell.Cells{Raw: a.raw, Unknown: a.unknown}); err != nil {
			return err
		}
		e.calls[id] = a
	}
	rowcell.Merge(c.Raw, c.Unknown, a.raw, a.unknown)
	return nil
}

func (e *memo) callRow(m parse.MapContext, id int64, c rowcell.Cells) error {
	row, st, err := rowcell.GetRow(m, tblMessage, id)
	switch {
	case err != nil:
		return err
	case st == rowcell.Undecided:
		rowcell.UndecidedJoin(c.Raw, tblMessage)
		return nil
	case row == nil:
		c.Raw["interaction_state"] = "no-interaction-row"
		return nil
	}
	r := rowcell.Cells{
		Row: row, Cols: rowrun.Resolve(m, tblMessage, "uniqueId", "callType", "recordType", "creatorUuid", "hasEnded", "joinedMemberUuids"),
		Raw: c.Raw, Unknown: c.Unknown, Prefix: tblMessage + ".",
	}
	rowcell.PutText(c.Raw, "interaction_guid", r.Text("uniqueId"))
	if v, ok := r.Int("callType"); ok {
		rowcell.PutText(c.Raw, "interaction_call_type", interactionCall(v).Label)
	}
	if t, ok := r.Int("recordType"); ok && t == rowGroupCall {
		return e.groupCall(m, r)
	}
	return nil
}

// groupCall states who started a group call and how many people were in it.
func (e *memo) groupCall(m parse.MapContext, r rowcell.Cells) error {
	g := map[string]any{}
	if id := r.Text("creatorUuid"); id != "" {
		w, err := e.person(m, address{ID: id})
		if err != nil {
			return err
		}
		g["creator"] = w.Raw
	}
	if v, ok := r.Int("hasEnded"); ok {
		g["ended"] = v != 0
	}
	if b := r.Blob("joinedMemberUuids"); len(b) > 0 {
		_, total, state := readStrings(b, m.Input().Budget)
		rowcell.PutText(g, "joined_state", state)
		if state == "" || state == keyed.StateDamaged {
			g["joined_total"] = total
		}
	}
	if len(g) > 0 {
		r.Raw["group_call"] = g
	}
	return nil
}

// readCallLink states the link of a call that was joined by one; its keys are never read.
func readCallLink(m parse.MapContext, c rowcell.Cells) error {
	id, ok := c.Int("callLinkRowId")
	if !ok {
		return nil
	}
	d := map[string]any{"id": id}
	c.Raw["call_link"] = d
	row, st, err := rowcell.GetRow(m, tblCallLink, id)
	switch {
	case err != nil:
		return err
	case st == rowcell.Undecided:
		rowcell.UndecidedJoin(c.Raw, tblCallLink)
		d["state"] = stateUndecided
		return nil
	case row == nil:
		d["state"] = "no-link-row"
		return nil
	}
	numbers := []string{"revoked", "expiration", "adminDeletedAtTimestampMs"}
	l := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblCallLink, append(numbers, "name")...), Raw: c.Raw, Unknown: c.Unknown, Prefix: tblCallLink + "."}
	rowcell.PutText(d, "name", l.Text("name"))
	for _, n := range numbers {
		if v, ok := l.Int(n); ok {
			d[n] = v
		}
	}
	return nil
}

// rowCall is the call of a row in the conversation that no CallRecord names: an older call, or one whose record is gone.
func (r *messageRow) rowCall() ([]records.Record, error) {
	raw := r.Raw
	raw["call_source"] = "interaction-row"
	rowcell.PutText(raw, "thread_id", r.conv.Thread.ID)
	cl := call.Call{Direction: call.DirUnknown, Outcome: call.OutcomeUnknown, Kind: call.KindUnknown, Service: appSignal, Address: r.conv.Who.Addr, Raw: raw}
	if v, ok := r.Int("read"); ok {
		raw["read"] = v
	}
	if r.num == rowGroupCall {
		if err := r.e.groupCall(r.m, r.Cells); err != nil {
			return nil, err
		}
	} else {
		if v, ok := r.Int("callType"); ok {
			s := interactionCall(v)
			raw["call_type"], cl.Direction, cl.Outcome = v, s.Direction, s.Outcome
			rowcell.PutText(raw, "call_type_label", s.Label)
		}
		v, ok := r.Int("offerType")
		cl.Kind = callKind(ok && v == 0, ok && v == 1)
	}
	finishRaw(raw, r.Unknown, r.Row)
	r.rec.Type, r.rec.Summary, r.rec.Payload = call.Type, call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return []records.Record{r.rec}, nil
}
