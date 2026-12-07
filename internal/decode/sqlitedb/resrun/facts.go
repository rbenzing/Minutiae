package resrun

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

// MethodFTS5SegmentResidue is the method of a finding read from an FTS5 segment leaf (ruling Q2).
const MethodFTS5SegmentResidue = "fts5-segment-residue"

// BaseConfidence is the confidence of a finding of method, false for a method outside the table. The
// table lives in this hashed package (ruling Q2): a change to it moves the ".recover" identity of every
// parser that declares residue mappings, and of no other parser.
func BaseConfidence(method string) (int, bool) {
	switch method {
	case MethodFTS5SegmentResidue:
		return 50, true
	}
	return 0, false
}

// Locator names a residue finding: sqlite:table=<table>;rowid=<rowid>;blob_offset=<blobOffset>, followed by
// ;wal_frame=<frame> when the live cell lies in the WAL (role wal; frame is the 1-based WAL slot). It is
// sqlitedb.Row.Locator's form with the blob offset after the rowid (plan 4I6d P4).
//
// Restated from sqlitedb.Row.Locator and its encodeComponent, because sqlitedb is in every SQLite
// parser's hash and is frozen: the table name is percent-encoded, every byte outside [A-Za-z0-9._~-]
// written as %XX in upper-case hex; the rowid and the offset are signed decimal; the frame is unsigned
// decimal. TestResidueLocatorIsTheRowLocator pins the two forms together on real rows.
func Locator(table string, rowid, blobOffset int64, role parse.FileRole, frame uint32) string {
	var sb strings.Builder
	sb.WriteString("sqlite:table=")
	for i := 0; i < len(table); i++ {
		c := table[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '~', c == '-':
			sb.WriteByte(c)
		default:
			const hexUpper = "0123456789ABCDEF"
			sb.WriteByte('%')
			sb.WriteByte(hexUpper[c>>4])
			sb.WriteByte(hexUpper[c&15])
		}
	}
	sb.WriteString(";rowid=")
	sb.WriteString(strconv.FormatInt(rowid, 10))
	sb.WriteString(";blob_offset=")
	sb.WriteString(strconv.FormatInt(blobOffset, 10))
	if role == parse.RoleWAL {
		sb.WriteString(";wal_frame=")
		sb.WriteString(strconv.FormatUint(uint64(frame), 10))
	}
	return sb.String()
}

// factsOf computes the facts of finding f, which lies at offset f.Offset in a value of the live row (plan 4I6d
// P4): basis schema, the row's file role, range, page and cell, the locator of the row with the offset, no WAL
// or journal facts (the live view states no salts, and none are invented), the confidence of method and the
// finding's notes, copied. The table is the row's, as the schema names it.
func factsOf(row sqlitedb.Row, f parse.Residue, method string, confidence int) parse.RecoveredFacts {
	rng, role := row.Range()
	loc := row.Loc()
	return parse.RecoveredFacts{
		Table:      row.Table(),
		Method:     method,
		Basis:      "schema",
		Relation:   f.Relation,
		Origin:     parse.OriginLiveStructure,
		Confidence: confidence,
		Role:       role,
		Range:      rng,
		Locator:    Locator(row.Table(), f.Rowid, f.Offset, role, loc.Frame),
		Page:       loc.Page,
		Cell:       loc.Cell,
		Notes:      slices.Clone(f.Notes),
	}
}
