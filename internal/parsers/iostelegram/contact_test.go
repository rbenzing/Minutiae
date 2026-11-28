package iostelegram_test

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// contactsOf are the t2 contact records of res by key (the t2 rowid).
func contactsOf(t *testing.T, res parsertest.Result) map[int64]records.Record {
	t.Helper()
	out := map[int64]records.Record{}
	for _, r := range res.Records {
		if !strings.HasPrefix(r.Locator, "sqlite:table=t2;") {
			continue
		}
		if r.Type != "contact" {
			t.Errorf("%s: a t2 record of type %s", r.Locator, r.Type)
		}
		out[rowidOf(r)] = r
	}
	return out
}

// listOf is a payload list of {value, kind} objects as "value/kind" strings.
func listOf(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, e := range list {
		m, _ := e.(map[string]any)
		s, _ := m["value"].(string)
		if k, ok := m["kind"].(string); ok {
			s += "/" + k
		}
		out = append(out, s)
	}
	return out
}

// TestTelegramIOSContactsFromUserRows (design 10.4, rulings T8d, T5s, Q13): each t2 row whose root class the type
// table names TelegramUser is one contact (U1-U6, U9 of tgios-main): names from fn and ln, display_name composed with
// raw.display_name_source, phones as stored, ims user:<id> (telegram) and the username (telegram_username), source_id
// the id, raw.flags with the facts' labels, raw.bot, raw.access_hash_present, Record.Time unset; a group, channel,
// community or secret-chat row gives no record. In tgios-hostile X11 (two agreeing fn copies) is mapped, X12 (two
// differing copies) states given_name_state conflict and no given name, X13 (trailing bytes) states them in
// raw.value_flags, X17 (a stopped TelegramUser value) states every mapped key undecided with raw.value_state.
func TestTelegramIOSContactsFromUserRows(t *testing.T) {
	cs := contactsOf(t, runVariant(t, "tgios-main"))
	type want struct {
		given, family, display string
		phones, ims            []string
		labels                 string
		bot, ah                bool
	}
	for id, w := range map[int64]want{
		1000001: {given: "Owner", display: "Owner", phones: []string{"15550000001"}, ims: []string{"user:1000001/telegram"}, labels: "verified,scam,premium,require_premium,require_stars"},
		1000002: {
			given: "Alice", family: "Example", display: "Alice Example", phones: []string{"15550000002"},
			ims: []string{"user:1000002/telegram", "alice_ex/telegram_username"}, labels: "support,fake,close_friend,mutual_contact", ah: true,
		},
		1000003: {given: "Bob", display: "Bob", ims: []string{"user:1000003/telegram"}},
		1000004: {family: "Solo", display: "Solo", ims: []string{"user:1000004/telegram"}},
		1000005: {ims: []string{"user:1000005/telegram"}},
		1000006: {given: "Botty", display: "Botty", ims: []string{"user:1000006/telegram"}, bot: true},
		1000009: {given: "Carol", display: "Carol", ims: []string{"user:1000009/telegram"}},
	} {
		r, ok := cs[id]
		if !ok {
			t.Errorf("no contact for TelegramUser %d", id)
			continue
		}
		p, raw := r.Payload, rawOf(r)
		names, _ := p["names"].(map[string]any)
		given, _ := names["given"].(string)
		family, _ := names["family"].(string)
		display, _ := p["display_name"].(string)
		if given != w.given || family != w.family || display != w.display {
			t.Errorf("%d: names %v, display_name %q", id, names, display)
		}
		if (display != "") != (raw["display_name_source"] == "composed") {
			t.Errorf("%d: display_name_source %v", id, raw["display_name_source"])
		}
		if got := listOf(p["phones"]); !reflect.DeepEqual(got, w.phones) {
			t.Errorf("%d: phones %v, want %v", id, got, w.phones)
		}
		if got := listOf(p["ims"]); !reflect.DeepEqual(got, w.ims) {
			t.Errorf("%d: ims %v, want %v", id, got, w.ims)
		}
		labels, _ := raw["flag_labels"].(string)
		if _, ok := asInt(raw["flags"]); !ok || labels != w.labels {
			t.Errorf("%d: flags %v, flag_labels %q, want %q", id, raw["flags"], labels, w.labels)
		}
		if (raw["bot"] == true) != w.bot || (raw["access_hash_present"] == true) != w.ah {
			t.Errorf("%d: bot %v, access_hash_present %v", id, raw["bot"], raw["access_hash_present"])
		}
		if p["source_id"] != strconv.FormatInt(id, 10) || r.Time != nil || raw["account"] != "9876543210" {
			t.Errorf("%d: source_id %v, Time %v, account %v", id, p["source_id"], r.Time, raw["account"])
		}
	}
	if len(cs) != 7 {
		t.Errorf("%d contacts, want the 7 TelegramUser rows (group, channel, community and secret rows give none)", len(cs))
	}
	for _, k := range []int64{packed(1, 2000001), packed(2, 3000001), packed(2, 3000002), packed(3, 4000001)} {
		if _, ok := cs[k]; ok {
			t.Errorf("t2 row %d (not a TelegramUser) gave a record", k)
		}
	}

	hs := contactsOf(t, runVariant(t, "tgios-hostile"))
	x11, x12, x13, x17 := rawOf(hs[1000011]), rawOf(hs[1000012]), rawOf(hs[1000013]), rawOf(hs[1000017])
	if names, _ := hs[1000011].Payload["names"].(map[string]any); names["given"] != "Dup" || x11["given_name_state"] != nil {
		t.Errorf("X11 (agreeing copies): names %v, given_name_state %v", names, x11["given_name_state"])
	}
	if hs[1000012].Payload["names"] != nil || x12["given_name_state"] != "conflict" {
		t.Errorf("X12 (differing copies): names %v, given_name_state %v", hs[1000012].Payload["names"], x12["given_name_state"])
	}
	if names, _ := hs[1000013].Payload["names"].(map[string]any); names["given"] != "Trail" || x13["value_flags"] != "trailing-bytes" {
		t.Errorf("X13 (trailing bytes): names %v, value_flags %v", names, x13["value_flags"])
	}
	for _, k := range []string{"given_name_state", "family_name_state", "phone_state", "username_state", "flags_state", "bot_state", "access_hash_state"} {
		if x17[k] != "undecided" {
			t.Errorf("X17 (stopped value): %s = %v, want undecided (ruling T5s)", k, x17[k])
		}
	}
	if x17["value_state"] != "truncated" || hs[1000017].Payload["names"] != nil || hs[1000017].Payload["phones"] != nil {
		t.Errorf("X17: value_state %v, names %v, phones %v", x17["value_state"], hs[1000017].Payload["names"], hs[1000017].Payload["phones"])
	}
	// final review F3 (ruling T9g): X27 stops after two differing fn copies read whole: the given name is conflict (a
	// copy past the stop cannot make them agree) with duplicate-key, and every other mapped key is undecided
	x27 := rawOf(hs[1000027])
	if x27["given_name_state"] != "conflict" || x27["value_flags"] != "duplicate-key" || x27["value_state"] != "truncated" || hs[1000027].Payload["names"] != nil {
		t.Errorf("X27 (stopped after differing copies): given_name_state %v, value_flags %v, value_state %v, names %v",
			x27["given_name_state"], x27["value_flags"], x27["value_state"], hs[1000027].Payload["names"])
	}
	for _, k := range []string{"family_name_state", "phone_state", "username_state", "flags_state", "bot_state", "access_hash_state"} {
		if x27[k] != "undecided" {
			t.Errorf("X27: %s = %v, want undecided", k, x27[k])
		}
	}

	// ruling T9b: identity only from a canonical key of the user namespace; a TelegramUser elsewhere keeps its names
	for _, c := range []struct {
		name  string
		key   int64
		given string
		state string
	}{
		{"X18", packed(1, 1000018), "Grp", "class-mismatch"},
		{"X19", 7 << 32, "NonCanon", "non-canonical"},
		{"X20", int64(0x7fffffff) << 32, "Max", "max"},
	} {
		r, ok := hs[c.key]
		if !ok {
			t.Errorf("%s: no contact", c.name)
			continue
		}
		names, _ := r.Payload["names"].(map[string]any)
		if names["given"] != c.given || rawOf(r)["key_state"] != c.state || r.Payload["source_id"] != nil || r.Payload["ims"] != nil {
			t.Errorf("%s: names %v, key_state %v, source_id %v, ims %v; want %s, %s and no identity", c.name, names, rawOf(r)["key_state"], r.Payload["source_id"], r.Payload["ims"], c.given, c.state)
		}
	}
	if raw := rawOf(hs[1000021]); raw["value_flags"] != nil || raw["key_state"] != nil {
		t.Errorf("X21 (a duplicated unmapped key): value_flags %v, key_state %v (ruling T9e: only mapped keys are flagged)", raw["value_flags"], raw["key_state"])
	}
	if raw := rawOf(hs[1000011]); raw["value_flags"] != "duplicate-key" {
		t.Errorf("X11: value_flags %v, want duplicate-key", raw["value_flags"])
	}
	// ruling T9c: a Nil bi or ah is not present and states nothing (U3, U9)
	for _, c := range []struct {
		id       int64
		out, key string
	}{{1000003, "bot", "bot_state"}, {1000009, "access_hash_present", "access_hash_state"}} {
		raw := rawOf(cs[c.id])
		if raw[c.out] != nil || raw[c.key] != nil {
			t.Errorf("%d: %s %v, %s %v; a Nil field is decided as not present", c.id, c.out, raw[c.out], c.key, raw[c.key])
		}
	}
}

// TestTelegramIOSUserAtAForeignKeyNamingNoOne (ruling T9b, the contact contract): a TelegramUser root at a key that
// gives no identity and with no name, phone or username names no one: no record, one row warning at its locator.
func TestTelegramIOSUserAtAForeignKeyNamingNoOne(t *testing.T) {
	key := packed(1, 2000077)
	res := parseOf(t, map[string][]byte{"db": goStore(t, insertT2(key, pbRoot(pbObj("TelegramUser", pbI64("i", key)))))}, appRemote, appLogical)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if n := len(contactsOf(t, res)); n != 0 {
		t.Errorf("%d contacts, want none", n)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || (strings.HasPrefix(w.Locator, "sqlite:table=t2;rowid="+strconv.FormatInt(key, 10)) && strings.Contains(w.Reason, "names no one"))
	}
	if !found {
		t.Errorf("no row warning: %v", res.Warnings)
	}
}

// TestTelegramIOSEmptyNamePartsAreAbsent (Review Focus 4, design 10.4): U4 stores fn "" and ln "Solo": no given name,
// family Solo, display_name Solo; an empty stored part is absent, never an empty string.
func TestTelegramIOSEmptyNamePartsAreAbsent(t *testing.T) {
	r := contactsOf(t, runVariant(t, "tgios-main"))[1000004]
	names, _ := r.Payload["names"].(map[string]any)
	if _, ok := names["given"]; ok || names["family"] != "Solo" || r.Payload["display_name"] != "Solo" || r.Body != "Solo" {
		t.Errorf("U4: names %v, display_name %v, Body %q", names, r.Payload["display_name"], r.Body)
	}
}

// userRow is the t2 statement of a TelegramUser at the user id id with fields.
func userRow(id int64, fields ...[]byte) string {
	return insertT2(id, pbRoot(pbObj("TelegramUser", append([][]byte{pbI64("i", id)}, fields...)...)))
}

// t16Value is the SQL row of a t16 entry: the packed peer id key (8 bytes, big-endian, design 4.4), an empty value.
func t16Value(key int64) string {
	return "(X'" + hex.EncodeToString(binary.BigEndian.AppendUint64(nil, uint64(key))) + "', X'')" //nolint:gosec // G115: the bits
}

// damageT16 breaks one child page of t16's root (its right-most child: the page type byte) in store b.
func damageT16(t *testing.T, b []byte) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.db")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	var root int64
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name = 't16'").Scan(&root); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	off := (root - 1) * 4096
	if b[off] != 0x02 {
		t.Fatalf("t16's root page %d is of type %#x, not an interior index page: the store needs more keys", root, b[off])
	}
	child := int64(binary.BigEndian.Uint32(b[off+8:]))
	out := append([]byte(nil), b...)
	out[(child-1)*4096] = 0x77 // no page type
	return out
}

// TestTelegramIOSContactRowLookup (ruling B2, design 10.4): raw.contact_row is the user's key in t16, which Parse scans
// once before the mappings into a key set charged to the job budget and freed after the run: U2 true, U3 false. A t16
// scan that loses rows makes every contact's contact_row undecided (raw.contact_row_state undecided, no contact_row,
// one telegram-ios-contacts-undecided warning), never false; a store without t16 states contact_row_state
// table-absent.
func TestTelegramIOSContactRowLookup(t *testing.T) {
	cs := contactsOf(t, runVariant(t, "tgios-main"))
	if rawOf(cs[1000002])["contact_row"] != true || rawOf(cs[1000003])["contact_row"] != false {
		t.Errorf("U2 contact_row %v (want true), U3 %v (want false)", rawOf(cs[1000002])["contact_row"], rawOf(cs[1000003])["contact_row"])
	}

	keys := make([]string, 0, 2000)
	for k := int64(1); k <= 2000; k++ {
		keys = append(keys, t16Value(k))
	}
	keys = append(keys, "(X'010203', X'')", "('textkey!', X'')") // M2: two keys that are not 8-byte BLOBs name no peer
	whole := goStore(t, userRow(1, pbStr("fn", "One")), userRow(2, pbStr("fn", "Two")), "INSERT INTO t16 VALUES "+strings.Join(keys, ", "))
	for name, c := range map[string]struct {
		db    []byte
		state string
	}{
		"whole":   {whole, ""},
		"damaged": {damageT16(t, whole), "undecided"},
		"absent":  {goStore(t, userRow(1, pbStr("fn", "One")), userRow(2, pbStr("fn", "Two")), "ALTER TABLE t16 RENAME TO t99"), "table-absent"},
	} {
		res := parseOf(t, map[string][]byte{"db": c.db}, appRemote, appLogical)
		if res.Err != nil {
			t.Fatalf("%s: Parse: %v", name, res.Err)
		}
		got := contactsOf(t, res)
		if len(got) != 2 {
			t.Fatalf("%s: %d contacts, want 2", name, len(got))
		}
		for id, r := range got {
			raw := rawOf(r)
			st, _ := raw["contact_row_state"].(string)
			if c.state == "" {
				if raw["contact_row"] != true || st != "" {
					t.Errorf("%s: user %d contact_row %v, contact_row_state %q", name, id, raw["contact_row"], st)
				}
				continue
			}
			if _, ok := raw["contact_row"]; ok || st != c.state {
				t.Errorf("%s: user %d contact_row %v, contact_row_state %q, want %s", name, id, raw["contact_row"], st, c.state)
			}
		}
		n := 0
		for _, w := range res.Warnings {
			if strings.Contains(w.Reason, "telegram-ios-contacts-undecided") {
				n++
			}
		}
		if want := boolCount(c.state == "undecided"); n != want {
			t.Errorf("%s: %d telegram-ios-contacts-undecided warnings, want %d", name, n, want)
		}
		if res.Notes["contacts"] != c.state {
			t.Errorf("%s: note contacts %q, want %q", name, res.Notes["contacts"], c.state)
		}
		if name == "whole" {
			found := false
			for _, w := range res.Warnings {
				found = found || (w.Locator == "sqlite:table=t16" && strings.Contains(w.Reason, "telegram-ios-contact-key-malformed: t16: 2 keys"))
			}
			if !found {
				t.Errorf("whole: no counted warning for the two malformed t16 keys: %v", res.Warnings)
			}
		}
	}

	// the key set is charged while it lives and freed with it; Parse gives the budget back
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, map[string][]byte{"db": whole}, appRemote, appLogical).Input(h, p, false)
	start := in.Budget.Used()
	n, charged, held, err := iostelegram.ScanContactKeys(context.Background(), in)
	if err != nil || n != 2000 || charged <= 0 || held < charged {
		t.Errorf("scan: %d keys, charged %d, held %d while alive, err %v", n, charged, held, err)
	}
	if in.Budget.Used() != start {
		t.Errorf("budget %d after the key set was freed, %d before", in.Budget.Used(), start)
	}
	if err := p.Parse(context.Background(), in, &noteEmitter{notes: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if in.Budget.Used() != start {
		t.Errorf("budget %d after Parse, %d before", in.Budget.Used(), start)
	}
}

// boolCount is 1 for true.
func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestTelegramIOSNoNameUserIsWarned (design 10.4, the 4I R2 shape): a TelegramUser with no name, phone or username
// is still a contact and is warned at its locator (U5 of tgios-main); past 1,000 such rows one summary counts the
// rest. A user whose fields are undecidable is never warned (ruling T5s, X17).
func TestTelegramIOSNoNameUserIsWarned(t *testing.T) {
	res := runVariant(t, "tgios-main")
	var at []string
	for _, w := range res.Warnings {
		if strings.Contains(w.Reason, "t2 user row has no name, phone or username") {
			at = append(at, w.Locator)
		}
	}
	if len(at) != 1 || !strings.HasPrefix(at[0], "sqlite:table=t2;rowid=1000005") {
		t.Errorf("no-name warnings at %v, want one at U5 (t2 rowid 1000005)", at)
	}
	for _, w := range runVariant(t, "tgios-hostile").Warnings {
		if strings.Contains(w.Reason, "no name, phone or username") {
			t.Errorf("hostile: %v (X17's fields are undecided, never absent)", w)
		}
	}

	users := make([]string, 0, 1001)
	for id := int64(1); id <= 1001; id++ {
		users = append(users, "("+strconv.FormatInt(id, 10)+", "+blobLit(pbRoot(pbObj("TelegramUser", pbI64("i", id))))+")")
	}
	big := parseOf(t, map[string][]byte{"db": goStore(t, "INSERT INTO t2 VALUES "+strings.Join(users, ", "))}, appRemote, appLogical)
	if big.Err != nil {
		t.Fatal(big.Err)
	}
	rows, summary := 0, ""
	for _, w := range big.Warnings {
		switch {
		case !strings.Contains(w.Reason, "no name, phone or username"):
		case strings.HasPrefix(w.Locator, "sqlite:table=t2;rowid="):
			rows++
		default:
			summary = w.Locator + " " + w.Reason
		}
	}
	if n := len(contactsOf(t, big)); rows != 1000 || n != 1001 || summary != "sqlite:table=t2 t2 user row has no name, phone or username: 1001 records, 1 not warned one by one" {
		t.Errorf("%d contacts, %d row warnings, summary %q", n, rows, summary)
	}
}
