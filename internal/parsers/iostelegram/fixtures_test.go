package iostelegram_test

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The fixtures are written by tools/fixtures/telegram_ios.py (plan 4I6 Task 4); every test here reads
// them as committed files, on temp copies for the engine.

const factsPath = "../../../tools/fixtures/schemas/telegram-ios/facts.tsv"

var engineVariants = []string{
	"tgios-main", "tgios-deleted", "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch", "tgios-hostile", "tgios-securedelete", "tgios-indextrace",
	"tgios-fts", "tgios-fts-sd", "tgios-fts-undecided", "tgios-fts-wal", "tgios-fts-hostile",
}

func gunzip(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return b
}

// openVariant copies the variant's files to a temp directory and opens them in the engine.
func openVariant(t *testing.T, name string) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "store.db")
	if err := os.WriteFile(p, gunzip(t, filepath.Join("testdata", name+".db.gz")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("testdata", name+".db-wal.gz")); err == nil {
		if err := os.WriteFile(p+"-wal", gunzip(t, filepath.Join("testdata", name+".db-wal.gz")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// ddlForms reads the ddl.* rows of facts.tsv with "IF NOT EXISTS" removed (SQLite stores the statement without it).
func ddlForms(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	forms := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) > 1 && strings.HasPrefix(f[0], "ddl.") {
			forms[strings.TrimPrefix(f[0], "ddl.")] = strings.ReplaceAll(f[1], " IF NOT EXISTS", "")
		}
	}
	return forms
}

// pinnedForms is the ddl.* form of t4, t6 and t14 from their facts.tsv rows at the pin: table.keytype.<t> (int64 or
// binary) and table.compact.<t> (rowid, or without-rowid for the .compact form).
func pinnedForms(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	key, compact := map[string]string{}, map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 || f[2] != "24638bc" {
			continue
		}
		if tab, ok := strings.CutPrefix(f[0], "table.keytype."); ok {
			key[tab] = f[1]
		}
		if tab, ok := strings.CutPrefix(f[0], "table.compact."); ok {
			compact[tab] = f[1]
		}
	}
	out := map[string]string{}
	for _, tab := range []string{"t4", "t6", "t14"} {
		form := key[tab]
		if compact[tab] == "without-rowid" {
			form += ".compact"
		}
		out[tab] = form
	}
	return out
}

func masterSQL(t *testing.T, db *sql.DB, table string) (string, bool) {
	t.Helper()
	var s string
	err := db.QueryRow("select sql from sqlite_master where name = ?", table).Scan(&s)
	if err == sql.ErrNoRows {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, true
}

func blobRows(t *testing.T, db *sql.DB, q string) [][]byte {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out [][]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestTelegramIOSFixtureSchemas pins the stores' shapes (design 15; ruling C6: the pin's DDL; the key material of
// design 12 sits in the two tables the parser never requests; plan 4I6b Task 10: tgios-securedelete has no t14; plan
// 4I6c Task 5: tgios-indextrace holds t0, t2, t4, t6, t7 and t14 only; plan 4I6d Task 8: the text-index variants hold
// every table, t4 included, but t18).
func TestTelegramIOSFixtureSchemas(t *testing.T) {
	forms := ddlForms(t)
	pinned := pinnedForms(t)
	if pinned["t4"] != "binary.compact" || pinned["t6"] != "binary" || pinned["t14"] != "int64" {
		t.Fatalf("facts.tsv gives the forms %v (t4 binary.compact, t6 binary, t14 int64 at the pin)", pinned)
	}
	for _, v := range engineVariants {
		t.Run(v, func(t *testing.T) {
			db := openVariant(t, v)
			want := map[string]string{
				"t0": forms["int64"], "t2": forms["int64"], "t7": forms["binary"], "t16": forms["binary.compact"],
				"t6": forms[pinned["t6"]], "t14": forms[pinned["t14"]], // plan 4I6b Task 4: the facts' compaction and key type
			}
			switch v {
			case "tgios-securedelete":
				want["t4"] = forms[pinned["t4"]] // WITHOUT ROWID
				delete(want, "t14")              // plan 4I6b Task 10: no read state was stored (no-read-state-table)
				if _, ok := masterSQL(t, db, "t14"); ok {
					t.Error("tgios-securedelete has a t14")
				}
			case "tgios-indextrace":
				// plan 4I6c Task 5: t0, t2, t4, t6, t7 and t14 only (no key material in t1 or t13, no t16)
				want["t4"] = forms[pinned["t4"]]
				delete(want, "t16")
				for _, tab := range []string{"t1", "t13", "t16"} {
					if _, ok := masterSQL(t, db, tab); ok {
						t.Errorf("tgios-indextrace has a %s", tab)
					}
				}
			default:
				if slices.Contains(ftsVariants, v) {
					want["t4"] = forms[pinned["t4"]]
					want["ft41"] = strings.ReplaceAll(forms["fts"], "ft<id>", "ft41")
					if _, ok := masterSQL(t, db, "t18"); ok {
						t.Errorf("%s has a t18", v)
					}
				} else if _, ok := masterSQL(t, db, "t4"); ok {
					t.Error("t4 exists outside tgios-securedelete, tgios-indextrace and the text-index variants")
				}
			}
			if v == "tgios-sigmismatch" {
				want["t7"] = forms["binary.compact"] // created against its pin
			}
			for tab, form := range want {
				if v == "tgios-nosig" && tab == "t7" {
					continue
				}
				got, ok := masterSQL(t, db, tab)
				if !ok {
					t.Fatalf("%s is missing", tab)
				}
				if exp := strings.ReplaceAll(form, "t<id>", tab); got != exp {
					t.Errorf("%s: sqlite_master SQL %q, want %q", tab, got, exp)
				}
			}
			if _, ok := masterSQL(t, db, "t7"); v == "tgios-nosig" && ok {
				t.Error("tgios-nosig has a t7")
			}
			ver := blobRows(t, db, "select value from t0 where key = 1")
			switch v {
			case "tgios-noversion":
				if len(ver) != 0 {
					t.Errorf("t0 key 1 is present: %x", ver)
				}
			case "tgios-v24":
				if len(ver) != 1 || !bytes.Equal(ver[0], []byte{0x18, 0, 0, 0}) {
					t.Errorf("t0 key 1 = %x, want 18000000", ver)
				}
			default:
				if len(ver) != 1 || !bytes.Equal(ver[0], []byte{0x19, 0, 0, 0}) {
					t.Errorf("t0 key 1 = %x, want 19000000", ver)
				}
			}
			if v == "tgios-main" {
				// the scenario rows MR1-MR8 and RS1-RS5 (plan 4I6b "Fixture scenario additions"); MR9 (plan 4I6c)
				for tab, n := range map[string]int{"t6": 9, "t14": 5} {
					if got := len(blobRows(t, db, "select value from "+tab)); got != n {
						t.Errorf("%s holds %d rows, want %d", tab, got, n)
					}
				}
			}
			if v == "tgios-indextrace" {
				return
			}
			// K1 and K2 (design 12): key material in t1 and t13 of every store but tgios-indextrace
			a5 := bytes.Repeat([]byte{0xA5}, 32)
			for tab, n := range map[string]string{"t1": "1", "t13": "2"} {
				rows := blobRows(t, db, "select value from "+tab)
				if len(rows) == 0 {
					t.Fatalf("%s holds no rows", tab)
				}
				if !bytes.Contains(rows[0], []byte("TGIOS-KEYMATERIAL-"+n)) || !bytes.Contains(rows[0], a5) {
					t.Errorf("%s: no pattern %s with a 32-byte 0xA5 key in its first row", tab, n)
				}
			}
		})
	}
}

type noBudget struct{}

func (noBudget) Alloc(int64) error { return nil }
func (noBudget) Free(int64)        {}

// TestTelegramIOSFixtureValuesDecode: the values the encoder wrote (from the facts) are accepted by the Go reader
// (written independently from the facts): every t7 entry reads whole, every attribute and media item and every t2
// value checks, with the sealed classes of the facts never walked.
func TestTelegramIOSFixtureValuesDecode(t *testing.T) {
	sealed := map[uint32]bool{}
	for _, n := range []string{
		"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
		"AuthorizedAccountState", "UnauthorizedAccountState",
	} {
		sealed[postbox.TypeHash(n)] = true
	}
	o := postbox.Opts{Budget: noBudget{}, Sealed: func(h uint32) bool { return sealed[h] }}
	db := openVariant(t, "tgios-main")
	entries := blobRows(t, db, "select value from t7")
	if len(entries) != 60 {
		t.Fatalf("t7 holds %d rows, want 60 (M1-M24, C1-C6, M30-M37, M40-M57, M60-M62, M64)", len(entries))
	}
	polls := 0
	for i, v := range entries {
		e, err := postbox.ReadMessageEntry(v, o)
		if err != nil || e.Done != postbox.FEnd {
			t.Fatalf("t7 row %d: done %v, err %v", i, e.Done, err)
		}
		for _, item := range append(append([][]byte{}, e.Attributes...), e.Media...) {
			if _, _, err := postbox.ReadRoot(item, o); err != nil {
				t.Errorf("t7 row %d: an embedded object does not check: %v", i, err)
			}
		}
		if string(e.Text) == "Poll" {
			polls++
			pollIDIs(t, "M48", e.Media, o, postbox.MediaRef{Namespace: 0, ID: 900})
		}
	}
	if polls != 1 {
		t.Errorf("%d t7 rows hold M48's text, want 1", polls)
	}
	peers := blobRows(t, db, "select value from t2")
	if len(peers) != 11 {
		t.Fatalf("t2 holds %d rows, want 11", len(peers))
	}
	for i, v := range peers {
		if _, root, err := postbox.ReadRoot(v, o); err != nil || root.Flags&postbox.FlagTrailingBytes != 0 {
			t.Errorf("t2 row %d: %v (flags %v)", i, err, root.Flags)
		}
	}
	mediaValuesDecode(t, db, o)
	readStatesDecode(t, db, o)
}

// mediaValuesDecode (plan 4I6b Task 4): every t6 row of tgios-main (MR1-MR8) reads by ReadMediaEntry to the kind the
// scenario gives its key, whole and without trailing bytes; a Direct medium's root object checks.
func mediaValuesDecode(t *testing.T, db *sql.DB, o postbox.Opts) {
	t.Helper()
	want := map[int64]postbox.MediaKind{
		555: postbox.MediaDirect, 556: postbox.MediaReference, 558: postbox.MediaReference, 559: postbox.MediaReference,
		560: postbox.MediaReference, 561: postbox.MediaDirect, 562: postbox.MediaDirect, 563: postbox.MediaDirect,
		564: postbox.MediaDirect, // MR9 (plan 4I6c Task 5): a Direct TelegramMediaPoll
	}
	rows, err := db.Query("select key, value from t6")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := map[int64]bool{}
	for rows.Next() {
		var k, v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		if len(k) != 12 || binary.BigEndian.Uint32(k) != 0 {
			t.Errorf("t6 key %x is not a namespace-0 media key", k)
			continue
		}
		id := int64(binary.BigEndian.Uint64(k[4:])) //nolint:gosec // G115: the wire int64
		kind, ok := want[id]
		if !ok {
			t.Errorf("t6 key %x is not a scenario row", k)
			continue
		}
		seen[id] = true
		e, err := postbox.ReadMediaEntry(v)
		if err != nil || e.Kind != kind || e.Flags != 0 {
			t.Errorf("t6 (0, %d): kind %d flags %v err %v, want kind %d", id, e.Kind, e.Flags, err, kind)
			continue
		}
		if kind == postbox.MediaDirect {
			if !e.HasRefCount {
				t.Errorf("t6 (0, %d): no reference count", id)
			}
			if _, root, err := postbox.ReadRoot(e.Object, o); err != nil || root.Flags&postbox.FlagTrailingBytes != 0 {
				t.Errorf("t6 (0, %d): the medium does not check: %v", id, err)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(want) {
		t.Errorf("t6 holds the scenario rows %v, want %d", seen, len(want))
	}
}

// readStatesDecode (plan 4I6b Task 4): every t14 row of tgios-main reads by ReadPeerReadStates as the scenario gives
// it: RS1 (user 1000002) and RS5 (self) one id-based state, RS2 (group 2000001) one index-based state, RS3 (secret chat
// 4000001) ErrKind, RS4 (community 3000002) two namespace-0 states flagged FlagDuplicateNamespace.
func readStatesDecode(t *testing.T, db *sql.DB, o postbox.Opts) {
	t.Helper()
	pack := func(ns int32, id int64) int64 { return postbox.PeerID{Namespace: ns, ID: id}.Pack() }
	rs1, rs2, rs3, rs4, rs5 := pack(0, 1000002), pack(1, 2000001), pack(3, 4000001), pack(2, 3000002), pack(0, 1000001)
	rows, err := db.Query("select key, value from t14")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var k int64
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		seen++
		r, err := postbox.ReadPeerReadStates(v, o)
		o.Budget.Free(r.Charged())
		switch k {
		case rs1, rs5:
			if err != nil || len(r.States) != 1 || r.States[0].Kind != 0 || r.States[0].Namespace != 0 || r.Flags != 0 {
				t.Errorf("t14 %d: %+v, %v, want one id-based namespace-0 state", k, r, err)
			}
		case rs2:
			if err != nil || len(r.States) != 1 || r.States[0].Kind != 1 || !r.States[0].MarkedUnread() || r.Flags != 0 {
				t.Errorf("t14 %d: %+v, %v, want one index-based state marked unread", k, r, err)
			}
		case rs3:
			if !errors.Is(err, postbox.ErrKind) {
				t.Errorf("t14 %d: %v, want ErrKind", k, err)
			}
		case rs4:
			if err != nil || len(r.States) != 2 || r.Flags&postbox.FlagDuplicateNamespace == 0 {
				t.Errorf("t14 %d: %+v, %v, want two states flagged FlagDuplicateNamespace", k, r, err)
			}
		default:
			t.Errorf("t14 key %d is not a scenario row", k)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != 5 {
		t.Errorf("t14 holds %d rows, want 5 (RS1-RS5)", seen)
	}
}

// pollIDIs checks that items (root objects) hold exactly one TelegramMediaPoll whose i is the 12-byte MediaId want
// (plan 4I6c Task 5: the poll's id is a MediaId; the key material K12 moved to the option and voter ids).
func pollIDIs(t *testing.T, row string, items [][]byte, o postbox.Opts, want postbox.MediaRef) {
	t.Helper()
	n := 0
	for _, item := range items {
		val, root, err := postbox.ReadRoot(item, o)
		if err != nil || root.Hash != postbox.TypeHash("TelegramMediaPoll") {
			continue
		}
		n++
		f, st, err := root.Find("i")
		if err != nil || st != postbox.Unique {
			t.Errorf("%s: the poll's i is %v (%v)", row, st, err)
		} else if got, err := postbox.ParseMediaID(f.Bytes); err != nil || got != want {
			t.Errorf("%s: the poll's i %x reads as %+v (%v), want the MediaId %+v", row, f.Bytes, got, err, want)
		}
		o.Budget.Free(val.Charged())
	}
	if n != 1 {
		t.Errorf("%s: %d TelegramMediaPoll items, want 1", row, n)
	}
}

// TestTelegramIOSStageCFixtureRows (plan 4I6c Task 5, design 7.2, the plan's "Fixture scenario additions"): the new
// variant tgios-indextrace loads with its expectation and its main file holds IT7's 16-byte t4 key (a checkpointed
// delete whose cell stays in a live page's free space); tgios-main holds MR9, a Direct TelegramMediaPoll at (0, 564)
// whose i is that MediaId, and the six t18 rows CU1-CU6 keyed by the packed ids of users 1000002-1000006 and 1000009,
// each a root of the class the scenario gives it; tgios-securedelete and tgios-indextrace have no t18.
func TestTelegramIOSStageCFixtureRows(t *testing.T) {
	parsertest.LoadFixture(t, "testdata", "tgios-indextrace")
	main := gunzip(t, filepath.Join("testdata", "tgios-indextrace.db.gz"))
	if it7 := indexKey(postbox.PeerID{Namespace: 0, ID: 1000007}.Pack(), 0, 7); !bytes.Contains(main, it7) {
		t.Errorf("IT7: the main file of tgios-indextrace lacks its 16-byte t4 key %x", it7)
	}
	o := postbox.Opts{Budget: noBudget{}}
	db := openVariant(t, "tgios-main")
	mr9 := blobRows(t, db, "select value from t6 where key = x'000000000000000000000234'") // (0, 564)
	if len(mr9) != 1 {
		t.Fatalf("t6 (0, 564): %d rows, want MR9", len(mr9))
	}
	e, err := postbox.ReadMediaEntry(mr9[0])
	if err != nil || e.Kind != postbox.MediaDirect {
		t.Fatalf("MR9: kind %d, %v; want a Direct entry", e.Kind, err)
	}
	pollIDIs(t, "MR9", [][]byte{e.Object}, o, postbox.MediaRef{Namespace: 0, ID: 564})
	wantClass := map[int64]uint32{
		1000002: postbox.TypeHash("CachedUserData"), 1000003: postbox.TypeHash("CachedUserData"),
		1000004: postbox.TypeHash("CachedUserData"), 1000005: postbox.TypeHash("CachedUserData"),
		1000006: postbox.TypeHash("CachedGroupData"), 1000009: postbox.TypeHash("NotACachedClass"),
	}
	rows, err := db.Query("select key, value from t18 order by key")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := 0
	for rows.Next() {
		var k int64
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		seen++
		h, ok := wantClass[k]
		if !ok {
			t.Errorf("t18 key %d is not CU1-CU6", k)
			continue
		}
		if postbox.SplitPeerID(k) != (postbox.PeerID{Namespace: 0, ID: k, Canonical: true}) {
			t.Errorf("t18 key %d is not a canonical user peer", k)
		}
		if _, root, err := postbox.ReadRoot(v, o); err != nil || root.Hash != h {
			t.Errorf("t18 %d: root hash %#x (%v), want %#x", k, root.Hash, err, h)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen != len(wantClass) {
		t.Errorf("t18 holds %d rows, want %d (CU1-CU6)", seen, len(wantClass))
	}
	for _, v := range []string{"tgios-securedelete", "tgios-indextrace"} {
		if _, ok := masterSQL(t, openVariant(t, v), "t18"); ok {
			t.Errorf("%s has a t18 (no-cached-data-table)", v)
		}
	}
}

// TestTelegramIOSHostilePollX117IsWhole (plan 4I6c Task 5 fix round 1, ruling T5a, design 6.6): X117's poll reads as
// one whole value (ReadRoot checks it once, so a cut would lose the whole poll) and its rs.v holds two entries, the
// first with a Bytes i and the second with an i written as Int32: an entry whose i cannot be read.
func TestTelegramIOSHostilePollX117IsWhole(t *testing.T) {
	o := postbox.Opts{Budget: noBudget{}}
	found := 0
	for _, v := range blobRows(t, openVariant(t, "tgios-hostile"), "select value from t7") {
		e, err := postbox.ReadMessageEntry(v, o)
		if err != nil {
			continue
		}
		for _, item := range e.Media {
			_, root, err := postbox.ReadRoot(item, o)
			if err != nil || root.Hash != postbox.TypeHash("TelegramMediaPoll") {
				continue
			}
			if q, st, _ := root.Find("t"); st != postbox.Unique || string(q.Bytes) != "X117?" {
				continue
			}
			found++
			rs, st, err := root.Find("rs")
			if err != nil || st != postbox.Unique || rs.Type != postbox.TObject {
				t.Fatalf("X117: rs is %v %v (%v), want one object", rs.Type, st, err)
			}
			vs, st, err := rs.Obj.Find("v")
			if err != nil || st != postbox.Unique || vs.Count != 2 {
				t.Fatalf("X117: rs.v is %v with %d entries (%v), want 2 entries", st, vs.Count, err)
			}
			for i, want := range []postbox.Type{postbox.TBytes, postbox.TInt32} {
				el, err := vs.Elem(i)
				if err != nil {
					t.Fatalf("X117: rs.v[%d]: %v", i, err)
				}
				if id, st, err := el.Obj.Find("i"); err != nil || st != postbox.Unique || id.Type != want {
					t.Errorf("X117: rs.v[%d].i is %v %v (%v), want %v", i, id.Type, st, err, want)
				}
			}
		}
	}
	if found != 1 {
		t.Errorf("tgios-hostile: %d whole polls titled X117?, want 1", found)
	}
}

// TestTelegramIOSSecureDeleteFixture (plan 4I6b Task 4, design 7.2, rulings A4 and F9): tgios-securedelete deletes as
// the app does (facts.tsv secure.pragma, secure.t4.*, secure.t6.*, secure.t7.*): the t4 rows of SD1 and SD2 were freed
// with secure_delete off, so the main file still holds their 16-byte keys, and their t7 rows with it on, so it holds
// none of their text; SD3 and SD4 were written after the last checkpoint and deleted in the WAL, so only the -wal holds
// them; SD5's t6 row was deleted (pragma off) and its entry rewritten in place (an upsert, no remove) after the last
// checkpoint, so the main file still holds its earlier entry as a live cell under the WAL's newer frame (Task 5 fix
// round 1), while no live view value holds it; SD6 is live.
func TestTelegramIOSSecureDeleteFixture(t *testing.T) {
	main := gunzip(t, filepath.Join("testdata", "tgios-securedelete.db.gz"))
	wal := gunzip(t, filepath.Join("testdata", "tgios-securedelete.db-wal.gz"))
	db := openVariant(t, "tgios-securedelete")
	peer := postbox.PeerID{Namespace: 0, ID: 1000005}.Pack()
	t4key := func(id int32) []byte {
		k := binary.BigEndian.AppendUint64(nil, uint64(peer)) //nolint:gosec // G115: the packed peer's bits
		k = binary.BigEndian.AppendUint32(k, 0)
		return binary.BigEndian.AppendUint32(k, uint32(id)) //nolint:gosec // G115: the wire int32
	}
	liveT4 := blobRows(t, db, "select key from t4")
	for _, id := range []int32{1, 2} {
		k := t4key(id)
		if !bytes.Contains(main, k) {
			t.Errorf("SD%d: the main file lacks its 16-byte t4 key %x (freed with secure_delete off)", id, k)
		}
		if slices.ContainsFunc(liveT4, func(b []byte) bool { return bytes.Equal(b, k) }) {
			t.Errorf("SD%d: its t4 key is live", id)
		}
	}
	for _, n := range []string{"1", "2", "3", "4"} {
		if bytes.Contains(main, []byte("TGIOS-SD-"+n)) {
			t.Errorf("the main file holds TGIOS-SD-%s", n)
		}
	}
	for _, n := range []string{"3", "4"} {
		if !bytes.Contains(wal, []byte("TGIOS-SD-"+n)) {
			t.Errorf("the -wal lacks TGIOS-SD-%s", n)
		}
	}
	live := blobRows(t, db, "select value from t7")
	if len(live) != 2 {
		t.Errorf("t7 holds %d live rows, want 2 (SD5, SD6)", len(live))
	}
	has := func(s string) bool {
		return slices.ContainsFunc(live, func(b []byte) bool { return bytes.Contains(b, []byte(s)) })
	}
	if !has("TGIOS-SD-6") || !has("TGIOS-SD-5") {
		t.Error("SD5 or SD6 is not live")
	}
	// SD5's earlier entry: its text, no attribute, no medium, one media ref (0, 601) to the t6 row deleted before it
	early := binary.LittleEndian.AppendUint32(nil, 10)
	early = append(early, "TGIOS-SD-5"...)
	early = binary.LittleEndian.AppendUint32(early, 0)
	early = binary.LittleEndian.AppendUint32(early, 0)
	early = binary.LittleEndian.AppendUint32(early, 1)
	early = binary.LittleEndian.AppendUint32(early, 0)
	early = binary.LittleEndian.AppendUint64(early, 601)
	if !bytes.Contains(main, early) {
		t.Error("the main file lacks SD5's earlier entry")
	}
	for tab, q := range map[string]string{"t7": "select value from t7", "t6": "select value from t6", "t4": "select value from t4"} {
		if slices.ContainsFunc(blobRows(t, db, q), func(b []byte) bool { return bytes.Contains(b, early) }) {
			t.Errorf("a live %s value holds SD5's earlier entry", tab)
		}
	}
	if len(blobRows(t, db, "select value from t6")) != 0 {
		t.Error("t6 holds a live row: SD3's and SD5's media rows were deleted")
	}
	secureDeleteRecoverFacts(t)
}

// secureDeleteRecoverFacts (plan 4I6b Task 5, rulings A4, F9 and F20) pins the typed recovery oracle of
// tgios-securedelete: a typed t7 record from the main file is an earlier version of a live message (raw.live_key_state
// present), never a deletion, and SD5's earlier entry is one (a main-file cell under the WAL's newer frame, origin
// db-under-wal); SD3 and SD4 come back from the -wal; SD1 and SD2, secure-deleted and checkpointed, never come back from
// the main file; the claim is t7, t4 (plan 4I6c Task 8, the stated move) and ft41_content (plan 4I6d Task 10; no row
// of it is recovered here), never t6, so the recovered t6 cells are no typed record and the t4 cells are message-index
// traces of SD3 and SD4 only, never a message with content (PASSES ON ARRIVAL for the claim; mutation: claimed t6 in
// the oracle's file fails it).
func secureDeleteRecoverFacts(t *testing.T) {
	t.Helper()
	want := parsertest.LoadRecoverExpect(t, "testdata", "tgios-securedelete")
	if !slices.Equal(want.Claimed, []string{"t7", "t4", "ft41_content"}) {
		t.Errorf("the oracle claims %v, want t7, t4 and ft41_content (t6 is not claimed, ruling Q8; t4 since plan 4I6c, ft41_content since plan 4I6d)", want.Claimed)
	}
	traced := map[string]bool{}
	fromWAL, fromDB := map[string]bool{}, map[string]bool{}
	for _, r := range want.Records {
		body := ""
		if r.Record.Body != nil {
			body = *r.Record.Body
		}
		raw, _ := r.Record.Payload["raw"].(map[string]any)
		id := fmt.Sprintf("%s %q (%s page %d offset %d)", r.Table, body, r.File, r.Page, r.Offset)
		switch {
		case r.Table == "t4" && r.Record.Type == "message" && body == "" && raw["trace"] == "message-index":
			traced[fmt.Sprint(raw["namespace"], ":", raw["id"])] = true
		case r.Table != "t7" || r.Record.Type != "message":
			t.Errorf("%s: a typed %s record of table %s", id, r.Record.Type, r.Table)
		case r.Record.Deleted:
			t.Errorf("%s: a recovered record presented as deleted (ruling A4)", id)
		case r.File == "db" && (body == "TGIOS-SD-1" || body == "TGIOS-SD-2"):
			t.Errorf("%s: a secure-deleted row came back from the main file", id)
		case r.File == "db" && raw["live_key_state"] != "present":
			t.Errorf("%s: a main-file record with live_key_state %v, want present (an earlier version of a live message)", id, raw["live_key_state"])
		case r.File == "db":
			fromDB[body] = true
		case r.File == "wal":
			fromWAL[body] = true
		}
	}
	for _, d := range want.Digests {
		if d.Table != "t7" && d.Table != "t4" {
			t.Errorf("a typed recovery digest of table %s", d.Table)
		}
	}
	if len(traced) != 2 || !traced["0:3"] || !traced["0:4"] {
		t.Errorf("message-index traces of %v, want SD3 and SD4 (0:3, 0:4) only", traced)
	}
	if !fromDB["TGIOS-SD-5"] {
		t.Error("SD5's earlier entry does not come back from the main file")
	}
	for _, body := range []string{"TGIOS-SD-3", "TGIOS-SD-4"} {
		if !fromWAL[body] {
			t.Errorf("%s does not come back from the -wal", body)
		}
	}
}

// TestTelegramIOSHostileRowsAreCutAtEveryBoundary: X101... are strict prefixes of X100 (M13's entry), one per field
// boundary and one inside each multi-byte field.
func TestTelegramIOSHostileRowsAreCutAtEveryBoundary(t *testing.T) {
	const cuts = 21 // the 12 field starts and 9 inside cuts of M13's entry (field_offsets of the encoder)
	db := openVariant(t, "tgios-hostile")
	rows, err := db.Query("select key, value from t7 order by rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var full []byte
	var cut [][]byte
	for rows.Next() {
		var k, v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		if len(k) != 20 {
			continue
		}
		id := int32(binary.BigEndian.Uint32(k[16:])) //nolint:gosec // G115: the wire int32
		switch {
		case id == 100:
			full = v
		case id > 100:
			cut = append(cut, v)
		}
	}
	if len(cut) != cuts {
		t.Fatalf("%d cut rows, want %d", len(cut), cuts)
	}
	last := -1
	for i, c := range cut {
		if !bytes.HasPrefix(full, c) || len(c) >= len(full) || len(c) <= last {
			t.Errorf("cut %d (%d bytes) is not a longer strict prefix of the %d-byte entry", i, len(c), len(full))
		}
		last = len(c)
	}
}

func entropy(b []byte) float64 {
	var n [256]float64
	for _, c := range b {
		n[c]++
	}
	h := 0.0
	for _, c := range n {
		if c > 0 {
			p := c / float64(len(b))
			h -= p * math.Log2(p)
		}
	}
	return h
}

// TestTelegramIOSHeaderFixturesHaveTheirShape (design 5, plan scenario; ruling B14: synthetic shapes only).
func TestTelegramIOSHeaderFixturesHaveTheirShape(t *testing.T) {
	magic := []byte("SQLite format 3\x00")
	load := func(n string) []byte { return gunzip(t, filepath.Join("testdata", "headers", n+".bin.gz")) }
	frac := func(b []byte) bool { return b[21] == 64 && b[22] == 32 && b[23] == 32 }
	zero := func(b []byte) bool {
		for _, c := range b[72:92] {
			if c != 0 {
				return false
			}
		}
		return true
	}
	pageType := func(b byte) bool { return b == 0x02 || b == 0x05 || b == 0x0A || b == 0x0D }
	plain := load("plaintext")

	type shape struct {
		magic bool
		check func(t *testing.T, b []byte)
	}
	cipher := func(reserve byte, b100 func(byte) bool) func(*testing.T, []byte) {
		return func(t *testing.T, b []byte) {
			if b[20] != reserve || !frac(b) || zero(b) || !b100(b[100]) {
				t.Errorf("byte 20 %d, fractions %v, bytes 72-91 zero %v, byte 100 %#x", b[20], frac(b), zero(b), b[100])
			}
			if !bytes.Equal(b[:20], plain[:20]) || !bytes.Equal(b[21:32], plain[21:32]) {
				t.Error("bytes 0-31 are not the plaintext store's (byte 20 apart)")
			}
		}
	}
	notPage := func(b byte) bool { return !pageType(b) }
	shapes := map[string]shape{
		"plaintext": {true, func(t *testing.T, b []byte) {
			if b[20] != 0 || !frac(b) || !zero(b) || (b[100] != 0x0D && b[100] != 0x05) {
				t.Errorf("not a plaintext page 1: byte 20 %d, byte 100 %#x", b[20], b[100])
			}
		}},
		"cipher":            {true, cipher(80, notPage)},
		"cipher-pagetype":   {true, cipher(80, func(b byte) bool { return b == 0x0D })},
		"cipher-odd-size":   {true, cipher(80, notPage)},
		"cipher-reserve-12": {true, cipher(12, notPage)},
		"bad-pagesize": {true, func(t *testing.T, b []byte) {
			if ps := int(binary.BigEndian.Uint16(b[16:])); ps == 1 || (ps >= 512 && ps&(ps-1) == 0) {
				t.Errorf("page size %d is valid", ps)
			}
			onlyDiffers(t, b, plain, 16, 18) // bytes 0-15, 20, 21-23, 72-91, 100 and the size are the plaintext store's
		}},
		"bad-fractions": {true, func(t *testing.T, b []byte) {
			if frac(b) {
				t.Error("the payload fractions are valid")
			}
			onlyDiffers(t, b, plain, 21, 22)
		}},
		"mixed-high-entropy": {true, func(t *testing.T, b []byte) {
			ps := int(binary.BigEndian.Uint16(b[16:]))
			enc, schema := binary.BigEndian.Uint32(b[56:]), binary.BigEndian.Uint32(b[44:])
			if !frac(b) || schema < 1 || schema > 4 || enc < 1 || enc > 3 || !zero(b) || b[100] != 0x0D || int(b[20]) <= ps-480 {
				t.Errorf("not the mixed shape (H1-H3, P1-P4 hold, P5 fails): page size %d, reserve %d", ps, b[20])
			}
			if len(b)%ps != 0 || entropy(b[101:]) < 7.9 {
				t.Errorf("size %d, entropy %.2f", len(b), entropy(b[101:]))
			}
		}},
		"random": {false, func(t *testing.T, b []byte) {
			if entropy(b) < 7.9 {
				t.Errorf("entropy %.2f", entropy(b))
			}
		}},
		"text": {false, func(t *testing.T, b []byte) {
			if entropy(b) > 5 {
				t.Errorf("entropy %.2f", entropy(b))
			}
			for i, c := range b {
				if c < 0x20 || c > 0x7e {
					t.Fatalf("byte %d is %#x, not printable ASCII", i, c)
				}
			}
		}},
		"short": {true, func(t *testing.T, b []byte) {
			if len(b) != 100 || !bytes.Equal(b, plain[:100]) {
				t.Errorf("size %d, want the plaintext store's first 100 bytes", len(b))
			}
		}},
	}
	// the size of every shape (Task 4 review, carried to Task 5: asserted for each, not only the cipher shapes)
	sizes := map[string]int{
		"plaintext": len(plain), "cipher": 5 * 4096, "cipher-pagetype": 5 * 4096, "cipher-odd-size": 5*4096 - 77,
		"cipher-reserve-12": 5 * 4096, "bad-pagesize": len(plain), "bad-fractions": len(plain), "mixed-high-entropy": 4 * 4096,
		"random": 4 * 4096, "text": 6000, "short": 100,
	}
	files, err := filepath.Glob("testdata/headers/*.bin.gz")
	if err != nil || len(files) != len(shapes) {
		t.Fatalf("%d header fixtures on disk, %d described (%v)", len(files), len(shapes), err)
	}
	for name, s := range shapes {
		t.Run(name, func(t *testing.T) {
			b := load(name)
			if hasMagic := bytes.HasPrefix(b, magic); hasMagic != s.magic {
				t.Errorf("magic present %v, want %v", hasMagic, s.magic)
			}
			if want, ok := sizes[name]; !ok || len(b) != want {
				t.Errorf("size %d, want %d", len(b), want)
			}
			switch name {
			case "cipher", "cipher-pagetype", "cipher-reserve-12", "plaintext":
				if len(b)%4096 != 0 {
					t.Errorf("size %d is not a multiple of 4096", len(b))
				}
			case "cipher-odd-size":
				if len(b)%4096 == 0 {
					t.Errorf("size %d is a multiple of 4096", len(b))
				}
			}
			s.check(t, b)
		})
	}
}

// onlyDiffers fails unless b has plain's size and bytes everywhere but [from, to).
func onlyDiffers(t *testing.T, b, plain []byte, from, to int) {
	t.Helper()
	if len(b) != len(plain) || !bytes.Equal(b[:from], plain[:from]) || !bytes.Equal(b[to:], plain[to:]) || bytes.Equal(b[from:to], plain[from:to]) {
		t.Errorf("not the plaintext store with bytes %d-%d changed (size %d, plaintext %d)", from, to-1, len(b), len(plain))
	}
}

// TestTelegramIOSWALOnlyHoldsPageOne (B8): a zero-byte main file and a WAL with a committed frame of page 1.
func TestTelegramIOSWALOnlyHoldsPageOne(t *testing.T) {
	if main := gunzip(t, "testdata/tgios-walonly.db.gz"); len(main) != 0 {
		t.Fatalf("the main file holds %d bytes", len(main))
	}
	wal := gunzip(t, "testdata/tgios-walonly.db-wal.gz")
	scan, err := sqlitefile.ScanWAL(bytes.NewReader(wal), int64(len(wal)), 0, sqlitefile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !scan.Info.HeaderValid {
		t.Fatalf("WAL header invalid: %s", scan.Info.HeaderProblem)
	}
	found := false
	for _, f := range scan.Frames {
		if f.Page == 1 && f.State == sqlitefile.FrameCommitted {
			found = true
		}
		if f.State != sqlitefile.FrameCommitted {
			t.Errorf("slot %d is %s", f.Slot, f.State)
		}
	}
	if !found {
		t.Error("no committed frame of page 1")
	}
}

// TestTelegramIOSHostilePeerKeys: X9's key peer is non-canonical (7<<32 splits to namespace 7 id 0, which packs back as
// the .max value), X10 is .max, X16 is the canonical namespace-7 edge (0x7fffffff<<32|9); the plan's vocabulary
// (raw.peer_state non-canonical) needs a fixture for the first.
func TestTelegramIOSHostilePeerKeys(t *testing.T) {
	db := openVariant(t, "tgios-hostile")
	rows, err := db.Query("select key from t7")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[int32]postbox.PeerID{}
	for rows.Next() {
		var k []byte
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		if len(k) == 20 {
			id := int32(binary.BigEndian.Uint32(k[16:]))                     //nolint:gosec // G115: the wire int32
			got[id] = postbox.SplitPeerID(int64(binary.BigEndian.Uint64(k))) //nolint:gosec // G115: the wire int64
		}
	}
	if p, ok := got[9]; !ok || p.Canonical || p.Namespace != 7 || p.Max {
		t.Errorf("X9: %+v, want a non-canonical namespace-7 peer", p)
	}
	if p, ok := got[10]; !ok || !p.Max || !p.Canonical {
		t.Errorf("X10: %+v, want the canonical .max peer", p)
	}
	if p, ok := got[16]; !ok || !p.Canonical || p.Namespace != 7 || p.Max {
		t.Errorf("X16: %+v, want a canonical namespace-7 peer", p)
	}
}

// ftsVariants are plan 4I6d Task 8's text-index variants (plan call P16): stores whose ft41 the pinned engine
// wrote. tgios-fts and tgios-fts-wal are app-faithful; tgios-fts-sd sets an index option the app never sets and has
// 2048-byte pages, tgios-fts-undecided has format version 6 and tgios-fts-hostile hand-made items.
var ftsVariants = []string{"tgios-fts", "tgios-fts-sd", "tgios-fts-undecided", "tgios-fts-wal", "tgios-fts-hostile"}

// ftsConfigVersion is the version row of the variant's ft41_config.
func ftsConfigVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("select v from ft41_config where k = 'version'").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestTelegramIOSStageDFixtureRows (plan 4I6d Task 8, design 7.2, the plan's "Fixture scenario additions", rulings Q8,
// T1a and T4a): every text-index variant loads with its expectation. tgios-fts holds a live ft41_data structure row,
// leaves of at least 2 segments, a doclist-index row (F8), F7's word as a kept delete marker, and F6's unique word in
// no ft41_data blob, in no page of the file and in no expectation; its leaves fit their 4096-byte pages, while
// tgios-fts-sd's 2048-byte pages make a leaf overflow (ruling T1a, C3). tgios-fts-sd's config version is 5 (a removal
// ran with secure-delete set), its removed S1B left no word in an ft41_data blob and its S1A did; tgios-fts-undecided's
// version is 6; tgios-fts-hostile's is 4 with automerge 8 (H11). tgios-fts-wal has a -wal holding ft41_data frames: the
// leaf W6's removal superseded exists in no page of the main file.
func TestTelegramIOSStageDFixtureRows(t *testing.T) {
	for _, v := range ftsVariants {
		f := parsertest.LoadFixture(t, "testdata", v)
		if f.Expect.Notes["ft41_present"] != "true" {
			t.Errorf("%s: note ft41_present = %q, want true", v, f.Expect.Notes["ft41_present"])
		}
	}
	leafSize := func(db *sql.DB) (largest int) {
		for _, b := range blobRows(t, db, "select block from ft41_data where id >= (1 << 37)") {
			largest = max(largest, len(b))
		}
		return largest
	}
	holds := func(db *sql.DB, word string) bool {
		return slices.ContainsFunc(blobRows(t, db, "select block from ft41_data"), func(b []byte) bool { return bytes.Contains(b, []byte(word)) })
	}

	fts := openVariant(t, "tgios-fts")
	if n := len(blobRows(t, fts, "select block from ft41_data where id = 10")); n != 1 {
		t.Errorf("tgios-fts holds %d structure rows, want 1", n)
	}
	var segments, dlidx int
	if err := fts.QueryRow("select count(distinct id >> 37), coalesce(sum((id >> 36) & 1), 0) from ft41_data where id >= (1 << 37)").Scan(&segments, &dlidx); err != nil {
		t.Fatal(err)
	}
	if segments < 2 || dlidx < 1 {
		t.Errorf("tgios-fts holds %d segments and %d doclist-index rows, want at least 2 and 1", segments, dlidx)
	}
	const f6, f7 = "quenched", "yonder"
	if holds(fts, f6) {
		t.Errorf("F6: an ft41_data blob still holds %q, merged away", f6)
	}
	if !holds(fts, f7) {
		t.Errorf("F7: no ft41_data blob holds %q: its delete markers were not kept", f7)
	}
	if bytes.Contains(gunzip(t, filepath.Join("testdata", "tgios-fts.db.gz")), []byte(f6)) {
		t.Errorf("F6: a page of tgios-fts still holds %q", f6)
	}
	outputs, err := filepath.Glob(filepath.Join("testdata", "tgios-fts*.expect.json"))
	if err != nil || len(outputs) < len(ftsVariants) {
		t.Fatalf("%d text-index expectations (%v), want at least %d", len(outputs), err, len(ftsVariants))
	}
	for _, p := range outputs {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(f6)) {
			t.Errorf("F6: %s holds %q", p, f6)
		}
	}
	if n := leafSize(fts); n == 0 || n > 4061 { // 4061: the largest table-leaf payload a 4096-byte page keeps in the page
		t.Errorf("tgios-fts: the largest leaf is %d bytes, want one that fits its page", n)
	}

	sd := openVariant(t, "tgios-fts-sd")
	if n := leafSize(sd); n <= 2048 {
		t.Errorf("tgios-fts-sd: the largest leaf is %d bytes, want more than its 2048-byte page", n)
	}
	if !holds(sd, "umbrella") || holds(sd, "zephyr") {
		t.Errorf("tgios-fts-sd: S1A's word held %v, S1B's %v; want true and false", holds(sd, "umbrella"), holds(sd, "zephyr"))
	}
	for v, want := range map[string]int{"tgios-fts": 4, "tgios-fts-sd": 5, "tgios-fts-undecided": 6, "tgios-fts-wal": 4, "tgios-fts-hostile": 4} {
		if got := ftsConfigVersion(t, openVariant(t, v)); got != want {
			t.Errorf("%s: ft41_config version %d, want %d", v, got, want)
		}
	}
	var automerge int
	if err := openVariant(t, "tgios-fts-hostile").QueryRow("select v from ft41_config where k = 'automerge'").Scan(&automerge); err != nil || automerge != 8 {
		t.Errorf("H11: automerge %d (%v), want 8", automerge, err)
	}

	const w6 = "kestrel"
	main := gunzip(t, filepath.Join("testdata", "tgios-fts-wal.db.gz"))
	wal := gunzip(t, filepath.Join("testdata", "tgios-fts-wal.db-wal.gz"))
	if bytes.Contains(main, []byte(w6)) || !bytes.Contains(wal, []byte(w6)) || !holds(openVariant(t, "tgios-fts-wal"), w6) {
		t.Errorf("W6: %q must be in an ft41_data blob of the -wal and nowhere in the main file", w6)
	}
}
