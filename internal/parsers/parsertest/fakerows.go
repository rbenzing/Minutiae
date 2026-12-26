package parsertest

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The storage classes of a FakeCell.
const (
	CellNull byte = iota
	CellInt
	CellFloat
	CellText
	CellBlob
	numCells
)

// FakeCell is a cell of a FakeRow: its storage class, and the value of each class.
type FakeCell struct {
	Kind byte
	I    int64
	B    []byte
}

// FakeRow is a decoded row without a database: a mapping sees only the parse.Row interface, so any class can be tried
// in any column.
type FakeRow struct {
	Name  string
	ID    int64
	NoID  bool
	Cells []FakeCell
}

var _ parse.Row = FakeRow{}

// Table is the name of the table.
func (r FakeRow) Table() string { return r.Name }

// Rowid is the rowid, unless the row has none.
func (r FakeRow) Rowid() (int64, bool) { return r.ID, !r.NoID }

// IsNull says that cell c is NULL.
func (r FakeRow) IsNull(c int) bool { return r.Cells[c].Kind == CellNull }

// Int is an INTEGER cell.
func (r FakeRow) Int(c int) (int64, bool) { return r.Cells[c].I, r.Cells[c].Kind == CellInt }

// Float is a REAL cell, always not a number.
func (r FakeRow) Float(c int) (float64, bool) { return math.NaN(), r.Cells[c].Kind == CellFloat }

// Text is a TEXT cell.
func (r FakeRow) Text(c int) ([]byte, bool) { return r.Cells[c].B, r.Cells[c].Kind == CellText }

// Blob is a BLOB cell.
func (r FakeRow) Blob(c int) ([]byte, bool) { return r.Cells[c].B, r.Cells[c].Kind == CellBlob }

// Locator names the row.
func (r FakeRow) Locator() (string, bool) { return "sqlite:table=" + r.Name + ";rowid=1", true }

// Range is a place in the main file.
func (FakeRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 10}, "db"
}

// FakeRows are the bytes the rows of a table and of every joined table are made of.
type FakeRows struct {
	Join                byte // how joins answer: bits 0-2 a rowid (0 no row, 7 undecidable), bits 3-5 a match (rows; 6 too many, 7 undecidable)
	NoID                bool
	Kinds, Nums, Bodies []byte
}

func (f FakeRows) row(table string, cols, n int) FakeRow {
	r := FakeRow{Name: table, ID: int64(n + 1), NoID: f.NoID && n == 0, Cells: make([]FakeCell, cols)}
	for i := range r.Cells {
		at := i + n
		c := FakeCell{B: f.Bodies}
		if len(f.Kinds) > 0 {
			c.Kind = f.Kinds[at%len(f.Kinds)] % numCells
		}
		var w [8]byte
		if len(f.Nums) > 0 {
			for j := range w {
				w[j] = f.Nums[(at*8+j)%len(f.Nums)]
			}
		}
		c.I = int64(binary.LittleEndian.Uint64(w[:])) //nolint:gosec // any bit pattern is wanted
		if len(f.Bodies) > 3 && at%3 != 0 {
			c.B = f.Bodies[len(f.Bodies)*(at%3)/3:]
		}
		r.Cells[i] = c
	}
	return r
}

// FakeNums are the bytes of integer cells, one after another.
func FakeNums(vs ...int64) []byte {
	var out []byte
	for _, v := range vs {
		out = binary.LittleEndian.AppendUint64(out, uint64(v)) //nolint:gosec // the bit pattern
	}
	return out
}

type fakeRowsCtx struct {
	in   *parse.Input
	cols map[string][]string
	f    FakeRows
}

func (c fakeRowsCtx) Input() *parse.Input          { return c.in }
func (fakeRowsCtx) Note(_, _ string)               {}
func (c fakeRowsCtx) Column(table, col string) int { return slices.Index(c.cols[table], col) }

func (c fakeRowsCtx) Get(table string, _ int64) (parse.Row, bool, error) {
	switch c.f.Join & 7 {
	case 0:
		return nil, false, nil
	case 7:
		return nil, false, sqlitedb.ErrKeyUndecidable
	}
	return c.f.row(table, len(c.cols[table]), 0), true, nil
}

func (c fakeRowsCtx) Match(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
	n := int(c.f.Join >> 3 & 7)
	switch n {
	case 7:
		return nil, sqlitedb.ErrKeyUndecidable
	case 6:
		n = rowcell.MaxList + 1
	}
	out := make([]parse.Row, n)
	for i := range out {
		out[i] = c.f.row(table, len(c.cols[table]), i)
	}
	return out, nil
}

func fakeInput(logical string) *parse.Input {
	art := parse.Artifact{ID: "a1", Size: 100, Source: parse.SourceInfo{RemotePath: logical}, Logical: logical}
	return &parse.Input{Primary: art, Artifacts: map[string]parse.Artifact{"db": art}, Budget: parse.NewBudget(256 << 20).View()}
}

// AssertMapsAnyRow gives mp a row, and joined rows, made of f. The mapping must keep its contract: no panic, and a typed
// row error or records that validate, carry their place and claim no recovery. It returns the row and the records.
// cols are the columns of every table the mapping reads.
func AssertMapsAnyRow(t testing.TB, mp parse.TableMapping, logical string, cols map[string][]string, f FakeRows) (FakeRow, []records.Record) {
	t.Helper()
	in := fakeInput(logical)
	row := f.row(mp.Table, len(cols[mp.Table]), 0)
	recs, err := mp.Map(fakeRowsCtx{in: in, cols: cols, f: f}, row)
	if err != nil {
		var re *rowrun.RowError
		if !errors.As(err, &re) {
			t.Fatalf("%s: untyped error %v", mp.Table, err)
		}
		return row, nil
	}
	for _, r := range recs {
		validate := map[string]func(map[string]any) error{message.Type: message.Validate, call.Type: call.Validate, contact.Type: contact.Validate}[r.Type]
		if validate == nil {
			t.Fatalf("%s: a record of type %q", mp.Table, r.Type)
		}
		if err := validate(r.Payload); err != nil {
			t.Fatalf("%s: payload refused: %v", mp.Table, err)
		}
		AssertStorable(t, r)
		if r.ArtifactID != "a1" || r.Range == nil || r.Locator == "" || r.Recovery != "" || r.Confidence != nil {
			t.Fatalf("%s: record lost its place or claims a recovery: %+v", mp.Table, r)
		}
		if r.TimeEnd != nil && r.Time == nil {
			t.Fatalf("%s: an end without a start", mp.Table)
		}
	}
	return row, recs
}
