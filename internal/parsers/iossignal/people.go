package iossignal

import (
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblRecipient = "model_SignalRecipient"
	tblAccount   = "model_SignalAccount"
	tblProfile   = "model_OWSUserProfile"
	tblUsername  = "UsernameLookupRecord"
	tblNickname  = "NicknameRecord"
	tblCard      = "AciContactShareName"
	tblKeyValue  = "keyvalue"

	maxMemo    = 4096 // people and conversations kept between rows
	maxMembers = 64   // members of a group, or values of a shared contact, listed in one record
	maxSame    = 64   // rows found by a key that should name one row; with more the join is undecided

	pniPrefix    = "PNI:"
	localProfile = "kLocalProfileUniqueId" // stands where the phone number is in the profile of the local user
)

// The states of a person.
const (
	stateNoID         = "no-id"
	stateUnreadableID = "unreadable-id"
	stateUndecided    = "undecided"
)

// who is a person: Raw describes it, Addr is "" when no address is known.
type who struct {
	Addr, Name string
	ID         address
	Self       bool
	Raw        map[string]any
	names      []sourced
	profile    map[string]any // the texts a profile holds beside the name
	note       string
}

// sourced is a name and who gave it.
type sourced struct{ Source, Name string }

// account is the local user as the app stores it in keyvalue (R7).
type account struct {
	ACI, PNI, Phone string
	State           string // why nothing is known
}

// memo keeps the people and conversations already read, for one input: they are facts about the database, so a kept
// answer equals a new one. One memo serves one Parse or Mappings call, which maps rows in turn. It also keeps the answers
// that many rows can ask for again: a hostile file could otherwise make each of its rows walk the same long list.
type memo struct {
	in      *parse.Input
	local   account
	people  map[address]who
	rows    map[int64]who
	threads map[int64]conversation
	byID    map[string]threadHit
	quotes  map[quoteKey]quoteTarget
	crowded map[int64]bool // sent times that more than maxList messages have
	many    map[joinKey]bool
	byGUID  map[string]threadHit // messages by their text id
	targets map[int64]target
	calls   map[int64]answer // what the row of a call in the conversation states
}

type joinKey struct{ Table, Col, Key string }

// few is ask for a key that should name one row. A key more than maxSame rows share is undecided, and is asked once.
func (e *memo) few(m parse.MapContext, k joinKey, ask func() ([]parse.Row, rowcell.JoinState, error)) ([]parse.Row, rowcell.JoinState, error) {
	if _, err := e.of(m); err != nil {
		return nil, rowcell.Joined, err
	}
	if e.many[k] {
		return nil, rowcell.Undecided, nil
	}
	rows, st, err := ask()
	if len(rows) > maxSame {
		e.many[k] = true
		return nil, rowcell.Undecided, err
	}
	return rows, st, err
}

func (e *memo) fewText(m parse.MapContext, table, col string, key []byte) ([]parse.Row, rowcell.JoinState, error) {
	return e.few(m, joinKey{table, col, string(key)}, func() ([]parse.Row, rowcell.JoinState, error) { return rowcell.MatchText(m, table, col, key) })
}

func (e *memo) of(m parse.MapContext) (*memo, error) {
	in := m.Input()
	if e.in == in && e.people != nil && max(len(e.people), len(e.rows), len(e.threads), len(e.byID), len(e.quotes), len(e.crowded),
		len(e.many), len(e.byGUID), len(e.targets), len(e.calls)) < maxMemo {
		return e, nil
	}
	local := e.local
	if e.in != in || e.people == nil {
		var err error
		if local, err = readAccount(m); err != nil {
			return e, err
		}
	}
	*e = memo{
		in: in, local: local, people: map[address]who{}, rows: map[int64]who{}, threads: map[int64]conversation{}, byID: map[string]threadHit{},
		quotes: map[quoteKey]quoteTarget{}, crowded: map[int64]bool{},
		many: map[joinKey]bool{}, byGUID: map[string]threadHit{}, targets: map[int64]target{}, calls: map[int64]answer{},
	}
	return e, nil
}

// readAccount reads the account entries: plain text, or an archived text in an older database.
func readAccount(m parse.MapContext) (account, error) {
	var a account
	cols := rowrun.Resolve(m, tblKeyValue, "collection", "VALUE")
	for _, k := range []struct {
		key string
		to  *string
	}{{"TSStorageRegisteredUUIDKey", &a.ACI}, {"TSStorageRegisteredNumberKey", &a.Phone}, {"TSAccountManager_RegisteredPNIKey", &a.PNI}} {
		rows, st, err := rowcell.MatchText(m, tblKeyValue, "KEY", []byte(k.key))
		if err != nil {
			return a, err
		}
		if st == rowcell.Undecided || len(rows) > rowcell.MaxList {
			a.State = stateUndecided
			continue
		}
		for _, row := range rows {
			if c, kind := rowrun.TextCell(row, cols.At("collection")); kind != rowrun.CellValue || string(c) != "TSStorageUserAccountCollection" {
				continue
			}
			v, kind := rowrun.TextCell(row, cols.At("VALUE"))
			text := string(v)
			if kind != rowrun.CellValue {
				text = ""
				if b, ok := row.Blob(cols.At("VALUE")); ok {
					if list, _, st := readStrings(b, m.Input().Budget); st == "" && len(list) == 1 {
						text = list[0]
					}
				}
			}
			if text, _ = rowcell.Ident([]byte(text)); text == "" {
				a.State = "unreadable"
				continue
			}
			*k.to = text
		}
	}
	if a.PNI != "" && !strings.HasPrefix(a.PNI, pniPrefix) {
		a.PNI = pniPrefix + a.PNI
	}
	return a, nil
}

// note is the local user for the notes of the job.
func (a account) note() string {
	switch {
	case a.Phone != "":
		return a.Phone
	case a.ACI != "":
		return a.ACI
	case a.State != "":
		return "unknown: the account entries cannot be read"
	}
	return "unknown: no account entry"
}

// is says whether a person is the local user.
func (a account) is(d map[string]any) bool {
	for _, k := range []struct{ key, v string }{{"aci", a.ACI}, {"pni", a.PNI}} {
		if v := textOf(d, k.key); v != "" && k.v != "" {
			return v == k.v
		}
	}
	return a.Phone != "" && textOf(d, "phone") == a.Phone
}

func textOf(raw map[string]any, key string) string {
	s, _ := raw[key].(string)
	return s
}

// person is the person with that service id, else phone number. A number stored beside an id is the one of that time: it
// can be another person's now, so it names nobody and is stated as stored_phone unless it is still theirs.
func (e *memo) person(m parse.MapContext, p address) (who, error) {
	if p.none() {
		return who{Raw: map[string]any{"state": stateNoID}}, nil
	}
	if _, err := e.of(m); err != nil {
		return who{}, err
	}
	if w, hit := e.people[p]; hit {
		return w, nil
	}
	d := map[string]any{}
	col, key := "recipientUUID", p.ID
	switch {
	case strings.HasPrefix(p.ID, pniPrefix):
		col, d["pni"] = "pni", p.ID
	case p.ID != "":
		d["aci"] = p.ID
	default:
		col, key = "recipientPhoneNumber", p.Phone
	}
	if p.ID == "" {
		d["phone"] = p.Phone
	}
	rows, st, err := e.fewText(m, tblRecipient, col, []byte(key))
	if err != nil {
		return who{}, err
	}
	state := ""
	var row parse.Row
	switch {
	case st == rowcell.Undecided:
		state = stateUndecided
	case len(rows) == 0:
		state = "no-recipient-row"
	case len(rows) > 1:
		state = "several-recipient-rows"
	default:
		row = rows[0]
	}
	w, err := e.describe(m, d, row)
	if err != nil {
		return w, err
	}
	rowcell.PutText(w.Raw, "state", state)
	if textOf(w.Raw, "phone") != p.Phone {
		rowcell.PutText(w.Raw, "stored_phone", p.Phone)
	}
	e.people[p] = w
	return w, nil
}

// personAt is the person that column col of a joined row names by the id of a recipient row. An unreadable cell is not an
// absent one.
func (e *memo) personAt(m parse.MapContext, row parse.Row, col int) (who, error) {
	id, k := rowrun.IntCell(row, col)
	switch k {
	case rowrun.CellOther, rowrun.CellUnknown:
		return who{Raw: map[string]any{"state": stateUnreadableID}}, nil
	case rowrun.CellValue:
	default:
		return who{Raw: map[string]any{"state": stateNoID}}, nil
	}
	if _, err := e.of(m); err != nil {
		return who{}, err
	}
	if w, hit := e.rows[id]; hit {
		return w, nil
	}
	r, st, err := rowcell.GetRow(m, tblRecipient, id)
	if err != nil {
		return who{}, err
	}
	w := who{Raw: map[string]any{"recipient_id": id}}
	switch {
	case st == rowcell.Undecided:
		w.Raw["state"] = stateUndecided
	case r == nil:
		w.Raw["state"] = "no-recipient-row"
	default:
		if w, err = e.describe(m, map[string]any{}, r); err != nil {
			return w, err
		}
	}
	e.rows[id] = w
	return w, nil
}

func recipientAddress() []string { return []string{"recipientUUID", "pni", "recipientPhoneNumber"} }

// describe completes the raw object d of a person from the recipient row (nil: none) and the tables that hold names.
func (e *memo) describe(m parse.MapContext, d map[string]any, row parse.Row) (who, error) {
	w, unknown := who{Raw: d, profile: map[string]any{}}, map[string]any{}
	rowID, hasRow := int64(0), false
	if row != nil {
		if rowID, hasRow = row.Rowid(); hasRow {
			d["recipient_id"] = rowID
		}
		c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblRecipient, recipientAddress()...), Raw: d, Unknown: unknown}
		for i, key := range []string{"aci", "pni", "phone"} {
			if v := c.Text(recipientAddress()[i]); v != "" && d[key] == nil {
				d[key] = v
			}
		}
	}
	if w.Self = e.local.is(d); w.Self {
		d["local_user"] = true
	}
	if err := e.readNames(m, &w, rowID, hasRow, unknown); err != nil {
		return w, err
	}
	if len(w.names) > 0 {
		w.Name, d["name"], d["name_source"] = w.names[0].Name, w.names[0].Name, w.names[0].Source
	}
	for _, n := range w.names {
		if n.Source == "username" {
			d["username"] = n.Name
		}
	}
	for _, k := range []string{"phone", "aci", "pni", "username"} {
		if v := textOf(d, k); w.Addr == "" && len(v) <= rowcell.MaxAddr {
			w.Addr = v
		}
	}
	w.ID = address{ID: textOf(d, "aci"), Phone: textOf(d, "phone")}
	if w.Addr == "" {
		d["state"] = "no-address"
		for _, col := range recipientAddress() {
			if unknown[col] != nil {
				d["state"] = "address-unreadable"
			}
		}
		for _, k := range []string{"phone", "aci", "pni"} {
			if textOf(d, k) != "" { // it has one, over the contract's limit
				d["state"] = "address-too-long"
			}
		}
	}
	flatten(d, unknown)
	return w, nil
}

// flatten states the damage of a person as texts: a person stands deep in the raw object.
func flatten(raw, unknown map[string]any) {
	var list []string
	for _, col := range slices.Sorted(maps.Keys(unknown)) {
		why, _ := unknown[col].(string)
		list = append(list, col+":"+why)
	}
	rowcell.PutText(raw, "unknown_columns", strings.Join(list, ","))
	for _, key := range []string{"text_flags", "join_undecided"} {
		if flags, ok := raw[key].([]any); ok {
			list = nil
			for _, f := range flags {
				s, _ := f.(string)
				list = append(list, s)
			}
			raw[key] = strings.Join(list, ",")
		}
	}
}

func joined2(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " ")
}

// readNames reads every stored name of a person in the order of R6: given by the local user, the address book, the
// person, the user name, and the name on a contact card somebody sent.
func (e *memo) readNames(m parse.MapContext, w *who, rowID int64, hasRow bool, unknown map[string]any) error {
	add := func(source, name string) {
		if name != "" {
			w.names = append(w.names, sourced{source, name})
		}
	}
	at := func(row parse.Row, table string, cols ...string) rowcell.Cells {
		return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, table, cols...), Raw: w.Raw, Unknown: unknown, Prefix: table + "."}
	}
	byRow := func(table string) (rowcell.Cells, bool, error) {
		if !hasRow {
			return rowcell.Cells{}, false, nil
		}
		row, st, err := rowcell.GetRow(m, table, rowID)
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(w.Raw, table)
		}
		if err != nil || row == nil {
			return rowcell.Cells{}, false, err
		}
		return at(row, table, "givenName", "familyName", "note"), true, nil
	}
	c, ok, err := byRow(tblNickname)
	if err != nil {
		return err
	}
	if ok {
		add("nickname", joined2(c.Text("givenName"), c.Text("familyName")))
		w.note = c.Text("note")
	}
	row, err := e.ofPerson(m, tblAccount, w.Raw)
	if err != nil {
		return err
	}
	if row != nil {
		add("address_book", accountName(m, at(row, tblAccount, "fullName", "givenName", "familyName", "nickname", "contact")))
	}
	if row, err = e.ofPerson(m, tblProfile, w.Raw); err != nil {
		return err
	}
	if row == nil && w.Self {
		rows, st, err := e.fewText(m, tblProfile, "recipientPhoneNumber", []byte(localProfile))
		if err != nil {
			return err
		}
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(w.Raw, tblProfile)
		}
		if len(rows) > 0 {
			row = rows[0]
		}
	}
	if row != nil {
		c := at(row, tblProfile, "profileName", "familyName", "bio", "bioEmoji")
		add("profile", joined2(c.Text("profileName"), c.Text("familyName")))
		rowcell.PutText(w.profile, "about", c.Text("bio"))
		rowcell.PutText(w.profile, "about_emoji", c.Text("bioEmoji"))
	}
	if key := aciBytes(textOf(w.Raw, "aci")); key != nil {
		rows, st, err := e.few(m, joinKey{tblUsername, "aci", string(key)}, func() ([]parse.Row, rowcell.JoinState, error) {
			return rowcell.MatchKey(m, tblUsername, "aci", sqlitedb.LiteralBlobKey(key))
		})
		if err != nil {
			return err
		}
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(w.Raw, tblUsername)
		}
		if len(rows) > 0 {
			add("username", at(rows[0], tblUsername, "username").Text("username"))
		}
	}
	if c, ok, err = byRow(tblCard); err != nil {
		return err
	}
	if ok {
		add("contact_card", joined2(c.Text("givenName"), c.Text("familyName")))
	}
	return nil
}

func aciBytes(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		return nil
	}
	return b
}

// ofPerson is the first row of table for a person: by account id, else by phone number, when that row is no other
// account's: a number can move to another person.
func (e *memo) ofPerson(m parse.MapContext, table string, d map[string]any) (parse.Row, error) {
	for _, k := range []struct{ key, col string }{{"aci", "recipientUUID"}, {"phone", "recipientPhoneNumber"}} {
		v := textOf(d, k.key)
		if v == "" {
			continue
		}
		rows, st, err := e.fewText(m, table, k.col, []byte(v))
		if err != nil {
			return nil, err
		}
		if st == rowcell.Undecided {
			rowcell.UndecidedJoin(d, table)
			return nil, nil
		}
		for _, row := range rows {
			owner, kind := rowrun.TextCell(row, m.Column(table, "recipientUUID"))
			switch {
			case kind == rowrun.CellOther, kind == rowrun.CellUnknown:
				rowcell.UndecidedJoin(d, table)
				return nil, nil
			case textOf(d, "aci") == "", len(owner) == 0, string(owner) == textOf(d, "aci"):
				return row, nil
			}
		}
	}
	return nil, nil
}

// accountName is the name in the address book: columns, or an archive in an older row.
func accountName(m parse.MapContext, c rowcell.Cells) string {
	if n := c.Text("fullName"); n != "" {
		return n
	}
	if n := joined2(c.Text("givenName"), c.Text("familyName")); n != "" {
		return n
	}
	if n := c.Text("nickname"); n != "" {
		return n
	}
	b := c.Blob("contact")
	if len(b) == 0 {
		return ""
	}
	n, st := readBookName(b, m.Input().Budget)
	rowcell.PutText(c.Raw, "address_book_state", st)
	return rowcell.CleanField(c.Raw, tblAccount+".contact", []byte(n))
}

func participant(role string, w who) message.Participant {
	return message.Participant{Role: role, Address: w.Addr, Name: w.Name, Kind: common.AddressKind(w.Addr)}
}

func rowText(id int64) string { return strconv.FormatInt(id, 10) }
