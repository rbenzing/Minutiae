package resrun_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

// input is the Input of the bundle of bytes: role db, and wal when given.
func input(db, wal []byte) *parse.Input {
	art := func(id string, b []byte) parse.Artifact {
		return parse.Artifact{ID: id, Size: int64(len(b)), R: bytes.NewReader(b), Platform: parse.PlatformIOS, Logical: "ios:/x/db.sqlite"}
	}
	in := &parse.Input{
		Primary: art("A-DB", db), Artifacts: map[string]parse.Artifact{"db": art("A-DB", db)},
		Limits: parse.DefaultLimits(), Budget: parse.NewBudget(1 << 30).View(),
	}
	if wal != nil {
		in.Artifacts["wal"] = art("A-WAL", wal)
	}
	return in
}

// failingReader fails every read: an input built on it proves that nothing was opened.
type failingReader struct{ reads *int }

func (f failingReader) ReadAt([]byte, int64) (int, error) {
	*f.reads++
	return 0, io.ErrUnexpectedEOF
}

type emitted struct {
	Rec   records.Record
	Facts parse.RecoveredFacts
}

type unmappedCall struct {
	Facts  parse.RecoveredFacts
	Reason string
}

type warn struct{ Locator, Reason string }

// recEmitter records everything the runner hands to the host. A plain Emit is a test failure: a
// residue finding must never become a live record.
type recEmitter struct {
	t        testing.TB
	recs     []emitted
	unmapped []unmappedCall
	warns    []warn
	notes    map[string]string
}

func newEmitter(t testing.TB) *recEmitter { return &recEmitter{t: t, notes: map[string]string{}} }

func (e *recEmitter) Emit(context.Context, records.Record) error {
	e.t.Errorf("the runner called Emit: a residue finding must never become a live record")
	return errors.New("live Emit refused")
}

func (e *recEmitter) EmitRecovered(_ context.Context, r records.Record, f parse.RecoveredFacts) error {
	e.recs = append(e.recs, emitted{r, f})
	return nil
}

func (e *recEmitter) Unmapped(_ context.Context, f parse.RecoveredFacts, reason string) error {
	e.unmapped = append(e.unmapped, unmappedCall{f, reason})
	return nil
}

func (e *recEmitter) Warn(_ context.Context, locator, reason string) error {
	e.warns = append(e.warns, warn{locator, reason})
	return nil
}

func (e *recEmitter) Note(k, v string)      { e.notes[k] = v }
func (e *recEmitter) Progress(int64, int64) {}

var _ parse.RecoveryEmitter = (*recEmitter)(nil)

// blob is n bytes of fill.
func blob(n int, fill byte) []byte { return bytes.Repeat([]byte{fill}, n) }

// residueStore is a 512-byte-page database with table d(id INTEGER PRIMARY KEY, block BLOB) and a
// text table x. Rows 2..7 and 9..11 of d are in the database file; rowid 8 is only in a committed WAL
// frame. The blobs are large enough that the leaf holding rowid 7 is not the leaf rowid 8 lands on. The
// header states WAL mode, so the view has no library warning.
func residueStore(t testing.TB) (db, wal []byte) {
	t.Helper()
	b := walModeStore()
	d := b.CreateTable("d", "CREATE TABLE d(id INTEGER PRIMARY KEY, block BLOB)")
	for _, id := range []int64{2, 3, 4, 5, 6, 7, 9, 10, 11} {
		d.Insert(id, nil, blob(150, byte(id)))
	}
	x := b.CreateTable("x", "CREATE TABLE x(id INTEGER PRIMARY KEY, body TEXT)")
	x.Insert(1, nil, "text, not a blob")
	x.Insert(2, nil, nil)
	db = b.Bytes()
	snap := b.Snapshot()
	w := b.NewWAL(false, 0x51, 0x52, 0)
	d.Insert(8, nil, blob(150, 8))
	b.CommitTo(w, snap)
	return db, w.Bytes()
}

// walModeStore is an empty 512-byte-page database whose header states WAL mode (read and write version 2).
func walModeStore() *sqlitetest.Builder {
	b := sqlitetest.New(sqlitetest.Options{PageSize: 512})
	b.Patch(18, 2, 2)
	return b
}

// liveRow reads one row of the bundle with sqlitedb alone, independently of the runner.
func liveRow(t testing.TB, db, wal []byte, table string, rowid int64) sqlitedb.Row {
	t.Helper()
	f := sqlitedb.Files{DB: bytes.NewReader(db), DBSize: int64(len(db))}
	if wal != nil {
		f.WAL, f.WALSize = bytes.NewReader(wal), int64(len(wal))
	}
	v, err := sqlitedb.Open(t.Context(), f, parse.NewBudget(1<<30).View())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Release)
	tb, err := v.Table(t.Context(), table, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, ok, err := tb.Get(t.Context(), rowid)
	if err != nil || !ok {
		t.Fatalf("%s rowid %d: found %v, %v", table, rowid, ok, err)
	}
	return r
}

// finding is a Residue that is a record.
func finding(table, col string, rowid, off int64, rel string) parse.Residue {
	return parse.Residue{
		Table: table, Column: col, Rowid: rowid, Offset: off, Relation: rel,
		Record: &records.Record{Type: "message", Payload: map[string]any{"rowid": rowid, "offset": off}},
	}
}

// fake is a residue mapping named "fake" that hands over the given findings, then returns end.
func fake(end error, fs ...parse.Residue) parse.ResidueMapping {
	return parse.ResidueMapping{Name: "fake", Method: "fts5-segment-residue", Run: func(ctx context.Context, _ parse.MapContext, out parse.ResidueSink) error {
		for _, f := range fs {
			if err := out.Version(ctx, f); err != nil {
				return err
			}
		}
		return end
	}}
}
