package resrun_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

// Plan 4I6d P4 (design §6.3): the facts of a residue finding are those of the live cell that holds it, read
// by the host: basis schema, role and range of the live row, WAL nil, and the WAL frame in the locator.
func TestResidueFactsFromTheLiveRow(t *testing.T) {
	db, wal := residueStore(t)
	r7, r8 := liveRow(t, db, wal, "d", 7), liveRow(t, db, wal, "d", 8)
	if _, role := r7.Range(); role != parse.RoleDB {
		t.Fatalf("the store does not hold rowid 7 in the database file (role %q)", role)
	}
	if _, role := r8.Range(); role != parse.RoleWAL || r8.Loc().Frame == 0 {
		t.Fatalf("the store does not hold rowid 8 in a WAL frame (role %q, frame %d)", role, r8.Loc().Frame)
	}
	em := newEmitter(t)
	rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{
		fake(nil, finding("d", "block", 7, 4, "absent-from-live"), finding("d", "block", 8, 0, "unknown")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(em.recs) != 2 || len(em.unmapped) != 0 || len(em.warns) != 0 {
		t.Fatalf("%d records, %d unmapped, warnings %v", len(em.recs), len(em.unmapped), em.warns)
	}
	want := []struct {
		row sqlitedb.Row
		rel string
		loc string
	}{
		{r7, "absent-from-live", "sqlite:table=d;rowid=7;blob_offset=4"},
		{r8, "unknown", "sqlite:table=d;rowid=8;blob_offset=0;wal_frame=" + strconv.FormatUint(uint64(r8.Loc().Frame), 10)},
	}
	for i, w := range want {
		f := em.recs[i].Facts
		rng, role := w.row.Range()
		loc := w.row.Loc()
		if f.Method != "fts5-segment-residue" || f.Confidence != 50 || f.Basis != "schema" || f.Origin != parse.OriginLiveStructure ||
			f.Relation != w.rel || f.Table != "d" || f.Role != role || f.Range != rng || f.Page != loc.Page || f.Cell != loc.Cell ||
			f.Locator != w.loc || f.WAL != nil || f.Journal != nil || f.Truncated {
			t.Errorf("record %d facts %+v; want role %q range %+v page %d cell %d locator %q", i, f, role, rng, loc.Page, loc.Cell, w.loc)
		}
		if err := f.Validate(); err != nil {
			t.Errorf("record %d: %v", i, err)
		}
		if em.recs[i].Rec.Payload["rowid"] != map[int]int64{0: 7, 1: 8}[i] {
			t.Errorf("record %d is not the mapping's: %v", i, em.recs[i].Rec.Payload)
		}
	}
	if em.notes["residue_versions.fake"] != "2" {
		t.Errorf("notes %v", em.notes)
	}
	if _, ok := em.notes["unmapped_residue.fake"]; ok {
		t.Errorf("an unmapped count of zero is noted: %v", em.notes)
	}
	if _, ok := em.notes["invalid_residue.fake"]; ok {
		t.Errorf("an invalid count of zero is noted: %v", em.notes)
	}
	if got := rep.Mappings; len(got) != 1 || got[0] != (resrun.MappingCounts{Name: "fake", Versions: 2, Emitted: 2}) || rep.Skipped != 0 {
		t.Errorf("report %+v", rep)
	}
}

// The finding's notes are the facts' notes, owned by the facts (a mapping that reuses its slice changes nothing).
func TestResidueNotesAreTheFindings(t *testing.T) {
	db, wal := residueStore(t)
	f := finding("d", "block", 7, 0, "absent-from-live")
	f.Notes = []string{"one", "two"}
	em := newEmitter(t)
	if _, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, f)}); err != nil {
		t.Fatal(err)
	}
	f.Notes[0] = "changed"
	if len(em.recs) != 1 || strings.Join(em.recs[0].Facts.Notes, ",") != "one,two" {
		t.Fatalf("records %+v", em.recs)
	}
}

// Plan 4I6d P5: the location is the host's. A finding the host cannot resolve in its own view, or whose facts fail
// Validate, is Skipped with a warning and never stamped.
func TestResidueLocationIsTheHosts(t *testing.T) {
	db, wal := residueStore(t)
	cases := []struct {
		name string
		f    parse.Residue
		why  string
	}{
		{"absent table", finding("nosuch", "block", 7, 0, "absent-from-live"), "no table"},
		{"absent column", finding("d", "nosuch", 7, 0, "absent-from-live"), "no column"},
		{"absent row", finding("d", "block", 99, 0, "absent-from-live"), "no row"},
		{"offset at the blob's end", finding("d", "block", 7, 150, "absent-from-live"), "outside"},
		{"negative offset", finding("d", "block", 7, -1, "absent-from-live"), "negative"},
		{"text value", finding("x", "body", 1, 0, "absent-from-live"), `column "body" of rowid 1 in table "x" is in state present, not a readable BLOB`},
		{"relation uncommitted", finding("d", "block", 7, 0, "uncommitted"), "invalid recovered-row facts"},
	}
	var all []parse.Residue
	for _, c := range cases {
		all = append(all, c.f)
	}
	em := newEmitter(t)
	rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, all...)})
	if err != nil {
		t.Fatal(err)
	}
	if len(em.recs) != 0 || len(em.unmapped) != 0 {
		t.Fatalf("%d records, %d unmapped: a finding that does not resolve was stamped", len(em.recs), len(em.unmapped))
	}
	if len(em.warns) != len(cases) {
		t.Fatalf("warnings %v", em.warns)
	}
	for i, c := range cases {
		if w := em.warns[i]; !strings.HasPrefix(w.Reason, "residue skipped: ") || !strings.Contains(w.Reason, c.why) || w.Locator == "" {
			t.Errorf("%s: warning %+v, want a reason naming %q", c.name, w, c.why)
		}
	}
	if em.notes["invalid_residue.fake"] != "7" || em.notes["residue_versions.fake"] != "7" {
		t.Errorf("notes %v", em.notes)
	}
	if got := rep.Mappings[0]; got != (resrun.MappingCounts{Name: "fake", Versions: 7, Skipped: 7}) || rep.Skipped != 7 {
		t.Errorf("report %+v", rep)
	}

	// a value that is not a readable BLOB is named by its state, never as a type fact about an unknown value
	em = newEmitter(t)
	if _, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, finding("x", "body", 2, 0, "absent-from-live"))}); err != nil {
		t.Fatal(err)
	}
	if want := `residue skipped: column "body" of rowid 2 in table "x" is in state null, not a readable BLOB`; len(em.warns) != 1 || em.warns[0].Reason != want || len(em.recs) != 0 {
		t.Errorf("a NULL value: warnings %v, want %q", em.warns, want)
	}

	// a finding is a record or a reason: neither, or both, is skipped
	neither := finding("d", "block", 7, 0, "absent-from-live")
	neither.Record = nil
	both := finding("d", "block", 7, 0, "absent-from-live")
	both.Reason = "why"
	for _, f := range []parse.Residue{neither, both} {
		em := newEmitter(t)
		rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, f)})
		if err != nil {
			t.Fatal(err)
		}
		if len(em.recs) != 0 || len(em.unmapped) != 0 || rep.Skipped != 1 || em.notes["invalid_residue.fake"] != "1" ||
			len(em.warns) != 1 || !strings.HasPrefix(em.warns[0].Reason, "residue skipped: ") {
			t.Errorf("record %v reason %q: %d records, %d unmapped, report %+v, warnings %v", f.Record != nil, f.Reason, len(em.recs), len(em.unmapped), rep, em.warns)
		}
	}
}

// The first 100 skipped findings are warned about; the rest are counted, and the cut is noted.
func TestResidueSkipWarningsAreCapped(t *testing.T) {
	db, wal := residueStore(t)
	var fs []parse.Residue
	for range 102 {
		fs = append(fs, finding("d", "block", 99, 0, "absent-from-live"))
	}
	em := newEmitter(t)
	rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, fs...)})
	if err != nil {
		t.Fatal(err)
	}
	if len(em.warns) != 100 || rep.Skipped != 102 || em.notes["invalid_residue.fake"] != "102" || em.notes["invalid_residue_warnings_dropped"] != "2" {
		t.Errorf("%d warnings, report %+v, notes %v", len(em.warns), rep, em.notes)
	}
}

// Plan 4I6d ruling Q2: a method outside the runner's table, and a malformed mapping, are refused before anything is
// read.
func TestResidueMethodRefused(t *testing.T) {
	run := func(ms ...parse.ResidueMapping) (int, error) {
		reads := 0
		r := failingReader{reads: &reads}
		a := parse.Artifact{ID: "A-DB", Size: 4096, R: r}
		in := &parse.Input{Primary: a, Artifacts: map[string]parse.Artifact{"db": a}, Limits: parse.DefaultLimits(), Budget: parse.NewBudget(1 << 30).View()}
		_, err := resrun.Run(t.Context(), in, newEmitter(t), ms)
		return reads, err
	}
	madeUp := fake(nil)
	madeUp.Method = "made-up"
	if reads, err := run(madeUp); !errors.Is(err, resrun.ErrUnknownMethod) || reads != 0 {
		t.Errorf("method made-up: %v after %d reads", err, reads)
	}
	named := func(name string) parse.ResidueMapping {
		m := fake(nil)
		m.Name = name
		return m
	}
	noRun := fake(nil)
	noRun.Run = nil
	bad := map[string][]parse.ResidueMapping{
		"duplicate name":   {named("a"), named("a")},
		"empty name":       {named("")},
		"upper-case name":  {named("Fake")},
		"name with a dash": {named("a-b")},
		"name of 33 bytes": {named(strings.Repeat("a", 33))},
		"nil Run":          {noRun},
	}
	for what, ms := range bad {
		if reads, err := run(ms...); !errors.Is(err, resrun.ErrMapping) || reads != 0 {
			t.Errorf("%s: %v after %d reads", what, err, reads)
		}
	}
	if _, err := run(named(strings.Repeat("a", 32)), named("b_0")); err == nil || errors.Is(err, resrun.ErrMapping) {
		t.Errorf("well-formed mappings: %v, want the open to fail on the reader", err)
	}
	if _, err := resrun.Run(t.Context(), nil, newEmitter(t), nil); err == nil {
		t.Error("a nil input was accepted")
	}
}

// Plan 4I6d BC3, T11b: an error a mapping returns, a failure of its context and a failure of the host emitter are
// fatal to the run.
func TestResidueRunErrorsAreFatal(t *testing.T) {
	db, wal := residueStore(t)
	refused := fmt.Errorf("residue view: %w", parse.ErrBudget)
	if _, err := resrun.Run(t.Context(), input(db, wal), newEmitter(t), []parse.ResidueMapping{fake(refused)}); !errors.Is(err, parse.ErrBudget) {
		t.Errorf("a budget refusal: %v", err)
	}

	// a virtual table cannot be served: Column reports -1 and keeps the failure in Context.Err
	b := sqlitetest.New(sqlitetest.Options{PageSize: 512})
	b.CreateTable("d", "CREATE TABLE d(id INTEGER PRIMARY KEY, block BLOB)").Insert(1, nil, blob(8, 1))
	b.CreateTable("v", "CREATE VIRTUAL TABLE v USING fts5(a)")
	col := parse.ResidueMapping{Name: "colfail", Method: resrun.MethodFTS5SegmentResidue, Run: func(_ context.Context, m parse.MapContext, _ parse.ResidueSink) error {
		if m.Column("v", "a") != -1 {
			t.Error("Column of a virtual table is not -1")
		}
		return nil
	}}
	_, err := resrun.Run(t.Context(), input(b.Bytes(), nil), newEmitter(t), []parse.ResidueMapping{col})
	if err == nil || !strings.Contains(err.Error(), "colfail") || !errors.Is(err, sqlitedb.ErrUnsupportedSchema) {
		t.Errorf("a failed Column: %v", err)
	}

	// the host's emitter refuses a record: the run fails even when the mapping drops the error
	ignoring := parse.ResidueMapping{Name: "ignoring", Method: resrun.MethodFTS5SegmentResidue, Run: func(ctx context.Context, _ parse.MapContext, out parse.ResidueSink) error {
		_ = out.Version(ctx, finding("d", "block", 7, 0, "absent-from-live"))
		return nil
	}}
	em := &refusingEmitter{recEmitter: newEmitter(t)}
	if _, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{ignoring}); !errors.Is(err, errRefused) {
		t.Errorf("a refused record: %v", err)
	}
}

var errRefused = errors.New("refused by the host")

type refusingEmitter struct{ *recEmitter }

func (e *refusingEmitter) EmitRecovered(context.Context, records.Record, parse.RecoveredFacts) error {
	return errRefused
}

// Plan 4I6d P2, P3 (BC1): a finding with a reason is handed to the host's Unmapped with the facts of its cell.
func TestResidueUnmappedHandedOver(t *testing.T) {
	db, wal := residueStore(t)
	f := finding("d", "block", 7, 4, "superseded-version")
	f.Record, f.Reason = nil, "why"
	em := newEmitter(t)
	rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{fake(nil, f)})
	if err != nil {
		t.Fatal(err)
	}
	if len(em.unmapped) != 1 || len(em.recs) != 0 {
		t.Fatalf("%d unmapped, %d records", len(em.unmapped), len(em.recs))
	}
	u := em.unmapped[0]
	if u.Reason != "why" || u.Facts.Locator != "sqlite:table=d;rowid=7;blob_offset=4" || u.Facts.Origin != parse.OriginLiveStructure || u.Facts.Relation != "superseded-version" {
		t.Errorf("unmapped %+v", u)
	}
	if em.notes["unmapped_residue.fake"] != "1" || em.notes["residue_versions.fake"] != "1" {
		t.Errorf("notes %v", em.notes)
	}
	if got := rep.Mappings[0]; got != (resrun.MappingCounts{Name: "fake", Versions: 1, Unmapped: 1}) {
		t.Errorf("report %+v", rep)
	}
}

// Warn passes a store-level failure through unchanged (ruling BC5), and the mappings run in order, each counted.
func TestResidueWarnPassesThrough(t *testing.T) {
	db, wal := residueStore(t)
	warner := parse.ResidueMapping{Name: "warner", Method: resrun.MethodFTS5SegmentResidue, Run: func(ctx context.Context, _ parse.MapContext, out parse.ResidueSink) error {
		return out.Warn(ctx, "sqlite:table=ft41_config", "text index format version 6 is not 4 or 5")
	}}
	em := newEmitter(t)
	rep, err := resrun.Run(t.Context(), input(db, wal), em, []parse.ResidueMapping{warner, fake(nil, finding("d", "block", 7, 0, "unknown"))})
	if err != nil {
		t.Fatal(err)
	}
	if len(em.warns) != 1 || em.warns[0] != (warn{"sqlite:table=ft41_config", "text index format version 6 is not 4 or 5"}) {
		t.Errorf("warnings %v", em.warns)
	}
	if len(rep.Mappings) != 2 || rep.Mappings[0].Name != "warner" || rep.Mappings[1].Name != "fake" || em.notes["residue_versions.warner"] != "0" {
		t.Errorf("report %+v notes %v", rep, em.notes)
	}
}

// The view's library warnings are forwarded in recrun's form, at most 1000, the cut noted.
func TestResidueLibraryWarningsForwarded(t *testing.T) {
	ws := []sqlitedb.Warning{
		{Code: "a", Page: 2, Offset: 10, Msg: "one"},
		{Code: "b", Page: 3, Offset: 20, Msg: "two"},
		{Code: "c", Page: 4, Offset: 30, Msg: "three"},
	}
	em := newEmitter(t)
	if err := resrun.ForwardWarnings(t.Context(), em, ws, 2); err != nil {
		t.Fatal(err)
	}
	if len(em.warns) != 2 || em.warns[1].Reason != "b: two" || !strings.HasPrefix(em.warns[1].Locator, "sqlite:file=") ||
		!strings.HasSuffix(em.warns[1].Locator, ";page=3;offset=20") || em.notes["residue_warnings_dropped"] != "1" {
		t.Errorf("warnings %v notes %v", em.warns, em.notes)
	}
	if resrun.MaxRunWarnings != 1000 {
		t.Errorf("the cap is %d", resrun.MaxRunWarnings)
	}

	// a real one: a WAL attached to a database whose header does not state WAL mode, forwarded by Run even when
	// the mapping fails
	b := sqlitetest.New(sqlitetest.Options{PageSize: 512})
	d := b.CreateTable("d", "CREATE TABLE d(id INTEGER PRIMARY KEY, block BLOB)")
	d.Insert(1, nil, blob(8, 1))
	db, snap := b.Bytes(), b.Snapshot()
	w := b.NewWAL(false, 0x71, 0x72, 0)
	d.Insert(2, nil, blob(8, 2))
	b.CommitTo(w, snap)
	em = newEmitter(t)
	if _, err := resrun.Run(t.Context(), input(db, w.Bytes()), em, []parse.ResidueMapping{fake(errRefused)}); !errors.Is(err, errRefused) {
		t.Fatalf("Run: %v", err)
	}
	if len(em.warns) != 1 || em.warns[0].Locator != "sqlite:file=wal;page=0;offset=0" || !strings.HasPrefix(em.warns[0].Reason, "wal-mode-mismatch: ") {
		t.Errorf("warnings %v", em.warns)
	}
}
