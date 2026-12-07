package artparse_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

// The residue route of the typed pass (plan 4I6d, design §6.3, rulings Q1, BC1, BC2, P3, P5).

// resParser is a claiming RowMapper (it maps every recovered row of its claimed table t7) that also
// declares residue mappings.
type resParser struct {
	*recParser
	residues []parse.ResidueMapping
}

func (p *resParser) Residues() []parse.ResidueMapping { return p.residues }

var _ parse.ResidueMapper = (*resParser)(nil)

func newResParser(ms ...parse.ResidueMapping) *resParser {
	return &resParser{recParser: newRecParser("rp", "t7"), residues: ms}
}

// residueMapping is a residue mapping named "fake" of method that hands over the findings, then
// returns end.
func residueMapping(method string, end error, fs ...parse.Residue) parse.ResidueMapping {
	return parse.ResidueMapping{Name: "fake", Method: method, Run: func(ctx context.Context, _ parse.MapContext, out parse.ResidueSink) error {
		for _, f := range fs {
			if err := out.Version(ctx, f); err != nil {
				return err
			}
		}
		return end
	}}
}

// residueAt is a finding inside the block of row rowid of table d, at offset 4; rec nil makes it
// unmapped for the reason "why".
func residueAt(rowid int64, rec *records.Record) parse.Residue {
	f := parse.Residue{Table: "d", Column: "block", Rowid: rowid, Offset: 4, Relation: "absent-from-live", Record: rec}
	if rec == nil {
		f.Reason = "why"
	}
	return f
}

func residueRecord() *records.Record {
	return &records.Record{Type: message.Type, Summary: "residue", Payload: recordstest.ValidPayload(message.Type)}
}

// residueBundle is a 512-byte-page database with d(id INTEGER PRIMARY KEY, block BLOB) (rows 2..9 in
// the database file) and t7(id INTEGER PRIMARY KEY, body TEXT) (rows 1 and 2), and a WAL whose one
// commit deletes t7 row 2, so the typed runner recovers it from the overlaid database page. walMode
// states WAL mode in the header; without it the library warns wal-mode-mismatch on every open.
func residueBundle(t testing.TB, walMode bool) (db, wal []byte) {
	t.Helper()
	b := sqlitetest.New(sqlitetest.Options{PageSize: 512})
	if walMode {
		b.Patch(18, 2, 2)
	}
	d := b.CreateTable("d", "CREATE TABLE d(id INTEGER PRIMARY KEY, block BLOB)")
	for id := int64(2); id <= 9; id++ {
		d.Insert(id, nil, bytes.Repeat([]byte{byte(id)}, 40))
	}
	t7 := b.CreateTable("t7", "CREATE TABLE t7(id INTEGER PRIMARY KEY, body TEXT)")
	t7.Insert(1, nil, "kept")
	t7.Insert(2, nil, "deleted in the WAL")
	db = b.Bytes()
	snap := b.Snapshot()
	w := b.NewWAL(false, 0x51, 0x52, 0)
	t7.Delete(2)
	b.CommitTo(w, snap)
	return db, w.Bytes()
}

// liveCell is the range and role of the live cell of d rowid, read with sqlitedb alone.
func liveCell(t testing.TB, db, wal []byte, rowid int64) (records.Range, parse.FileRole) {
	t.Helper()
	v, err := sqlitedb.Open(t.Context(), sqlitedb.Files{DB: bytes.NewReader(db), DBSize: int64(len(db)), WAL: bytes.NewReader(wal), WALSize: int64(len(wal))}, parse.NewBudget(1<<30).View())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Release()
	tb, err := v.Table(t.Context(), "d", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, ok, err := tb.Get(t.Context(), rowid)
	if err != nil || !ok {
		t.Fatalf("d rowid %d: found %v, %v", rowid, ok, err)
	}
	return r.Range()
}

// residueRun runs the typed pass of p over the bundle and returns the case and the one job.
func residueRun(t *testing.T, db, wal []byte, p *resParser, mod func(*artparse.Options)) (*recCase, artparse.JobResult) {
	t.Helper()
	rc := newRecCaseOf(t, db, wal)
	sum := recoverOK(t, rc.host(mod, regFake(t, p, p.name)), artparse.RecoverOptions{})
	if len(sum.Jobs) != 1 {
		t.Fatalf("%d jobs: %+v", len(sum.Jobs), sum.Jobs)
	}
	return rc, sum.Jobs[0]
}

func recoveryOf(t *testing.T, rc *recCase, id int64) map[string]any {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(rc.full(id).Payload, &p); err != nil {
		t.Fatal(err)
	}
	rec, _ := p["recovery"].(map[string]any)
	return rec
}

// warnings are the reasons of the job's analysis.warning entries at each locator.
func warnings(rc *recCase) map[string][]string {
	out := map[string][]string{}
	for _, e := range rc.audit(evidence.ActionAnalysisWarning) {
		loc, _ := e.Details["path"].(string)
		r, _ := e.Details["reason"].(string)
		out[loc] = append(out[loc], r)
	}
	return out
}

// The host stamps a residue record as recovered (design §6.3, BC2: the end-to-end test of the real stamp):
// Deleted, the residue method, its base confidence, the locator and range of the live cell and
// payload.recovery with origin live-structure and via typed-residue; a recovered row of the same job keeps
// via typed-recovery.
func TestResidueRecordsAreStamped(t *testing.T) {
	db, wal := residueBundle(t, true)
	rc, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(7, residueRecord()))), nil)
	if j.Outcome != artparse.OutcomeComplete || j.Notes["residue_versions.fake"] != "1" || j.SkippedInvalid != 0 {
		t.Fatalf("job %+v", j)
	}
	wantRange, role := liveCell(t, db, wal, 7)
	if role != parse.RoleDB {
		t.Fatalf("the live cell of d rowid 7 is in %q, the fixture wants it in the database file", role)
	}
	var sawResidue, sawRow bool
	for _, r := range rc.rows(byParser("rp.recover")) {
		rec := recoveryOf(t, rc, r.ID)
		switch {
		case r.Locator == "sqlite:table=d;rowid=7;blob_offset=4":
			sawResidue = true
			if !r.Deleted || !r.Recovered || r.Method != "fts5-segment-residue" || r.Confidence == nil || *r.Confidence != 50 || r.ArtifactID != rc.dbs[0].ID {
				t.Errorf("residue record %+v", r)
			}
			if r.Range == nil || *r.Range != wantRange {
				t.Errorf("residue range %v, want the live cell's %v", r.Range, wantRange)
			}
			for k, want := range map[string]any{"relation": "absent-from-live", "origin": "live-structure", "via": "typed-residue", "table_basis": "schema", "file": "db"} {
				if rec[k] != want {
					t.Errorf("payload.recovery.%s = %v, want %v", k, rec[k], want)
				}
			}
			if _, ok := rec["page"].(float64); !ok {
				t.Errorf("payload.recovery.page = %v", rec["page"])
			}
			if _, ok := rec["cell"].(float64); !ok {
				t.Errorf("payload.recovery.cell = %v", rec["cell"])
			}
			if _, ok := rec["wal"]; ok {
				t.Errorf("payload.recovery.wal = %v: the live view states no salts", rec["wal"])
			}
		case strings.HasPrefix(r.Locator, "sqlite:table=t7;"):
			sawRow = true
			if rec["via"] != "typed-recovery" || rec["origin"] == "live-structure" {
				t.Errorf("recovered row %s: payload.recovery = %v", r.Locator, rec)
			}
		default:
			t.Errorf("unexpected record at %q", r.Locator)
		}
	}
	if !sawResidue || !sawRow {
		t.Fatalf("residue record %v, recovered t7 row %v: want both", sawResidue, sawRow)
	}
}

// A residue mapping cannot stamp: a record that sets Recovery is refused and counted, and the job is
// incomplete (4I6c C1).
func TestResidueParserCannotStamp(t *testing.T) {
	db, wal := residueBundle(t, true)
	rec := residueRecord()
	rec.Recovery = "fts5-segment-residue"
	rc, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(7, rec))), nil)
	if j.Outcome != artparse.OutcomeIncomplete || j.Reason != "records-refused" {
		t.Fatalf("job %+v, want incomplete records-refused", j)
	}
	for _, r := range rc.rows(records.Filter{IncludeSuperseded: true, Parsers: []records.ParserRef{{Name: "rp.recover"}}}) {
		if strings.HasPrefix(r.Locator, "sqlite:table=d;") {
			t.Errorf("the refused residue was written: %+v", r)
		}
	}
	refused := 0
	for _, e := range rc.audit() {
		if r, _ := e.Details["reason"].(string); strings.Contains(r, "the mapper marked the record as recovered") {
			refused++
		}
	}
	if refused != 1 {
		t.Errorf("%d refusals audited, want 1", refused)
	}
}

// An unmapped residue is a counted warning at its locator and a note, never an unmapped claimed row: it
// is not in JobResult.Unmapped and its locator is not handed to the generic run (P3).
func TestResidueUnmappedIsCounted(t *testing.T) {
	db, wal := residueBundle(t, true)
	rc, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(7, nil))), nil)
	if j.Outcome != artparse.OutcomeComplete || j.Notes["unmapped_residue.fake"] != "1" || j.Unmapped != 0 || len(j.UnmappedLocators) != 0 || j.UnmappedOverflow {
		t.Fatalf("job %+v", j)
	}
	if got := warnings(rc)["sqlite:table=d;rowid=7;blob_offset=4"]; !slices.Equal(got, []string{"residue not mapped: why"}) {
		t.Errorf("warnings at the residue's locator: %q", got)
	}
}

// A finding the host cannot locate is skipped, warned about once and makes the job incomplete (P5, F13).
func TestResidueSkippedMakesTheJobIncomplete(t *testing.T) {
	db, wal := residueBundle(t, true)
	rc, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(99, residueRecord()))), nil)
	if j.Outcome != artparse.OutcomeIncomplete || j.Reason != "1 residue versions skipped: the host could not locate or validate them" || j.SkippedInvalid != 1 {
		t.Fatalf("job %+v", j)
	}
	if got := warnings(rc)["sqlite:table=d;rowid=99;blob_offset=4"]; len(got) != 1 || !strings.HasPrefix(got[0], "residue skipped: ") {
		t.Errorf("warnings at the skipped finding: %q, want one skip warning", got)
	}
}

// A method outside the runner's method table is refused before anything is read: the job is incomplete
// and its reason names the runner (Q2).
func TestResidueMethodRefused(t *testing.T) {
	db, wal := residueBundle(t, true)
	rc, j := residueRun(t, db, wal, newResParser(residueMapping("made-up", nil, residueAt(7, residueRecord()))), nil)
	if j.Outcome != artparse.OutcomeIncomplete || !strings.Contains(j.Reason, "resrun") || !strings.Contains(j.Reason, "made-up") {
		t.Fatalf("job %+v, want incomplete with a reason naming resrun and the method", j)
	}
	for _, r := range rc.rows(byParser("rp.recover")) {
		if strings.HasPrefix(r.Locator, "sqlite:table=d;") {
			t.Errorf("a residue record was written by a refused mapping: %+v", r)
		}
	}
}

// A budget refusal in a residue mapping is fatal: the job ends with the memory-budget reason (BC3).
func TestResidueBudgetRefusalIsFatal(t *testing.T) {
	db, wal := residueBundle(t, true)
	end := fmt.Errorf("%w: the index does not fit", parse.ErrBudget)
	_, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, end)), nil)
	if j.Outcome != artparse.OutcomeIncomplete || j.Reason != "memory budget exceeded (raise --mem-budget)" {
		t.Fatalf("job %+v, want incomplete with the memory-budget reason", j)
	}
}

// Both runners open a view of the same files, so the library warnings of those files are seen twice;
// exactly one copy reaches the job (coordinator ruling T2a). A warning of the residue runner's own is not
// filtered.
func TestResidueLibraryWarningsReachTheJobOnce(t *testing.T) {
	db, wal := residueBundle(t, false) // the header states rollback mode beside a WAL: wal-mode-mismatch
	rc, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(99, residueRecord()))), nil)
	if j.SkippedInvalid != 1 {
		t.Fatalf("job %+v", j)
	}
	mismatch, skipped := 0, 0
	for _, rs := range warnings(rc) {
		for _, r := range rs {
			switch {
			case strings.HasPrefix(r, "wal-mode-mismatch: "):
				mismatch++
			case strings.HasPrefix(r, "residue skipped: "):
				skipped++
			}
		}
	}
	if mismatch != 1 || skipped != 1 {
		t.Errorf("%d wal-mode-mismatch and %d residue-skipped warnings reached the job, want 1 and 1", mismatch, skipped)
	}
}

// The host runs the residue runner only for a parser that declares residue mappings, only after the typed
// runner in the same job, and never after a failed typed runner: so the job's incomplete.<role> notes are
// always written (by the typed runner; coordinator ruling T2a) and the residue runner writes none.
func TestResidueRunsAfterTheTypedRunner(t *testing.T) {
	db, wal := residueBundle(t, true)
	var calls []string
	var typedErr error
	seams := func(o *artparse.Options) {
		artparse.WithTypedRunner(o, func(ctx context.Context, in *parse.Input, out parse.RecoveryEmitter, ms []parse.TableMapping, cs []parse.TableClaim) (recrun.Report, error) {
			calls = append(calls, "recrun")
			if typedErr != nil {
				return recrun.Report{}, typedErr
			}
			return recrun.Run(ctx, in, out, ms, cs)
		})
		artparse.WithResidueRunner(o, func(ctx context.Context, in *parse.Input, out parse.RecoveryEmitter, rs []parse.ResidueMapping) (resrun.Report, error) {
			calls = append(calls, "resrun")
			return resrun.Run(ctx, in, out, rs)
		})
	}
	_, j := residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(7, residueRecord()))), seams)
	if j.Outcome != artparse.OutcomeComplete || !slices.Equal(calls, []string{"recrun", "resrun"}) {
		t.Fatalf("job %s, runners %v: want complete, recrun then resrun", j.Outcome, calls)
	}

	calls, typedErr = nil, errors.New("typed runner failed")
	_, j = residueRun(t, db, wal, newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil, residueAt(7, residueRecord()))), seams)
	if j.Outcome != artparse.OutcomeIncomplete || !slices.Equal(calls, []string{"recrun"}) {
		t.Errorf("job %s, runners %v: want incomplete and no residue run after a failed typed runner", j.Outcome, calls)
	}

	// a parser without residue mappings runs exactly as before: the residue runner is never called
	calls, typedErr = nil, nil
	rc := newRecCaseOf(t, db, wal)
	sum := recoverOK(t, rc.host(seams, regRec(t, newRecParser("rm", "t7"))), artparse.RecoverOptions{})
	if len(sum.Jobs) != 1 {
		t.Fatalf("%d jobs: %+v", len(sum.Jobs), sum.Jobs)
	}
	if sum.Jobs[0].Outcome != artparse.OutcomeComplete || !slices.Equal(calls, []string{"recrun"}) {
		t.Errorf("job %s, runners %v: want complete with the typed runner alone", sum.Jobs[0].Outcome, calls)
	}
}

// A parser that declares residue mappings but claims no table would never have them run (the typed pass
// runs only claiming parsers, and only those have a ".recover" identity): New refuses it.
func TestResidueMapperWithoutClaimsRefused(t *testing.T) {
	p := newResParser(residueMapping(resrun.MethodFTS5SegmentResidue, nil))
	p.claims = nil
	reg := regFake(t, p, p.name)
	_, err := artparse.New(newCase(t), []artparse.Registered{reg}, artparse.Options{Limits: parse.DefaultLimits()})
	if !errors.Is(err, artparse.ErrResiduesWithoutClaims) {
		t.Fatalf("New = %v, want ErrResiduesWithoutClaims", err)
	}
	if !strings.Contains(err.Error(), "rp") {
		t.Errorf("the error %q does not name the parser", err)
	}
	// the same parser with a claim is accepted
	if _, err := artparse.New(newCase(t), []artparse.Registered{regFake(t, newResParser(), "rp")}, artparse.Options{Limits: parse.DefaultLimits()}); err != nil {
		t.Errorf("New with a claiming residue parser = %v", err)
	}
}
