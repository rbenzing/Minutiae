package parsertest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

// The residue kit (plan 4I6d Task 7, ruling BC2; stated reason: the first parser residue mapping had no fixture-level
// comparison). A residue record is matched to the oracle by its live locator (resrun.Locator of the table, rowid,
// blob offset and WAL frame), never by its order, and every fact the host stamps is compared.

func residueRec() records.Record {
	return records.Record{Type: "message", Body: "deleted words", Summary: "telegram: deleted words", Payload: map[string]any{"k": "v"}}
}

func residueWant(rec records.Record) ResidueExpectRecord {
	return ResidueExpectRecord{
		Table: "ft41_data", Rowid: 137438953473, BlobOffset: 12, File: "db", Page: 5, Offset: 4000, Length: 90,
		Method: resrun.MethodFTS5SegmentResidue, Relation: "absent-from-live", Origin: parse.OriginLiveStructure,
		Basis: "schema", Confidence: 50, Notes: []string{"segment 3"}, Digest: recordDigest(rec),
	}
}

// residueGot is the emitted record that matches w exactly, as resrun would stamp it.
func residueGot(rec records.Record, w ResidueExpectRecord) recoverEmitted {
	return recoverEmitted{rec: rec, facts: parse.RecoveredFacts{
		Table: w.Table, Method: w.Method, Basis: w.Basis, Relation: w.Relation, Origin: w.Origin, Confidence: w.Confidence,
		Role: parse.FileRole(w.File), Range: records.Range{Offset: w.Offset, Length: w.Length},
		Locator: resrun.Locator(w.Table, w.Rowid, w.BlobOffset, parse.FileRole(w.File), w.Frame),
		Page:    w.Page, Notes: slices.Clone(w.Notes),
	}}
}

func oneMapping(versions, emitted, unmapped int64) resrun.Report {
	return resrun.Report{Mappings: []resrun.MappingCounts{{Name: "ft41", Versions: versions, Emitted: emitted, Unmapped: unmapped}}}
}

func TestResidueKitMatchesByLocator(t *testing.T) {
	rec := residueRec()
	w := residueWant(rec)
	wal := w
	wal.File, wal.Frame, wal.Offset = "wal", 3, 9000
	full := w
	exp := ExpRecord{Type: "message", Body: &rec.Body, Summary: &rec.Summary, Payload: map[string]any{"k": "v"}}
	full.Record = &exp
	with := func(f func(*recoverEmitted)) recoverEmitted {
		g := residueGot(rec, w)
		f(&g)
		return g
	}
	other := w
	other.Rowid = 137438953474
	cases := []struct {
		name string
		want []ResidueExpectRecord
		got  []recoverEmitted
		n    int
		word string
	}{
		{"matching record", []ResidueExpectRecord{w}, []recoverEmitted{residueGot(rec, w)}, 0, ""},
		{"matching record in a WAL frame", []ResidueExpectRecord{wal}, []recoverEmitted{residueGot(rec, wal)}, 0, ""},
		{"matching full record", []ResidueExpectRecord{full}, []recoverEmitted{residueGot(rec, full)}, 0, ""},
		{"wrong relation", []ResidueExpectRecord{w}, []recoverEmitted{with(func(g *recoverEmitted) { g.facts.Relation = "superseded-version" })}, 1, "relation"},
		{"wrong confidence", []ResidueExpectRecord{w}, []recoverEmitted{with(func(g *recoverEmitted) { g.facts.Confidence = 49 })}, 1, "confidence"},
		{"wrong notes", []ResidueExpectRecord{w}, []recoverEmitted{with(func(g *recoverEmitted) { g.facts.Notes = nil })}, 1, "notes"},
		{"wrong digest", []ResidueExpectRecord{w}, []recoverEmitted{with(func(g *recoverEmitted) { g.rec.Body = "other words" })}, 1, "digest"},
		{"wrong cell", []ResidueExpectRecord{w}, []recoverEmitted{with(func(g *recoverEmitted) { g.facts.Range.Offset = 4001 })}, 1, "cell"},
		{"wrong summary of a full record", []ResidueExpectRecord{full}, []recoverEmitted{func() recoverEmitted {
			g := residueGot(rec, full)
			g.rec.Summary = "telegram: other"
			return g
		}()}, 1, "Summary"},
		{"no record at the locator", []ResidueExpectRecord{w}, nil, 1, "no residue record"},
		{"two records at one locator", []ResidueExpectRecord{w}, []recoverEmitted{residueGot(rec, w), residueGot(rec, w)}, 1, "2 residue records"},
		{"a surplus record", []ResidueExpectRecord{w}, []recoverEmitted{residueGot(rec, w), residueGot(rec, other)}, 1, "does not list"},
		{"two wants at one locator, one record", []ResidueExpectRecord{w, w}, []recoverEmitted{residueGot(rec, w)}, 1, "twice"},
		{"a surplus record of another origin", []ResidueExpectRecord{w}, []recoverEmitted{residueGot(rec, w), func() recoverEmitted {
			g := residueGot(rec, other)
			g.facts.Origin = "db-under-wal"
			return g
		}()}, 1, "does not list"},
		{"another WAL frame", []ResidueExpectRecord{wal}, []recoverEmitted{func() recoverEmitted {
			g := residueGot(rec, wal)
			g.facts.Locator = resrun.Locator(wal.Table, wal.Rowid, wal.BlobOffset, parse.RoleWAL, 4)
			return g
		}()}, 2, "no residue record"},
	}
	for _, c := range cases {
		got := residueProblems(ResidueExpect{Mappings: []string{"ft41"}, Records: c.want}, Bundle{}, c.got, nil, nil, nil, oneMapping(1, 1, 0))
		if len(got) != c.n || (c.n > 0 && !strings.Contains(got[0], c.word)) {
			t.Errorf("%s: problems %q, want %d naming %q", c.name, got, c.n, c.word)
		}
	}
}

func TestResidueKitUnmappedAndWarnings(t *testing.T) {
	u := ResidueExpectUnmapped{Table: "ft41_data", Rowid: 137438953473, BlobOffset: 40, File: "db", Contains: "no item identifier"}
	uw := u
	uw.File, uw.Frame = "wal", 7
	report := func(role parse.FileRole, frame uint32, reason string) recoverUnmapped {
		return recoverUnmapped{reason: reason, facts: parse.RecoveredFacts{
			Table: u.Table, Origin: parse.OriginLiveStructure, Role: role,
			Locator: resrun.Locator(u.Table, u.Rowid, u.BlobOffset, role, frame),
		}}
	}
	reason := "text-index residue: no item identifier in column 1"
	otherOrigin := report(parse.RoleDB, 0, reason)
	otherOrigin.facts.Origin = "db-under-wal"
	w := ResidueExpectWarning{Locator: "sqlite:table=ft41_config", Contains: "format version 6"}
	warn := Warning{Locator: "sqlite:table=ft41_config", Reason: "text index format version 6 is not 4 or 5"}
	cases := []struct {
		name  string
		un    []ResidueExpectUnmapped
		got   []recoverUnmapped
		wants []ResidueExpectWarning
		warns []Warning
		notes map[string]string
		n     int
	}{
		{"unmapped matched", []ResidueExpectUnmapped{u}, []recoverUnmapped{report(parse.RoleDB, 0, reason)}, nil, nil, nil, 0},
		{"unmapped matched in a WAL frame", []ResidueExpectUnmapped{uw}, []recoverUnmapped{report(parse.RoleWAL, 7, reason)}, nil, nil, nil, 0},
		{"unmapped in another WAL frame", []ResidueExpectUnmapped{uw}, []recoverUnmapped{report(parse.RoleWAL, 8, reason)}, nil, nil, nil, 2},
		{"unmapped in the WAL, wanted in the db file", []ResidueExpectUnmapped{u}, []recoverUnmapped{report(parse.RoleWAL, 7, reason)}, nil, nil, nil, 2},
		{"unmapped surplus of another origin", nil, []recoverUnmapped{otherOrigin}, nil, nil, nil, 1},
		{"unmapped missing", []ResidueExpectUnmapped{u}, nil, nil, nil, nil, 1},
		{"unmapped surplus", nil, []recoverUnmapped{report(parse.RoleDB, 0, reason)}, nil, nil, nil, 1},
		{"unmapped for another reason", []ResidueExpectUnmapped{u}, []recoverUnmapped{report(parse.RoleDB, 0, "something else")}, nil, nil, nil, 2},
		{"two wants, one report", []ResidueExpectUnmapped{u, u}, []recoverUnmapped{report(parse.RoleDB, 0, reason)}, nil, nil, nil, 1},
		{"warning matched", nil, nil, []ResidueExpectWarning{w}, []Warning{warn}, nil, 0},
		{"warning missing", nil, nil, []ResidueExpectWarning{w}, nil, nil, 1},
		{"warning at another locator", nil, nil, []ResidueExpectWarning{w}, []Warning{{Locator: "sqlite:table=ft41", Reason: warn.Reason}}, nil, 1},
		{"a warning not wanted is no problem", nil, nil, nil, []Warning{warn}, nil, 0},
		{"note equal", nil, nil, nil, nil, map[string]string{"ft41_residue_state": "read"}, 0},
		{"note different", nil, nil, nil, nil, map[string]string{"ft41_residue_state": "undecided"}, 1},
		{"note missing", nil, nil, nil, nil, map[string]string{}, 1},
	}
	for _, c := range cases {
		want := ResidueExpect{Mappings: []string{"ft41"}, Unmapped: c.un, Warnings: c.wants}
		if c.notes != nil {
			want.Notes = map[string]string{"ft41_residue_state": "read"}
		}
		if got := residueProblems(want, Bundle{}, nil, c.got, c.warns, c.notes, oneMapping(0, 0, 0)); len(got) != c.n {
			t.Errorf("%s: problems %q, want %d", c.name, got, c.n)
		}
	}
}

func TestResidueKitCounts(t *testing.T) {
	want := ResidueExpect{Mappings: []string{"ft41"}}
	skipped := oneMapping(2, 1, 1)
	skipped.Skipped, skipped.Mappings[0].Skipped = 1, 1
	cases := []struct {
		name string
		rep  resrun.Report
		word string
	}{
		{"a skipped finding", skipped, "skipped"},
		{"versions are not emitted plus unmapped", oneMapping(3, 1, 1), "versions"},
		{"another mapping ran", resrun.Report{Mappings: []resrun.MappingCounts{{Name: "ft42"}}}, "mappings"},
	}
	if got := residueProblems(want, Bundle{}, nil, nil, nil, nil, oneMapping(2, 1, 1)); len(got) != 0 {
		t.Errorf("consistent counts: problems %q", got)
	}
	for _, c := range cases {
		got := residueProblems(want, Bundle{}, nil, nil, nil, nil, c.rep)
		if len(got) != 1 || !strings.Contains(got[0], c.word) {
			t.Errorf("%s: problems %q, want one naming %q", c.name, got, c.word)
		}
	}
}

func TestResidueExpectRefusesUnknownFields(t *testing.T) {
	good := `{"generator":{"tool":"t","files":{"db":"00"}},"variant":"v","mappings":["ft41"],` +
		`"records":[{"table":"ft41_data","rowid":1,"blob_offset":2,"file":"db","page":3,"offset":4,"length":5,"frame":0,` +
		`"method":"fts5-segment-residue","relation":"absent-from-live","origin":"live-structure","basis":"schema",` +
		`"confidence":50,"notes":[],"digest":"ab","record":{"type":"message","body":"x","payload":{}}}],` +
		`"unmapped":[{"table":"ft41_data","rowid":1,"blob_offset":9,"file":"db","frame":0,"contains":"why"}],` +
		`"warnings":[{"locator":"sqlite:table=ft41","contains":"differs"}],"notes":{"ft41_residue_state":"read"}}`
	x, err := decodeResidueExpect([]byte(good))
	if err != nil {
		t.Fatalf("a well-formed residue oracle: %v", err)
	}
	if len(x.Records) != 1 || x.Records[0].BlobOffset != 2 || x.Records[0].Record == nil || x.Unmapped[0].BlobOffset != 9 || x.Unmapped[0].File != "db" ||
		x.Warnings[0].Contains != "differs" || x.Notes["ft41_residue_state"] != "read" {
		t.Errorf("decoded %+v", x)
	}
	for _, bad := range []struct{ name, from, to string }{
		{"top level", `"variant":"v"`, `"variant":"v","residue":[]`},
		{"record", `"blob_offset":2`, `"blob_offset":2,"blob_ofset":2`},
		{"unmapped", `"contains":"why"`, `"contains":"why","reason":"why"`},
		{"warning", `"contains":"differs"`, `"contains":"differs","reason":"x"`},
		{"expected record", `"type":"message"`, `"type":"message","kind":"x"`},
	} {
		if _, err := decodeResidueExpect([]byte(strings.Replace(good, bad.from, bad.to, 1))); err == nil {
			t.Errorf("%s: an unknown key was accepted", bad.name)
		}
	}
}

// residueStub declares one residue mapping, fake, that hands over the given findings; a finding with no Reason is a
// record of the primary artifact (artifact), as the parser's own mapping would make it.
type residueStub struct {
	WellBehaved
	artifact string
	finds    []parse.Residue
}

func (p *residueStub) Residues() []parse.ResidueMapping {
	return []parse.ResidueMapping{{Name: "fake", Method: resrun.MethodFTS5SegmentResidue, Run: func(ctx context.Context, _ parse.MapContext, out parse.ResidueSink) error {
		for _, f := range p.finds {
			if f.Reason == "" {
				r := messageRecord(p.artifact, 1, "deleted words", 0, 0)
				f.Record = &r
			}
			if err := out.Version(ctx, f); err != nil {
				return err
			}
		}
		return nil
	}}}
}

// TestResidueKitRunsTheHostRunner: AssertResidueMapsLiveRows runs the real resrun.Run over a bundle and accepts a run
// that equals its oracle, whose cells are read here independently with sqlitedb; a wrong oracle and a skipped finding
// are reported.
func TestResidueKitRunsTheHostRunner(t *testing.T) {
	sb := sqlitetest.New(sqlitetest.Options{PageSize: 1024})
	d := sb.CreateTable("d", "CREATE TABLE d(id INTEGER PRIMARY KEY, block BLOB)")
	d.Insert(1, nil, bytes.Repeat([]byte{1}, 200))
	d.Insert(2, nil, bytes.Repeat([]byte{2}, 200))
	db := sb.Bytes()
	h := NewHarness(t)
	b := Fixture{Name: "x", Files: map[string][]byte{"db": db}}.Bundle(h, "/data/parsertest/residue.db")
	p := &residueStub{WellBehaved: WellBehaved{Name: "res", Version: "1.0.0"}, artifact: b.Primary.ID, finds: []parse.Residue{
		{Table: "d", Column: "block", Rowid: 2, Offset: 4, Relation: "absent-from-live", Notes: []string{"n1"}},
		{Table: "d", Column: "block", Rowid: 1, Offset: 0, Relation: "unknown", Reason: "no item identifier"},
	}}
	v, err := sqlitedb.Open(t.Context(), sqlitedb.Files{DB: bytes.NewReader(db), DBSize: int64(len(db))}, parse.NewBudget(1<<30).View())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Release()
	tb, err := v.Table(t.Context(), "d", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, ok, err := tb.Get(t.Context(), 2)
	if err != nil || !ok {
		t.Fatalf("rowid 2: %v %v", ok, err)
	}
	rng, role := row.Range()
	want := ResidueExpect{
		Mappings: []string{"fake"},
		Records: []ResidueExpectRecord{{
			Table: "d", Rowid: 2, BlobOffset: 4, File: string(role), Page: row.Loc().Page, Offset: rng.Offset, Length: rng.Length,
			Method: resrun.MethodFTS5SegmentResidue, Relation: "absent-from-live", Origin: parse.OriginLiveStructure,
			Basis: "schema", Confidence: 50, Notes: []string{"n1"}, Digest: recordDigest(messageRecord(b.Primary.ID, 1, "deleted words", 0, 0)),
		}},
		Unmapped: []ResidueExpectUnmapped{{Table: "d", Rowid: 1, BlobOffset: 0, File: "db", Contains: "item identifier"}},
		Notes:    map[string]string{"residue_versions.fake": "2", "unmapped_residue.fake": "1"},
	}
	rec := &recorder{TB: t}
	AssertResidueMapsLiveRows(rec, h, p, b, want)
	if rec.Failed() {
		t.Errorf("a run equal to its oracle was refused: %q", rec.errs)
	}
	p.artifact = "" // a residue mapping may leave the place to the host, which stamps it from the facts
	rec = &recorder{TB: t}
	AssertResidueMapsLiveRows(rec, h, p, b, want)
	if rec.Failed() {
		t.Errorf("a record that names no artifact, which the host stamps, was refused: %q", rec.errs)
	}
	p.artifact = b.Primary.ID
	wrong := want
	wrong.Records = slices.Clone(want.Records)
	wrong.Records[0].Relation = "superseded-version"
	rec = &recorder{TB: t}
	AssertResidueMapsLiveRows(rec, h, p, b, wrong)
	if len(rec.errs) != 1 || !strings.Contains(rec.errs[0], "relation") {
		t.Errorf("a wrong relation: %q, want one problem", rec.errs)
	}
	p.finds = append(p.finds, parse.Residue{Table: "d", Column: "block", Rowid: 99, Relation: "unknown", Reason: "x"})
	rec = &recorder{TB: t}
	AssertResidueMapsLiveRows(rec, h, p, b, want)
	if !slices.ContainsFunc(rec.errs, func(s string) bool { return strings.Contains(s, "skipped") }) {
		t.Errorf("a skipped finding: %q, want a problem naming it", rec.errs)
	}
}

// TestLoadResidueExpectRefusesAStaleOrForeignOracle: LoadResidueExpect accepts an oracle computed from the committed
// fixture files, and refuses one computed from other files, one for another variant and one with an unknown key.
func TestLoadResidueExpectRefusesAStaleOrForeignOracle(t *testing.T) {
	db := []byte("SQLite format 3\x00 fake body")
	sum := sha256.Sum256(db)
	hash := hex.EncodeToString(sum[:])
	dir := t.TempDir()
	writeFixture(t, dir, "v", db, hash)
	oracle := func(files, variant, extra string) string {
		return `{"generator":{"tool":"t","files":{"db":"` + files + `"}},"variant":"` + variant + `","mappings":["ft41"],` +
			`"records":[],"unmapped":[],"warnings":[],"notes":{}` + extra + `}`
	}
	cases := []struct{ name, body, word string }{
		{"current", oracle(hash, "v", ""), ""},
		{"stale generator files", oracle(strings.Repeat("0", 64), "v", ""), "other fixture files"},
		{"another variant", oracle(hash, "w", ""), "for variant"},
		{"an unknown key", oracle(hash, "v", `,"residues":[]`), "unknown field"},
	}
	for _, c := range cases {
		if err := os.WriteFile(filepath.Join(dir, "v.residue.expect.json"), []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := &recorder{TB: t}
		x := LoadResidueExpect(rec, dir, "v")
		switch {
		case c.word == "" && (rec.Failed() || x.Variant != "v" || x.Mappings[0] != "ft41"):
			t.Errorf("%s: refused or misread: %q %+v", c.name, rec.errs, x)
		case c.word != "" && (len(rec.errs) != 1 || !strings.Contains(rec.errs[0], c.word)):
			t.Errorf("%s: failures %q, want one naming %q", c.name, rec.errs, c.word)
		}
	}
}
