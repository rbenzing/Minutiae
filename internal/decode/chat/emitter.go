package chat

import (
	"context"
	"fmt"
	"maps"
	"strconv"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
)

const (
	maxHeldCalls = 50_000   // events of calls kept until the end of the run
	maxHeldBytes = 64 << 20 // and what they hold; with more than either no call is joined
	maxSeenBytes = 32 << 20 // of the people remembered; one seen after them may be written twice
)

// RawState is the key in raw under which a parser states that the content of a row was not read, or not wholly.
const RawState = "message_state"

// Emitter passes records on, joins the start and the end of a call, and writes a person who is a member of several
// conversations once. Close writes the calls.
type Emitter struct {
	parse.Emitter
	seen      map[string]bool
	seenBytes int
	calls     []records.Record
	callBytes int
	at        map[string]*events
	full      bool
	again     int64 // people who were written before
}

type events struct{ start, end []int }

// NewEmitter returns an Emitter over out.
func NewEmitter(out parse.Emitter) *Emitter {
	return &Emitter{Emitter: out, seen: map[string]bool{}, at: map[string]*events{}}
}

// Emit passes r on, or keeps it until Close.
func (e *Emitter) Emit(ctx context.Context, r records.Record) error {
	switch r.Type {
	case contact.Type:
		key := fmt.Sprintf("%s\x00%#v", r.ArtifactID, r.Payload) // all of it: what differs in one value is another record
		if e.seen[key] {
			e.again++
			return nil
		}
		if e.seenBytes+len(key) <= maxSeenBytes {
			e.seenBytes += len(key)
			e.seen[key] = true
		}
	case call.Type:
		raw, _ := r.Payload["raw"].(map[string]any)
		id, _ := raw["call_id"].(string)
		owner, _ := raw["owner"].(string)
		event, _ := raw["event"].(string)
		if e.full || id == "" || owner == "" || event != EventStart && event != EventEnd {
			break
		}
		n := size(r.Payload)
		if len(e.calls) == maxHeldCalls || e.callBytes+n > maxHeldBytes {
			e.full = true // an event that was not kept could be a second start or end of any call
			if err := e.flush(ctx, nil); err != nil {
				return err
			}
			break
		}
		e.callBytes += n
		key := owner + "\x00" + id
		if e.at[key] == nil {
			e.at[key] = &events{}
		}
		if ev := e.at[key]; event == EventStart {
			ev.start = append(ev.start, len(e.calls))
		} else {
			ev.end = append(ev.end, len(e.calls))
		}
		e.calls = append(e.calls, r)
		return nil
	}
	return e.Emitter.Emit(ctx, r)
}

// size estimates the bytes v holds.
func size(v any) int {
	n := 16
	switch x := v.(type) {
	case string:
		n += len(x)
	case []any:
		for _, w := range x {
			n += size(w)
		}
	case map[string]any:
		for k, w := range x {
			n += 48 + len(k) + size(w)
		}
	}
	return n
}

// flush writes the calls that were kept, in the order of their rows, without those in skip.
func (e *Emitter) flush(ctx context.Context, skip map[int]bool) error {
	calls := e.calls
	e.calls, e.callBytes, e.at = nil, 0, map[string]*events{}
	for i, r := range calls {
		if skip[i] {
			continue
		}
		if err := e.Emitter.Emit(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// Close joins and writes the calls that were kept. runErr is how the run ended: after an error the rows that were not
// read could hold more events of a call, so each event stays a record of its own. Close returns runErr, or its own error.
// Notes count what has no record of its own: the ends of calls that are part of the record of their start, and the people
// who were written before.
func (e *Emitter) Close(ctx context.Context, runErr error) error {
	joined := map[int]bool{}
	for _, ev := range e.at {
		if runErr != nil || len(ev.start) != 1 || len(ev.end) != 1 { // which end belongs to which start is not known
			continue
		}
		if join(&e.calls[ev.start[0]], e.calls[ev.end[0]]) {
			joined[ev.end[0]] = true
		}
	}
	err := e.flush(ctx, joined)
	e.Note("joined_call_ends", strconv.Itoa(len(joined)))
	e.Note("repeated_contacts", strconv.FormatInt(e.again, 10))
	if e.full && err == nil {
		err = e.Warn(ctx, "sqlite:calls", "too many events of calls to keep: the start and the end of a call are records of their own")
	}
	if runErr != nil {
		return runErr
	}
	return err
}

// join adds the end of a call to its start: all the end states is in raw.end. An end before the start is not joined, nor
// one in another conversation.
func join(start *records.Record, end records.Record) bool {
	if start.Time == nil || end.Time == nil {
		return false
	}
	s, t := start.Time.T, end.Time.T
	whole := t.Nanosecond() == 0 && t.Unix() == s.Unix() // an end in whole seconds, within the second of the start
	if t.Before(s) && !whole {
		return false
	}
	raw, _ := start.Payload["raw"].(map[string]any)
	last, _ := end.Payload["raw"].(map[string]any)
	th, _ := raw["thread"].(map[string]any)
	lastTh, _ := last["thread"].(map[string]any)
	if th["id"] != nil && lastTh["id"] != nil && th["id"] != lastTh["id"] {
		return false
	}
	last = maps.Clone(last)
	if fmt.Sprintf("%#v", th) == fmt.Sprintf("%#v", lastTh) {
		delete(last, "thread")
	}
	p := maps.Clone(start.Payload)
	raw = maps.Clone(raw)
	p["raw"], raw["end"], raw["end_locator"] = raw, last, end.Locator
	if _, known := raw["audio_only"]; !known && last["audio_only"] != nil {
		p["kind"] = end.Payload["kind"]
	}
	read := last[RawState] == nil && last["row_flags"] == nil && last["unknown_columns"] == nil
	if read && last["did_join"] == true && p["direction"] == call.DirIn {
		p["outcome"] = call.OutcomeAnswered
	}
	if call.Validate(p) != nil {
		return false
	}
	start.Payload = p
	if !t.Before(s) {
		start.TimeEnd = end.Time
	}
	addr, _ := p["address"].(string)
	way, _ := p["direction"].(string)
	outcome, _ := p["outcome"].(string)
	start.Summary = call.Summary(way, outcome, addr)
	return true
}
