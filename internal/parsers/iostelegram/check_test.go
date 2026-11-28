package iostelegram_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// fakeRow is a row of blob cells.
type fakeRow struct {
	table string
	cells [][]byte
}

func (r fakeRow) Table() string         { return r.table }
func (r fakeRow) Rowid() (int64, bool)  { return 1, true }
func (r fakeRow) IsNull(c int) bool     { return c < 0 || c >= len(r.cells) || r.cells[c] == nil }
func (r fakeRow) Int(int) (int64, bool) { return 0, false }
func (r fakeRow) Float(int) (float64, bool) {
	return 0, false
}
func (r fakeRow) Text(int) ([]byte, bool) { return nil, false }
func (r fakeRow) Blob(c int) ([]byte, bool) {
	if r.IsNull(c) {
		return nil, false
	}
	return r.cells[c], true
}

func (r fakeRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 1}, parse.FileRole("db")
}

// fakeCtx is a MapContext whose t0 key 1 holds version (nil: no row); it counts the Gets.
type fakeCtx struct {
	version []byte
	gets    int
}

func (c *fakeCtx) Input() *parse.Input { return &parse.Input{Budget: parse.NewBudget(1 << 20).View()} }
func (c *fakeCtx) Note(string, string) {}
func (c *fakeCtx) Column(table, col string) int {
	switch {
	case table == "t0" && col == "value", table == "t7" && col == "value":
		return 1
	case col == "key":
		return 0
	}
	return -1
}

func (c *fakeCtx) Get(table string, rowid int64) (parse.Row, bool, error) {
	c.gets++
	if table != "t0" || rowid != 1 {
		return nil, false, errors.New("only t0 key 1 is read")
	}
	if c.version == nil {
		return nil, false, nil
	}
	return fakeRow{table: "t0", cells: [][]byte{{1}, c.version}}, true, nil
}

func (c *fakeCtx) Match(string, string, parse.JoinKey) ([]parse.Row, error) {
	return nil, errors.New("no join")
}

// TestTelegramIOSMappingChecksTheVersion (P8, ruling B4, F16): the t7 mapping re-reads the Postbox version (t0 key 1)
// before it decodes anything: version 24 makes every row a *rowrun.RowError "Postbox version 24; only 25 is read",
// a 3-byte value and an absent row "Postbox version undecided", with no entry handed to the decoder; t0 key 1 is read
// once for two rows, with an env and without one (the typed pass's nil env).
func TestTelegramIOSMappingChecksTheVersion(t *testing.T) {
	entry := [][]byte{make([]byte, 20), {0, 1, 0, 0, 0}}
	rows := []parse.Row{fakeRow{table: "t7", cells: entry}, fakeRow{table: "t7", cells: entry}}
	for _, c := range []struct {
		name    string
		version []byte
		reason  string
	}{
		{"version 24", []byte{0x18, 0, 0, 0}, "Postbox version 24; only 25 is read"},
		{"3 bytes", []byte{0x19, 0, 0}, "Postbox version undecided"},
		{"no row", nil, "Postbox version undecided"},
	} {
		for _, live := range []bool{true, false} {
			m := &fakeCtx{version: c.version}
			errs, decodes, reads := iostelegram.MapMessageRows(m, rows, live)
			for i, err := range errs {
				var re *rowrun.RowError
				if !errors.As(err, &re) || re.Reason != c.reason {
					t.Errorf("%s (live %v): row %d: %v, want the row error %q", c.name, live, i, err, c.reason)
				}
			}
			if decodes != 0 || m.gets != 1 || reads != 1 {
				t.Errorf("%s (live %v): %d entry decodes, %d Gets, %d version reads; want 0, 1, 1", c.name, live, decodes, m.gets, reads)
			}
		}
	}
}

// typedEmitter keeps what the typed pass hands over: the recovered records and the unmapped rows' reasons.
type typedEmitter struct {
	recs     []records.Record
	unmapped []string
	live     int
}

func (e *typedEmitter) Emit(context.Context, records.Record) error { e.live++; return nil }
func (e *typedEmitter) EmitRecovered(_ context.Context, r records.Record, _ parse.RecoveredFacts) error {
	e.recs = append(e.recs, r)
	return nil
}

func (e *typedEmitter) Unmapped(_ context.Context, _ parse.RecoveredFacts, reason string) error {
	e.unmapped = append(e.unmapped, reason)
	return nil
}
func (e *typedEmitter) Warn(context.Context, string, string) error { return nil }
func (e *typedEmitter) Note(string, string)                        {}
func (e *typedEmitter) Progress(int64, int64)                      {}

// typedRun is the typed recovery pass of ios.telegram over a committed variant with its -wal at the app path, as the
// host runs it (restated from androidtelegram/recover_test.go): recrun.Run with the parser's mappings and claims.
func typedRun(t *testing.T, variant string) *typedEmitter {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	b := bundleOf(h, variantFiles(t, variant, true), appRemote, appLogical)
	e := &typedEmitter{}
	if _, err := recrun.Run(t.Context(), b.Input(h, p, false), e, p.Mappings(), p.Meta().Claims); err != nil {
		t.Fatal(err)
	}
	if e.live != 0 {
		t.Errorf("the typed pass emitted %d live records", e.live)
	}
	return e
}

// TestTelegramIOSTypedPassChecksTheVersion (P8, ruling B4; extended in plan Task 10): the typed pass over tgios-v24,
// whose -wal holds deleted t7 rows, maps none of them: every delivered t7 row is unmapped with "Postbox version 24;
// only 25 is read".
func TestTelegramIOSTypedPassChecksTheVersion(t *testing.T) {
	e := typedRun(t, "tgios-v24")
	if len(e.recs) != 0 {
		t.Errorf("%d recovered records from a version-24 store", len(e.recs))
	}
	if len(e.unmapped) == 0 {
		t.Fatal("no recovered t7 row was delivered")
	}
	for _, r := range e.unmapped {
		if !strings.Contains(r, "Postbox version 24; only 25 is read") {
			t.Errorf("unmapped reason %q", r)
		}
	}
}
