package iossignal

import (
	"encoding/hex"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const tblThread = "model_TSThread"

// The kinds of a conversation.
const (
	threadContact = "contact"
	threadGroup   = "group"
)

func threadKind(recordType int64) string {
	switch recordType {
	case 27:
		return threadContact
	case 26:
		return threadGroup
	case 72:
		return "story_list"
	case 80:
		return "release_notes"
	}
	return "unknown"
}

// conversation is a thread: Raw and Unknown are what its records state of it, Who the person of a contact thread.
type conversation struct {
	Thread message.Thread
	Kind   string
	Who    who
	answer
}

// answer is what a join states, for merge.
type answer struct{ raw, unknown map[string]any }

// threadHit is the thread row a text id leads to, or why there is none.
type threadHit struct {
	Row   int64
	State string
	Join  bool // the join was undecided
}

// threadByID is the conversation a row names by its text id, stated in raw.
func (e *memo) threadByID(m parse.MapContext, id string, raw, unknown map[string]any) (conversation, error) { // id as stored
	if id == "" {
		return conversation{}, nil
	}
	if _, err := e.of(m); err != nil {
		return conversation{}, err
	}
	h, hit := e.byID[id]
	if !hit {
		rows, st, err := matchText(m, tblThread, "uniqueId", []byte(id))
		if err != nil {
			return conversation{}, err
		}
		switch {
		case st == undecided || len(rows) > 1:
			h = threadHit{State: stateUndecided, Join: true}
		case len(rows) == 0:
			h.State = "no-thread-row"
		default:
			var ok bool
			if h.Row, ok = rows[0].Rowid(); !ok {
				h.State = stateUndecided
			}
		}
		e.byID[id] = h
	}
	if h.State != "" {
		raw["thread_state"] = h.State
		if h.Join {
			undecidedJoin(raw, tblThread)
		}
		name, ok := ident([]byte(id))
		if !ok {
			raw["thread_id_state"], raw["thread_id_len"] = stateTooLong, int64(len(id))
		}
		return conversation{Thread: message.Thread{ID: name}}, nil
	}
	return e.threadAt(m, h.Row, raw, unknown)
}

// threadAt is the conversation in row id, stated in raw.
func (e *memo) threadAt(m parse.MapContext, id int64, raw, unknown map[string]any) (conversation, error) {
	if _, err := e.of(m); err != nil {
		return conversation{}, err
	}
	cv, hit := e.threads[id]
	if !hit {
		var err error
		if cv, err = e.readThread(m, id); err != nil {
			return cv, err
		}
		e.threads[id] = cv
	}
	merge(raw, unknown, cv.raw, cv.unknown)
	return cv, nil
}

func (e *memo) readThread(m parse.MapContext, id int64) (conversation, error) {
	cv := conversation{answer: answer{raw: map[string]any{}, unknown: map[string]any{}}}
	row, st, err := getRow(m, tblThread, id)
	switch {
	case err != nil:
		return cv, err
	case st == undecided:
		undecidedJoin(cv.raw, tblThread)
		cv.raw["thread_state"] = stateUndecided
		return cv, nil
	case row == nil:
		cv.raw["thread_state"] = "no-thread-row"
		return cv, nil
	}
	c := cells{
		row: row, cols: rowrun.Resolve(m, tblThread, "uniqueId", "recordType", "contactUUID", "contactPhoneNumber", "groupModel"),
		raw: cv.raw, unknown: cv.unknown, prefix: tblThread + ".",
	}
	cv.Thread.ID = c.idText("uniqueId", "thread_id")
	t, _ := c.int("recordType")
	cv.Kind = threadKind(t)
	cv.raw["thread_kind"] = cv.Kind
	switch cv.Kind {
	case threadContact:
		if cv.Who, err = e.person(m, address{c.text("contactUUID"), c.text("contactPhoneNumber")}); err != nil {
			return cv, err
		}
		cv.raw["thread_contact"], cv.Thread.Title, cv.Thread.Group = cv.Who.Raw, cv.Who.Name, new(bool)
	case threadGroup:
		yes := true
		cv.Thread.Group = &yes
		err = e.readGroupModel(m, c, &cv)
	}
	return cv, err
}

// readGroupModel states the group of a thread (R15): what its archive does not say is unknown, never an empty group.
func (e *memo) readGroupModel(m parse.MapContext, c cells, cv *conversation) error {
	d := map[string]any{}
	cv.raw["group"] = d
	b := c.blob("groupModel")
	if len(b) == 0 {
		d["state"] = "no-group-model"
		return nil
	}
	g, state := readGroup(b, m.Input().Budget)
	putText(d, "state", state)
	putText(d, "id", hex.EncodeToString(g.ID[:min(len(g.ID), 64)]))
	putText(d, "about", cleanField(cv.raw, "group.about", []byte(g.About)))
	cv.Thread.Title = cleanField(cv.raw, "group.name", []byte(g.Title))
	if state == stateOtherClass || state == stateUndecodable || state == stateBudget {
		return nil
	}
	if !g.Known {
		d["members_state"] = "unknown"
		return nil
	}
	for key, n := range map[string]int64{"invited": g.Invited, "requesting": g.Requesting} {
		if n > 0 {
			d[key] = n
		}
	}
	d["members_total"] = int64(len(g.Members))
	var admins []any
	var odd int64
	for _, mb := range g.Members {
		if mb.Role == "unknown" {
			odd++
		}
	}
	if odd > 0 {
		d["roles_unknown"] = odd
	}
	for _, mb := range g.Members[:min(len(g.Members), maxMembers)] {
		w, err := e.person(m, mb.Who.clean())
		if err != nil {
			return err
		}
		if w.Addr == "" {
			continue
		}
		cv.Thread.Members = append(cv.Thread.Members, w.Addr)
		if mb.Role == "admin" {
			admins = append(admins, w.Addr)
		}
	}
	if n := len(g.Members) - len(cv.Thread.Members); n > 0 {
		d["members_unlisted"] = int64(n)
	}
	if len(admins) > 0 {
		d["admins"] = admins
	}
	return nil
}
