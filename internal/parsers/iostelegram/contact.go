package iostelegram

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
)

// The fixed values of the contact mapping (design 10.4, plan "State vocabularies": Contacts).
const (
	kindTelegram         = "telegram"
	kindTelegramUsername = "telegram_username"
	sourceComposed       = "composed"
)

// userFlagLabel is the label facts.tsv gives bit of a TelegramUser's fl (user.flag.<bit>, design 10.4), "" for a bit
// it names not.
func userFlagLabel(bit int) string {
	switch bit {
	case 0:
		return userFlag0
	case 1:
		return userFlag1
	case 2:
		return userFlag2
	case 3:
		return userFlag3
	case 4:
		return userFlag4
	case 5:
		return userFlag5
	case 6:
		return userFlag6
	case 7:
		return userFlag7
	case 8:
		return userFlag8
	}
	return ""
}

// userFlagLabels is the comma-joined labels of the set bits of fl, in bit order ("" when none is labelled).
func userFlagLabels(fl int64) string {
	var out []string
	for bit := range 32 {
		if fl&(1<<bit) != 0 {
			if l := userFlagLabel(bit); l != "" {
				out = append(out, l)
			}
		}
	}
	return strings.Join(out, ",")
}

// peerColumns are the two columns of t2 (design 4.3: key INTEGER PRIMARY KEY, the rowid, and value BLOB).
func peerColumns() []parse.ColumnSpec {
	return []parse.ColumnSpec{{Name: "key", Required: true, Affinity: "integer"}, {Name: "value", Required: true, Affinity: "blob"}}
}

// peerMapping is the mapping of t2 in Parse (design 10.4, rulings T8d, T5s, B2): a row whose root class the type
// table names TelegramUser is one contact; every other row (a group, channel, community or secret chat, an unknown or
// sealed class, a value that names no class) gives no record. Every row's read state is counted (the
// telegram-ios-peer-undecoded warning). Each row first returns the store check's answer (P8). A nil e (no live
// joins) states contact_row_state not-joined-recovered; Parse always passes its env.
func peerMapping(e *env, tab typeTable, sc *storeCheck) parse.TableMapping {
	return parse.TableMapping{Table: tablePeers, Columns: peerColumns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		if err := sc.check(m); err != nil {
			return nil, err
		}
		return mapPeer(m, row, e, tab)
	}}
}

// userRead is the find-by-key view of one TelegramUser root: lookups that note whether a mapped key had several
// copies (for raw.value_flags).
type userRead struct {
	o   postbox.Object
	dup bool
}

// get is lookup of key with the copies noted: Agree and Conflict both mean the key occurs more than once. The error is
// a refused budget (plan 4I6c ruling T11b).
func (u *userRead) get(key string, t postbox.Type) (postbox.Field, string, bool, error) {
	f, found, st, ok, err := find(u.o, key, t)
	if found == postbox.Agree || found == postbox.Conflict {
		u.dup = true
	}
	return f, st, ok, err
}

// present is the presence of an optional key (design 10.4: "bi present and not Nil"): true for a field of type t,
// false with no state for an absent key or one whose every copy is Nil (decided as not present, ruling T9c), else
// false with the field state (presence undecidable: never stated as absent). The error is a refused budget.
func (u *userRead) present(key string, t postbox.Type) (bool, string, error) {
	f, st, ok, err := u.get(key, t)
	if st == fieldTypeMismatch && f.Type == postbox.TNil {
		return false, "", nil
	}
	return ok, st, err
}

// labelUserNamespace is the facts' name of the peer namespace of users (namespace.peer.<n> = cloud-user).
const labelUserNamespace = "cloud-user"

// userKeyState says why a t2 key gives a contact no identity (ruling T9b: identity comes from structure): max for the
// .max value, non-canonical for one whose re-packing differs, class-mismatch for a canonical key of a namespace facts.tsv
// does not name cloud-user; "" for a canonical user key.
func userKeyState(key int64) string {
	p := postbox.SplitPeerID(key)
	switch {
	case p.Max:
		return peerMax
	case !p.Canonical:
		return peerNonCanon
	case peerNamespaceLabel(p.Namespace) != labelUserNamespace:
		return classMismatch
	}
	return ""
}

// valueFlags is raw.value_flags of a t2 root: the comma-joined postbox flag names the mapping observed, in the
// vocabulary's order (trailing-bytes on the root, duplicate-key for a mapped key with several copies). A key the
// mapping does not ask for is never materialised (B10), so its copies are not seen.
func valueFlags(root postbox.Object, dup bool) string {
	var out []string
	if root.Flags&postbox.FlagTrailingBytes != 0 {
		out = append(out, "trailing-bytes")
	}
	if dup {
		out = append(out, "duplicate-key")
	}
	return strings.Join(out, ",")
}

// rootHash is the class hash of a stored value whenever its bytes are there (bytes 3-6 after the root field "_" of
// type Object), as readItems reads an item's.
func rootHash(v []byte) (uint32, bool) {
	if len(v) >= 7 && v[0] == 1 && v[1] == '_' && v[2] == byte(postbox.TObject) {
		return binary.LittleEndian.Uint32(v[3:]), true
	}
	return 0, false
}

// mapPeer maps one t2 row (design 10.4): it counts the row's read state (decoded, the stop's word, or the value
// cell's null, type-mismatch or undecided) and, for a TelegramUser root, returns its contact (userContact).
func mapPeer(m parse.MapContext, row parse.Row, e *env, tab typeTable) ([]records.Record, error) {
	b, cst := blobCell(row, m.Column(tablePeers, "value"))
	if cst != "" {
		e.countPeer(cst)
		return nil, nil
	}
	bud := budgetOf(m)
	val, root, err := postbox.ReadRoot(b, postboxOpts(bud))
	defer val.Release()
	state := stateDecoded
	if err != nil {
		state = errState(err)
	}
	e.countPeer(state)
	h, ok := rootHash(b)
	if !ok {
		return nil, nil
	}
	if name, st := tab.classOf(h); st != "" || name != classUser {
		return nil, nil
	}
	return userContact(m, row, e, tab, root, state)
}

// countPeer counts a t2 row's read state (a nil env counts nothing).
func (e *env) countPeer(state string) {
	if e != nil {
		e.stats.peers[state]++
	}
}

// userContact is the contact of a TelegramUser root (design 10.4, rulings Q13, T2c1, T5s, B2): names from fn and ln
// (cleaned at 1 KiB; an empty part is absent), display_name composed (raw.display_name_source), the phone p and the
// username un as stored (identifiers, never cut), ims user:<id> and the username, source_id the id (both only for a
// canonical user-namespace key, else raw.key_state, userKeyState), raw.flags and flag_labels, raw.bot (bi present and
// not Nil), raw.access_hash_present (ah present and not Nil; its value is never read out), raw.value_flags,
// raw.contact_row from the t16 key set (or raw.contact_row_state), and for a canonical user key the about text of t18 (aboutRaw). A key the view cannot give states
// raw.<field>_state (conflict, type-mismatch, undecided: a value that did not read whole, raw.value_state, has every
// key undecided, ruling T5s) and no value. Record.Time is unset. A refused budget of a key read is returned, naming the
// row, fatal to the run, and the row gives no record (plan 4I6c ruling T11b).
func userContact(m parse.MapContext, row parse.Row, e *env, tab typeTable, root postbox.Object, state string) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	key, keyOK := row.Rowid()
	if !keyOK {
		return nil, rowrun.Unmappable("the t2 row has no key")
	}
	raw := map[string]any{}
	if fl := rowrun.DamageFlags(row); fl != nil {
		raw["row_flags"] = fl
	}
	if e != nil {
		raw["account"] = e.Account
	}
	if state != stateDecoded {
		raw["value_state"] = state
	}
	u := &userRead{o: root}
	refused := func(err error) ([]records.Record, error) {
		return nil, fmt.Errorf("the %s %s row of key %d: %w", tablePeers, classUser, key, err)
	}
	var names contact.Names
	var phone, username string
	for _, f := range []struct {
		key, stateKey string
		set           func(b []byte)
	}{
		{"fn", "given_name_state", func(b []byte) { names.Given = cleanInto(raw, "names.given", b, maxName) }},
		{"ln", "family_name_state", func(b []byte) { names.Family = cleanInto(raw, "names.family", b, maxName) }},
		{"p", "phone_state", func(b []byte) { phone, _ = ident(raw, "phone", b) }},
		{"un", "username_state", func(b []byte) { username, _ = ident(raw, "username", b) }},
	} {
		v, st, ok, err := u.get(f.key, postbox.TString)
		switch {
		case err != nil:
			return refused(err)
		case ok:
			f.set(v.Bytes)
		case st != "":
			raw[f.stateKey] = st
		}
	}
	f, st, ok, err := u.get("fl", postbox.TInt32)
	switch {
	case err != nil:
		return refused(err)
	case ok:
		raw["flags"] = f.Int
		if l := userFlagLabels(f.Int); l != "" {
			raw["flag_labels"] = l
		}
	case st != "":
		raw["flags_state"] = st
	}
	for _, p := range []struct {
		key     string
		t       postbox.Type
		out, st string
	}{{"bi", postbox.TObject, "bot", "bot_state"}, {"ah", postbox.TInt64, "access_hash_present", "access_hash_state"}} {
		ok, st, err := u.present(p.key, p.t)
		switch {
		case err != nil:
			return refused(err)
		case ok:
			raw[p.out] = true
		case st != "":
			raw[p.st] = st // presence undecidable: never stated as absent
		}
	}
	if vf := valueFlags(root, u.dup); vf != "" {
		raw["value_flags"] = vf
	}
	switch {
	case e == nil:
		raw["contact_row_state"] = joinNotJoined
	case e.contactsState != "":
		raw["contact_row_state"] = e.contactsState
	case e.contacts == nil: // no scan answered: never false
		raw["contact_row_state"] = contactsUndecided
	default:
		raw["contact_row"] = e.contacts.has(key)
	}

	var cn contact.Contact
	if ks := userKeyState(key); ks != "" {
		raw["key_state"] = ks // the names are kept; the key gives no identity (ruling T9b); no about is looked up
	} else {
		if err := aboutRaw(m, raw, key, e, tab); err != nil {
			return nil, err
		}
		id := strconv.FormatInt(postbox.SplitPeerID(key).ID, 10)
		cn.SourceID, cn.IMs = id, []contact.Value{{Value: "user:" + id, Kind: kindTelegram}}
	}
	cn.DisplayName = strings.Join(nonEmpty(names.Given, names.Family), " ")
	if cn.DisplayName != "" {
		raw["display_name_source"] = sourceComposed
	}
	if names != (contact.Names{}) {
		cn.Names = &names
	}
	if phone != "" {
		cn.Phones = []contact.Value{{Value: phone}}
	}
	if username != "" {
		cn.IMs = append(cn.IMs, contact.Value{Value: username, Kind: kindTelegramUsername})
	}
	if cn.DisplayName == "" && len(cn.Phones) == 0 && len(cn.IMs) == 0 {
		// no identity and no name: a record the contact contract refuses; a counted row warning, never dropped silently
		return nil, rowrun.Unmappable("a t2 TelegramUser at a key that gives no identity (key_state %s) names no one", raw["key_state"])
	}
	cn.Raw = raw
	return []records.Record{{
		Type: contact.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator,
		Range: &place.Range, Body: strings.Join(nonEmpty(cn.DisplayName, phone, username), "\n"),
		Summary: contact.Summary(cn), Payload: cn.Payload(),
	}}, nil
}

// nonEmpty are the non-empty strings of its arguments, in order.
func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// noNameUser says a contact record names nobody (design 10.4, the 4I R2 shape): no display name, no phone, no
// username, and no name, phone or username key the view could not give (a contact whose fields are undecided is
// never warned, ruling T5s).
func noNameUser(r records.Record) bool {
	if r.Type != contact.Type || r.Payload["display_name"] != nil || r.Payload["phones"] != nil {
		return false
	}
	ims, _ := r.Payload["ims"].([]any)
	for _, im := range ims {
		if v, _ := im.(map[string]any); v["kind"] == kindTelegramUsername {
			return false
		}
	}
	raw, _ := r.Payload["raw"].(map[string]any)
	for _, k := range []string{"given_name_state", "family_name_state", "phone_state", "username_state"} {
		if _, ok := raw[k]; ok {
			return false
		}
	}
	return true
}
