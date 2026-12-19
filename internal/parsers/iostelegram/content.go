package iostelegram

import (
	"bytes"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// Recovered rows of the text index's content table (plan 4I6d, design 6.5 as ruling T1a amends it). The typed pass claims
// ft41_content beside t7 and t4 and counts every recovered row as unmapped with a named reason; none is a record. A row
// removed from the index says its message is gone, or was given another id, only beside the message's own live state, and
// that needs t4, which is WITHOUT ROWID and so has no key lookup through the mapping context (P1). The row's text stays in
// its generic db_row.

// The reasons of a recovered ft41_content row (plan 4I6d "State vocabularies").
const (
	reasonContentUnread   = "text-index content row: the item identifier could not be read"
	reasonContentNotText  = "text-index content row: the item identifier is not text"
	reasonContentForm     = "text-index content row: the item identifier is not the pinned form"
	reasonContentEqual    = "text-index content equal to the live item's (a tag change)"
	reasonContentRelation = "text-index content row: relation undecided"
	reasonContentNoItem   = "text-index content row: live-undecided (" + tableTextContent + "." + contentItem + ")"
	reasonContentNoT4     = "text-index content row: live-undecided (" + tableIndex + ".key)"
)

// The notes that state, once per run, why a live lookup of the content rows is undecided.
const (
	noteContentItemUndecided = "live_index_undecided." + tableTextContent + "." + contentItem
	noteIndexKeyUndecided    = "live_key_undecided." + tableIndex + ".key"
	textIndexKeyUndecided    = tableIndex + " is WITHOUT ROWID: the mapping context has no key lookup for it"
)

// contentItem and contentText are the columns of ft41_content that hold the item identifier and the indexed text.
const (
	contentItem = "c1"
	contentText = "c2"
)

// contentColumns are the columns of ft41_content (facts.tsv ddl.fts5.content: c0 to c3 with no declared type).
func contentColumns() []parse.ColumnSpec {
	return []parse.ColumnSpec{{Name: "c0"}, {Name: contentItem, Required: true}, {Name: contentText, Required: true}, {Name: "c3"}}
}

// contentMapping is the typed pass's mapping of ft41_content: it shares the pass's one store check (sc) with the t7 and
// t4 mappings, and it makes no record.
func contentMapping(sc *storeCheck) parse.TableMapping {
	return parse.TableMapping{Table: tableTextContent, Columns: contentColumns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return nil, refuseContent(m, row, sc)
	}}
}

// refuseContent is why one recovered ft41_content row is unmapped (design 6.5, P11, rulings T1a, T9c), a
// *rowrun.RowError, in this order: the store check's answer; the text index's; the item identifier (c1: a cell
// the database vouches for, a TEXT, of the pinned form); the contents of a live row of the same item (equal: the row was rewritten for its tags); the row's
// relation to the live table; the live state of its message. A lookup by item that fails leaves the row live-undecided
// and is noted once; a refused budget is returned, fatal to the run.
func refuseContent(m parse.MapContext, row parse.Row, sc *storeCheck) error {
	if err := sc.check(m); err != nil {
		return err
	}
	if sc.contentReason != "" {
		return rowrun.Unmappable("%s", sc.contentReason)
	}
	col := m.Column(tableTextContent, contentItem)
	if col < 0 || !rowrun.StateOf(row, col).Known() {
		return rowrun.Unmappable("%s", reasonContentUnread)
	}
	item, ok := row.Text(col)
	if !ok {
		return rowrun.Unmappable("%s", reasonContentNotText)
	}
	if _, ok := parseItemID(item); !ok {
		return rowrun.Unmappable("%s", reasonContentForm)
	}
	live, err := m.Match(tableTextContent, contentItem, parse.JoinKey{Kind: parse.JoinText, S: string(item), Class: parse.ClassBlob})
	switch {
	case budgetRefused(err):
		return budgetErr("the live "+tableTextContent+"."+contentItem+" lookup", err)
	case err != nil:
		sc.noteOnce(m, noteContentItemUndecided, "the live "+tableTextContent+"."+contentItem+" lookup failed: "+err.Error())
		return rowrun.Unmappable("%s", reasonContentNoItem)
	}
	col = m.Column(tableTextContent, contentText)
	for _, l := range live {
		if sameCell(row, l, col) {
			return rowrun.Unmappable("%s", reasonContentEqual)
		}
	}
	if rel, ok := relationOf(row); !ok || (rel != sqlitefile.RelAbsentFromLive && rel != sqlitefile.RelSupersededVersion) {
		return rowrun.Unmappable("%s", reasonContentRelation)
	}
	sc.noteOnce(m, noteIndexKeyUndecided, textIndexKeyUndecided)
	return rowrun.Unmappable("%s", reasonContentNoT4)
}

// sameCell says column col of a and of b holds the same value of the same storage class, NULL included; a cell the
// database does not vouch for (clipped, unread) equals nothing.
func sameCell(a, b parse.Row, col int) bool {
	if a.IsNull(col) || b.IsNull(col) {
		return a.IsNull(col) && b.IsNull(col)
	}
	if x, ok := a.Text(col); ok {
		y, ok := b.Text(col)
		return ok && bytes.Equal(x, y)
	}
	if x, ok := a.Blob(col); ok {
		y, ok := b.Blob(col)
		return ok && bytes.Equal(x, y)
	}
	if x, ok := a.Int(col); ok {
		y, ok := b.Int(col)
		return ok && x == y
	}
	x, okX := a.Float(col)
	y, okY := b.Float(col)
	return okX && okY && x == y
}
