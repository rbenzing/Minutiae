package iostelegram_test

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

const t4DDL = "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"

// residueStore is a store the engine wrote, with one superseded version (p5a0b1, "abcdef") and one live row in ft41,
// changed by damage, checkpointed, and then with one t4 and one ft41_content row removed in the WAL: rows of the typed
// pass that no damage to ft41_data touches.
func residueStore(t *testing.T, damage ...string) map[string][]byte {
	t.Helper()
	return indexStoreWith(t, append(slices.Clone(signatureDDL), t4DDL, storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO t4 VALUES (X'00000000000000050000000000000009', X'0210270000')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'abcdef', 't1')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b2', 'stays', 't1')")
		exec("DELETE FROM ft41 WHERE rowid = 1")
		for _, q := range damage {
			exec(q)
		}
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM t4")
		exec("DELETE FROM ft41_content")
	})
}

// TestTelegramIOSResidueHostileStores (plan 4I6d Task 12, design 6.7; Go-only, stated in the limitation item): a damaged
// structure record or leaf leaves the index undecided with one warning that says why, at the row, and no finding; the
// typed rows of t4 and ft41_content are what they are without the damage.
func TestTelegramIOSResidueHostileStores(t *testing.T) {
	whole := residueStore(t)
	if e := residueRun(t, whole); len(e.recs) != 1 || e.recs[0].Body != "abcdef" || e.notes["ft41_residue_state"] != "read" {
		t.Fatalf("the undamaged store gives %d records, notes %v; the damage would prove nothing", len(e.recs), e.notes)
	}
	typed := func(files map[string][]byte) []string {
		e, err := typedRunFiles(t, files)
		if err != nil {
			t.Fatal(err)
		}
		out := slices.Clone(e.reasons)
		for i, r := range e.recs {
			out = append(out, fmt.Sprint(e.facts[i].Table, " ", r.Payload["guid"]))
		}
		slices.Sort(out)
		return out
	}
	base := typed(whole)
	if len(base) < 2 {
		t.Fatalf("the typed pass gives %q, want rows of t4 and ft41_content", base)
	}
	const structure, segments = "text index structure: ", "text index segments could not be resolved: "
	leaf := func(from, to string) string { // the same change in every leaf that holds it
		return "UPDATE ft41_data SET block = unhex(replace(hex(block), '" + from + "', '" + to + "')) WHERE id > 1000"
	}
	for _, c := range []struct{ name, change, at, why string }{
		{"a structure cut short", "UPDATE ft41_data SET block = substr(block, 1, 6) WHERE id = 10", ";rowid=10", structure},
		{"2,001 levels", "UPDATE ft41_data SET block = X'000000008F510000' WHERE id = 10", ";rowid=10", structure},
		{"a structure of the second form", "UPDATE ft41_data SET block = X'00000000FF000001000000' WHERE id = 10", ";rowid=10", structure},
		{"a leaf cut short", "UPDATE ft41_data SET block = substr(block, 1, 12) WHERE id > 1000", ";rowid=", segments},
		{"a term of no index", leaf("0730616263646566", "0778616263646566"), ";rowid=", segments},
		{"column 4", leaf("06010302", "06010402"), ";rowid=", segments},
		{"a negative rowid delta", leaf("06010302", "FF010302"), ";rowid=", segments},
	} {
		files := residueStore(t, c.change)
		e := residueRun(t, files)
		if len(e.recs)+len(e.reasons) != 0 || e.notes["ft41_residue_state"] != "undecided" || len(e.warnings) != 2 ||
			!strings.HasPrefix(e.warnings[0], "sqlite:table=ft41_data"+c.at) || !strings.HasPrefix(e.warnings[1], c.why) {
			t.Errorf("%s: %d records, unmapped %q, state %q, warnings %q; want undecided and one warning at %s starting %q",
				c.name, len(e.recs), e.reasons, e.notes["ft41_residue_state"], e.warnings, c.at, c.why)
		}
		if got := typed(files); !slices.Equal(got, base) {
			t.Errorf("%s: the typed pass gives %q, want %q as without the damage", c.name, got, base)
		}
	}

	// a leaf that overflows its page into a broken chain is clipped: no readable BLOB (ruling T2d)
	files := residueStore(t, "UPDATE ft41_data SET block = block || CAST(printf('%.*c', 9000, 'x') AS BLOB) WHERE id = (1 << 37) + 1")
	files["db"] = breakOverflow(t, files["db"], 'x')
	e := residueRun(t, files)
	if len(e.recs)+len(e.reasons) != 0 || e.notes["ft41_residue_state"] != "undecided" || len(e.warnings) != 2 ||
		e.warnings[0] != "sqlite:table=ft41_data;rowid=137438953473" || !strings.HasPrefix(e.warnings[1], segments) {
		t.Errorf("a clipped leaf: %d records, notes %v, warnings %q; want undecided", len(e.recs), e.notes, e.warnings)
	}
}

// residueStates is every value of a raw key that a residue record may take and of its relation and the run's state, by
// whether a committed fixture reaches it ("") or the test that does (plan 4I6d Task 12: none is unreached).
var residueStates = map[string]string{
	"live_item_state present": "", "live_item_state absent": "",
	"live_message_state present": "", "live_message_state absent": "", "live_message_state undecided": "TestTelegramIOSResidueIndexUnanswered",
	"supersession earlier-version": "", "supersession not-excluded": "", "supersession undecided": "",
	"supersession_basis item-live-in-index": "", "supersession_basis id-change-unjoinable": "", "supersession_basis live-message-unindexed": "",
	"collection_state match": "", "collection_state mismatch": "", "collection_state absent": "",
	"tags_state unexpected-term": "", "tags_truncated true": "TestTelegramIOSResidueTagsAreCapped",
	"token_coverage no-gap-seen": "", "token_coverage gaps": "TestTelegramIOSTokenText",
	"peer_namespace_state not-in-pinned-seed": "",
	"index_secure_delete used":                "", "index_secure_delete set": "TestTelegramIOSResidueOptions",
	"relation superseded-version": "", "relation absent-from-live": "", "relation unknown": "TestTelegramIOSResidueIndexUnanswered",
	"run read": "", "run undecided": "", "run no-text-index": "TestTelegramIOSResidueStoreCheck", "run limit-reached": "TestTelegramIOSResidueLimits",
}

// TestTelegramIOSResidueReachesEveryState (plan 4I6d Task 12, the FR1 rule of TestTelegramIOSHostileReachesEveryEmittedState):
// the committed fixtures reach exactly the states residueStates gives them, and every other one names a test that exists.
func TestTelegramIOSResidueReachesEveryState(t *testing.T) {
	keys := map[string]bool{}
	for s := range residueStates {
		k, _, _ := strings.Cut(s, " ")
		keys[k] = true
	}
	reached := map[string]bool{}
	for _, v := range residueVariants {
		e := residueRun(t, variantFiles(t, v, true))
		reached["run "+e.notes["ft41_residue_state"]] = true
		for i, r := range e.recs {
			reached["relation "+e.facts[i].Relation] = true
			for k, val := range rawOf(r) {
				if keys[k] {
					reached[fmt.Sprint(k, " ", val)] = true
				}
			}
		}
	}
	want := map[string]bool{}
	var src []byte
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, b...)
	}
	for s, by := range residueStates {
		if by == "" {
			want[s] = true
		} else if !bytes.Contains(src, []byte("func "+by+"(")) {
			t.Errorf("%s names %s, which does not exist", s, by)
		}
	}
	if !maps.Equal(reached, want) {
		t.Errorf("the fixtures reach %q, want %q", slices.Sorted(maps.Keys(reached)), slices.Sorted(maps.Keys(want)))
	}
}

// TestTelegramIOSResidueEmitsNoKeyMaterial (plan 4I6d Task 12, design 6.8, ruling T12a): of a store whose sealed account
// state (t0 key 2), secret-chat message (a t7 value with a sealed file key), live indexed text and ft41_content row hold
// key patterns beside a superseded version, the live, typed and residue runs emit the version's words and no pattern, in
// its own case or as the folded tokens the index keeps.
func TestTelegramIOSResidueEmitsNoKeyMaterial(t *testing.T) {
	src := openVariant(t, "tgios-main")
	var account, secretKey, secret []byte
	if err := src.QueryRow("select value from t0 where key = 2").Scan(&account); err != nil {
		t.Fatal(err)
	}
	if err := src.QueryRow("select key, value from t7 where substr(key, 1, 8) = ?", binary.BigEndian.AppendUint64(nil, 3<<32|4000001)).Scan(&secretKey, &secret); err != nil {
		t.Fatal(err)
	}
	const indexed, contentOnly = "TGIOS-KEYMATERIAL-17", "TGIOS-KEYMATERIAL-18"
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), t4DDL, storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000'), (2, ?)", account)
		exec("INSERT INTO t7 VALUES (?, ?)", secretKey, secret)
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'harbor lantern', 't1')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b2', '" + indexed + "', 't1')")
		exec("DELETE FROM ft41 WHERE rowid = 1")
		exec("INSERT INTO ft41_content VALUES (9, 'p5', 'p5a0b9', '" + contentOnly + "', 't1')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM ft41_content WHERE id = 9")
	})
	patterns, ints := keyMaterial()
	patterns["key:17"], patterns["key:18"] = []byte(indexed), []byte(contentOnly)
	f := newKMFinder(kmNeedles(patterns, ints))
	held := f.labels(string(files["db"]) + string(files["wal"]))
	for _, want := range []string{"key:3", "key:8", "key:17", "key:18"} {
		if !held[want] {
			t.Errorf("the store holds no %s: the check proves nothing for it", want)
		}
	}
	typed, err := typedRunFiles(t, files)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(typed.utables, "ft41_content") {
		t.Error("the typed pass was handed no ft41_content row")
	}
	residue := residueRun(t, files)
	if len(residue.recs) != 1 || residue.recs[0].Body != "harbor lantern" {
		t.Fatalf("%d residue records, want the one version", len(residue.recs))
	}
	live := parseOf(t, files, appRemote, appLogical)
	if live.Err != nil || len(live.Records) == 0 {
		t.Errorf("the live parse gave %d records, error %v", len(live.Records), live.Err)
	}
	for name, texts := range map[string][]string{"live": outputTexts(t, live), "typed": typedTexts(t, typed), "residue": typedTexts(t, residue)} {
		for _, s := range texts {
			if label, form, ok := f.find(s); ok {
				t.Errorf("the %s output holds %s (form %q)", name, label, form)
			}
			if strings.Contains(strings.ToLower(s), "keymaterial") {
				t.Errorf("the %s output holds the tokens of a pattern: %.80q", name, s)
			}
		}
	}
}

// fuzzResidueStore is a whole store, built without the engine, whose ft41_data holds the structure record st and the one
// leaf of segments 1 to 3; t4 holds the message p5a0b1.
func fuzzResidueStore(st []byte, leaves [3][]byte) []byte {
	b := sqlitetest.New(sqlitetest.Options{PageSize: 4096})
	b.CreateTable("t0", signatureDDL[0]).Insert(1, nil, []byte{0x19, 0, 0, 0})
	b.CreateTable("t2", signatureDDL[1])
	b.CreateTable("t7", signatureDDL[2])
	b.CreateAutoIndex("sqlite_autoindex_t7_1", "t7", 0)
	b.CreateTableWithoutRowid("t16", signatureDDL[3], 1)
	b.CreateTableWithoutRowid("t4", t4DDL, 1).Insert(1, binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, 5), 1), []byte{2, 0x10, 0x27, 0, 0})
	b.AddSchemaRow("table", "ft41", "ft41", 0, storedFTS)
	data := b.CreateTable("ft41_data", "CREATE TABLE 'ft41_data'(id INTEGER PRIMARY KEY, block BLOB)")
	data.Insert(fts5.RowidStructure, nil, st)
	for i, l := range leaves {
		data.Insert(fts5.LeafRowid(uint32(i+1), 1), nil, l) //nolint:gosec // G115: three segments
	}
	b.CreateTable("ft41_content", "CREATE TABLE 'ft41_content'(id INTEGER PRIMARY KEY, c0, c1, c2, c3)")
	b.CreateTableWithoutRowid("ft41_config", "CREATE TABLE 'ft41_config'(k PRIMARY KEY, v) WITHOUT ROWID", 1).Insert(1, "version", 4)
	return b.Bytes()
}

// FuzzIOSTelegramResidue (plan 4I6d Task 12, design 6.7): over a store with any structure record and any three leaves, the
// residue run never panics, returns nil or a refused budget, leaves nothing charged and names its state; every finding
// is one the host can locate and whose facts it accepts, and every state is of the vocabulary.
func FuzzIOSTelegramResidue(f *testing.F) {
	// the structure and the segments of a removal, a tag change and an edit as the engine writes them
	files := indexStoreWith(f, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'one two', 't1')")
		exec("DELETE FROM ft41")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b2', 'three', 't1 x')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	})
	p := filepath.Join(f.TempDir(), "seed.db")
	if err := os.WriteFile(p, files["db"], 0o600); err != nil {
		f.Fatal(err)
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		f.Fatal(err)
	}
	block := func(id int64) (b []byte) {
		if err := db.QueryRow("select block from ft41_data where id = ?", id).Scan(&b); err != nil {
			f.Fatal(err)
		}
		return b
	}
	st := block(fts5.RowidStructure)
	a, b, c := block(fts5.LeafRowid(1, 1)), block(fts5.LeafRowid(2, 1)), block(fts5.LeafRowid(3, 1))
	if err := db.Close(); err != nil {
		f.Fatal(err)
	}
	f.Add(st, a, b, c)
	f.Add(st, a, c, b)
	f.Add(st, a, a, a)
	f.Add(st, b, a, c)
	f.Add(st[:len(st)-1], a, b, c)
	f.Fuzz(func(t *testing.T, st, a, b, c []byte) {
		if len(st)+len(a)+len(b)+len(c) > maxSeedBytes {
			return
		}
		db := fuzzResidueStore(st, [3][]byte{a, b, c})
		art := parse.Artifact{ID: "a1", Logical: appLogical, Size: int64(len(db)), R: bytes.NewReader(db)}
		in := &parse.Input{Budget: parse.NewBudget(64 << 20).View(), Primary: art, Artifacts: map[string]parse.Artifact{"db": art}}
		e := &typedEmitter{notes: map[string]string{}}
		rep, err := resrun.Run(t.Context(), in, e, iostelegram.Parser{}.Residues())
		if used := in.Budget.Used(); used != 0 {
			t.Fatalf("%d bytes still charged", used)
		}
		if err != nil {
			if !errors.Is(err, parse.ErrBudget) {
				t.Fatal(err)
			}
			return
		}
		if rep.Skipped != 0 || e.live != 0 {
			t.Fatalf("%d findings skipped, %d live records", rep.Skipped, e.live)
		}
		if s := e.notes["ft41_residue_state"]; s != "read" && s != "undecided" && s != "limit-reached" || s != "read" && len(e.recs)+len(e.reasons) != 0 {
			t.Fatalf("state %q with %d records and %d unmapped versions", s, len(e.recs), len(e.reasons))
		}
		for i, r := range e.recs {
			if err := e.facts[i].Validate(); err != nil {
				t.Fatal(err)
			}
			checkStates(t, "residue", rawOf(r))
		}
		for _, r := range e.reasons {
			if !slices.Contains(residueReasonPrefixes, r) {
				t.Fatalf("unmapped reason %q", r)
			}
		}
	})
}
