package iostelegram_test

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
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

// secretRow is the t7 row of the secret-chat message of tgios-main, whose value holds key patterns.
func secretRow(t *testing.T) (key, value []byte) {
	t.Helper()
	peer := binary.BigEndian.AppendUint64(nil, 3<<32|4000001)
	if err := openVariant(t, "tgios-main").QueryRow("select key, value from t7 where substr(key, 1, 8) = ?", peer).Scan(&key, &value); err != nil {
		t.Fatal(err)
	}
	return key, value
}

// farRowid is so far from row 1 that the engine writes the step between them as a 9-byte varint.
const farRowid = 1<<62 + 1

// residueStore is a store the engine wrote, with one superseded version (p5a0b1, "abcdef") and one live row in ft41, both
// of one segment, changed by damage, checkpointed, and then with its t7, t4 and ft41_content rows removed in the WAL: rows
// of the typed pass that no damage to ft41_data touches.
func residueStore(t *testing.T, damage ...string) map[string][]byte {
	t.Helper()
	key, value := secretRow(t)
	return indexStoreWith(t, append(slices.Clone(signatureDDL), t4DDL, storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO t4 VALUES (X'00000000000000050000000000000009', X'0210270000')")
		exec("INSERT INTO t7 VALUES (?, ?)", key, value)
		exec("INSERT INTO ft41(rowid, collectionId, itemId, contents, tags) VALUES (1, 'p5', 'p5a0b1', 'abcdef', 't1'), (?, 'p5', 'p5a0b2', 'stays', 't1')", int64(farRowid))
		exec("DELETE FROM ft41 WHERE rowid = 1")
		for _, q := range damage {
			exec(q)
		}
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM t7")
		exec("DELETE FROM t4")
		exec("DELETE FROM ft41_content")
	})
}

// TestTelegramIOSResidueHostileStores (plan 4I6d Task 12, design 6.7; Go-only, stated in the limitation item): a damaged
// structure record or leaf leaves the index undecided with one warning that says why, at the row, and no finding; the
// typed rows of t7, t4 and ft41_content are, whole and with their places, what they are without the damage.
func TestTelegramIOSResidueHostileStores(t *testing.T) {
	whole := residueStore(t)
	if e := residueRun(t, whole); len(e.recs) != 1 || e.recs[0].Body != "abcdef" || e.notes["ft41_residue_state"] != "read" {
		t.Fatalf("the undamaged store gives %d records, notes %v; the damage would prove nothing", len(e.recs), e.notes)
	}
	tables := map[string]bool{}
	typed := func(files map[string][]byte) []string {
		e, err := typedRunFiles(t, files)
		if err != nil {
			t.Fatal(err)
		}
		out := slices.Clone(e.unmapped)
		for i, r := range e.recs {
			r.ArtifactID = "" // of the harness, new for each run
			b, err := json.Marshal([]any{e.facts[i], r})
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
			tables[e.facts[i].Table] = true
		}
		for _, table := range e.utables {
			tables[table] = true
		}
		slices.Sort(out)
		return out
	}
	base := typed(whole)
	if !tables["t7"] || !tables["t4"] || !tables["ft41_content"] {
		t.Fatalf("the typed pass gives rows of %v, want t7, t4 and ft41_content", tables)
	}
	const structure, segments = "text index structure: ", "text index segments could not be resolved: "
	leaf := func(from, to string) string { // the same change in every leaf that holds it
		return "UPDATE ft41_data SET block = unhex(replace(hex(block), '" + from + "', '" + to + "')) WHERE id > 1000"
	}
	for _, c := range []struct{ name, change, at, why string }{
		{"a structure cut short", "UPDATE ft41_data SET block = substr(block, 1, 6) WHERE id = 10", ";rowid=10", structure + "fts5: truncated at %_data rowid 10 offset 6 (structure: the write counter)"},
		{"2,001 levels", "UPDATE ft41_data SET block = X'000000008F510000' WHERE id = 10", ";rowid=10", structure + "fts5: count out of bounds at %_data rowid 10 offset 4 (structure: the level count)"},
		{"a structure of the second form", "UPDATE ft41_data SET block = X'00000000FF000001000000' WHERE id = 10", ";rowid=10", structure + "fts5: V2 structure record at %_data rowid 10 offset 4 (structure)"},
		{"a leaf cut short", "UPDATE ft41_data SET block = substr(block, 1, 12) WHERE id > 1000", ";rowid=274877906945", segments + "fts5: bad page header or footer at %_data rowid 274877906945 offset 2 (page header: the footer offset)"},
		{"a term of no index", leaf("0730616263646566", "0778616263646566"), ";rowid=274877906945", segments + "fts5: term is not of the main index at %_data rowid 274877906945 offset 4 (term)"},
		{"column 4", leaf("06010302", "06010402"), ";rowid=137438953473", segments + "fts5: bad poslist column at %_data rowid 137438953473 offset 89 (poslist: a column not after the previous one or past the table's)"},
		{"a negative rowid delta", leaf("A08080808080808000", "FFFFFFFFFFFFFFFFFF"), ";rowid=137438953473", segments + "fts5: out of order at %_data rowid 137438953473 offset 24 (doclist: a rowid delta of 0 or past the largest rowid)"},
	} {
		files := residueStore(t, c.change)
		e := residueRun(t, files)
		if len(e.recs)+len(e.reasons) != 0 || e.notes["ft41_residue_state"] != "undecided" || len(e.warnings) != 2 ||
			e.warnings[0] != "sqlite:table=ft41_data"+c.at || e.warnings[1] != c.why {
			t.Errorf("%s: %d records, unmapped %q, state %q, warnings %q; want undecided and one warning at %s, %q",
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

// residueStates is every value of a raw key that a residue record may take, of its relation and of the run's state, and
// every reason of an unmapped version and of a recovered content row, by whether a residue run of a committed fixture
// reaches it ("") or the test that does (plan 4I6d Task 12: none is unreached).
var residueStates = map[string]string{
	"live_item_state present": "", "live_item_state absent": "",
	"live_message_state present": "", "live_message_state absent": "", "live_message_state undecided": "TestTelegramIOSResidueIndexUnanswered",
	"supersession earlier-version": "", "supersession not-excluded": "", "supersession undecided": "",
	"supersession_basis item-live-in-index": "", "supersession_basis id-change-unjoinable": "", "supersession_basis live-message-unindexed": "",
	"collection_state match": "", "collection_state mismatch": "", "collection_state absent": "",
	"tags_state unexpected-term": "", "tags_truncated true": "TestTelegramIOSResidueTagsAreCapped",
	"token_coverage no-gap-seen": "", "token_coverage gaps": "TestTelegramIOSResidueGapsAreStated",
	"peer_namespace_state not-in-pinned-seed": "",
	"index_secure_delete used":                "", "index_secure_delete set": "TestTelegramIOSResidueOptions",
	"relation superseded-version": "", "relation absent-from-live": "", "relation unknown": "TestTelegramIOSResidueIndexUnanswered",
	"trace text-index": "", "body_form fts5-index-tokens": "", "peer_class_state not-joined-recovered": "",
	"time_state not-in-index": "", "counterparty_state not-joined-recovered": "",
	"unmapped text-index residue: no item identifier in column 1":                                  "",
	"unmapped text-index residue: the item identifier in column 1 is not unique":                   "",
	"unmapped text-index residue: the item identifier in column 1 is not the pinned form":          "",
	"unmapped text-index residue equal to the live item's indexed text (a tag or re-index change)": "",
	"content " + reasonContentUnread:                                                               "TestTelegramIOSContentItemUnread",
	"content " + reasonContentItem:                                                                 "TestTelegramIOSContentLiveItemUndecided",
	"content " + reasonContentNotText:                                                              "TestTelegramIOSContentIdentityAndEquality",
	"content " + reasonContentForm:                                                                 "TestTelegramIOSContentIdentityAndEquality",
	"content " + reasonContentEqual:                                                                "TestTelegramIOSContentClaim",
	"content " + reasonContentRelation:                                                             "TestTelegramIOSContentClaim",
	"content " + reasonContentT4:                                                                   "TestTelegramIOSContentClaim",
	"run read":                                                                                     "", "run undecided": "", "run no-text-index": "TestTelegramIOSResidueStoreCheck", "run limit-reached": "TestTelegramIOSResidueLimits",
}

// residueValueKeys are the raw keys of a residue record that hold a value of its version, not a state.
var residueValueKeys = []string{
	"peer", "peer_packed", "namespace", "namespace_label", "id", "secret_chat", "fts_rowid", "segment", "level", "segment_age_rank",
	"live_item_rowids_total", "content_tokens_total", "tags", "tags_unexpected_total",
}

// residueVocabulary is the values residueStates gives each key.
func residueVocabulary() map[string][]string {
	out := map[string][]string{}
	for s := range residueStates {
		k, v, _ := strings.Cut(s, " ")
		out[k] = append(out[k], v)
	}
	return out
}

// TestTelegramIOSResidueGapsAreStated (design 6.4.3; Go-only, stated in the limitation item): a version that holds no word
// at some position of its text says so: the mark in Body, token_coverage gaps and the number of runs.
func TestTelegramIOSResidueGapsAreStated(t *testing.T) {
	e := residueRun(t, indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'one two three', 't1')")
		exec("DELETE FROM ft41")
		// the position of "three", the third word of column 2, moved one on: none is left at its own place
		exec("UPDATE ft41_data SET block = unhex(replace(hex(block), '06010204', '06010205')) WHERE id > 1000")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	}))
	r, _ := residueOf(t, e, "0:1", "one two \u2026 three")
	raw := rawOf(r)
	gaps, _ := asInt(raw["content_gaps"])
	words, _ := asInt(raw["content_tokens_total"])
	if raw["token_coverage"] != "gaps" || gaps != 1 || words != 3 {
		t.Errorf("token_coverage %v, content_gaps %v, content_tokens_total %v; want gaps, 1 and 3", raw["token_coverage"], raw["content_gaps"], raw["content_tokens_total"])
	}
}

// TestTelegramIOSResidueReachesEveryState (plan 4I6d Task 12, the FR1 rule of TestTelegramIOSHostileReachesEveryEmittedState):
// the committed fixtures reach exactly the states residueStates gives them, every other one names a test that exists, and
// a raw key of neither list fails.
func TestTelegramIOSResidueReachesEveryState(t *testing.T) {
	keys := residueVocabulary()
	reached := map[string]bool{}
	for _, v := range residueVariants {
		e := residueRun(t, variantFiles(t, v, true))
		reached["run "+e.notes["ft41_residue_state"]] = true
		for _, why := range e.reasons {
			reached["unmapped "+why] = true
		}
		for i, r := range e.recs {
			reached["relation "+e.facts[i].Relation] = true
			for k, val := range rawOf(r) {
				switch {
				case keys[k] != nil:
					reached[fmt.Sprint(k, " ", val)] = true
				case !slices.Contains(residueValueKeys, k):
					t.Errorf("%s: raw.%s = %v is of neither list", v, k, val)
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
	var account []byte
	if err := openVariant(t, "tgios-main").QueryRow("select value from t0 where key = 2").Scan(&account); err != nil {
		t.Fatal(err)
	}
	secretKey, secret := secretRow(t)
	removed := slices.Clone(secretKey)
	removed[len(removed)-1]++ // the same message under the next id, removed in the WAL for the typed pass
	const indexed, contentOnly = "TGIOS-KEYMATERIAL-17", "TGIOS-KEYMATERIAL-18"
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), t4DDL, storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000'), (2, ?)", account)
		exec("INSERT INTO t7 VALUES (?, ?), (?, ?)", secretKey, secret, removed, secret)
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'harbor lantern', 't1')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b2', '" + indexed + "', 't1')")
		exec("DELETE FROM ft41 WHERE rowid = 1")
		exec("INSERT INTO ft41_content VALUES (9, 'p5', 'p5a0b9', '" + contentOnly + "', 't1')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM t7 WHERE key = ?", removed)
		exec("DELETE FROM ft41_content WHERE id = 9")
	})
	patterns, ints := keyMaterial()
	patterns["key:17"], patterns["key:18"] = []byte(indexed), []byte(contentOnly)
	f := newKMFinder(kmNeedles(patterns, ints))
	for _, want := range []string{"key:3", "key:8", "key:17", "key:18"} { // whole: every pattern starts with the same words
		if p := patterns[want]; len(p) == 0 || !bytes.Contains(files["db"], p) && !bytes.Contains(files["wal"], p) {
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
	if !slices.ContainsFunc(typed.facts, func(f parse.RecoveredFacts) bool { return f.Table == "t7" }) {
		t.Error("the typed pass recovered no t7 row")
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
// residue run never panics, returns nil or a refused budget, leaves nothing charged, names its state and, when that is not
// read, says why in one warning; every finding is one the host can locate and whose facts it accepts, and every state is
// of residueStates.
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
	first, err := fuzzResidueRun(f, fuzzResidueStore(st, [3][]byte{a, b, c}))
	if err != nil || first.notes["ft41_residue_state"] != "read" || len(first.recs) != 1 {
		f.Fatalf("the first seed gives %d records, notes %v, error %v; the target would prove nothing", len(first.recs), first.notes, err)
	}
	vocabulary := residueVocabulary()
	f.Fuzz(func(t *testing.T, st, a, b, c []byte) {
		if len(st)+len(a)+len(b)+len(c) > maxSeedBytes {
			return
		}
		e, err := fuzzResidueRun(t, fuzzResidueStore(st, [3][]byte{a, b, c}))
		if err != nil {
			if !errors.Is(err, parse.ErrBudget) {
				t.Fatal(err)
			}
			return
		}
		s, warnings := e.notes["ft41_residue_state"], 0
		if s != "read" {
			warnings = 2 // one: its place and its reason
		}
		if s != "read" && s != "undecided" && s != "limit-reached" || s != "read" && len(e.recs)+len(e.reasons) != 0 || len(e.warnings) != warnings {
			t.Fatalf("state %q with %d records, %d unmapped versions and the warnings %q", s, len(e.recs), len(e.reasons), e.warnings)
		}
		for i, r := range e.recs {
			if err := e.facts[i].Validate(); err != nil {
				t.Fatal(err)
			}
			raw := rawOf(r)
			checkStates(t, "residue", raw)
			for k, allowed := range vocabulary {
				if v, ok := raw[k]; ok && !slices.Contains(allowed, fmt.Sprint(v)) {
					t.Fatalf("raw.%s = %v, not in the vocabulary %q", k, v, allowed)
				}
			}
		}
		for _, r := range e.reasons {
			if !slices.Contains(residueReasonPrefixes, r) {
				t.Fatalf("unmapped reason %q", r)
			}
		}
	})
}

// fuzzResidueRun is the residue run over the store db under a budget of 64 MiB, which it must leave uncharged.
func fuzzResidueRun(t testing.TB, db []byte) (*typedEmitter, error) {
	t.Helper()
	art := parse.Artifact{ID: "a1", Logical: appLogical, Size: int64(len(db)), R: bytes.NewReader(db)}
	in := &parse.Input{Budget: parse.NewBudget(64 << 20).View(), Primary: art, Artifacts: map[string]parse.Artifact{"db": art}}
	e := &typedEmitter{notes: map[string]string{}}
	rep, err := resrun.Run(t.Context(), in, e, iostelegram.Parser{}.Residues())
	if used := in.Budget.Used(); used != 0 {
		t.Fatalf("%d bytes still charged", used)
	}
	if rep.Skipped != 0 || e.live != 0 {
		t.Fatalf("%d findings skipped, %d live records", rep.Skipped, e.live)
	}
	e.warnings = mappingWarnings(e.warnings)
	return e, err
}
