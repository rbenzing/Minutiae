package chat

import (
	"context"
	"fmt"
	"strconv"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
)

const (
	maxHeldCalls    = 10_000  // events of calls kept until the end of the run; the ones after them are written as they are
	maxSeenContacts = 100_000 // people remembered; one seen after them may be written twice
)

// Emitter passes records on, joins the start and the end of a call, and writes a person who is a member of several
// conversations once. Close writes the calls.
type Emitter struct {
	parse.Emitter
	seen  map[string]bool
	calls []records.Record
	at    map[string]*events
	full  bool
	again int64 // people who were written before
}

type events struct{ start, end []int }

// NewEmitter returns an Emitter over out.
func NewEmitter(out parse.Emitter) *Emitter {
	return &Emitter{Emitter: out, seen: map[string]bool{}, at: map[string]*events{}}
}

// Emit passes r on, or keeps it until Close.
func (e *Emitter) Emit(ctx context.Context, r records.Record) error {
	raw, _ := r.Payload["raw"].(map[string]any)
	switch r.Type {
	case contact.Type:
		key := fmt.Sprint(r.ArtifactID, "\x00", r.Payload["source_id"], "\x00", r.Body, "\x00", raw["local_user"], "\x00", raw["owner"])
		if e.seen[key] {
			e.again++
			return nil
		}
		if len(e.seen) < maxSeenContacts {
			e.seen[key] = true
		}
	case call.Type:
		id, _ := raw["call_id"].(string)
		event, _ := raw["event"].(string)
		if id == "" || event != EventStart && event != EventEnd {
			break
		}
		if len(e.calls) == maxHeldCalls {
			e.full = true
			break
		}
		owner, _ := raw["owner"].(string)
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

// Close joins and writes the calls that were kept, in the order of their rows. Notes count what has no record of its own:
// the ends of calls that are part of the record of their start, and the people who were written before.
func (e *Emitter) Close(ctx context.Context) error {
	joined := map[int]bool{}
	for _, ev := range e.at {
		if len(ev.start) != 1 || len(ev.end) != 1 { // which end belongs to which start is not known
			continue
		}
		if join(&e.calls[ev.start[0]], e.calls[ev.end[0]]) {
			joined[ev.end[0]] = true
		}
	}
	for i, r := range e.calls {
		if joined[i] {
			continue
		}
		if err := e.Emitter.Emit(ctx, r); err != nil {
			return err
		}
	}
	e.calls, e.at = nil, map[string]*events{}
	e.Note("joined_call_ends", strconv.Itoa(len(joined)))
	e.Note("repeated_contacts", strconv.FormatInt(e.again, 10))
	if e.full {
		return e.Warn(ctx, "sqlite:calls", "more than "+strconv.Itoa(maxHeldCalls)+" events of calls: the later ones are records of their own")
	}
	return nil
}

// join adds the end of a call to its start. An end before the start is not joined.
func join(start *records.Record, end records.Record) bool {
	if start.Time == nil || end.Time == nil || end.Time.T.Before(start.Time.T) {
		return false
	}
	raw, _ := start.Payload["raw"].(map[string]any)
	last, _ := end.Payload["raw"].(map[string]any)
	if raw == nil {
		return false
	}
	start.TimeEnd = end.Time
	raw["end_locator"] = end.Locator
	for _, k := range []string{"did_join", "call_end_time", "timestamp", "description", "guid"} {
		if v, ok := last[k]; ok {
			raw["end_"+k] = v
		}
	}
	if last["did_join"] == true && start.Payload["direction"] == call.DirIn {
		start.Payload["outcome"] = call.OutcomeAnswered
		addr, _ := start.Payload["address"].(string)
		start.Summary = call.Summary(call.DirIn, call.OutcomeAnswered, addr)
	}
	return true
}
