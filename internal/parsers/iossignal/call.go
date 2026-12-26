package iossignal

import (
	"slices"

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
		columns("integer", true, callRequired()...),
		columns("text", false, "callId"),
		columns("integer", false, "interactionRowId", "threadRowId", "callLinkRowId", "unreadStatus", "callBeganTimestamp", "timestamp", "callEndedTimestamp"),
		columns("blob", false, "groupCallRingerAci"),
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
	c := cells{row: row, cols: rowrun.Resolve(m, tblCall, names(callSpecs())...), raw: raw, unknown: unknown}
	rec := records.Record{Type: call.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	cl := call.Call{Direction: call.DirUnknown, Outcome: call.OutcomeUnknown, Kind: call.KindUnknown, Service: appSignal, Raw: raw}
	if id, ok := row.Rowid(); ok {
		raw["row_id"] = id
	}
	putText(raw, "call_id", c.text("callId"))
	if v, ok := c.int("direction"); ok {
		raw["direction"] = v
		switch v {
		case 0:
			cl.Direction = call.DirIn
		case 1:
			cl.Direction = call.DirOut
		}
	}
	typ, tok := c.int("type")
	if tok {
		raw["type"], cl.Kind = typ, callKind(typ == recordAudio, typ == recordVideo)
		putText(raw, "type_label", labelAt([]string{"audio", "video", "group", "call_link"}, typ))
	}
	if v, ok := c.int("status"); ok {
		raw["status"] = v
		if tok {
			var label string
			cl.Outcome, label = recordStatus(typ, v, cl.Direction)
			putText(raw, "status_label", label)
		}
	}
	began := "callBeganTimestamp"
	if c.cols.At(began) < 0 {
		began = "timestamp"
	}
	rec.Time = c.time(began)
	if v, ok := c.int("callEndedTimestamp"); ok && v != 0 {
		if end := c.time("callEndedTimestamp"); end != nil && rec.Time != nil && !end.T.Before(rec.Time.T) {
			rec.TimeEnd = end
		}
	}
	if v, ok := c.int("unreadStatus"); ok && cl.Direction == call.DirIn && (v == 0 || v == 1) {
		b := v == 0
		cl.Read = &b
	}
	if b := c.blob("groupCallRingerAci"); len(b) > 0 {
		raw["ringer"] = map[string]any{"state": stateUnreadableID}
		if id := serviceID(b); len(b) == 16 && id != "" {
			w, err := e.person(m, address{ID: id})
			if err != nil {
				return nil, err
			}
			raw["ringer"] = w.Raw
		}
	}
	if id, ok := c.int("threadRowId"); ok {
		cv, err := e.threadAt(m, id, raw, unknown)
		if err != nil {
			return nil, err
		}
		cl.Address = cv.Who.Addr
		putText(raw, "thread_id", cv.Thread.ID)
		putText(raw, "thread_title", cv.Thread.Title)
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
func (e *memo) readCallRow(m parse.MapContext, c cells) error {
	id, ok := c.int("interactionRowId")
	if !ok {
		return nil
	}
	c.raw["interaction_id"] = id
	if _, err := e.of(m); err != nil {
		return err
	}
	a, hit := e.calls[id]
	if !hit {
		a = answer{raw: map[string]any{}, unknown: map[string]any{}}
		if err := e.callRow(m, id, cells{raw: a.raw, unknown: a.unknown}); err != nil {
			return err
		}
		e.calls[id] = a
	}
	merge(c.raw, c.unknown, a.raw, a.unknown)
	return nil
}

func (e *memo) callRow(m parse.MapContext, id int64, c cells) error {
	row, st, err := getRow(m, tblMessage, id)
	switch {
	case err != nil:
		return err
	case st == undecided:
		undecidedJoin(c.raw, tblMessage)
		return nil
	case row == nil:
		c.raw["interaction_state"] = "no-interaction-row"
		return nil
	}
	r := cells{
		row: row, cols: rowrun.Resolve(m, tblMessage, "uniqueId", "callType", "recordType", "creatorUuid", "hasEnded", "joinedMemberUuids"),
		raw: c.raw, unknown: c.unknown, prefix: tblMessage + ".",
	}
	putText(c.raw, "interaction_guid", r.text("uniqueId"))
	if v, ok := r.int("callType"); ok {
		putText(c.raw, "interaction_call_type", interactionCall(v).Label)
	}
	if t, ok := r.int("recordType"); ok && t == rowGroupCall {
		return e.groupCall(m, r)
	}
	return nil
}

// groupCall states who started a group call and how many people were in it.
func (e *memo) groupCall(m parse.MapContext, r cells) error {
	g := map[string]any{}
	if id := r.text("creatorUuid"); id != "" {
		w, err := e.person(m, address{ID: id})
		if err != nil {
			return err
		}
		g["creator"] = w.Raw
	}
	if v, ok := r.int("hasEnded"); ok {
		g["ended"] = v != 0
	}
	if b := r.blob("joinedMemberUuids"); len(b) > 0 {
		_, total, state := readStrings(b, m.Input().Budget)
		putText(g, "joined_state", state)
		if state == "" || state == stateDamaged {
			g["joined_total"] = total
		}
	}
	if len(g) > 0 {
		r.raw["group_call"] = g
	}
	return nil
}

// readCallLink states the link of a call that was joined by one; its keys are never read.
func readCallLink(m parse.MapContext, c cells) error {
	id, ok := c.int("callLinkRowId")
	if !ok {
		return nil
	}
	d := map[string]any{"id": id}
	c.raw["call_link"] = d
	row, st, err := getRow(m, tblCallLink, id)
	switch {
	case err != nil:
		return err
	case st == undecided:
		undecidedJoin(c.raw, tblCallLink)
		d["state"] = stateUndecided
		return nil
	case row == nil:
		d["state"] = "no-link-row"
		return nil
	}
	numbers := []string{"revoked", "expiration", "adminDeletedAtTimestampMs"}
	l := cells{row: row, cols: rowrun.Resolve(m, tblCallLink, append(numbers, "name")...), raw: c.raw, unknown: c.unknown, prefix: tblCallLink + "."}
	putText(d, "name", l.text("name"))
	for _, n := range numbers {
		if v, ok := l.int(n); ok {
			d[n] = v
		}
	}
	return nil
}

// rowCall is the call of a row in the conversation that no CallRecord names: an older call, or one whose record is gone.
func (r *messageRow) rowCall() ([]records.Record, error) {
	raw := r.raw
	raw["call_source"] = "interaction-row"
	putText(raw, "thread_id", r.conv.Thread.ID)
	cl := call.Call{Direction: call.DirUnknown, Outcome: call.OutcomeUnknown, Kind: call.KindUnknown, Service: appSignal, Address: r.conv.Who.Addr, Raw: raw}
	if v, ok := r.int("read"); ok {
		raw["read"] = v
	}
	if r.num == rowGroupCall {
		if err := r.e.groupCall(r.m, r.cells); err != nil {
			return nil, err
		}
	} else {
		if v, ok := r.int("callType"); ok {
			s := interactionCall(v)
			raw["call_type"], cl.Direction, cl.Outcome = v, s.Direction, s.Outcome
			putText(raw, "call_type_label", s.Label)
		}
		v, ok := r.int("offerType")
		cl.Kind = callKind(ok && v == 0, ok && v == 1)
	}
	finishRaw(raw, r.unknown, r.row)
	r.rec.Type, r.rec.Summary, r.rec.Payload = call.Type, call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return []records.Record{r.rec}, nil
}
