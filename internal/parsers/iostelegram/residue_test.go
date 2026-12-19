package iostelegram_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// residueReasonPrefixes are the per-version reasons and store-level warnings of the residue run (plan 4I6d "State
// vocabularies"), pinned literally.
var residueReasonPrefixes = []string{
	"text-index residue: no item identifier in column 1",
	"text-index residue: the item identifier in column 1 is not unique",
	"text-index residue: the item identifier in column 1 is not the pinned form",
	"text-index residue equal to the live item's indexed text (a tag or re-index change)",
}

var residueWarningPrefixes = []string{
	"text index differs from the pinned definition: ", "text index could not be read: ", "text index format version ",
	"text index structure: ", "text index segments could not be resolved: ", "text index limit reached: ",
}

// residueVariants are the variants with a residue oracle (plan 4I6d Task 9).
var residueVariants = []string{"tgios-main", "tgios-fts", "tgios-fts-sd", "tgios-fts-undecided", "tgios-fts-wal", "tgios-fts-hostile"}

// residueRunWith runs the residue mappings ms over files at the app path through the host's runner. Of the warnings it
// keeps those of the mapping (mappingWarnings).
func residueRunWith(t *testing.T, files map[string][]byte, ms []parse.ResidueMapping) (*typedEmitter, resrun.Report, error) {
	t.Helper()
	h := parsertest.NewHarness(t)
	in := bundleOf(h, files, appRemote, appLogical).Input(h, iostelegram.Parser{}, false)
	e := &typedEmitter{notes: map[string]string{}}
	before := in.Budget.Used()
	rep, err := resrun.Run(t.Context(), in, e, ms)
	if got := in.Budget.Used(); got != before {
		t.Errorf("the budget holds %d bytes after the run, %d before it", got, before)
	}
	if e.live != 0 || rep.Skipped != 0 {
		t.Errorf("%d live records, %d skipped findings, want none", e.live, rep.Skipped)
	}
	e.warnings = mappingWarnings(e.warnings)
	return e, rep, err
}

// mappingWarnings are the warnings (a place, then a reason, for each) that are not the reader's own about the files.
func mappingWarnings(all []string) (own []string) {
	for i := 0; i < len(all); i += 2 {
		if !strings.HasPrefix(all[i], "sqlite:file=") {
			own = append(own, all[i:i+2]...)
		}
	}
	return own
}

func residueRun(t *testing.T, files map[string][]byte) *typedEmitter {
	t.Helper()
	e, _, err := residueRunWith(t, files, iostelegram.Parser{}.Residues())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// residueOf is the one residue record of guid whose Body is body.
func residueOf(t *testing.T, e *typedEmitter, guid, body string) (records.Record, parse.RecoveredFacts) {
	t.Helper()
	at := -1
	for i, r := range e.recs {
		if r.Payload["guid"] == guid && r.Body == body {
			if at >= 0 {
				t.Fatalf("two records of %s with the Body %q", guid, body)
			}
			at = i
		}
	}
	if at < 0 {
		t.Fatalf("no record of %s with the Body %q", guid, body)
	}
	return e.recs[at], e.facts[at]
}

// TestTelegramIOSResidueMethodIsTheRunners (preflight F4): the parser restates the runner's method, so the live hash does
// not cover the runner.
func TestTelegramIOSResidueMethodIsTheRunners(t *testing.T) {
	ms := iostelegram.Parser{}.Residues()
	if len(ms) != 1 || ms[0].Name != "ft41" || ms[0].Method != resrun.MethodFTS5SegmentResidue || ms[0].Run == nil {
		t.Errorf("Residues() = %+v, want one mapping ft41 by %s", ms, resrun.MethodFTS5SegmentResidue)
	}
}

// TestTelegramIOSResidue (plan 4I6d Task 11, design 6.4; scenario rows F1-F10, S1, U1, W1-W6, H1-H12): over every variant
// the residue run gives exactly the versions stageDResidue lists, by message, token text, relation and supersession, and
// exactly its unmapped reasons; what each is comes from live rows, so every record is the host's live-structure finding
// of method fts5-segment-residue, and claims no time, direction or participant. The text of F6, merged away, is in none.
func TestTelegramIOSResidue(t *testing.T) {
	for variant, want := range stageDResidue {
		e := residueRun(t, variantFiles(t, variant, true))
		var got []string
		for i, r := range e.recs {
			raw, f := rawOf(r), e.facts[i]
			body := r.Body
			if w := strings.Fields(body); len(w) == 3000 {
				body = w[0] + "..."
			}
			got = append(got, fmt.Sprintf("%v %s %s %v", r.Payload["guid"], body, f.Relation, raw["supersession"]))
			if f.Origin != parse.OriginLiveStructure || f.Method != resrun.MethodFTS5SegmentResidue || f.Table != "ft41_data" {
				t.Errorf("%s %s: facts %+v", variant, body, f)
			}
			if r.Type != "message" || r.Time != nil || r.TimeEnd != nil || len(r.Times) != 0 || r.Payload["direction"] != "unknown" ||
				r.Payload["kind"] != "unknown" || r.Payload["status"] != "unknown" || r.Payload["participants_unknown"] != true ||
				raw["trace"] != "text-index" || raw["body_form"] != "fts5-index-tokens" || raw["time_state"] != "not-in-index" ||
				raw["counterparty_state"] != "not-joined-recovered" || raw["timestamp"] != nil || raw["timestamp_status"] != nil {
				t.Errorf("%s %s: %+v, want index tokens that claim no time, direction or participant", variant, body, r)
			}
			if _, ok := r.Payload["text_source"]; ok {
				t.Errorf("%s %s: a text source is stated for index tokens", variant, body)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want.records) {
			t.Errorf("%s: residue %q, want %q", variant, got, want.records)
		}
		reasons := slices.Clone(e.reasons)
		wantReasons := slices.Clone(want.unmapped)
		slices.Sort(reasons)
		slices.Sort(wantReasons)
		if !slices.Equal(reasons, wantReasons) {
			t.Errorf("%s: unmapped %q, want %q", variant, reasons, wantReasons)
		}
		if got := e.notes["ft41_residue_state"]; got != want.state || (len(e.warnings) > 0) != (want.state == "undecided") {
			t.Errorf("%s: ft41_residue_state %q with the warnings %q, want %s", variant, got, e.warnings, want.state)
		}
	}
}

// TestIOSTelegramResidueMatchesOracle (plan 4I6d Task 11, design 7.4, ruling BC2): through the kit's strict emitter, the
// residue run of every variant with a residue oracle gives exactly its records, unmapped versions, warnings and notes, each
// at its live cell.
func TestIOSTelegramResidueMatchesOracle(t *testing.T) {
	for _, variant := range residueVariants {
		t.Run(variant, func(t *testing.T) {
			h := parsertest.NewHarness(t)
			b := bundleOf(h, variantFiles(t, variant, true), appRemote, appLogical)
			parsertest.AssertResidueMapsLiveRows(t, h, iostelegram.Parser{}, b, parsertest.LoadResidueExpect(t, "testdata", variant))
		})
	}
}

// TestTelegramIOSResidueStates (plan 4I6d Task 11): the states the scenario rows reach. F1's message is gone from t4, F2's
// is live and its item indexed again; F9's 3,000 tokens over split leaves are whole; F10's two earlier versions are two
// records of two segments (Review Focus 3); F7 leaves markers only and F8 a doclist index, both counted; S1 reads a
// store whose secure delete was used; H6 takes its identity from column 1, never from its text; H7's odd tag is counted;
// H8 is of a peer the app does not index; H9 and H10 name another collection and none; H11's option is noted; H12's
// message is live but unindexed, so nothing says which version this is.
func TestTelegramIOSResidueStates(t *testing.T) {
	want := func(where string, r records.Record, states map[string]any) {
		t.Helper()
		raw := rawOf(r)
		for k, v := range states {
			got := raw[k]
			if n, ok := asInt(got); ok {
				got = int(n)
			}
			if fmt.Sprint(got) != fmt.Sprint(v) {
				t.Errorf("%s: raw.%s = %v, want %v", where, k, got, v)
			}
		}
	}
	e := residueRun(t, variantFiles(t, "tgios-fts", true))
	f1, _ := residueOf(t, e, "0:1", "harbor lantern out")
	want("F1", f1, map[string]any{
		"live_item_state": "absent", "live_message_state": "absent", "supersession_basis": "id-change-unjoinable",
		"live_item_rowids_total": nil, "collection_state": "match", "tags": "[1]", "tags_state": nil, "content_tokens_total": 3,
		"token_coverage": "no-gap-seen", "content_gaps": nil, "peer_packed": itSecret, "secret_chat": true, "index_secure_delete": nil,
		"peer_namespace_state": nil, "text_flags": nil,
	})
	if !strings.HasPrefix(f1.Summary, "telegram secret") {
		t.Errorf("F1: summary %q, want a secret chat's", f1.Summary)
	}
	f2, _ := residueOf(t, e, "0:2", "meet at noon")
	want("F2", f2, map[string]any{"live_item_state": "present", "live_item_rowids_total": 1, "live_message_state": "present", "supersession_basis": "item-live-in-index"})
	for _, r := range e.recs {
		if r.Payload["guid"] == "0:9" {
			want("F9", r, map[string]any{"content_tokens_total": 3000, "token_coverage": "no-gap-seen"})
		}
	}
	a, _ := residueOf(t, e, "0:10", "first draft")
	b, _ := residueOf(t, e, "0:10", "second draft")
	if sa, sb := rawOf(a)["segment"], rawOf(b)["segment"]; sa == nil || sa == sb {
		t.Errorf("F10: the two earlier versions are of segments %v and %v, want two", sa, sb)
	}
	for k, atLeast := range map[string]int{"ft41_segments": 1, "ft41_levels": 1, "ft41_marker_only_versions": 1, "ft41_dlidx_rows": 1} {
		var n int
		if _, err := fmt.Sscan(e.notes[k], &n); err != nil || n < atLeast {
			t.Errorf("tgios-fts: note %s = %q, want at least %d", k, e.notes[k], atLeast)
		}
	}
	if v, ok := e.notes["live_key_undecided.residue.t4.key"]; ok {
		t.Errorf("tgios-fts: note live_key_undecided.residue.t4.key = %q: t4 answers every key", v)
	}

	e = residueRun(t, variantFiles(t, "tgios-fts-sd", true))
	s1, _ := residueOf(t, e, "0:1", "umbrella first")
	want("S1", s1, map[string]any{"index_secure_delete": "used"})

	e = residueRun(t, variantFiles(t, "tgios-fts-hostile", true))
	h := func(guid, body string, states map[string]any) {
		t.Helper()
		r, _ := residueOf(t, e, guid, body)
		want(body, r, states)
	}
	h("0:6", "see p4000002a0b10 there", map[string]any{"id": 6})
	h("0:7", "odd tags", map[string]any{"tags": "[1]", "tags_state": "unexpected-term", "tags_unexpected_total": 1})
	h("0:8", "plain chat", map[string]any{"peer_namespace_state": "not-in-pinned-seed", "secret_chat": nil})
	h("0:9", "other chat", map[string]any{"collection_state": "mismatch"})
	h("0:10", "no chat", map[string]any{"collection_state": "absent"})
	h("0:12", "orphan words", map[string]any{"live_message_state": "present", "live_item_state": "absent", "supersession_basis": "live-message-unindexed"})
	if got := e.notes["ft41_config_options"]; got != "automerge=8" {
		t.Errorf("H11: note ft41_config_options = %q, want automerge=8", got)
	}
}

// TestTelegramIOSResidueInWALFrame (Review Focus 5): W6's version lies in a live leaf row a WAL frame holds: its facts
// name the wal role and the frame.
func TestTelegramIOSResidueInWALFrame(t *testing.T) {
	_, f := residueOf(t, residueRun(t, variantFiles(t, "tgios-fts-wal", true)), "0:6", "kestrel nest")
	if f.Role != "wal" || !strings.Contains(f.Locator, ";blob_offset=") || !strings.Contains(f.Locator, ";wal_frame=") {
		t.Errorf("W6: role %s at %s, want a wal_frame of the wal", f.Role, f.Locator)
	}
}

// TestTelegramIOSResidueReasonsAreNamed (plan 4I6d "State vocabularies"): every unmapped reason and every warning starts
// with one of the vocabulary's prefixes, and unmapped_residue.ft41 equals the unmapped count.
func TestTelegramIOSResidueReasonsAreNamed(t *testing.T) {
	unmapped, warned := 0, 0
	for _, variant := range residueVariants {
		e := residueRun(t, variantFiles(t, variant, true))
		for _, r := range e.reasons {
			if !slices.Contains(residueReasonPrefixes, r) {
				t.Errorf("%s: unmapped reason %q is not of the vocabulary", variant, r)
			}
		}
		for i := 1; i < len(e.warnings); i += 2 {
			warned++
			if !slices.ContainsFunc(residueWarningPrefixes, func(p string) bool { return strings.HasPrefix(e.warnings[i], p) }) {
				t.Errorf("%s: the warning %q starts with none of the vocabulary's prefixes", variant, e.warnings[i])
			}
		}
		n := ""
		if len(e.reasons) > 0 {
			n = fmt.Sprint(len(e.reasons))
		}
		if got := e.notes["unmapped_residue.ft41"]; got != n {
			t.Errorf("%s: unmapped_residue.ft41 = %q, want %q", variant, got, n)
		}
		unmapped += len(e.reasons)
	}
	if unmapped == 0 || warned == 0 {
		t.Fatalf("%d unmapped versions and %d warnings checked", unmapped, warned)
	}
}

// residueSink keeps what the mapping hands over, before the host.
type residueSink struct {
	found    []parse.Residue
	warnings []string
}

func (s *residueSink) Version(_ context.Context, r parse.Residue) error {
	s.found = append(s.found, r)
	return nil
}

func (s *residueSink) Warn(_ context.Context, locator, reason string) error {
	s.warnings = append(s.warnings, locator, reason)
	return nil
}

// residueContext is a mapping context over files as the runner makes it, with the notes it was given.
func residueContext(t *testing.T, files map[string][]byte, limit int64) (*sqlitedb.Context, *parse.Input, *typedEmitter) {
	t.Helper()
	h := parsertest.NewHarness(t)
	in := bundleOf(h, files, appRemote, appLogical).Input(h, iostelegram.Parser{}, false)
	if limit > 0 {
		in.Budget = parse.NewBudget(limit).View()
	}
	db, err := sqlitedb.Open(t.Context(), sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size, WAL: in.Artifacts["wal"].R, WALSize: in.Artifacts["wal"].Size}, in.Budget)
	if err != nil {
		t.Fatal(err)
	}
	e := &typedEmitter{notes: map[string]string{}}
	mc := sqlitedb.NewContext(t.Context(), db, in, e)
	t.Cleanup(func() { mc.Close(); db.Release() })
	return mc, in, e
}

// TestTelegramIOSResidueNeverClaimsDeletion (plan 4I6d Task 11, ruling Q2): the mapping's own records state no deletion,
// recovery or confidence, no place, and no word of a deletion in any value; the host stamps them.
func TestTelegramIOSResidueNeverClaimsDeletion(t *testing.T) {
	mc, _, _ := residueContext(t, variantFiles(t, "tgios-fts", true), 0)
	s := &residueSink{}
	if err := (iostelegram.Parser{}).Residues()[0].Run(t.Context(), mc, s); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range s.found {
		if f.Record == nil {
			continue
		}
		n++
		r := f.Record
		if r.Deleted || r.Recovery != "" || r.Confidence != nil || r.ArtifactID != "" || r.Locator != "" || r.Range != nil {
			t.Errorf("%v: the mapping stamped %+v", r.Payload["guid"], r)
		}
		for k, v := range rawOf(*r) {
			if s, ok := v.(string); ok && strings.Contains(s, "delet") {
				t.Errorf("%v: raw.%s = %q names a deletion", r.Payload["guid"], k, s)
			}
		}
	}
	if n == 0 {
		t.Fatal("no record")
	}
}

// TestTelegramIOSResidueStoreCheck (plan 4I6d Task 11, BC5, preflight F8): a store with no ft41 is no-text-index and
// nothing else; one the pass may not read, or whose index is not as pinned or cannot be read, is undecided with exactly
// one warning at the table it is about, and no finding: a store-level failure is never an unmapped version.
func TestTelegramIOSResidueStoreCheck(t *testing.T) {
	version := func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	}
	edit := func(stmts ...string) map[string][]byte { // a store the engine built, then changed by hand
		return indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
			for _, q := range stmts {
				exec(q)
			}
			version(exec)
		})
	}
	damage := func(files map[string][]byte, change func(db []byte) []byte) map[string][]byte {
		files["db"] = change(files["db"])
		return files
	}
	twice := damage(edit("INSERT INTO ft41_config VALUES ('versioX', 4)"), func(db []byte) []byte {
		if n := bytes.Count(db, []byte("versioX")); n != 1 {
			t.Fatalf("%d keys to rewrite, want 1", n)
		}
		return bytes.Replace(db, []byte("versioX"), []byte("version"), 1)
	})
	lostKey := damage(edit("INSERT INTO ft41_config VALUES ('"+strings.Repeat("x", 9000)+"', 1)"), func(db []byte) []byte { return breakOverflow(t, db, 'x') })
	// a config of several pages, one of them wiped: the scan goes on past it and only counts a warning
	lostPage := damage(edit("WITH RECURSIVE n(i) AS (SELECT 10 UNION ALL SELECT i + 1 FROM n WHERE i < 69) INSERT INTO ft41_config SELECT 'x' || i, printf('%.*c', 500, 'q') FROM n"), func(db []byte) []byte {
		const page = 4096
		at := bytes.Index(db, append([]byte("x40"), bytes.Repeat([]byte("q"), 500)...))
		if at < 0 {
			t.Fatal("no row to wipe")
		}
		clear(db[at/page*page : (at/page+1)*page])
		return db
	})
	for _, c := range []struct {
		name           string
		files          map[string][]byte
		state, at, why string
	}{
		{"two format versions", twice, "undecided", "sqlite:table=ft41_config", "text index could not be read: ft41_config: "},
		{"a key in a lost page", lostKey, "undecided", "sqlite:table=ft41_config", "text index could not be read: ft41_config: a key that cannot be read"},
		{"a config with a lost page", lostPage, "undecided", "sqlite:table=ft41_config", "text index could not be read: ft41_config: "},
		{"a leaf that is text", edit("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'gone', 't1')", "UPDATE ft41_data SET block = 'x' WHERE id > 1000"), "undecided", "sqlite:table=ft41_data;rowid=137438953473", "text index segments could not be resolved: fts5: leaf rowid 137438953473: the block is not a readable BLOB"},
		{"no text index", indexStoreWith(t, signatureDDL, version), "no-text-index", "", ""},
		{"Postbox version 24", variantFiles(t, "tgios-v24", true), "undecided", "sqlite:table=t7", "Postbox version 24; only 25 is read"},
		{"format version 6", variantFiles(t, "tgios-fts-undecided", true), "undecided", "sqlite:table=ft41_config", "text index format version 6 is not 4 or 5"},
		{"an option", indexStoreWith(t, append(slices.Clone(signatureDDL), strings.Replace(storedFTS, "tags)", "tags, detail=none)", 1)), version), "undecided", "sqlite:table=ft41", "text index differs from the pinned definition: ft41: "},
		{"no format version", edit("DELETE FROM ft41_config"), "undecided", "sqlite:table=ft41_config", "text index format version is absent"},
		{"a text version", edit("UPDATE ft41_config SET v = 'four' WHERE k = 'version'"), "undecided", "sqlite:table=ft41_config", "text index format version is not an integer"},
		{"a key that is no text", edit("INSERT INTO ft41_config VALUES (X'00', 1)"), "undecided", "sqlite:table=ft41_config", "text index could not be read: ft41_config: a key that is not text"},
		{"65 options", edit("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 64) INSERT INTO ft41_config SELECT 'x' || i, i FROM n"), "undecided", "sqlite:table=ft41_config", "text index could not be read: ft41_config: more than 64 rows"},
		{"no structure record", edit("DELETE FROM ft41_data WHERE id = 10"), "undecided", "sqlite:table=ft41_data;rowid=10", "text index structure: no structure record"},
		{"a structure that is text", edit("UPDATE ft41_data SET block = 'x' WHERE id = 10"), "undecided", "sqlite:table=ft41_data;rowid=10", "text index structure: the structure record is not a readable BLOB"},
		{"a short structure", edit("UPDATE ft41_data SET block = X'0000' WHERE id = 10"), "undecided", "sqlite:table=ft41_data;rowid=10", "text index structure: "},
		{"a structure that names a lost leaf", edit("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'gone', 't1')", "DELETE FROM ft41_data WHERE id > 1000"), "undecided", "sqlite:table=ft41_data;rowid=137438953473", "text index segments could not be resolved: "},
	} {
		e := residueRun(t, c.files)
		if len(e.recs) != 0 || len(e.reasons) != 0 {
			t.Errorf("%s: %d records and the unmapped versions %q, want none", c.name, len(e.recs), e.reasons)
		}
		if got := e.notes["ft41_residue_state"]; got != c.state {
			t.Errorf("%s: ft41_residue_state %q, want %q", c.name, got, c.state)
		}
		if c.why == "" {
			if len(e.warnings) != 0 {
				t.Errorf("%s: warnings %q, want none", c.name, e.warnings)
			}
			continue
		}
		if len(e.warnings) != 2 || e.warnings[0] != c.at || !strings.HasPrefix(e.warnings[1], c.why) {
			t.Errorf("%s: warnings %q, want one at %s starting %q", c.name, e.warnings, c.at, c.why)
		}
		if _, ok := e.notes["ft41_segments"]; ok {
			t.Errorf("%s: counts are noted of an index that was not read", c.name)
		}
	}
}

// TestTelegramIOSResidueIndexUnanswered (plan 4I6d P1, P7; Go-only, stated in the limitation item): when t4 cannot be
// asked (it is gone, or a lookup fails) the live state of every message is undecided, the relation of a version whose item
// is gone is unknown, and the cause is noted once; a version whose item is live needs no t4. A refused budget is fatal.
func TestTelegramIOSResidueIndexUnanswered(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		for i, s := range []string{"one", "two", "three"} {
			exec(fmt.Sprintf("INSERT INTO ft41 VALUES ('p5', 'p5a0b%d', '%s', 't1')", i+1, s))
		}
		exec("DELETE FROM ft41 WHERE rowid < 3")
		exec("UPDATE ft41 SET contents = 'four' WHERE rowid = 3")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	})
	e := residueRun(t, files)
	if len(e.recs) != 3 {
		t.Fatalf("%d records, want 3; warnings %q, unmapped %q", len(e.recs), e.warnings, e.reasons)
	}
	for i, r := range e.recs {
		raw, rel, sup := rawOf(r), "unknown", "not-excluded"
		if r.Body == "three" {
			rel, sup = "superseded-version", "earlier-version"
		}
		if raw["live_message_state"] != "undecided" || e.facts[i].Relation != rel || raw["supersession"] != sup {
			t.Errorf("%s: live_message_state %v, relation %s, supersession %v; want undecided, %s and %s", r.Body, raw["live_message_state"], e.facts[i].Relation, raw["supersession"], rel, sup)
		}
	}
	if got := e.notes["live_key_undecided.residue.t4.key"]; got != "Postbox table t4 absent" {
		t.Errorf("note live_key_undecided.residue.t4.key = %q, want the table's absence", got)
	}

	m := &fakeCtx{}
	boom := errors.New("a damaged page")
	if st, err := iostelegram.MessageStateFrom(t.Context(), m, boom); st != "undecided" || err != nil { // two failed lookups
		t.Errorf("a failed lookup: %q, %v; want undecided", st, err)
	}
	if len(m.notes) != 1 || m.notes[0][0] != "live_key_undecided.residue.t4.key" || !strings.Contains(m.notes[0][1], boom.Error()) {
		t.Errorf("notes %q, want the cause stated once", m.notes)
	}
	for _, refused := range []error{parse.ErrBudget, sqlitedb.ErrNoBudget} {
		if st, err := iostelegram.MessageStateFrom(t.Context(), &fakeCtx{}, refused); st != "" || !errors.Is(err, parse.ErrBudget) {
			t.Errorf("a budget refused with %v: %q, %v; want a fatal error wrapping parse.ErrBudget", refused, st, err)
		}
	}
}

// editedIndex is a store the engine wrote, with one superseded version of p5a0b1 ("gone") in ft41 and nothing live, then
// changed by stmts and checkpointed.
func editedIndex(t *testing.T, stmts ...string) map[string][]byte {
	t.Helper()
	return indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'gone', 't1')")
		exec("DELETE FROM ft41")
		for _, q := range stmts {
			exec(q)
		}
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	})
}

// TestTelegramIOSResidueOptions (design 6.4.1; Go-only, stated in the limitation item): the options of the index are
// noted as stored. A text value is quoted, a key only where it would not read back, a cut states the whole length, and
// the secure-delete option alone is "set", also at 0, with the format version still 4.
func TestTelegramIOSResidueOptions(t *testing.T) {
	long := strings.Repeat("q", 300)
	for _, c := range []struct{ name, change, note, secure string }{
		{"an option of the engine", "INSERT INTO ft41(ft41, rank) VALUES ('secure-delete', 1)", "secure-delete=1", "set"},
		{"the option at 0", "INSERT INTO ft41(ft41, rank) VALUES ('secure-delete', 0)", "secure-delete=0", "set"},
		{"a long value", "INSERT INTO ft41_config VALUES ('x', '" + long + "')", `x="` + long[:256] + `" (cut at 256 of 300 bytes)`, ""},
		{"a long key", "INSERT INTO ft41_config VALUES ('" + long + "', 1)", `"` + long[:256] + `" (cut at 256 of 300 bytes)=1`, ""},
		{"a key that reads as two options", "INSERT INTO ft41_config VALUES ('a=1,b', 2)", `"a=1,b"=2`, ""},
		{"a key of no valid text", "INSERT INTO ft41_config VALUES (CAST(X'61FF00' AS TEXT), 2)", `"a\xff\x00"=2`, ""},
		{"a text that looks like a number", "INSERT INTO ft41_config VALUES ('x', '8')", `x="8"`, ""},
		{"other values", "INSERT INTO ft41_config VALUES ('w', NULL), ('x', 0.5), ('y', X'0102'), ('z', 'NULL')", `w=NULL,x=0.5,y=a BLOB of 2 bytes,z="NULL"`, ""},
	} {
		e := residueRun(t, editedIndex(t, c.change))
		if got := e.notes["ft41_config_options"]; got != c.note {
			t.Errorf("%s: note ft41_config_options = %q, want %q", c.name, got, c.note)
		}
		r, _ := residueOf(t, e, "0:1", "gone")
		if got, _ := rawOf(r)["index_secure_delete"].(string); got != c.secure {
			t.Errorf("%s: index_secure_delete %q, want %q", c.name, got, c.secure)
		}
	}
}

// TestTelegramIOSResidueUnreferencedRows (design 6.4.4, Q9; Go-only, stated in the limitation item): the rows of ft41_data
// no live segment names are counted and never decoded; when the table cannot be read whole the counts are undecided, not
// a number, and the versions of the leaves that were read are still given.
func TestTelegramIOSResidueUnreferencedRows(t *testing.T) {
	const orphans = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60) INSERT INTO ft41_data SELECT (900 << 37) + i, CAST(printf('orphan%03d%.*c', i, 500, 'q') AS BLOB) FROM n"
	files := editedIndex(t, orphans)
	e := residueRun(t, files)
	residueOf(t, e, "0:1", "gone")
	if got := e.notes["ft41_data_rows_unreferenced"]; got != "60" {
		t.Errorf("ft41_data_rows_unreferenced = %q, want 60", got)
	}

	const page = 4096
	at := bytes.Index(files["db"], []byte("orphan030"))
	if at < 0 {
		t.Fatal("no row to wipe")
	}
	clear(files["db"][at/page*page : (at/page+1)*page])
	e = residueRun(t, files)
	residueOf(t, e, "0:1", "gone")
	for _, k := range []string{"ft41_data_rows_unreferenced", "ft41_dlidx_rows"} {
		if got := e.notes[k]; !strings.HasPrefix(got, "undecided: ") {
			t.Errorf("a lost page: note %s = %q, want undecided", k, got)
		}
	}
	if got := e.notes["ft41_residue_state"]; got != "read" {
		t.Errorf("a lost page no segment names: state %q, want read", got)
	}
}

// TestTelegramIOSRunsStateTheirOwnUndecidedLookup (4I6d final review I1): the typed rows and the residue run of one job
// write to one emitter, which keeps the first value of a note, and each states why its own t4 lookup is undecided. The
// content rows never have a key lookup; the residue run has one, so it states a cause only when the lookup failed.
func TestTelegramIOSRunsStateTheirOwnUndecidedLookup(t *testing.T) {
	noT4 := indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'gone', 't1')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM ft41 WHERE rowid = 1")
	})
	for _, c := range []struct {
		name, residue, state string
		files                map[string][]byte
	}{
		{"t4 absent", "Postbox table t4 absent", "undecided", noT4},
		{"t4 whole", "", "", variantFiles(t, "tgios-fts-wal", true)},
	} {
		h, p := parsertest.NewHarness(t), iostelegram.Parser{}
		in, e := bundleOf(h, c.files, appRemote, appLogical).Input(h, p, false), &typedEmitter{notes: map[string]string{}}
		if _, err := recrun.Run(t.Context(), in, e, p.Mappings(), p.Meta().Claims); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		typed := len(e.recs)
		if _, err := resrun.Run(t.Context(), in, e, p.Residues()); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(e.recs) == typed {
			t.Fatalf("%s: no residue record", c.name)
		}
		for _, r := range e.recs[typed:] {
			if got := rawOf(r)["live_message_state"]; (got == "undecided") != (c.state == "undecided") {
				t.Errorf("%s: %s: live_message_state %v", c.name, r.Body, got)
			}
		}
		if got := e.notes[noteContentT4]; got != textContentT4 {
			t.Errorf("%s: note %s = %q, want the content rows' cause %q", c.name, noteContentT4, got, textContentT4)
		}
		if got := e.notes["live_key_undecided.residue.t4.key"]; got != c.residue {
			t.Errorf("%s: note live_key_undecided.residue.t4.key = %q, want %q", c.name, got, c.residue)
		}
	}
}

// TestTelegramIOSResidueItemLiveElsewhereInItsColumn (design 6.4.2 step 3): an identifier the live index holds in column 1
// is live there whatever its position; such a row is no identity of its own, and never equals a version.
func TestTelegramIOSResidueItemLiveElsewhereInItsColumn(t *testing.T) {
	e := residueRun(t, editedIndex(t, "INSERT INTO ft41 VALUES ('p5', 'x p5a0b1', 'gone', 't1')"))
	r, f := residueOf(t, e, "0:1", "gone")
	raw := rawOf(r)
	if n, _ := asInt(raw["live_item_rowids_total"]); raw["live_item_state"] != "present" || n != 1 || f.Relation != "superseded-version" {
		t.Errorf("live_item_state %v, %v rowids, relation %s; want present, 1, superseded-version", raw["live_item_state"], raw["live_item_rowids_total"], f.Relation)
	}
}

// TestTelegramIOSResidueRunFailureIsFatal: a failure that is no fact about the stored data (a read of the file that
// failed, a recovered panic of the reader or of the decoder, a broken promise of the resolver) ends the run; it is never
// stated as an index that is undecided. The calls are direct: no store is known that makes a decoder panic, and a row
// lookup gives a payload over the cap as a damaged page, so a bare ErrLimit is held only against a change of the reader.
func TestTelegramIOSResidueRunFailureIsFatal(t *testing.T) {
	boom := errors.New("the device went away")
	m, out := &fakeCtx{}, &residueSink{}
	if err := iostelegram.SegmentsFailed(t.Context(), m, out, fmt.Errorf("fts5: leaf rowid 7: %w", boom)); !errors.Is(err, boom) {
		t.Errorf("a failed read: %v, want it returned", err)
	}
	if len(out.warnings)+len(m.notes) != 0 {
		t.Errorf("a failed read is stated as a fact of the index: warnings %q, notes %q", out.warnings, m.notes)
	}
	for _, fault := range []error{sqlitedb.ErrInternal, &fts5.Error{Err: fts5.ErrInternal, Rowid: 7}} { // a panic of the reader, of the decoder
		out := &residueSink{}
		if err := iostelegram.SegmentsFailed(t.Context(), m, out, fault); !errors.Is(err, fault) || len(out.warnings) != 0 {
			t.Errorf("%v: %v, warnings %q; want it returned and nothing stated", fault, err, out.warnings)
		}
	}
	for _, data := range []error{sqlitedb.ErrCorrupt, sqlitefile.ErrLimit} { // a damaged page, a payload over the reader's cap
		out := &residueSink{}
		if err := iostelegram.SegmentsFailed(t.Context(), m, out, data); err != nil || len(out.warnings) != 2 {
			t.Errorf("%v: %v, warnings %q; want one warning", data, err, out.warnings)
		}
	}
}

// TestTelegramIOSResidueLimits (plan 4I6d Task 11, preflight F5; Go-only, stated in the limitation item): a step or entry
// limit is limit-reached with one warning and no finding, never undecided and never a part of the versions; a budget that
// refuses the resolver is the run's error, wrapping parse.ErrBudget, whatever it had read.
func TestTelegramIOSResidueLimits(t *testing.T) {
	files := variantFiles(t, "tgios-fts", true)
	for name, o := range map[string]fts5.Opts{"steps": {StepLimit: 10}, "entries": {EntryLimit: 1}} {
		e, _, err := residueRunWith(t, files, iostelegram.ResiduesWith(o))
		if err != nil {
			t.Fatal(err)
		}
		if len(e.recs)+len(e.reasons) != 0 || e.notes["ft41_residue_state"] != "limit-reached" || len(e.warnings) != 2 ||
			!strings.HasPrefix(e.warnings[0], "sqlite:table=ft41_data;rowid=") || !strings.HasPrefix(e.warnings[1], "text index limit reached: ") {
			t.Errorf("%s: %d records, state %q, warnings %q; want limit-reached and one warning", name, len(e.recs), e.notes["ft41_residue_state"], e.warnings)
		}
	}
	mc, _, _ := residueContext(t, files, 0)
	if err := iostelegram.SegmentsFailed(t.Context(), mc, &residueSink{}, &fts5.Error{Err: fts5.ErrNoBudget}); !errors.Is(err, parse.ErrBudget) || !errors.Is(err, fts5.ErrNoBudget) {
		t.Errorf("a refused budget: %v, want an error wrapping parse.ErrBudget and fts5.ErrNoBudget", err)
	}
	refusals, done := 0, false
	for limit := int64(64 << 10); limit <= 64<<20 && !done; limit += 48 << 10 {
		h := parsertest.NewHarness(t)
		in := bundleOf(h, files, appRemote, appLogical).Input(h, iostelegram.Parser{}, false)
		in.Budget = parse.NewBudget(limit).View()
		e := &typedEmitter{notes: map[string]string{}}
		_, err := resrun.Run(t.Context(), in, e, iostelegram.Parser{}.Residues())
		switch {
		case err == nil:
			done = len(e.recs) == len(stageDResidue["tgios-fts"].records)
			if !done {
				t.Fatalf("a budget of %d: %d records and no error, state %q", limit, len(e.recs), e.notes["ft41_residue_state"])
			}
		case !errors.Is(err, parse.ErrBudget) && !errors.Is(err, sqlitedb.ErrNoBudget):
			t.Fatalf("a budget of %d: %v, want a budget error", limit, err)
		default:
			refusals++
		}
		if used := in.Budget.Used(); used != 0 {
			t.Fatalf("a budget of %d holds %d bytes after the run", limit, used)
		}
	}
	if refusals == 0 || !done {
		t.Errorf("%d refusals, read whole %v: the sweep proves nothing", refusals, done)
	}
}

// TestTelegramIOSResidueVersionItem (ruling Q3): the identity of a version is its column 1, exactly one word of the pinned
// form at position 0; the same word in another column, a second identifier, a second word, a later position, or a word of
// another form decide no identity.
func TestTelegramIOSResidueVersionItem(t *testing.T) {
	e := func(term string, pos ...fts5.Pos) fts5.Entry { return fts5.Entry{Term: []byte(term), Pos: pos} }
	for _, c := range []struct {
		name    string
		entries []fts5.Entry
		want    postbox.IndexKey
		why     string
	}{
		{"one", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1})}, postbox.IndexKey{PeerID: 5, ID: 1}, ""},
		{"in the contents too", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1}, fts5.Pos{Col: 2, Off: 4})}, postbox.IndexKey{PeerID: 5, ID: 1}, ""},
		{"only in the contents", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 2})}, postbox.IndexKey{}, residueReasonPrefixes[0]},
		{"two", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1}), e("p5a0b2", fts5.Pos{Col: 1, Off: 1})}, postbox.IndexKey{}, residueReasonPrefixes[1]},
		{"one twice", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1}, fts5.Pos{Col: 1, Off: 1})}, postbox.IndexKey{}, residueReasonPrefixes[1]},
		{"a second word", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1}), e("x", fts5.Pos{Col: 1, Off: 1})}, postbox.IndexKey{}, residueReasonPrefixes[2]},
		{"a later position", []fts5.Entry{e("p5a0b1", fts5.Pos{Col: 1, Off: 1})}, postbox.IndexKey{}, residueReasonPrefixes[2]},
		{"another form", []fts5.Entry{e("p05a0b1", fts5.Pos{Col: 1})}, postbox.IndexKey{}, residueReasonPrefixes[2]},
	} {
		key, why := iostelegram.VersionItem(fts5.Version{Entries: c.entries})
		if why != c.why || why == "" && key != c.want {
			t.Errorf("%s: %+v, %q; want %+v, %q", c.name, key, why, c.want, c.why)
		}
	}
}

// TestTelegramIOSResidueTagsAreCapped (plan 4I6d Task 11; Go-only, stated in the limitation item): a version of 70 tags
// lists the first 64 in their order, with the total and the cut stated; a word that is no tag is counted beside them.
func TestTelegramIOSResidueTagsAreCapped(t *testing.T) {
	var tags []string
	for i := range 70 {
		tags = append(tags, fmt.Sprintf("t%d", i))
	}
	e := residueRun(t, indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41 VALUES ('p5', 'p5a0b1', 'gone', ?)", strings.Join(append(tags, "t01"), " "))
		exec("DELETE FROM ft41")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	}))
	r, _ := residueOf(t, e, "0:1", "gone")
	raw := rawOf(r)
	list, _ := raw["tags"].([]any)
	total, _ := asInt(raw["tags_total"])
	odd, _ := asInt(raw["tags_unexpected_total"])
	if len(list) != 64 || total != 70 || raw["tags_truncated"] != true || odd != 1 {
		t.Fatalf("%d tags, total %v, truncated %v, %d unexpected; want 64 of 70 and one", len(list), raw["tags_total"], raw["tags_truncated"], odd)
	}
	for i, v := range list {
		if n, ok := asInt(v); !ok || n != int64(i) {
			t.Errorf("tag %d is %v", i, v)
		}
	}
}

// TestTelegramIOSTokenText (plan 4I6d P9, design 6.4.3): tokens are joined by single spaces in position order, each run of
// missing positions is one mark and counted once, and the text stops growing past what a Body keeps while the runs are
// still counted.
func TestTelegramIOSTokenText(t *testing.T) {
	for _, c := range []struct {
		offs []int
		want string
		gaps int
	}{
		{nil, "", 0},
		{[]int{0, 1, 2}, "a b c", 0},
		{[]int{2, 3}, "\u2026 a b", 1},
		{[]int{0, 4, 5, 9}, "a \u2026 b c \u2026 d", 2},
		{[]int{0, 0, 1}, "a b c", 0},
	} {
		if got, gaps := iostelegram.TokenText(c.offs, ""); got != c.want || gaps != c.gaps {
			t.Errorf("%v: %q with %d gaps, want %q with %d", c.offs, got, gaps, c.want, c.gaps)
		}
	}
	offs := make([]int, 200_000)
	for i := range offs {
		offs[i] = 2 * i
	}
	text, gaps := iostelegram.TokenText(offs, "word")
	if len(text) <= 256<<10 || len(text) > 257<<10 || gaps != len(offs)-1 {
		t.Errorf("%d bytes with %d gaps, want just past %d bytes and every gap counted (%d)", len(text), gaps, 256<<10, len(offs)-1)
	}
}

// TestTelegramIOSSupersessionTable (plan 4I6d P7): the relation and the supersession of every pair of live states.
func TestTelegramIOSSupersessionTable(t *testing.T) {
	for _, c := range []struct {
		live                 bool
		msg, rel, sup, basis string
	}{
		{true, "present", "superseded-version", "earlier-version", "item-live-in-index"},
		{true, "absent", "superseded-version", "earlier-version", "item-live-in-index"},
		{true, "undecided", "superseded-version", "earlier-version", "item-live-in-index"},
		{false, "absent", "absent-from-live", "not-excluded", "id-change-unjoinable"},
		{false, "present", "absent-from-live", "undecided", "live-message-unindexed"},
		{false, "undecided", "unknown", "not-excluded", "id-change-unjoinable"},
	} {
		if rel, sup, basis := iostelegram.SupersessionOf(c.live, c.msg); rel != c.rel || sup != c.sup || basis != c.basis {
			t.Errorf("item live %v, message %s: %s, %s, %s; want %s, %s, %s", c.live, c.msg, rel, sup, basis, c.rel, c.sup, c.basis)
		}
	}
}
