package iostelegram_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// TestTelegramIOSAbout (plan 4I6c Task 11, design 6.7, ruling Q12, P9): each contact with a canonical user key takes
// its about text from the t18 CachedUserData root at its own key, and every other case is stated, never left empty.
// tgios-main: CU1's a is the text (and only a is read: the root's photo key holds K15, which no output carries); the
// owner's row has no t18 row (no-cached-data-row); CU2's root has no a and CU3's a is Nil (absent); CU4's a is Nil then
// a string (conflict with nil-and-value); CU5's root is a CachedGroupData (class-mismatch, about_class) and CU6's a
// class hash no row names (unknown-class, about_hash). tgios-indextrace and tgios-securedelete have no t18 at all
// (no-cached-data-table). tgios-hostile: X120's value is TEXT (type-mismatch), X121's root is cut (undecided), X122's
// a sealed class (sealed, about_hash), X123's a is empty and kept as stored, X124's is 5,000 bytes and cut at 4 KiB
// with about named in text_flags.
func TestTelegramIOSAbout(t *testing.T) {
	type want map[string]any
	check := func(variant string, cases map[int64]want) {
		t.Helper()
		cs := contactsOf(t, runVariant(t, variant))
		for id, w := range cases {
			c, ok := cs[id]
			if !ok {
				t.Errorf("%s: no contact at key %d", variant, id)
				continue
			}
			raw := rawOf(c)
			for _, k := range []string{"about", "about_state", "about_class", "about_hash", "about_value_flags"} {
				if raw[k] != w[k] {
					t.Errorf("%s %d: raw.%s = %v, want %v", variant, id, k, raw[k], w[k])
				}
			}
			if _, bad := raw["about_text_flags"]; bad {
				t.Errorf("%s %d: raw.about_text_flags is stated (P9: the name is in text_flags)", variant, id)
			}
		}
	}
	check("tgios-main", map[int64]want{
		1000001: {"about_state": "no-cached-data-row"},
		1000002: {"about": "Fixture about text"},
		1000003: {"about_state": "absent"},
		1000004: {"about_state": "absent"},
		1000005: {"about_state": "conflict", "about_value_flags": "nil-and-value"},
		1000006: {"about_state": "class-mismatch", "about_class": "CachedGroupData"},
		1000009: {"about_state": "unknown-class", "about_hash": fmt.Sprintf("0x%08x", postbox.TypeHash("NotACachedClass"))},
	})
	for _, v := range []string{"tgios-indextrace", "tgios-securedelete"} {
		n := 0
		for id, c := range contactsOf(t, runVariant(t, v)) {
			n++
			if raw := rawOf(c); raw["about_state"] != "no-cached-data-table" || raw["about"] != nil {
				t.Errorf("%s %d: about %v, about_state %v; want no-cached-data-table", v, id, raw["about"], raw["about_state"])
			}
		}
		if n == 0 {
			t.Errorf("%s: no contact", v)
		}
	}
	hostile := contactsOf(t, runVariant(t, "tgios-hostile"))
	for id, w := range map[int64]string{1000010: "type-mismatch", 1000011: "undecided", 1000012: "sealed"} {
		raw := rawOf(hostile[id])
		if raw["about_state"] != w || raw["about"] != nil {
			t.Errorf("tgios-hostile %d: about_state %v, about %v; want %s alone", id, raw["about_state"], raw["about"], w)
		}
	}
	if h := rawOf(hostile[1000012])["about_hash"]; h == nil {
		t.Error("X122: a sealed class states about_hash")
	}
	if raw := rawOf(hostile[1000013]); raw["about"] != "" || raw["about_state"] != nil || raw["text_flags"] != nil {
		t.Errorf("X123: about %q, about_state %v, text_flags %v; want an empty text kept as stored", raw["about"], raw["about_state"], raw["text_flags"])
	}
	raw := rawOf(hostile[1000014])
	if s, _ := raw["about"].(string); len(s) != 4096 || !strings.Contains(raw["text_flags"].(string), "about") {
		t.Errorf("X124: about of %d bytes, text_flags %v; want 4096 bytes and about named", len(s), raw["text_flags"])
	}
}

// parsertestInput is the Input of a Parse over files.
func parsertestInput(t *testing.T, files map[string][]byte) *parse.Input {
	t.Helper()
	h := parsertest.NewHarness(t)
	return bundleOf(h, files, appRemote, appLogical).Input(h, iostelegram.Parser{}, false)
}

// aboutCtx is a fakeCtx that also answers t2 and t18 value cells: cached answers a t18 Get (nil: a clean miss).
type aboutCtx struct {
	*fakeCtx
	cached func(rowid int64) (parse.Row, bool, error)
	gets18 int
}

func (c *aboutCtx) Column(table, col string) int {
	if (table == "t2" || table == "t18") && col == "value" {
		return 1
	}
	return c.fakeCtx.Column(table, col)
}

func (c *aboutCtx) Get(table string, rowid int64) (parse.Row, bool, error) {
	if table != "t18" {
		return c.fakeCtx.Get(table, rowid)
	}
	c.gets18++
	if c.cached == nil {
		return nil, false, nil
	}
	return c.cached(rowid)
}

// aboutNotes are the about_lookup_undecided notes of a fake context.
func aboutNotes(c *aboutCtx) []string {
	var out []string
	for _, n := range c.notes {
		if n[0] == "about_lookup_undecided" {
			out = append(out, n[1])
		}
	}
	return out
}

// TestTelegramIOSAboutStates (plan 4I6c Task 11, design 6.7; Go-only: no fixture reaches them): a t18 whose definition
// differs from the pin (WITHOUT ROWID) gives every contact about_state undecided with one note and no Get; a failed
// t18 Get gives each contact undecided with one note for two contacts; a refused budget is fatal (the error, and no
// record); a NULL value is null; a differing pair of a copies is conflict with duplicate-key; an a of another type is
// absent with mixed-type-key; an invalid UTF-8 a is cleaned with about in text_flags; two agreeing copies are the text.
func TestTelegramIOSAboutStates(t *testing.T) {
	users := []string{userRow(1000010, pbStr("fn", "N")), userRow(1000011, pbStr("fn", "N"))}
	res := parseOf(t, map[string][]byte{"db": goStore(t, append([]string{
		"CREATE TABLE t18 (key INTEGER PRIMARY KEY, value BLOB) WITHOUT ROWID",
		"INSERT INTO t18 VALUES (1000010, " + blobLit(pbRoot(pbObj("CachedUserData", pbStr("a", "x")))) + ")",
	}, users...)...)}, appRemote, appLogical)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	cs := contactsOf(t, res)
	if len(cs) != 2 {
		t.Fatalf("%d contacts, want 2", len(cs))
	}
	for id, c := range cs {
		if raw := rawOf(c); raw["about_state"] != "undecided" || raw["about"] != nil {
			t.Errorf("a t18 that differs, contact %d: about_state %v, about %v; want undecided alone", id, raw["about_state"], raw["about"])
		}
	}
	if n, has := res.Notes["about_lookup_undecided"]; !has || !strings.Contains(n, "t18") {
		t.Errorf("a t18 that differs: note about_lookup_undecided %q (present %v), want one naming t18", n, has)
	}
	_, _, _, gets, err := iostelegram.ParseCounters(context.Background(), parsertestInput(t, map[string][]byte{"db": goStore(t, append([]string{
		"CREATE TABLE t18 (key INTEGER PRIMARY KEY, value BLOB) WITHOUT ROWID",
	}, users...)...)}), &noteEmitter{notes: map[string]string{}})
	if err != nil || gets != 0 {
		t.Errorf("a t18 that differs: %d Gets, error %v; want none", gets, err)
	}

	// a failed Get: undecided for each contact, one note, a Get for each
	user := fakeRow{table: "t2", cells: [][]byte{{1}, pbRoot(pbObj("TelegramUser", pbI64("i", 1), pbStr("fn", "N")))}}
	c := &aboutCtx{
		fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}},
		cached:  func(int64) (parse.Row, bool, error) { return nil, false, fmt.Errorf("t18: %w", sqlitedb.ErrCorrupt) },
	}
	recs, errs := iostelegram.MapPeerRows(c, []parse.Row{user, user}, false)
	for i, r := range recs {
		if errs[i] != nil || len(r) != 1 {
			t.Fatalf("a failed Get, row %d: %v, %d records", i, errs[i], len(r))
		}
		if raw := rawOf(r[0]); raw["about_state"] != "undecided" || raw["about"] != nil {
			t.Errorf("a failed Get, row %d: about_state %v, about %v; want undecided", i, raw["about_state"], raw["about"])
		}
	}
	if notes := aboutNotes(c); len(notes) != 1 || !strings.Contains(notes[0], "the live t18 lookup failed") || !strings.Contains(notes[0], sqlitedb.ErrCorrupt.Error()) {
		t.Errorf("a failed Get: notes %q, want one naming the lookup and the error", notes)
	}
	if c.gets18 != 2 {
		t.Errorf("a failed Get: %d t18 Gets for two contacts, want 2", c.gets18)
	}

	// a refused budget is fatal (plan 4I6c rulings T11a, T11b): under every byte limit up to the one that holds the whole mapping,
	// a refusal is the budget error and no record, with neither a state nor a note for it; some limit grants the t2
	// row's reads and refuses the read of a, so the error names t18 and the about read
	row18 := fakeRow{table: "t18", cells: [][]byte{{1}, pbRoot(pbObj("CachedUserData", pbStr("a", "x")))}}
	refuse := func(in *parse.Input) (bool, error) {
		t.Helper()
		c := &aboutCtx{
			fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}, in: in},
			cached:  func(int64) (parse.Row, bool, error) { return row18, true, nil },
		}
		recs, errs := iostelegram.MapPeerRows(c, []parse.Row{user}, false)
		if notes := aboutNotes(c); len(notes) != 0 {
			t.Errorf("notes %q; the refusal is fatal, not a note", notes)
		}
		if errs[0] == nil {
			return len(recs[0]) == 1 && rawOf(recs[0][0])["about"] == "x", nil
		}
		if (!errors.Is(errs[0], postbox.ErrNoBudget) && !errors.Is(errs[0], parse.ErrBudget)) || len(recs[0]) != 0 {
			t.Errorf("error %v, %d records; want a budget error and none", errs[0], len(recs[0]))
		}
		return false, errs[0]
	}
	atAbout, whole := false, false
	for limit := int64(0); limit <= 1<<12 && !whole; limit++ {
		in := &parse.Input{Budget: parse.NewBudget(limit).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}
		ok, err := refuse(in)
		whole = ok
		atAbout = atAbout || (err != nil && strings.Contains(err.Error(), "t18 about read") && strings.Contains(err.Error(), `key "a"`))
	}
	if !atAbout || !whole {
		t.Errorf("about read refused at some limit %v, the whole mapping held at last %v; want both", atAbout, whole)
	}
	if _, err := refuse(iostelegram.RefusingInput()); err == nil {
		t.Error("a budget that refuses every charge: no error")
	}
	// defensive: Parse never gives a mapping an Input without a budget, but ReadRoot then refuses the t18 root
	if _, err := refuse(&parse.Input{Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}); err == nil || !strings.Contains(err.Error(), "t18") {
		t.Errorf("no budget: error %v, want one naming t18", err)
	}

	// the rest, over a store of the pinned definition
	a := func(t postbox.Type, v []byte) []byte { return pbField("a", t, v) }
	str := func(s string) []byte { return a(postbox.TString, cat(le32(len(s)), []byte(s))) }
	cached := func(fields ...[]byte) string { return blobLit(pbRoot(pbObj("CachedUserData", fields...))) }
	cases := []struct {
		id    int64
		value string
		want  map[string]any
	}{
		{1000010, "NULL", map[string]any{"about_state": "null"}},
		{1000011, cached(str("one"), str("two")), map[string]any{"about_state": "conflict", "about_value_flags": "duplicate-key"}},
		{1000012, cached(a(postbox.TInt32, le32(7))), map[string]any{"about_state": "absent", "about_value_flags": "mixed-type-key"}},
		{1000013, cached(a(postbox.TString, cat(le32(5), []byte("ab\xffcd")))), map[string]any{"about": "ab\ufffdcd", "text_flags": "about"}},
		{1000014, cached(str("same"), str("same")), map[string]any{"about": "same", "about_value_flags": "duplicate-key"}},
	}
	stmts := []string{"CREATE TABLE t18 (key INTEGER PRIMARY KEY, value BLOB)"}
	for _, c := range cases {
		stmts = append(stmts, userRow(c.id, pbStr("fn", "N")), "INSERT INTO t18 VALUES ("+strconv.FormatInt(c.id, 10)+", "+c.value+")")
	}
	res = parseOf(t, map[string][]byte{"db": goStore(t, stmts...)}, appRemote, appLogical)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	cs = contactsOf(t, res)
	for _, c := range cases {
		raw := rawOf(cs[c.id])
		for _, k := range []string{"about", "about_state", "about_value_flags", "text_flags"} {
			if raw[k] != c.want[k] {
				t.Errorf("contact %d: raw.%s = %v, want %v", c.id, k, raw[k], c.want[k])
			}
		}
	}
	if _, has := res.Notes["about_lookup_undecided"]; has {
		t.Error("a t18 of the pinned definition is noted undecided")
	}
}

// TestTelegramIOSAboutWorkCounters (design 6.7, plan 4I6c Task 11): one t18 Get for each canonical user contact:
// aboutGets equals the contacts of tgios-main that state no key_state; a store without t18 makes none (every contact
// states no-cached-data-table); the typed pass (a nil env) makes no t18 Get and states no about.
func TestTelegramIOSAboutWorkCounters(t *testing.T) {
	f := parsertest.LoadFixture(t, "testdata", "tgios-main")
	want := int64(0)
	for _, r := range f.Expect.Records {
		if r.Type == "contact" && rawOfPayload(r.Payload)["key_state"] == nil {
			want++
		}
	}
	count := func(variant string) int64 {
		t.Helper()
		_, _, _, n, err := iostelegram.ParseCounters(context.Background(), parsertestInput(t, variantFiles(t, variant, true)), &noteEmitter{notes: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count("tgios-main"); want < 6 || got != want {
		t.Errorf("aboutGets %d, want %d (the canonical user contacts of tgios-main)", got, want)
	}
	if got := count("tgios-securedelete"); got != 0 {
		t.Errorf("a store without t18: aboutGets %d, want 0", got)
	}
	c := &aboutCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}}}
	raw := map[string]any{}
	if err := iostelegram.AboutRawNilEnv(c, raw, 1000002); err != nil || len(raw) != 0 || c.gets18 != 0 {
		t.Errorf("a nil env: error %v, raw %v, %d Gets; want nothing", err, raw, c.gets18)
	}
	for _, v := range []string{"tgios-deleted", "tgios-indextrace"} {
		for _, r := range typedRun(t, v).recs {
			for k := range rawOf(r) {
				if strings.HasPrefix(k, "about") {
					t.Errorf("typed %s %s: raw.%s is stated", v, r.Locator, k)
				}
			}
		}
	}
}
