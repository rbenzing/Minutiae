package parsertest

import (
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// Vals are the values of a row by column: string, []byte or int64. A column that is not named is NULL.
type Vals map[string]any

// Joins are the rows of the joined tables: a join gives all rows of its table, whatever its key.
type Joins map[string][]Vals

// OneRow maps one row beside the rows of joined tables, without a database.
type OneRow struct {
	Logical string
	Columns map[string][]string // of every table the mapping reads
}

func (o OneRow) row(table string, vals Vals) parse.Row {
	names := o.Columns[table]
	r := FakeRow{Name: table, ID: 1, Cells: make([]FakeCell, len(names))}
	for i, n := range names {
		switch v := vals[n].(type) {
		case string:
			r.Cells[i] = FakeCell{Kind: CellText, B: []byte(v)}
		case []byte:
			r.Cells[i] = FakeCell{Kind: CellBlob, B: v}
		case int64:
			r.Cells[i] = FakeCell{Kind: CellInt, I: v}
		}
	}
	return r
}

type oneRowCtx struct {
	fakeRowsCtx
	rows map[string][]parse.Row
}

func (c oneRowCtx) Get(table string, _ int64) (parse.Row, bool, error) {
	if len(c.rows[table]) == 0 {
		return nil, false, nil
	}
	return c.rows[table][0], true, nil
}

func (c oneRowCtx) Match(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
	return c.rows[table], nil
}

// Map gives the records of the row of mp with vals.
func (o OneRow) Map(t testing.TB, mp parse.TableMapping, vals Vals, joins Joins) []records.Record {
	t.Helper()
	for n := range vals {
		if !slices.Contains(o.Columns[mp.Table], n) {
			t.Fatalf("%s has no column %s", mp.Table, n)
		}
	}
	c := oneRowCtx{fakeRowsCtx: fakeRowsCtx{in: fakeInput(o.Logical), cols: o.Columns}, rows: map[string][]parse.Row{}}
	for table, rows := range joins {
		for _, v := range rows {
			c.rows[table] = append(c.rows[table], o.row(table, v))
		}
	}
	recs, err := mp.Map(c, o.row(mp.Table, vals))
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

// RawOf is payload.raw of r.
func RawOf(r records.Record) map[string]any {
	raw, _ := r.Payload["raw"].(map[string]any)
	return raw
}
