package androidsignal

import (
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
)

const (
	tblCall     = "call"
	tblCallLink = "call_link"

	typeGroupCall = 12 // message.type
)

func callSpecs() []parse.ColumnSpec {
	return slices.Concat(
		columns("integer", true, "peer", "type", "direction", "event", "timestamp"),
		columns("integer", false, "call_id", "message_id", "ringer", "deletion_timestamp", "read", "local_joined", "group_call_active"),
	)
}

func callMapping(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblCall, Columns: callSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapCall(m, row, e)
	}}
}

func callKind(t int64) (kind, label string) {
	switch t {
	case 0:
		return call.KindVoice, "audio"
	case 1:
		return call.KindVideo, "video"
	case 3:
		return call.KindUnknown, "group"
	case 4:
		return call.KindUnknown, "ad_hoc"
	}
	return call.KindUnknown, ""
}

// callEvent is the name of call.event and the outcome it proves. An incoming call that was not accepted was declined: the
// app shows it so, and a missed call has numbers of its own. For an outgoing one the number does not say who ended it.
func callEvent(v int64, direction string) (label, outcome string) {
	outcome = call.OutcomeUnknown
	switch v {
	case 0:
		label = "ongoing"
	case 1:
		label, outcome = "accepted", call.OutcomeAnswered
	case 2:
		label = "not_accepted"
		if direction == call.DirIn {
			outcome = call.OutcomeRejected
		}
	case 3:
		label, outcome = "missed", call.OutcomeMissed
	case eventDeleted:
		label = "deleted"
	case 5:
		label = "generic_group_call"
	case 6:
		label, outcome = "joined", call.OutcomeAnswered
	case 7:
		label = "ringing"
	case 8:
		label, outcome = "declined", call.OutcomeRejected
	case 9:
		label = "outgoing_ring"
	case 10:
		label, outcome = "missed_notification_profile", call.OutcomeMissed
	}
	return label, outcome
}

const eventDeleted = 4

// mapCall maps one row of the call table. No duration is stored (R14): the times a group call states are in raw, and
// they are those of the call, not of the local user's part in it.
func mapCall(m parse.MapContext, row parse.Row, e *memo) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw, unknown := map[string]any{"source_table": tblCall}, map[string]any{}
	c := cells{row: row, cols: rowrun.Resolve(m, tblCall, names(callSpecs())...), raw: raw, unknown: unknown}
	rec := records.Record{Type: call.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator, Range: &place.Range}
	cl := call.Call{Direction: call.DirUnknown, Outcome: call.OutcomeUnknown, Kind: call.KindUnknown, Service: appSignal, Raw: raw}
	if v, ok := c.int("call_id"); ok {
		raw["call_id"] = v
	}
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
		raw["type"] = typ
		var label string
		cl.Kind, label = callKind(typ)
		putText(raw, "type_label", label)
	}
	event, eok := c.int("event")
	if eok {
		raw["event"] = event
		var label string
		label, cl.Outcome = callEvent(event, cl.Direction)
		putText(raw, "event_label", label)
	}
	rec.Time = c.time("timestamp")
	id, ok := c.int("peer")
	peer, err := e.person(m, id, ok)
	if err != nil {
		return nil, err
	}
	cl.Address, raw["peer"] = peer.Addr, peer.Raw
	if id, ok := c.int("ringer"); ok {
		w, err := e.person(m, id, true)
		if err != nil {
			return nil, err
		}
		raw["ringer"] = w.Raw
	}
	if v, ok := c.int("read"); ok && cl.Direction == call.DirIn && (v == 0 || v == 1) {
		b := v == 1
		cl.Read = &b
	}
	c.kept("local_joined", "group_call_active")
	if v, ok := c.int("deletion_timestamp"); ok && v != 0 {
		if t := c.time("deletion_timestamp"); t != nil {
			rec.Times = []records.NamedTime{{Kind: "deleted", Time: *t}}
		}
		cl.Deleted = map[string]any{"source": "call.deletion_timestamp"}
	} else if eok && event == eventDeleted {
		cl.Deleted = map[string]any{"source": "call.event"}
	}
	if err := readCallMessage(m, c); err != nil {
		return nil, err
	}
	if tok && typ == 4 && peer.RowID != 0 {
		a, hit := e.of(m).links[peer.RowID]
		if !hit {
			if a, err = readCallLink(m, peer.RowID); err != nil {
				return nil, err
			}
			e.links[peer.RowID] = a
		}
		merge(raw, unknown, a.raw, a.unknown)
	}
	finishRaw(raw, unknown, row)
	rec.Deleted = cl.Deleted != nil
	rec.Summary, rec.Payload = call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return []records.Record{rec}, nil
}

// readCallMessage states the event row of the call in the message table and what a group call says there.
func readCallMessage(m parse.MapContext, c cells) error {
	id, ok := c.int("message_id")
	if !ok {
		return nil
	}
	c.raw["message_id"] = id
	row, st, err := getRow(m, tblMessage, id)
	switch {
	case err != nil:
		return err
	case st == undecided:
		undecidedJoin(c.raw, tblMessage)
		return nil
	case row == nil:
		c.raw["message_state"] = "no-message-row"
		return nil
	}
	r := cells{row: row, cols: rowrun.Resolve(m, tblMessage, "type", "body"), raw: c.raw, unknown: c.unknown, prefix: tblMessage + "."}
	t, ok := r.int("type")
	if !ok {
		return nil
	}
	c.raw["message_type"] = t
	if body := r.bytes("body"); t == typeGroupCall && len(body) > 0 {
		if g, state := groupCall(body); g != nil {
			c.raw["group_call"] = g
		} else {
			c.raw["message_body_state"] = state
		}
	}
	return nil
}

// readCallLink states the link of a call that was joined by one; its keys are never read.
func readCallLink(m parse.MapContext, recipient int64) (answer, error) {
	a := answer{raw: map[string]any{}, unknown: map[string]any{}}
	rows, st, err := matchInt(m, tblCallLink, "recipient_id", recipient)
	if err != nil {
		return a, err
	}
	if st == undecided {
		undecidedJoin(a.raw, tblCallLink)
		return a, nil
	}
	if len(rows) == 0 {
		return a, nil
	}
	l := cells{row: rows[0], cols: rowrun.Resolve(m, tblCallLink, "name", "revoked", "expiration"), raw: a.raw, unknown: a.unknown, prefix: tblCallLink + "."}
	d := map[string]any{}
	putText(d, "name", l.text("name"))
	for _, n := range []string{"revoked", "expiration"} {
		if v, ok := l.int(n); ok {
			d[n] = v
		}
	}
	a.raw["call_link"] = d
	return a, nil
}

// eventCall is the call of an event row in the message table that no call row names: older rows, or a call row that is
// gone. Only a missed call states its outcome there.
func (r *messageRow) eventCall() []records.Record {
	raw := r.raw
	raw["call_source"] = "message-row"
	cl := call.Call{Direction: r.typ.Direction, Outcome: call.OutcomeUnknown, Kind: call.KindVoice, Service: appSignal, Raw: raw}
	switch r.num {
	case 3:
		cl.Outcome = call.OutcomeMissed
	case 8:
		cl.Outcome, cl.Kind = call.OutcomeMissed, call.KindVideo
	case 10, 11:
		cl.Kind = call.KindVideo
	case typeGroupCall:
		cl.Kind = call.KindUnknown
	}
	switch {
	case r.num == typeGroupCall:
		cl.Address = r.peer.Addr
	case cl.Direction == call.DirIn:
		cl.Address = r.from.Addr
	default:
		cl.Address = r.to.Addr
	}
	r.keepRead()
	if body := r.bytes("body"); len(body) > 0 {
		g, state := map[string]any(nil), "not-expected"
		if r.num == typeGroupCall {
			g, state = groupCall(body)
		}
		if g != nil {
			raw["group_call"] = g
		} else {
			raw["body_state"], raw["body_len"] = state, int64(len(body))
		}
	}
	finishRaw(raw, r.unknown, r.row)
	r.rec.Type, r.rec.Summary, r.rec.Payload = call.Type, call.Summary(cl.Direction, cl.Outcome, cl.Address), cl.Payload()
	return []records.Record{r.rec}
}
