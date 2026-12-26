package chat

import (
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// NewBase is the base of the records of row. The caller adds the owner and the time.
func NewBase(app string, m parse.MapContext, row parse.Row) (Base, error) {
	place, err := rowrun.Where(m, row)
	return Base{App: app, Place: place, Row: row, Raw: map[string]any{"source_table": row.Table()}, Unknown: map[string]any{}}, err
}

// CellsOf are the cells of the row of b.
func (b Base) CellsOf(m parse.MapContext, specs []parse.ColumnSpec) rowcell.Cells {
	return rowcell.Cells{Row: b.Row, Cols: rowrun.Resolve(m, b.Row.Table(), rowcell.Names(specs)...), Raw: b.Raw, Unknown: b.Unknown}
}

// JoinedCells are the cells of a joined row; what cannot be read is listed in unknown under the name of the table.
func JoinedCells(m parse.MapContext, row parse.Row, unknown map[string]any, cols ...string) rowcell.Cells {
	return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, row.Table(), cols...), Raw: map[string]any{}, Unknown: unknown, Prefix: row.Table() + "."}
}

// Named adds t to the named times of b, when it is one.
func (b *Base) Named(kind string, t *records.Time) {
	if t != nil {
		b.Times = append(b.Times, records.NamedTime{Kind: kind, Time: *t})
	}
}
