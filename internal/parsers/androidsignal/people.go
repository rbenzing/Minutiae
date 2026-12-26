package androidsignal

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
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
//
// It also keeps the answers that many rows can ask for again: a hostile file could otherwise make each of its rows walk
// the same long list.
type memo struct {
	in      *parse.Input
	people  map[int64]who
	threads map[int64]conversation
	groups  map[string]answer // the groups row of a group id
	members map[string]membership
	links   map[int64]answer // the call link of a recipient
	quotes  map[quoteKey]quoteTarget
	crowded map[int64]bool // sent times that more than maxList messages have
}

// answer is what a join states, for merge.
type answer struct{ raw, unknown map[string]any }

// membership is the group_membership rows of a group.
type membership struct {
	Addrs     []string
	Total     int64
	Undecided bool
}

func (e *memo) of(m parse.MapContext) *memo {
	most := max(len(e.people), len(e.threads), len(e.groups), len(e.members), len(e.links), len(e.quotes))
	if in := m.Input(); e.in != in || e.people == nil || most >= maxMemo {
		*e = memo{
			in: in, people: map[int64]who{}, threads: map[int64]conversation{}, groups: map[string]answer{},
			members: map[string]membership{}, links: map[int64]answer{}, quotes: map[quoteKey]quoteTarget{}, crowded: map[int64]bool{},
		}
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
	w, err := e.readPerson(m, id)
	if err == nil {
		e.of(m).people[id] = w
	}
	return w, err
}

// personIn is the recipient that column col of a joined row names. An unreadable cell is not an absent one.
func (e *memo) personIn(m parse.MapContext, row parse.Row, col int) (who, error) {
	id, k := rowrun.IntCell(row, col)
	if k == rowrun.CellOther || k == rowrun.CellUnknown {
		return who{Raw: map[string]any{"state": stateUnreadableID}}, nil
	}
	return e.person(m, id, k == rowrun.CellValue)
}

const stateUnreadableID = "unreadable-id"

func (e *memo) readPerson(m parse.MapContext, id int64) (who, error) {
	w := who{ID: id, Raw: map[string]any{"recipient_id": id}}
	lost := func() (who, error) {
		w.Raw["state"] = "undecided"
		return w, nil
	}
	found := id
	row, st, err := rowcell.GetRow(m, tblRecipient, id)
	if err != nil {
		return w, err
	}
	if st == rowcell.Undecided {
		return lost()
	}
	if row == nil { // the app merges recipients and keeps where the old id went
		moved, st, err := rowcell.MatchInt(m, tblRemapped, "old_id", id)
		if err != nil {
			return w, err
		}
		if st == rowcell.Undecided || len(moved) > 1 {
			return lost()
		}
		if len(moved) == 1 {
			switch to, k := rowrun.IntCell(moved[0], m.Column(tblRemapped, "new_id")); k {
			case rowrun.CellOther, rowrun.CellUnknown:
				return lost()
			case rowrun.CellValue:
				w.Raw["remapped_to"], found = to, to
				if row, st, err = rowcell.GetRow(m, tblRecipient, to); err != nil {
					return w, err
				}
				if st == rowcell.Undecided {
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
	c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblRecipient, rowcell.Names(recipientSpecs())...), Raw: w.Raw, Unknown: unknown}
	t, tok := c.Int("type")
	kind, known := recipientKind(t)
	switch {
	case !tok || !known:
		w.Raw["kind"] = "unknown"
		if tok {
			w.Raw["type"] = t
		}
		for _, col := range addressColumns() { // shown, but not taken for the address of a person
			rowcell.PutText(w.Raw, col, c.Text(col))
		}
	case kind == kindPerson:
		w.Raw["kind"], w.Group = kind, new(bool)
		for _, col := range addressColumns() {
			v := c.Text(col)
			rowcell.PutText(w.Raw, col, v)
			w.setAddr(v)
		}
		var source string
		if w.Name, source = nameOf(c); w.Name != "" {
			w.Raw["name"], w.Raw["name_source"] = w.Name, source
		}
	case kind == kindCallLink:
		w.Raw["kind"] = kind
		v := c.Text("call_link_room_id")
		rowcell.PutText(w.Raw, "call_link_room_id", v)
		w.setAddr(v)
	case t >= 1 && t <= 3:
		yes := true
		w.Raw["kind"], w.Group = kind, &yes
		if err := e.readGroup(m, c, &w); err != nil {
			return w, err
		}
	default:
		w.Raw["kind"] = kind
	}
	if w.Addr == "" {
		w.Raw["state"] = noAddress(known && tok, unknown)
	}
	return w, nil
}

// noAddress says why a recipient has no address.
func noAddress(known bool, unknown map[string]any) string {
	if !known {
		return "unknown-kind"
	}
	for _, col := range append(addressColumns(), "group_id", "call_link_room_id") {
		if unknown[col] != nil {
			return "address-unreadable"
		}
	}
	return "no-address"
}

// flatten states the damage of a recipient as texts: raw holds four levels, and a person stands at the third of a quote.
func flatten(raw, unknown map[string]any) {
	var list []string
	for _, col := range slices.Sorted(maps.Keys(unknown)) {
		why, _ := unknown[col].(string)
		list = append(list, col+":"+why)
	}
	rowcell.PutText(raw, "unknown_columns", strings.Join(list, ","))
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
	if w.Addr == "" && len(v) <= rowcell.MaxAddr {
		w.Addr = v
	}
}

// nameOf is the first name stored and who gave it (R6).
func nameOf(c rowcell.Cells) (name, source string) {
	for _, p := range [][2]string{{"nickname", "nickname"}, {"system", "address_book"}, {"profile", "profile"}} {
		n := c.Text(p[0] + "_joined_name")
		if n == "" {
			given, family := c.Text(p[0]+"_given_name"), c.Text(p[0]+"_family_name")
			if n = given + family; given != "" && family != "" {
				n = given + " " + family
			}
		}
		if n != "" {
			return n, p[1]
		}
	}
	if u := c.Text("username"); u != "" {
		return u, "username"
	}
	return "", ""
}

// readGroup reads the title of a group. The key and the encoded state of the group are never read.
func (e *memo) readGroup(m parse.MapContext, c rowcell.Cells, w *who) error {
	key := c.Bytes("group_id")
	if len(key) == 0 {
		return nil
	}
	w.GroupKey = bytes.Clone(key)
	id := rowcell.CleanField(w.Raw, "group_id", key)
	w.Raw["group_id"] = id
	w.setAddr(id)
	a, hit := e.of(m).groups[string(key)]
	if !hit {
		var err error
		if a, err = groupRow(m, key); err != nil {
			return err
		}
		e.groups[string(w.GroupKey)] = a
	}
	rowcell.Merge(w.Raw, c.Unknown, a.raw, a.unknown)
	w.Name, _ = a.raw["name"].(string)
	return nil
}

func groupRow(m parse.MapContext, key []byte) (answer, error) {
	a := answer{raw: map[string]any{}, unknown: map[string]any{}}
	rows, st, err := rowcell.MatchText(m, tblGroups, "group_id", key)
	switch {
	case err != nil:
		return a, err
	case st == rowcell.Undecided:
		a.raw["group_state"] = "undecided"
		return a, nil
	case len(rows) != 1:
		a.raw["group_state"] = "no-groups-row"
		return a, nil
	}
	g := rowcell.Cells{Row: rows[0], Cols: rowrun.Resolve(m, tblGroups, "title", "active"), Raw: a.raw, Unknown: a.unknown, Prefix: tblGroups + "."}
	if name := g.Text("title"); name != "" {
		a.raw["name"], a.raw["name_source"] = name, "group"
	}
	if v, ok := g.Int("active"); ok {
		a.raw["group_active"] = v
	}
	return a, nil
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
		rowcell.UndecidedJoin(raw, t)
	}
	rowcell.PutText(raw, "thread_state", cv.State)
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
	row, st, err := rowcell.GetRow(m, tblThread, id)
	switch {
	case err != nil:
		return cv, err
	case st == rowcell.Undecided:
		cv.State, cv.Joins = "undecided", []string{tblThread}
		return cv, nil
	case row == nil:
		cv.State = "no-thread-row"
		return cv, nil
	}
	if cv.Who, err = e.personIn(m, row, m.Column(tblThread, "recipient_id")); err != nil {
		return cv, err
	}
	cv.Thread.Title, cv.Thread.Group = cv.Who.Name, cv.Who.Group
	if len(cv.Who.GroupKey) == 0 {
		return cv, nil
	}
	g, hit := e.of(m).members[string(cv.Who.GroupKey)]
	if !hit {
		if g, err = e.readMembers(m, cv.Who.GroupKey); err != nil {
			return cv, err
		}
		e.of(m).members[string(cv.Who.GroupKey)] = g
	}
	if g.Undecided {
		cv.Joins = []string{tblMembership}
		return cv, nil
	}
	cv.Thread.Members, cv.Total, cv.Unread = g.Addrs, g.Total, g.Total-int64(len(g.Addrs))
	return cv, nil
}

func (e *memo) readMembers(m parse.MapContext, key []byte) (membership, error) {
	rows, st, err := rowcell.MatchText(m, tblMembership, "group_id", key)
	if err != nil || st == rowcell.Undecided {
		return membership{Undecided: st == rowcell.Undecided}, err
	}
	g := membership{Total: int64(len(rows))}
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
			return g, err
		}
		if w.Addr != "" {
			g.Addrs = append(g.Addrs, w.Addr)
		}
	}
	return g, nil
}

func participant(role string, w who) message.Participant {
	return message.Participant{Role: role, Address: w.Addr, Name: w.Name, Kind: common.AddressKind(w.Addr)}
}
