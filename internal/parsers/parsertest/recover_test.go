package parsertest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// The recover kit over rows that have no rowid (plan 4I6c Task 4; stated reason: the first claimed WITHOUT ROWID
// table). A rowless row is told apart by its values (written) and by its cell (digests and unmapped reports), never
// by a rowid it does not have.

func rid(n int64) *int64 { return &n }

func kitFacts(table string, page uint32, off, n int64) parse.RecoveredFacts {
	return parse.RecoveredFacts{
		Table: table, Role: parse.RoleDB, Page: page, Range: records.Range{Offset: off, Length: n},
		Locator: fmt.Sprintf("sqlite:table=%s;page=%d;offset=%d", table, page, off),
	}
}

func rowlessRow(vals map[string]any) *recoveredCapture {
	return &recoveredCapture{table: "t4", vals: vals}
}

func rowidRow(id int64, vals map[string]any) *recoveredCapture {
	return &recoveredCapture{table: "r", rowid: id, hasRowid: true, vals: vals}
}

func TestRecoverKitRowlessWrittenMatchesByValues(t *testing.T) {
	want := RecoverExpect{
		Columns: map[string][]string{"t4": {"key", "value"}, "r": {"_id", "v"}},
		Written: []RecoverWritten{
			{Table: "t4", Rowid: nil, Values: []any{"K1", map[string]any{"blob_b64": "VjE="}}}, // value "V1"
			{Table: "t4", Rowid: rid(7), Values: []any{"K2", "V2"}},
			{Table: "r", Rowid: rid(2), Values: []any{json.Number("2"), "r-2"}},
		},
	}
	cases := []struct {
		name string
		g    recoverEmitted
		ok   bool
	}{
		{"rowless, equal values", recoverEmitted{facts: kitFacts("t4", 3, 100, 20), row: rowlessRow(map[string]any{"key": "K1", "value": blobValue("V1")})}, true},
		{"rowless, one value differs", recoverEmitted{facts: kitFacts("t4", 3, 100, 20), row: rowlessRow(map[string]any{"key": "K1", "value": blobValue("V2")})}, false},
		{"rowless row vs a written entry with a rowid", recoverEmitted{facts: kitFacts("t4", 3, 100, 20), row: rowlessRow(map[string]any{"key": "K2", "value": "V2"})}, false},
		{"rowid row vs a rowless written entry", recoverEmitted{facts: kitFacts("t4", 3, 100, 20), row: &recoveredCapture{table: "t4", rowid: 1, hasRowid: true, vals: map[string]any{"key": "K1", "value": blobValue("V1")}}}, false},
		{"rowid row, same rowid and values", recoverEmitted{facts: kitFacts("r", 2, 50, 10), row: rowidRow(2, map[string]any{"_id": int64(2), "v": "r-2"})}, true},
		{"rowid row, other rowid", recoverEmitted{facts: kitFacts("r", 2, 50, 10), row: rowidRow(3, map[string]any{"_id": int64(2), "v": "r-2"})}, false},
		{"rowid row, other value", recoverEmitted{facts: kitFacts("r", 2, 50, 10), row: rowidRow(2, map[string]any{"_id": int64(2), "v": "r-3"})}, false},
		{"rowless row that captured no column", recoverEmitted{facts: kitFacts("t4", 3, 100, 20), row: rowlessRow(map[string]any{})}, false},
	}
	for _, c := range cases {
		if got := isWritten(want, c.g); got != c.ok {
			t.Errorf("%s: isWritten = %v, want %v", c.name, got, c.ok)
		}
	}
}

func TestRecoverKitRowlessDigestIsRequired(t *testing.T) {
	rec := records.Record{Type: "message", Body: "hello"}
	good := recordDigest(rec)
	rowless := recoverEmitted{rec: rec, facts: kitFacts("t4", 3, 100, 20), row: rowlessRow(map[string]any{"key": "K1"})}
	cell := func(d string, r *int64) RecoverDigest {
		return RecoverDigest{Table: "t4", Rowid: r, File: "db", Page: 3, Offset: 100, Length: 20, Digest: d}
	}
	other := RecoverDigest{Table: "t4", File: "db", Page: 3, Offset: 200, Length: 20, Digest: good} // another cell
	cases := []struct {
		name    string
		digests []RecoverDigest
		g       recoverEmitted
		n       int
		word    string
	}{
		{"rowless, no digest at its cell", []RecoverDigest{other}, rowless, 1, "no oracle digest"},
		{"rowless, only a rowid digest at its cell", []RecoverDigest{cell(good, rid(1))}, rowless, 1, "no oracle digest"},
		{"rowless, wrong digest", []RecoverDigest{cell(strings.Repeat("0", 64), nil)}, rowless, 1, "not the oracle's"},
		{"rowless, right digest", []RecoverDigest{cell(good, nil)}, rowless, 0, ""},
		{"rowid record, no digest", nil, recoverEmitted{rec: rec, facts: kitFacts("r", 2, 50, 10), row: rowidRow(2, map[string]any{"v": "x"})}, 0, ""},
		{
			"rowid record, wrong digest",
			[]RecoverDigest{{Table: "r", Rowid: rid(2), File: "db", Page: 2, Offset: 50, Length: 10, Digest: "00"}},
			recoverEmitted{rec: rec, facts: kitFacts("r", 2, 50, 10), row: rowidRow(2, map[string]any{"v": "x"})},
			1, "not the oracle's",
		},
	}
	for _, c := range cases {
		got := digestProblems(RecoverExpect{Digests: c.digests}, []recoverEmitted{c.g})
		if len(got) != c.n || (c.n > 0 && !strings.Contains(got[0], c.word)) {
			t.Errorf("%s: problems %q, want %d naming %q", c.name, got, c.n, c.word)
		}
	}
}

func TestRecoverKitUnmappedByCell(t *testing.T) {
	report := func(page uint32, off int64, reason string) recoverUnmapped {
		return recoverUnmapped{facts: kitFacts("t4", page, off, 20), reason: reason, row: rowlessRow(map[string]any{"key": "K"})}
	}
	wantAt := func(page uint32, off int64) RecoverExpectUnmapped {
		return RecoverExpectUnmapped{Table: "t4", File: "db", Page: page, Offset: off, Length: 20, Contains: "relation undecided"}
	}
	two := []RecoverExpectUnmapped{wantAt(3, 100), wantAt(3, 200)}
	a, b := report(3, 100, "row: relation undecided here"), report(3, 200, "relation undecided")
	ridWant := RecoverExpectUnmapped{Table: "r", Rowid: rid(5), Contains: "identifies nobody"}
	ridReport := recoverUnmapped{facts: kitFacts("r", 2, 50, 10), reason: "it identifies nobody", row: rowidRow(5, map[string]any{"v": "x"})}
	cases := []struct {
		name  string
		wants []RecoverExpectUnmapped
		got   []recoverUnmapped
		n     int
	}{
		{"two wants at two cells, two reports", two, []recoverUnmapped{b, a}, 0},
		{"one report missing", two, []recoverUnmapped{a}, 1},
		{"a report at a third cell with no want", two, []recoverUnmapped{a, b, report(4, 300, "relation undecided")}, 1},
		{"two reports at one wanted cell", two[:1], []recoverUnmapped{a, a}, 1},
		{"the reason does not hold Contains", two[:1], []recoverUnmapped{report(3, 100, "something else")}, 2},
		{"a captured rowless report in a table with no rowless want", nil, []recoverUnmapped{report(3, 100, "relation undecided")}, 1},
		{
			"a captured rowless report beside a rowid want of another table",
			[]RecoverExpectUnmapped{ridWant},
			[]recoverUnmapped{ridReport, report(3, 100, "relation undecided")},
			1,
		},
		{"a report with no capture in a table with no rowless want", nil, []recoverUnmapped{{facts: kitFacts("t4", 3, 100, 20), reason: "table t4 is absent"}}, 0},
		{"a report with no capture at a third cell of a table with rowless wants", two, []recoverUnmapped{a, b, {facts: kitFacts("t4", 4, 300, 20), reason: "x"}}, 1},
		{"a rowid want, reported", []RecoverExpectUnmapped{ridWant}, []recoverUnmapped{ridReport}, 0},
		{"a rowid want, not reported", []RecoverExpectUnmapped{ridWant}, nil, 1},
		{
			"a rowid want, another rowid reported",
			[]RecoverExpectUnmapped{ridWant},
			[]recoverUnmapped{{facts: ridReport.facts, reason: ridReport.reason, row: rowidRow(6, nil)}},
			1,
		},
	}
	for _, c := range cases {
		if got := unmappedProblems(RecoverExpect{Unmapped: c.wants}, c.got); len(got) != c.n {
			t.Errorf("%s: problems %q, want %d", c.name, got, c.n)
		}
	}
}

// A row the runner reports unmapped without mapping it (its table is absent) carries no captured row: the capture of
// the last mapped row, of another table, must not be taken for it. A row of the table the capture belongs to keeps it.
func TestRecoverKitUnmappedNeverTakesAnotherTablesCapture(t *testing.T) {
	e := &recoverRecorder{t: t, notes: map[string]string{}}
	e.cur = rowidRow(9, map[string]any{"v": "x"}) // the last row mapped, of table r
	if err := e.Unmapped(context.Background(), kitFacts("t4", 3, 100, 20), "table t4 is absent from the live schema"); err != nil {
		t.Fatal(err)
	}
	if e.unmapped[0].row != nil {
		t.Errorf("the unmapped t4 report carries the capture of table %s rowid %d", e.unmapped[0].row.table, e.unmapped[0].row.rowid)
	}
	own := rowlessRow(map[string]any{"key": "K1"}) // the t4 row just mapped
	e.cur = own
	if err := e.Unmapped(context.Background(), kitFacts("t4", 3, 100, 20), "relation undecided"); err != nil {
		t.Fatal(err)
	}
	if e.unmapped[1].row != own {
		t.Errorf("the unmapped t4 report lost the capture of its own row: %v", e.unmapped[1].row)
	}
}
