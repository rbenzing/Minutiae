package iostelegram

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parse"
)

// The notes of the store (plan "Notes, warnings, reasons"): written before rowrun.Run, so the host's note cap keeps
// them; a list is cut at an entry boundary within maxNote bytes with a trailing ",…".
const (
	maxNote         = 512
	noteUnreadable  = "unreadable"
	noteListCutMark = ",…"
	noteUndecided   = "undecided"
)

// readTables are the tables whose rows the parser reads (design 6, ruling F12; t6 since plan 4I6b Task 6, B2; t14
// since Task 10; t18 since plan 4I6c Task 11);
// countedTables those only counted; presenceTables those only looked for. No other table is requested, counted or looked for by name: every other
// table of the schema is only named in unmapped_tables (ruling B9).
func readTables() []string {
	return []string{tableMeta, tablePeers, tableMedia, tableMessages, tableReadState, tableContacts, tableCachedPeer}
}
func countedTables() []string  { return []string{tableIndex} }
func presenceTables() []string { return []string{tableText} }

// rowNoteTables are the tables of the notes rows.<table>, in the plan's order (t0 is read at key 1 only and never
// counted).
func rowNoteTables() []string {
	return []string{tablePeers, tableMessages, tableContacts, tableMedia, tableIndex, tableReadState, tableCachedPeer}
}

// shadowPrefix starts the names of the full-text table's own shadow tables (ft41_data, ft41_idx, ...): they belong to
// tableText and are not listed as unmapped (ruling F12).
const shadowPrefix = tableText + "_"

// writeGateNotes states the gate's verdict (design 5): header_verdict (with the failed rules of an undecided
// verdict, or "main and wal disagree" for a main/WAL pair whose verdicts differ), header_source (the image the verdict
// comes from, when there was one) and reserved_bytes (byte 20, when the rules ran on the one image the verdict is
// about; never for a pair that disagrees, as no one image's byte speaks for it: final review F5).
func writeGateNotes(out parse.Emitter, g gateResult) {
	v := string(g.Verdict)
	switch {
	case g.Disagree:
		v += " (main and wal disagree)"
	case len(g.Failed) > 0:
		v += " (failed: " + strings.Join(g.Failed, ",") + ")"
	}
	out.Note("header_verdict", v)
	if g.Source != "" {
		out.Note("header_source", g.Source)
	}
	if g.Reserved >= 0 {
		out.Note("reserved_bytes", strconv.Itoa(g.Reserved))
	}
}

// countSpecs are the census specs of rowNoteTables.
func countSpecs() []census.CountSpec {
	ts := rowNoteTables()
	specs := make([]census.CountSpec, len(ts))
	for i, t := range ts {
		specs[i] = census.CountSpec{Table: t}
	}
	return specs
}

// writeCensusNotes states what the census saw: rows.<table> for each counted table present, <table> = "unreadable"
// for one whose count was not whole (never a number), ft41_present (true, false, or undecided when the schema was read
// in part), table_count (the tables of the schema, as found) and unmapped_tables (every other table, as found). A
// schema read in part adds tables_state = "incomplete", and table_count is then a lower bound ">=<n>".
func writeCensusNotes(out parse.Emitter, rep census.Report) {
	for _, c := range rep.Counts {
		switch {
		case c.Unreadable != "":
			out.Note(c.Table, noteUnreadable)
		case c.Present:
			out.Note("rows."+c.Table, strconv.FormatInt(c.Rows, 10))
		}
	}
	known := slices.Concat(readTables(), countedTables(), presenceTables())
	ft, tables := false, 0
	var unmapped []string
	for _, o := range rep.Objects {
		if o.Type != "table" {
			continue
		}
		tables++
		if asciiEqualFold(o.Name, tableText) {
			ft = true
		}
		if slices.ContainsFunc(known, func(n string) bool { return asciiEqualFold(n, o.Name) }) ||
			(len(o.Name) > len(shadowPrefix) && asciiEqualFold(o.Name[:len(shadowPrefix)], shadowPrefix)) {
			continue
		}
		unmapped = append(unmapped, o.Name)
	}
	switch {
	case ft:
		out.Note("ft41_present", "true")
	case rep.SchemaSkipped > 0:
		out.Note("ft41_present", noteUndecided)
	default:
		out.Note("ft41_present", "false")
	}
	if rep.SchemaSkipped > 0 {
		// a schema read in part (fix round 1 I3, the androidcalendar I4 precedent): the count and the list are of the
		// tables seen, and a table not seen is never claimed absent
		out.Note("tables_state", "incomplete")
		out.Note("table_count", ">="+strconv.Itoa(tables))
	} else {
		out.Note("table_count", strconv.Itoa(tables))
	}
	if s := noteList(unmapped, maxNote); s != "" {
		out.Note("unmapped_tables", s)
	}
}

// noteList is the comma list of names cut at an entry boundary within limit bytes, with a trailing ",…".
func noteList(names []string, limit int) string {
	var sb strings.Builder
	for _, n := range names {
		add := len(n)
		if sb.Len() > 0 {
			add++
		}
		if sb.Len()+add > limit-len(noteListCutMark) {
			sb.WriteString(noteListCutMark)
			break
		}
		if sb.Len() > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(n)
	}
	return sb.String()
}

// asciiEqualFold compares two names folding the ASCII letters only, as SQLite does.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
