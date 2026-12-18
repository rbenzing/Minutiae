package iostelegram_test

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

const notJoined = "not-joined-recovered" // pinned literally (plan P10)

// TestClaimsEqualClaimableTables (design 13, ruling B5; plan 4I6c design 6.3.2; plan 4I6d design 6.5): ios.telegram
// claims t7, t4 and ft41_content, on the db role; Meta().Claims is ClaimableTables(), and Mappings() maps exactly the claimed tables.
func TestClaimsEqualClaimableTables(t *testing.T) {
	p := iostelegram.Parser{}
	if got := iostelegram.ClaimableTables(); !slices.Equal(got, []string{"t7", "t4", "ft41_content"}) {
		t.Fatalf("ClaimableTables() = %v, want [t7 t4 ft41_content]", got)
	}
	var claimed []string
	for _, c := range p.Meta().Claims {
		if c.Role != "db" {
			t.Errorf("claim %+v is not on the db role", c)
		}
		claimed = append(claimed, c.Table)
	}
	if !slices.Equal(claimed, iostelegram.ClaimableTables()) {
		t.Errorf("Meta().Claims tables %v, want ClaimableTables() %v", claimed, iostelegram.ClaimableTables())
	}
	var mapped []string
	for _, m := range p.Mappings() {
		if m.Map == nil {
			t.Errorf("mapping of %s has no Map", m.Table)
		}
		mapped = append(mapped, m.Table)
	}
	if !slices.Equal(mapped, claimed) {
		t.Errorf("Mappings() tables %v, want the claims %v", mapped, claimed)
	}
}

// TestClaimedTablesMapRecoveredRows (design 13, plan P10, ruling B5; plan 4I6b Task 5, rulings A4 and F14): the typed
// pass over tgios-deleted, the app-faithful tgios-securedelete, (plan 4I6c Task 5) tgios-indextrace and (plan 4I6d
// Task 8) the text-index variants with a recover scenario, tgios-fts and tgios-fts-wal, gives exactly
// the independent oracle's typed records (recover.expect.json), values only from versions the scenario wrote. The
// oracle of tgios-fts is the empty set, and only that variant may have an empty one: its t7 and ft41 removals were
// secure-deleted and everything was checkpointed, and a t4 removal, which the app does not secure, leaves its cell in a
// live page's free space, which the typed recovery does not read. A typed record there carries no version the oracle
// lists as written, so it fails the check.
func TestClaimedTablesMapRecoveredRows(t *testing.T) {
	for _, variant := range []string{"tgios-deleted", "tgios-securedelete", "tgios-indextrace", "tgios-fts", "tgios-fts-wal"} {
		t.Run(variant, func(t *testing.T) {
			h := parsertest.NewHarness(t)
			want := parsertest.LoadRecoverExpect(t, "testdata", variant)
			if (len(want.Records) == 0) != (variant == "tgios-fts") {
				t.Fatalf("the recover oracle lists %d records, want none for tgios-fts and some for every other variant: the check proves nothing", len(want.Records))
			}
			b := bundleOf(h, variantFiles(t, variant, true), appRemote, appLogical)
			parsertest.AssertClaimedTablesMapRecoveredRows(t, h, iostelegram.Parser{}, b, want)
		})
	}
}

// recoveredBy are the typed records of the pass whose Body is body, with their facts.
func recoveredBy(e *typedEmitter, body string) ([]records.Record, []parse.RecoveredFacts) {
	var rs []records.Record
	var fs []parse.RecoveredFacts
	for i, r := range e.recs {
		if r.Body == body {
			rs, fs = append(rs, r), append(fs, e.facts[i])
		}
	}
	return rs, fs
}

// labelKeys are raw keys a live parse's account and container label could take; a recovered record has none.
var labelKeys = []string{"account", "app", "app_basis", "app_state", "container_identifier", "container_meta_error", "label"}

// TestTelegramIOSRecoveredRowsJoinNothing (plan P10, rulings B5, T8d): the recovered M2, M3 and M5 rows of
// tgios-deleted decode their own entry (entry_state decoded, their own text) and join nothing: raw.peer_class_state
// not-joined-recovered, M5's group thread raw.thread_title_state not-joined-recovered with no title, no raw.account and
// no label; a recovered secret-dialog row (M10, only in WAL frames of a Go-built store) states raw.counterparty_state
// not-joined-recovered and no participant. No recovered t2 row reaches a mapping (U9 is deleted from t2 in
// tgios-deleted): every row a mapping is handed is a t7 row, and no contact is typed; plan 4I6c Task 5 adds
// tgios-indextrace (IT14, a recovered secret-chat message, joins nothing), where Task 8 hands its t4 rows to the t4
// mapping too: every row handed there is a t7 or t4 row, every typed record a message of one of them, and a trace
// joins nothing either; plan 4I6d Task 10 adds tgios-fts-wal, whose ft41_content rows reach their mapping too.
func TestTelegramIOSRecoveredRowsJoinNothing(t *testing.T) {
	e := typedRun(t, "tgios-deleted")
	for _, c := range []struct {
		row, body string
		group     bool
	}{{"M2", "Hi back", false}, {"M3", "Third message", false}, {"M5", "Group message", true}} {
		rs, fs := recoveredBy(e, c.body)
		if len(rs) == 0 {
			t.Errorf("%s: no recovered record", c.row)
			continue
		}
		for i, r := range rs {
			raw := rawOf(r)
			if raw["entry_state"] != "decoded" || raw["peer_class_state"] != notJoined || raw["peer_class"] != nil {
				t.Errorf("%s %s: entry_state %v, peer_class_state %v, peer_class %v", c.row, fs[i].Locator, raw["entry_state"], raw["peer_class_state"], raw["peer_class"])
			}
			th := threadOf(r)
			if c.group && (raw["thread_title_state"] != notJoined || th["title"] != nil) {
				t.Errorf("%s %s: thread_title_state %v, title %v", c.row, fs[i].Locator, raw["thread_title_state"], th["title"])
			}
			for _, k := range labelKeys {
				if _, ok := raw[k]; ok {
					t.Errorf("%s %s: raw.%s is stated on a recovered record", c.row, fs[i].Locator, k)
				}
			}
		}
	}
	for i, r := range e.recs {
		if r.Type == "contact" || e.facts[i].Table != "t7" {
			t.Errorf("%s: a typed %s record of table %s", e.facts[i].Locator, r.Type, e.facts[i].Table)
		}
	}
	// every row a mapping is handed is a t7 row
	p := iostelegram.Parser{}
	var tables []string
	ms := p.Mappings()
	for i := range ms {
		inner := ms[i].Map
		ms[i].Map = func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
			tables = append(tables, row.Table())
			return inner(m, row)
		}
	}
	for v, allowed := range map[string][]string{"tgios-deleted": {"t7"}, "tgios-indextrace": {"t7", "t4"}, "tgios-fts-wal": {"t7", "t4", "ft41_content"}} {
		tables = nil
		h := parsertest.NewHarness(t)
		te := &typedEmitter{notes: map[string]string{}}
		b := bundleOf(h, variantFiles(t, v, true), appRemote, appLogical)
		if _, err := recrunRun(t, h, b, te, ms, p.Meta().Claims); err != nil {
			t.Fatal(err)
		}
		if len(tables) == 0 {
			t.Fatal("no row was handed to a mapping")
		}
		for _, tb := range tables {
			if !slices.Contains(allowed, tb) {
				t.Errorf("%s: a recovered %s row reached a mapping", v, tb)
			}
		}
		for _, tb := range allowed {
			if !slices.Contains(tables, tb) {
				t.Errorf("%s: no %s row reached a mapping", v, tb)
			}
		}
	}
	// plan 4I6c Task 5: over tgios-indextrace every typed record is a message of t7 (Task 8: or a t4 trace), and IT14, a
	// message of the secret chat 4000002 recovered from page images, joins no TelegramSecretChat row, as its trace does
	ie := typedRun(t, "tgios-indextrace")
	secret := map[string]int{}
	for i, r := range ie.recs {
		if r.Type != "message" || (ie.facts[i].Table != "t7" && ie.facts[i].Table != "t4") {
			t.Errorf("tgios-indextrace %s: a typed %s record of table %s", ie.facts[i].Locator, r.Type, ie.facts[i].Table)
		}
		raw := rawOf(r)
		if raw["peer_class_state"] != notJoined || raw["peer_class"] != nil {
			t.Errorf("tgios-indextrace %s (%s): peer_class_state %v, peer_class %v", ie.facts[i].Locator, ie.facts[i].Table, raw["peer_class_state"], raw["peer_class"])
		}
		for _, k := range labelKeys {
			if _, ok := raw[k]; ok {
				t.Errorf("tgios-indextrace %s: raw.%s is stated on a recovered record", ie.facts[i].Locator, k)
			}
		}
		if raw["secret_chat"] != true {
			continue
		}
		secret[ie.facts[i].Table]++
		parts, _ := partsOf(t, r)
		if raw["counterparty_state"] != notJoined || len(parts) != 0 || raw["account"] != nil {
			t.Errorf("tgios-indextrace %s: counterparty_state %v, participants %v, account %v", ie.facts[i].Locator, raw["counterparty_state"], parts, raw["account"])
		}
	}
	if secret["t7"] == 0 || secret["t4"] == 0 {
		t.Errorf("tgios-indextrace: recovered secret-chat records by table %v, want t7 and t4 records (IT14)", secret)
	}
	// the secret dialog: M10 recovered from WAL frames joins no TelegramSecretChat row
	se, err := typedRunFiles(t, secretRowsInWAL(t))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, r := range se.recs {
		raw := rawOf(r)
		if raw["secret_chat"] != true {
			continue
		}
		n++
		parts, _ := partsOf(t, r)
		if raw["counterparty_state"] != notJoined || len(parts) != 0 || raw["account"] != nil {
			t.Errorf("%s: recovered secret row: counterparty_state %v, participants %v, account %v", se.facts[i].Locator, raw["counterparty_state"], parts, raw["account"])
		}
	}
	if n == 0 {
		t.Error("no recovered secret-dialog record: the counterparty check proves nothing")
	}
}

// TestTelegramIOSRecoveredLiveKeyState (design 13, plan P10; 4I4 T2/T8/T9: identity from the row's own key, never a
// join): a recovered t7 record states raw.live_key_state by its own key against live t7: M1's older image ("Hello",
// edited in place to "Hello (edited)") is present, carries its own text, never the live one, and states no deletion of
// its own; M2 (deleted) is absent; a Match that answers sqlitedb.ErrKeyUndecidable (or the index cap) is undecided and
// the row is still mapped. The key is matched as a BLOB on t7.key. No live record states live_key_state.
func TestTelegramIOSRecoveredLiveKeyState(t *testing.T) {
	e := typedRun(t, "tgios-deleted")
	m1, f1 := recoveredBy(e, "Hello")
	if len(m1) == 0 {
		t.Fatal("no recovered older image of M1")
	}
	for i, r := range m1 {
		raw := rawOf(r)
		_, delField := r.Payload["deleted"]
		if raw["live_key_state"] != "present" || r.Deleted || delField {
			t.Errorf("M1 %s: live_key_state %v, Deleted %v, payload.deleted present %v", f1[i].Locator, raw["live_key_state"], r.Deleted, delField)
		}
	}
	if rs, _ := recoveredBy(e, "Hello (edited)"); len(rs) != 0 {
		t.Errorf("%d recovered records carry M1's live text", len(rs))
	}
	m2, f2 := recoveredBy(e, "Hi back")
	if len(m2) == 0 {
		t.Fatal("no recovered M2")
	}
	for i, r := range m2 {
		if st := rawOf(r)["live_key_state"]; st != "absent" {
			t.Errorf("M2 %s: live_key_state %v, want absent", f2[i].Locator, st)
		}
	}
	for _, r := range runVariant(t, "tgios-deleted").Records {
		if _, ok := rawOf(r)["live_key_state"]; ok {
			t.Errorf("live record %s states live_key_state", r.Locator)
		}
	}

	key := []byte{0, 0, 0, 0, 0, 0x0f, 0x42, 0x42, 0, 0, 0, 0, 0x65, 0x53, 0xf1, 0x02, 0, 0, 0, 2}
	entry := gunzipEntry(t, "Hi back")
	for name, answer := range map[string]error{
		"undecidable": sqlitedb.ErrKeyUndecidable,
		"index cap":   sqlitedb.ErrIndexLimit,
	} {
		c := &liveCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) {
			return nil, answer
		}}}
		row := locRow{fakeRow{table: "t7", cells: [][]byte{key, entry}}}
		recs, errs := iostelegram.MapRecoveredRows(c, []parse.Row{row, row})
		for i := range errs {
			if errs[i] != nil || len(recs[i]) != 1 {
				t.Fatalf("%s: row %d: %d records, error %v: the row must be mapped", name, i, len(recs[i]), errs[i])
			}
			if st := rawOf(recs[i][0])["live_key_state"]; st != "undecided" {
				t.Errorf("%s: row %d: live_key_state %v, want undecided", name, i, st)
			}
		}
		want := parse.JoinKey{Kind: parse.JoinBlob, S: string(key), Class: parse.ClassBlob}
		if len(c.keys) != 2 || c.keys[0] != want {
			t.Errorf("%s: Match keys %+v, want the row's own BLOB key once per row", name, c.keys)
		}
		// ruling T10e: the failed lookup is stated once per run with its cause, never with the key's bytes
		if len(c.notes) != 1 || c.notes[0][0] != "live_key_undecided.t7.key" || !strings.Contains(c.notes[0][1], answer.Error()) {
			t.Errorf("%s: notes %q, want one live_key_undecided.t7.key note naming %q", name, c.notes, answer.Error())
		}
		for _, n := range c.notes {
			for _, form := range []string{string(key), hex.EncodeToString(key), strings.ToUpper(hex.EncodeToString(key)), base64.StdEncoding.EncodeToString(key)} {
				if strings.Contains(n[1], form) {
					t.Errorf("%s: note %q holds the key's bytes", name, n[1])
				}
			}
		}
	}
}

// gunzipEntry is the t7 value of tgios-deleted's written version whose text is text (the recover oracle's).
func gunzipEntry(t *testing.T, text string) []byte {
	t.Helper()
	want := parsertest.LoadRecoverExpect(t, "testdata", "tgios-deleted")
	for _, w := range want.Written {
		if len(w.Values) != 2 {
			continue
		}
		v, ok := w.Values[1].(map[string]any)
		if !ok {
			continue
		}
		b, err := decodeB64(v["blob_b64"])
		if err == nil && bytes.Contains(b, []byte(text)) {
			return b
		}
	}
	t.Fatalf("the recover oracle wrote no t7 value holding %q", text)
	return nil
}

// liveCtx is a fakeCtx whose input holds a db artifact, so rowrun.Where places a row. With files set the input is
// those files at the app path (the primary and its -wal, readable), so a typed-pass store check can gate it and open
// its second view (plan 4I6b Task 1).
type liveCtx struct {
	*fakeCtx
	files map[string][]byte
	lin   *parse.Input // made on the first Input call and kept: one input per context (final review F1)
}

func (c *liveCtx) Input() *parse.Input {
	if c.lin == nil {
		c.lin = &parse.Input{
			Budget:    parse.NewBudget(1 << 20).View(),
			Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}},
		}
		if db, ok := c.files["db"]; ok {
			c.lin.Budget = parse.NewBudget(1 << 30).View()
			c.lin.Primary = parse.Artifact{ID: "a1", Logical: appLogical, Size: int64(len(db)), R: bytes.NewReader(db)}
			c.lin.Artifacts["db"] = c.lin.Primary
			if w, ok := c.files["wal"]; ok {
				c.lin.Artifacts["wal"] = parse.Artifact{ID: "a2", Logical: appLogical + "-wal", Size: int64(len(w)), R: bytes.NewReader(w)}
			}
		}
	}
	return c.lin
}

// locRow is a fakeRow with a locator.
type locRow struct{ fakeRow }

func (locRow) Locator() (string, bool) { return "sqlite:table=t7;rowid=1", true }

// TestTelegramIOSTypedPassRunsTheGate (plan P7, rulings B7, PL1): the typed pass gates the live view on its first row
// before anything is decoded. tgios-deleted with byte 72 of the main file's page 1 set to 1 (P3 fails, E2 does not
// hold either: the reader opens it, the gate says undecided) maps none of its recovered rows: every delivered row is
// unmapped with the "header undecided" reason whose failed rules name P3. tgios-deleted's WAL holds no frame of page 1
// (its header_source is main), so the verdict is the main image's by the rules, never a main/WAL mismatch. tgios-walonly (a zero-byte main file and a -wal holding every page) is
// gated plaintext from its WAL image, but the shared reader refuses to open an empty main file (ruling T6w: no shared
// reader change in this leg), so recrun.Run's own open fails loudly before any row is delivered: never an empty
// success.
func TestTelegramIOSTypedPassRunsTheGate(t *testing.T) {
	files := variantFiles(t, "tgios-deleted", true)
	db := append([]byte(nil), files["db"]...)
	db[72] = 1
	files["db"] = db
	e, err := typedRunFiles(t, files)
	if err != nil {
		t.Fatalf("the reader refused the store (the gate is what must refuse it): %v", err)
	}
	if len(e.recs) != 0 {
		t.Errorf("%d recovered records from a store whose header is undecided", len(e.recs))
	}
	if len(e.reasons) == 0 {
		t.Fatal("no recovered row was delivered")
	}
	for _, r := range e.reasons {
		_, failed, _ := strings.Cut(r, "(failed: ")
		if !strings.HasPrefix(r, "header undecided: ") || !slices.Contains(strings.Split(strings.TrimSuffix(failed, ")"), ","), "P3") {
			t.Errorf("unmapped reason %q, want the header undecided reason naming P3 (byte 72)", r)
		}
	}

	we, err := typedRunFiles(t, variantFiles(t, "tgios-walonly", true))
	if err == nil {
		t.Fatalf("the typed pass over tgios-walonly succeeded with %d records and %d unmapped rows; ruling T6w expects the reader's refusal", len(we.recs), len(we.reasons))
	}
	if len(we.recs) != 0 || len(we.reasons) != 0 {
		t.Errorf("tgios-walonly: %d records and %d unmapped rows beside the error %v", len(we.recs), len(we.reasons), err)
	}
}

// secretRowsInWAL is a Go-built store (the androidtelegram secretRowsInWAL pattern, plan 4I4 Task 14) whose main file
// holds the pinned tables with no key material and no message, and whose WAL holds, in a first committed frame set,
// tgios-main's secret-dialog t7 row (M10, whose media holds a SecretFileEncryptionKey) and its rows of the two
// key-material tables (K1, K2), and in a second the same pages after those rows were deleted: M10, K1 and K2 lie only
// in WAL frames. The engine writes it; the files are read while the connection is open (the -wal still exists).
func secretRowsInWAL(t *testing.T) map[string][]byte {
	t.Helper()
	src := openVariant(t, "tgios-main")
	secret := binary.BigEndian.AppendUint64(nil, 3<<32|4000001)
	type kv struct{ k, v []byte }
	var msgs []kv
	rows, err := src.Query("select key, value from t7")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var r kv
		if err := rows.Scan(&r.k, &r.v); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		if bytes.HasPrefix(r.k, secret) {
			msgs = append(msgs, r)
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 {
		t.Fatal("tgios-main holds no secret-dialog t7 row")
	}
	kmTables := []string{"t1", "t13"}
	ddl := map[string]string{}
	key := map[string][]any{}
	val := map[string][][]byte{}
	for _, tb := range kmTables {
		s, ok := masterSQL(t, src, tb)
		if !ok {
			t.Fatalf("tgios-main has no %s", tb)
		}
		ddl[tb] = s
		rs, err := src.Query(map[string]string{"t1": "select key, value from t1", "t13": "select key, value from t13"}[tb])
		if err != nil {
			t.Fatal(err)
		}
		for rs.Next() {
			var k any
			var v []byte
			if err := rs.Scan(&k, &v); err != nil {
				_ = rs.Close()
				t.Fatal(err)
			}
			key[tb], val[tb] = append(key[tb], k), append(val[tb], v)
		}
		if err := rs.Close(); err != nil {
			t.Fatal(err)
		}
		if len(key[tb]) == 0 {
			t.Fatalf("tgios-main's %s holds no row", tb)
		}
	}

	p := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("PRAGMA page_size = 4096")
	exec("PRAGMA journal_mode = WAL")
	exec("PRAGMA wal_autocheckpoint = 0")
	for _, s := range []string{
		"CREATE TABLE t0 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)",
		"CREATE TABLE t16 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID",
		ddl[kmTables[0]], ddl[kmTables[1]],
	} {
		exec(s)
	}
	exec("INSERT INTO t0 VALUES (1, X'19000000')")
	exec("PRAGMA wal_checkpoint(TRUNCATE)")
	// the first committed frame set: M10, K1, K2
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if _, err := tx.Exec("INSERT INTO t7 VALUES (?, ?)", m.k, m.v); err != nil {
			t.Fatal(err)
		}
	}
	// literal statements per table (the record-table SQL check reads each statement's table)
	insert := map[string]string{"t1": "INSERT INTO t1 VALUES (?, ?)", "t13": "INSERT INTO t13 VALUES (?, ?)"}
	for _, tb := range kmTables {
		for i := range key[tb] {
			if _, err := tx.Exec(insert[tb], key[tb][i], val[tb][i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// the second: the same pages after the rows were deleted
	exec("DELETE FROM t7")
	exec("DELETE FROM t1")
	exec("DELETE FROM t13")
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	main, wal := read(p), read(p+"-wal")
	if len(wal) == 0 {
		t.Fatal("the engine left an empty WAL")
	}
	ps, _ := keyMaterial()
	for _, n := range []string{"key:1", "key:2", "key:3"} {
		if bytes.Contains(main, ps[n]) {
			t.Fatalf("the main file holds %s: it must lie only in WAL frames", n)
		}
		if !bytes.Contains(wal, ps[n]) {
			t.Fatalf("the WAL holds no %s: the check proves nothing", n)
		}
	}
	return map[string][]byte{"db": main, "wal": wal}
}

// errNoB64 says a written value is not a blob.
var errNoB64 = errors.New("not a blob_b64 value")

func decodeB64(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, errNoB64
	}
	return base64.StdEncoding.DecodeString(s)
}

// recrunRun is recrun.Run over b with the given mappings and claims.
func recrunRun(t *testing.T, h *parsertest.Harness, b parsertest.Bundle, e *typedEmitter, ms []parse.TableMapping, claims []parse.TableClaim) (recrun.Report, error) {
	t.Helper()
	return recrun.Run(t.Context(), b.Input(h, iostelegram.Parser{}, false), e, ms, claims)
}

// indexKey is a t4 key (facts.tsv layout.t4.key): peer int64, namespace int32, id int32, big-endian, 16 bytes.
func indexKey(peer int64, namespace, id int32) []byte {
	k := make([]byte, 16)
	binary.BigEndian.PutUint64(k, uint64(peer))
	binary.BigEndian.PutUint32(k[8:], uint32(namespace))
	binary.BigEndian.PutUint32(k[12:], uint32(id))
	return k
}

// indexValue is a t4 value (facts.tsv layout.t4.value): flags int8, timestamp int32 little-endian.
func indexValue(flags byte, ts int32) []byte {
	v := []byte{flags, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(v[1:], uint32(ts))
	return v
}

// indexStore is a Go-built store (the engine writes it) holding the pinned t7 definition and t4 as
// `(key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID` (facts.tsv ddl.binary.compact, table.compact.t4), in WAL mode with
// secure_delete off; steps run in order on one connection, and the files are read while it is open (the -wal still
// exists).
func indexStore(t *testing.T, steps func(exec func(q string, args ...any))) map[string][]byte {
	t.Helper()
	return indexStoreWith(t, []string{
		"CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)",
		"CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID",
	}, steps)
}

// indexStoreWith is indexStore with the tables of ddl in place of t7 and t4 (plan 4I6c Task 8: a whole Postbox
// signature beside a t4 of another definition, or none).
func indexStoreWith(t *testing.T, ddl []string, steps func(exec func(q string, args ...any))) map[string][]byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("PRAGMA page_size = 4096")
	exec("PRAGMA journal_mode = WAL")
	exec("PRAGMA wal_autocheckpoint = 0")
	exec("PRAGMA secure_delete = OFF")
	for _, s := range ddl {
		exec(s)
	}
	steps(exec)
	files := map[string][]byte{}
	for role, name := range map[string]string{"db": p, "wal": p + "-wal"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > 0 {
			files[role] = b
		}
	}
	return files
}

// indexDelivery is what a stub t4 mapping was handed by the typed recovery pass.
type indexDelivery struct {
	key, value []byte
	relation   sqlitefile.Relation
	origin     sqlitefile.Origin
	basis      sqlitefile.TableBasis
}

// indexRowsDelivered runs the typed recovery pass over files with one stub mapping on t4 and the given claims; the stub
// records each row as the concrete sqlitedb.Row (a row that is not one fails the test) with its key, value, relation
// and page origin, and maps it to no record.
func indexRowsDelivered(t *testing.T, files map[string][]byte, claims []parse.TableClaim) []indexDelivery {
	t.Helper()
	var got []indexDelivery
	ms := []parse.TableMapping{{Table: "t4", Map: func(_ parse.MapContext, row parse.Row) ([]records.Record, error) {
		r, ok := row.(sqlitedb.Row)
		if !ok {
			t.Errorf("a delivered t4 row is a %T, not a sqlitedb.Row", row)
			return nil, nil
		}
		rec := r.Recovered()
		if rec == nil {
			t.Error("a delivered t4 row carries no Recovered() label")
			return nil, nil
		}
		k, _ := r.Blob(0)
		v, _ := r.Blob(1)
		got = append(got, indexDelivery{key: bytes.Clone(k), value: bytes.Clone(v), relation: rec.Relation, origin: rec.Origin, basis: rec.Basis})
		return nil, nil
	}}}
	h := parsertest.NewHarness(t)
	e := &typedEmitter{notes: map[string]string{}}
	if _, err := recrunRun(t, h, bundleOf(h, files, appRemote, appLogical), e, ms, claims); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestTelegramIOSIndexRowsReachAClaimingMapping (PASSES ON ARRIVAL; plan 4I6c Task 1, the recovery-path probe; design
// §4.2, rulings Q3, Q7, C7): the typed recovery pass hands a claimed WITHOUT ROWID t4 table's recovered rows to its
// mapping as concrete sqlitedb.Row values carrying the host's relation to the live table. A store whose t4 holds K1, K2
// and K3 (checkpointed) and whose WAL deletes K1 and replaces K2's value delivers K1 absent-from-live and K2's old
// value superseded-version; K3, byte-identical to live, is not delivered. A second store whose 300 t4 rows were
// committed, checkpointed, all deleted and checkpointed again (their leaves on the freelist) states what a t4 freelist
// page gives a claiming mapping, asserted at its observed value: design §4.2 expected no row (Postbox holds many tables
// of t4's shape); in this store, whose only WITHOUT ROWID table is t4, the freelist leaf's 151 cells are delivered with
// basis fit and relation unknown (so ruling C2 makes them counted Unmapped rows, never traces). Mutation (shown in the
// Task 1 report): with t4 dropped from the claims no row is delivered and the K1 assertion fails.
func TestTelegramIOSIndexRowsReachAClaimingMapping(t *testing.T) {
	claims := []parse.TableClaim{{Role: "db", Table: "t4"}}
	const peer = 1000002
	k1, k2, k3 := indexKey(peer, 0, 1), indexKey(peer, 0, 2), indexKey(peer, 0, 3)
	k2old, k2new := indexValue(2, 1700000002), indexValue(2, 1700000099)

	t.Run("wal", func(t *testing.T) {
		files := indexStore(t, func(exec func(string, ...any)) {
			exec("INSERT INTO t4 VALUES (?, ?), (?, ?), (?, ?)", k1, indexValue(0, 1700000001), k2, k2old, k3, indexValue(2, 1700000003))
			exec("PRAGMA wal_checkpoint(TRUNCATE)")
			exec("BEGIN")
			exec("DELETE FROM t4 WHERE key = ?", k1)
			exec("UPDATE t4 SET value = ? WHERE key = ?", k2new, k2)
			exec("COMMIT")
		})
		if files["wal"] == nil {
			t.Fatal("the engine left no WAL: the store proves nothing")
		}
		got := indexRowsDelivered(t, files, claims)
		var sawK1, sawK2 bool
		for _, d := range got {
			switch {
			case bytes.Equal(d.key, k1):
				sawK1 = true
				if d.relation != sqlitefile.RelAbsentFromLive {
					t.Errorf("K1: relation %q, want %q", d.relation, sqlitefile.RelAbsentFromLive)
				}
			case bytes.Equal(d.key, k2) && bytes.Equal(d.value, k2old):
				sawK2 = true
				if d.relation != sqlitefile.RelSupersededVersion {
					t.Errorf("K2's old value: relation %q, want %q", d.relation, sqlitefile.RelSupersededVersion)
				}
			case bytes.Equal(d.key, k2):
				t.Errorf("K2's live value was delivered (relation %q)", d.relation)
			case bytes.Equal(d.key, k3):
				t.Errorf("K3, byte-identical to live, was delivered (relation %q)", d.relation)
			}
		}
		if !sawK1 {
			t.Errorf("K1 was not delivered (%d t4 rows delivered)", len(got))
		}
		if !sawK2 {
			t.Errorf("K2's old value was not delivered (%d t4 rows delivered)", len(got))
		}
	})

	t.Run("freelist", func(t *testing.T) {
		files := indexStore(t, func(exec func(string, ...any)) {
			exec("BEGIN")
			for i := range int32(300) {
				exec("INSERT INTO t4 VALUES (?, ?)", indexKey(peer, 0, 100+i), indexValue(2, 1700000100+i))
			}
			exec("COMMIT")
			exec("PRAGMA wal_checkpoint(TRUNCATE)")
			exec("DELETE FROM t4")
			exec("PRAGMA wal_checkpoint(TRUNCATE)")
		})
		if fl := binary.BigEndian.Uint32(files["db"][36:]); fl == 0 {
			t.Fatal("the store has no freelist page: the probe proves nothing")
		}
		got := indexRowsDelivered(t, files, claims)
		fromFreelist := 0
		for _, d := range got {
			if d.origin != sqlitefile.OriginFreelistLeaf {
				continue
			}
			fromFreelist++
			// one table of this shape here, so a fit names t4; the host then cannot decide the relation (design §4.2)
			if d.basis != sqlitefile.BasisFit || d.relation != sqlitefile.RelUnknown {
				t.Errorf("a freelist t4 row: basis %q, relation %q, want %q %q", d.basis, d.relation, sqlitefile.BasisFit, sqlitefile.RelUnknown)
			}
		}
		// The observed value (plan 4I6c Task 1, ruling Q7; design §4.2 expected 0): every cell of the one freelist leaf
		// page (the other freed page is the trunk), named t4 by an unambiguous fit in a store whose only WITHOUT ROWID
		// table is t4. Task 8's limitation wording follows.
		const observed = 151
		if fromFreelist != observed {
			t.Errorf("%d t4 rows delivered from freelist pages (of %d delivered), observed %d", fromFreelist, len(got), observed)
		}
	})
}

// ft41Probe is a Go-built store for the plan 4I6d Task 1 probe: the engine (modernc.org/sqlite) writes it with the app's
// statements (facts.tsv ddl.binary.compact for t4, ddl.fts as written, fts.write.insert one row per transaction,
// fts.write.remove after PRAGMA secure_delete=1 as fullTextRemove sets it, secure.fts.remove), in WAL mode with no
// automatic checkpoint. The removed item's content row lies in the main file only: its removal sits in WAL frames.
// The page size is 2048 so that every full ft41_data leaf (fts5.default.pgsz 4050 bytes) is a cell with overflow
// pages. blocks are the engine's ft41_data rows, read on the open connection.
type ft41Probe struct {
	files     map[string][]byte
	blocks    map[int64][]byte
	sourceID  string
	liveKey   []byte
	absentKey []byte
	removed   string // the removed item's itemId
	long      string // the itemId of the 3,000-token item, still live
}

func buildFT41Probe(t *testing.T) ft41Probe {
	t.Helper()
	const pin = "24638bc"
	sub := func(key, id string) string { // the facts.tsv statement at the pin for table id
		v, ok := factRows(t, key)[pin]
		if !ok {
			t.Fatalf("facts.tsv: no %s at the pin", key)
		}
		return strings.ReplaceAll(v, "<id>", id)
	}
	pr := ft41Probe{
		blocks: map[int64][]byte{}, liveKey: indexKey(4000002, 0, 1), absentKey: indexKey(4000002, 0, 9),
		removed: "p4000002a0b1", long: "p4000002a0b2",
	}
	words := make([]string, 3000)
	for i := range words {
		words[i] = "w" + strconv.Itoa(i)
	}
	p := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("PRAGMA page_size = 2048")
	exec("PRAGMA journal_mode = WAL")
	exec("PRAGMA wal_autocheckpoint = 0")
	exec("PRAGMA secure_delete = OFF") // the connection's setting at open (facts.tsv secure.pragma)
	exec(sub("ddl.binary.compact", "4"))
	exec(sub("ddl.fts", "41"))
	exec("INSERT INTO t4 VALUES (?, ?)", pr.liveKey, indexValue(2, 1700000001))
	insert := sub("fts.write.insert", "41")
	exec(insert, "p4000002", pr.removed, "alpha secret words", "t1")
	exec(insert, "p4000002", pr.long, strings.Join(words, " "), "t1")
	exec("PRAGMA wal_checkpoint(TRUNCATE)")
	exec("PRAGMA secure_delete = 1")
	exec(sub("fts.write.remove", "41"), pr.removed)
	if err := db.QueryRow("SELECT fts5_source_id()").Scan(&pr.sourceID); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT id, block FROM ft41_data")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		pr.blocks[id] = b
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	pr.files = map[string][]byte{}
	for role, name := range map[string]string{"db": p, "wal": p + "-wal"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		pr.files[role] = b
	}
	if len(pr.files["wal"]) == 0 {
		t.Fatal("the engine left an empty WAL: the probe proves nothing")
	}
	return pr
}

// TestFTS5StoreReachesTheTypedPass (PASSES ON ARRIVAL; plan 4I6d Task 1, the typed-path probe; design §4.5, §7.1;
// rulings Q7, Q8, BC3, BC4, plan call P1): on an engine-built ft41 store, (a) the typed recovery pass hands a stub
// mapping claiming ft41_content the content row removed in the WAL, a concrete sqlitedb.Row labelled
// absent-from-live; (b) a sqlitedb.Context reads ft41_data rows byte-equal to the engine's blocks, an overflowing
// leaf included; (c) Context.Match on t4.key fails with ErrWithoutRowid (P1's premise); (d) Table.GetByKey on t4 finds
// a live key and misses an absent one; (e) a scan of ft41_config yields ('version', 4); (f) the census lists ft41 with
// the SQL of facts.tsv ddl.fts.stored at id 41. The engine's fts5_source_id equals facts.tsv fts5.source_id. Mutation
// (shown in the Task 1 report): with ft41_content dropped from the stub's claims, (a) fails.
func TestFTS5StoreReachesTheTypedPass(t *testing.T) {
	pr := buildFT41Probe(t)
	if want := factRows(t, "fts5.source_id")["24638bc"]; pr.sourceID != want {
		t.Fatalf("the engine's fts5_source_id is %q, facts.tsv fts5.source_id %q", pr.sourceID, want)
	}

	t.Run("a typed pass", func(t *testing.T) {
		claims := []parse.TableClaim{{Role: "db", Table: "ft41_content"}}
		var removed []sqlitedb.Row
		ms := []parse.TableMapping{{Table: "ft41_content", Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
			r, ok := row.(sqlitedb.Row)
			if !ok {
				t.Errorf("a delivered ft41_content row is a %T, not a sqlitedb.Row", row)
				return nil, nil
			}
			if item, _ := r.Text(m.Column("ft41_content", "c1")); string(item) == pr.removed {
				removed = append(removed, r)
			}
			return nil, nil
		}}}
		h := parsertest.NewHarness(t)
		e := &typedEmitter{notes: map[string]string{}}
		if _, err := recrunRun(t, h, bundleOf(h, pr.files, appRemote, appLogical), e, ms, claims); err != nil {
			t.Fatal(err)
		}
		if len(removed) == 0 {
			t.Fatal("the removed item's content row was not delivered")
		}
		for _, r := range removed {
			if rec := r.Recovered(); rec == nil || rec.Relation != sqlitefile.RelAbsentFromLive {
				t.Errorf("the removed item's content row carries %+v, want relation %q", rec, sqlitefile.RelAbsentFromLive)
			}
		}
	})

	h := parsertest.NewHarness(t)
	in := bundleOf(h, pr.files, appRemote, appLogical).Input(h, iostelegram.Parser{}, false)
	wal := in.Artifacts["wal"]
	files := sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size, WAL: wal.R, WALSize: wal.Size}
	db, err := sqlitedb.Open(t.Context(), files, in.Budget)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Release()

	t.Run("b leaves through the context", func(t *testing.T) {
		mc := sqlitedb.NewContext(t.Context(), db, in, nil)
		defer mc.Close()
		col := mc.Column("ft41_data", "block")
		if _, ok := pr.blocks[1<<37|1]; !ok || col < 0 {
			t.Fatalf("the engine wrote no ft41_data row %d (block column %d)", int64(1<<37|1), col)
		}
		overflow := 0
		for id, want := range pr.blocks {
			row, found, err := mc.Get("ft41_data", id)
			if err != nil || !found {
				t.Errorf("Get(ft41_data, %d): found %v, %v", id, found, err)
				continue
			}
			got, _ := row.Blob(col)
			if !bytes.Equal(got, want) {
				t.Errorf("ft41_data %d: %d bytes read, the engine's block is %d bytes", id, len(got), len(want))
			}
			if len(want) > 2048 { // larger than a page: the cell has overflow pages
				overflow++
			}
		}
		if overflow == 0 {
			t.Error("no ft41_data leaf overflows its page: the probe proves nothing about overflow pages")
		}
	})

	t.Run("c Match on t4", func(t *testing.T) {
		mc := sqlitedb.NewContext(t.Context(), db, in, nil)
		defer mc.Close()
		if _, err := mc.Match("t4", "key", sqlitedb.LiteralBlobKey(pr.liveKey)); !errors.Is(err, sqlitedb.ErrWithoutRowid) {
			t.Errorf("Match(t4, key): %v, want an error wrapping ErrWithoutRowid (plan call P1)", err)
		}
	})

	t.Run("d GetByKey on t4", func(t *testing.T) {
		tb, err := db.Table(t.Context(), "t4", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			key  []byte
			want bool
		}{{pr.liveKey, true}, {pr.absentKey, false}} {
			if _, found, err := tb.GetByKey(t.Context(), sqlitedb.LiteralBlobKey(c.key)); err != nil || found != c.want {
				t.Errorf("GetByKey(%x): found %v, %v; want found %v", c.key, found, err, c.want)
			}
		}
	})

	t.Run("e config scan", func(t *testing.T) {
		tb, err := db.Table(t.Context(), "ft41_config", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := tb.Scan(t.Context(), func(r sqlitedb.Row) error {
			k, _ := r.Text(tb.Col("k"))
			v, _ := r.Int(tb.Col("v"))
			got = append(got, string(k)+"="+strconv.FormatInt(v, 10))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{"version=4"}) {
			t.Errorf("ft41_config holds %v, want [version=4] (facts.tsv fts5.version)", got)
		}
	})

	t.Run("f census", func(t *testing.T) {
		rep, err := census.Take(t.Context(), files, in.Budget, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := strings.ReplaceAll(factRows(t, "ddl.fts.stored")["24638bc"], "<id>", "41")
		var got []string
		for _, o := range rep.Objects {
			if o.Name == "ft41" {
				got = append(got, o.SQL)
			}
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("the census lists ft41 with %q, want one object with %q (facts.tsv ddl.fts.stored)", got, want)
		}
	})
}
