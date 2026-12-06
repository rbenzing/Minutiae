package iostelegram

import (
	"context"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// damagedRow is a fuzzRow the reader flagged as damaged.
type damagedRow struct{ fuzzRow }

func (damagedRow) Flags() sqlitedb.RowFlags { return sqlitedb.FlagLengthMismatch }

// noteEmitter keeps the notes of a run.
type noteEmitter struct{ notes map[string]string }

func (*noteEmitter) Emit(context.Context, records.Record) error { return nil }
func (*noteEmitter) Warn(context.Context, string, string) error { return nil }
func (n *noteEmitter) Note(key, value string)                   { n.notes[key] = value }
func (*noteEmitter) Progress(int64, int64)                      {}

// TestTelegramIOSUnreferencedNoteStates (plan 4I6b ruling T6f; rulings T6d, T6e): one live t6 row whose 12-byte key no
// message names gives t6_unreferenced 1, exact, over a whole census; the same row flagged damaged by the reader, or a
// census whose t6 count is unreadable, makes it undecided with no number and no bound; a census whose t7 count is
// unreadable keeps the count and states t6_unreferenced_bound upper (a key a lost message names is unknown).
// (PASSES ON ARRIVAL: each path is mutated in turn, its row below failing.)
func TestTelegramIOSUnreferencedNoteStates(t *testing.T) {
	clean := fuzzRow{key: make([]byte, 12), value: []byte{0}}
	lost := func(table string) census.Report {
		return census.Report{Counts: []census.Count{{Table: table, Present: true, Unreadable: "the scan lost 1 pages and 0 cells"}}}
	}
	for _, c := range []struct {
		name         string
		damaged      bool
		rep          census.Report
		count, bound string
	}{
		{"whole", false, census.Report{}, "1", ""},
		{"damaged t6 row", true, census.Report{}, "undecided", ""},
		{"census t6 unreadable", false, lost(tableMedia), "undecided", ""},
		{"census t7 unreadable", false, lost(tableMessages), "1", "upper"},
	} {
		e := newEnv("", openBudget{}, defaultMediaCap)
		sc := &storeCheck{done: true} // its kept answer: the store checked out, on the nil input fuzzCtx gives
		m := &fuzzCtx{}
		var row parse.Row = clean
		if c.damaged {
			row = damagedRow{clean}
		}
		if _, err := mediaTableMapping(e, sc).Map(m, row); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out := &noteEmitter{notes: map[string]string{}}
		e.unreferencedNotes(out, c.rep)
		e.release()
		if out.notes[noteT6Unreferenced] != c.count || out.notes[noteT6UnreferencedBound] != c.bound {
			t.Errorf("%s: t6_unreferenced %q, bound %q; want %q, %q", c.name, out.notes[noteT6Unreferenced], out.notes[noteT6UnreferencedBound], c.count, c.bound)
		}
	}
}
