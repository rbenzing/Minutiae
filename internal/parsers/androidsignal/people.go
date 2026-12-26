package androidsignal

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblRecipient  = "recipient"
	tblRemapped   = "remapped_recipients"
	tblGroups     = "groups"
	tblMembership = "group_membership"
	tblThread     = "thread"

	maxMembers = 64   // members of a group listed in one record; the total is stated
	maxMemo    = 4096 // recipients and conversations kept between rows
)

// The kinds of a recipient (recipient.type).
const (
	kindPerson   = "person"
	kindCallLink = "call_link"
)

func recipientKind(t int64) (string, bool) {
	switch t {
	case 0:
		return kindPerson, true
	case 1:
		return "group_mms", true
	case 2:
		return "group_v1", true
	case 3:
		return "group_v2", true
	case 4:
		return "distribution_list", true
	case 5:
		return kindCallLink, true
	}
	return "", false
}

// addressColumns are the addresses of a person in the order of preference (R6).
func addressColumns() []string { return []string{"e164", "aci", "pni", "username", "email"} }

// nameColumns are the names of a person, by who gave them: the local user, the address book, the person.
func nameColumns() []string {
	var out []string
	for _, p := range []string{"nickname", "system", "profile"} {
		out = append(out, p+"_joined_name", p+"_given_name", p+"_family_name")
	}
	return out
}

// who is a recipient: Raw describes it, Addr is "" when it has no address or is not known.
type who struct {
	ID         int64
	Addr, Name string
	Group      *bool // nil when the recipient is neither a person nor a group, or is not known
	GroupKey   []byte
	RowID      int64 // the recipient row found (another one than ID when the id was remapped); 0 = none
	Raw        map[string]any
}

// conversation is a thread: its recipient and, for a group, its members.
type conversation struct {
	Thread message.Thread
	Who    who
	State  string
	Joins  []string // the tables whose join was undecided
	Total  int64    // members stored
	Unread int64    // members not listed
}

// memo keeps the recipients and conversations already read, for one input: they are facts about the database, so a
// kept answer equals a new one. One memo serves one Parse or Mappings call, which maps rows in turn.
type memo struct {
	in      *parse.Input
	people  map[int64]who
	threads map[int64]conversation
}

func (e *memo) of(m parse.MapContext) *memo {
	if in := m.Input(); e.in != in || e.people == nil || len(e.people) >= maxMemo || len(e.threads) >= maxMemo {
		e.in, e.people, e.threads = in, map[int64]who{}, map[int64]conversation{}
	}
	return e
}

// person is the recipient id; ok is false when the row holds none.
func (e *memo) person(m parse.MapContext, id int64, ok bool) (who, error) {
	if !ok {
		return who{Raw: map[string]any{"state": "no-id"}}, nil
	}
	e.of(m)
	if w, hit := e.people[id]; hit {
		return w, nil
	}
	w, err := readPerson(m, id)
	if err == nil {
		e.people[id] = w
	}
	return w, err
}

func readPerson(m parse.MapContext, id int64) (who, error) {
	w := who{ID: id, Raw: map[string]any{"recipient_id": id}}
	lost := func() (who, error) {
		w.Raw["state"] = "undecided"
		return w, nil
	}
	found := id
	row, st, err := getRow(m, tblRecipient, id)
	if err != nil {
		return w, err
	}
	if st == undecided {
		return lost()
	}
	if row == nil { // the app merges recipients and keeps where the old id went
		moved, st, err := matchInt(m, tblRemapped, "old_id", id)
		if err != nil {
			return w, err
		}
		if st == undecided {
			return lost()
		}
		if len(moved) == 1 {
			if to, k := rowrun.IntCell(moved[0], m.Column(tblRemapped, "new_id")); k == rowrun.CellValue {
				w.Raw["remapped_to"], found = to, to
				if row, st, err = getRow(m, tblRecipient, to); err != nil {
					return w, err
				}
				if st == undecided {
					return lost()
				}
			}
		}
	}
	if row == nil {
		w.Raw["state"] = "no-recipient-row"
		return w, nil
	}
	w.RowID = found
	unknown := map[string]any{}
	defer flatten(w.Raw, unknown)
	c := cells{row: row, cols: rowrun.Resolve(m, tblRecipient, names(recipientSpecs())...), raw: w.Raw, unknown: unknown}
	t, tok := c.int("type")
	kind, known := recipientKind(t)
	switch {
	case !tok || !known:
		w.Raw["kind"] = "unknown"
		if tok {
			w.Raw["type"] = t
		}
	case kind == kindPerson:
		w.Raw["kind"], w.Group = kind, new(bool)
		for _, col := range addressColumns() {
			v := c.text(col)
			putText(w.Raw, col, v)
			w.setAddr(v)
		}
		var source string
		if w.Name, source = nameOf(c); w.Name != "" {
			w.Raw["name"], w.Raw["name_source"] = w.Name, source
		}
	case kind == kindCallLink:
		w.Raw["kind"] = kind
		v := c.text("call_link_room_id")
		putText(w.Raw, "call_link_room_id", v)
		w.setAddr(v)
	case t >= 1 && t <= 3:
		yes := true
		w.Raw["kind"], w.Group = kind, &yes
		if err := readGroup(m, c, &w); err != nil {
			return w, err
		}
	default:
		w.Raw["kind"] = kind
	}
	if w.Addr == "" {
		w.Raw["state"] = "no-address"
	}
	return w, nil
}

// flatten states the damage of a recipient as texts: raw holds four levels, and a person stands at the third of a quote.
func flatten(raw, unknown map[string]any) {
	var list []string
	for _, col := range slices.Sorted(maps.Keys(unknown)) {
		why, _ := unknown[col].(string)
		list = append(list, col+":"+why)
	}
	putText(raw, "unknown_columns", strings.Join(list, ","))
	if flags, ok := raw["text_flags"].([]any); ok {
		list = nil
		for _, f := range flags {
			s, _ := f.(string)
			list = append(list, s)
		}
		raw["text_flags"] = strings.Join(list, ",")
	}
}

// setAddr takes the first address that fits the contract: a longer one stays in raw only.
func (w *who) setAddr(v string) {
	if w.Addr == "" && len(v) <= maxAddr {
		w.Addr = v
	}
}

// nameOf is the first name stored and who gave it (R6).
func nameOf(c cells) (name, source string) {
	for _, p := range [][2]string{{"nickname", "nickname"}, {"system", "address_book"}, {"profile", "profile"}} {
		n := c.text(p[0] + "_joined_name")
		if n == "" {
			given, family := c.text(p[0]+"_given_name"), c.text(p[0]+"_family_name")
			if n = given + family; given != "" && family != "" {
				n = given + " " + family
			}
		}
		if n != "" {
			return n, p[1]
		}
	}
	if u := c.text("username"); u != "" {
		return u, "username"
	}
	return "", ""
}

// readGroup reads the title of a group. The key and the encoded state of the group are never read.
func readGroup(m parse.MapContext, c cells, w *who) error {
	key := c.bytes("group_id")
	if len(key) == 0 {
		return nil
	}
	w.GroupKey = bytes.Clone(key)
	id := cleanField(w.Raw, "group_id", key)
	w.Raw["group_id"] = id
	w.setAddr(id)
	rows, st, err := matchText(m, tblGroups, "group_id", key)
	switch {
	case err != nil:
		return err
	case st == undecided:
		w.Raw["group_state"] = "undecided"
		return nil
	case len(rows) != 1:
		w.Raw["group_state"] = "no-groups-row"
		return nil
	}
	g := cells{row: rows[0], cols: rowrun.Resolve(m, tblGroups, "title", "active"), raw: w.Raw, unknown: c.unknown, prefix: tblGroups + "."}
	if w.Name = g.text("title"); w.Name != "" {
		w.Raw["name"], w.Raw["name_source"] = w.Name, "group"
	}
	if v, ok := g.int("active"); ok {
		w.Raw["group_active"] = v
	}
	return nil
}

// thread reads the conversation id and states it in raw.
func (e *memo) thread(m parse.MapContext, id int64, ok bool, raw map[string]any) (*message.Thread, who, error) {
	if !ok {
		return nil, who{}, nil
	}
	e.of(m)
	cv, hit := e.threads[id]
	if !hit {
		var err error
		if cv, err = e.readThread(m, id); err != nil {
			return nil, who{}, err
		}
		e.of(m).threads[id] = cv
	}
	for _, t := range cv.Joins {
		undecidedJoin(raw, t)
	}
	putText(raw, "thread_state", cv.State)
	if cv.State == "" {
		raw["thread_recipient"] = cv.Who.Raw
		for _, k := range []string{"from", "to"} {
			if d, _ := raw[k].(map[string]any); d != nil && cv.Who.Raw["recipient_id"] != nil && d["recipient_id"] == cv.Who.Raw["recipient_id"] {
				raw["thread_recipient"] = map[string]any{"recipient_id": cv.Who.ID} // described there
			}
		}
	}
	if cv.Total > 0 {
		raw["thread_members_total"] = cv.Total
	}
	if cv.Unread > 0 {
		raw["thread_members_unlisted"] = cv.Unread
	}
	th := cv.Thread
	return &th, cv.Who, nil
}

func (e *memo) readThread(m parse.MapContext, id int64) (conversation, error) {
	cv := conversation{Thread: message.Thread{ID: strconv.FormatInt(id, 10)}}
	row, st, err := getRow(m, tblThread, id)
	switch {
	case err != nil:
		return cv, err
	case st == undecided:
		cv.State, cv.Joins = "undecided", []string{tblThread}
		return cv, nil
	case row == nil:
		cv.State = "no-thread-row"
		return cv, nil
	}
	rid, k := rowrun.IntCell(row, m.Column(tblThread, "recipient_id"))
	if cv.Who, err = e.person(m, rid, k == rowrun.CellValue); err != nil {
		return cv, err
	}
	cv.Thread.Title, cv.Thread.Group = cv.Who.Name, cv.Who.Group
	if len(cv.Who.GroupKey) == 0 {
		return cv, nil
	}
	rows, st, err := matchText(m, tblMembership, "group_id", cv.Who.GroupKey)
	if err != nil {
		return cv, err
	}
	if st == undecided {
		cv.Joins = []string{tblMembership}
		return cv, nil
	}
	cv.Total = int64(len(rows))
	col := m.Column(tblMembership, "recipient_id")
	ids := make([]int64, 0, min(len(rows), maxMembers))
	for _, r := range rows[:min(len(rows), maxMembers)] {
		if v, k := rowrun.IntCell(r, col); k == rowrun.CellValue {
			ids = append(ids, v)
		}
	}
	for _, v := range ids {
		w, err := e.person(m, v, true)
		if err != nil {
			return cv, err
		}
		if w.Addr != "" {
			cv.Thread.Members = append(cv.Thread.Members, w.Addr)
		}
	}
	cv.Unread = cv.Total - int64(len(cv.Thread.Members))
	return cv, nil
}

func participant(role string, w who) message.Participant {
	return message.Participant{Role: role, Address: w.Addr, Name: w.Name, Kind: common.AddressKind(w.Addr)}
}
