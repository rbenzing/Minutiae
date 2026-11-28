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

// fakeCtx is a MapContext whose t0 key 1 holds version (nil: no row); it counts the Gets. match answers Match (nil:
// an error that is not a join answer), and keys keeps every key Match was asked for.
type fakeCtx struct {
	version []byte
	gets    int
	match   func(table, col string, key parse.JoinKey) ([]parse.Row, error)
	keys    []parse.JoinKey
	notes   [][2]string
	in      *parse.Input // made on the first Input call and kept: one input per context (final review F1)
}

func (c *fakeCtx) Input() *parse.Input {
	if c.in == nil {
		c.in = &parse.Input{Budget: parse.NewBudget(1 << 20).View()}
	}
	return c.in
}

func (c *fakeCtx) Note(k, v string) { c.notes = append(c.notes, [2]string{k, v}) }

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

func (c *fakeCtx) Match(table, col string, key parse.JoinKey) ([]parse.Row, error) {
	c.keys = append(c.keys, key)
	if c.match != nil {
		return c.match(table, col, key)
	}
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

// typedEmitter keeps everything the typed pass hands over: the recovered records with their facts, the unmapped rows
// (reason, then the facts' locator and notes), the warnings and notes, and the count of live emits (which a typed pass
// never makes).
type typedEmitter struct {
	recs     []records.Record
	facts    []parse.RecoveredFacts
	unmapped []string
	reasons  []string
	warnings []string
	notes    map[string]string
	live     int
}

func (e *typedEmitter) Emit(context.Context, records.Record) error { e.live++; return nil }
func (e *typedEmitter) EmitRecovered(_ context.Context, r records.Record, f parse.RecoveredFacts) error {
	e.recs, e.facts = append(e.recs, r), append(e.facts, f)
	return nil
}

func (e *typedEmitter) Unmapped(_ context.Context, f parse.RecoveredFacts, reason string) error {
	e.reasons = append(e.reasons, reason)
	e.unmapped = append(e.unmapped, reason+" "+f.Locator+" "+strings.Join(f.Notes, ","))
	return nil
}

func (e *typedEmitter) Warn(_ context.Context, locator, reason string) error {
	e.warnings = append(e.warnings, locator, reason)
	return nil
}
func (e *typedEmitter) Note(k, v string)      { e.notes[k] = v }
func (e *typedEmitter) Progress(int64, int64) {}

// typedRunFiles is the typed recovery pass of ios.telegram over files at the app path, as the host runs it (restated
// from androidtelegram/recover_test.go): recrun.Run with the parser's mappings and claims, and its error.
func typedRunFiles(t *testing.T, files map[string][]byte) (*typedEmitter, error) {
	t.Helper()
	return typedRunMappings(t, files, iostelegram.Parser{}.Mappings())
}

// typedRunMappings is typedRunFiles with the given mappings (a slice kept across runs: final review F1).
func typedRunMappings(t *testing.T, files map[string][]byte, ms []parse.TableMapping) (*typedEmitter, error) {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	b := bundleOf(h, files, appRemote, appLogical)
	e := &typedEmitter{notes: map[string]string{}}
	_, err := recrun.Run(t.Context(), b.Input(h, p, false), e, ms, p.Meta().Claims)
	if e.live != 0 {
		t.Errorf("the typed pass emitted %d live records", e.live)
	}
	return e, err
}

// typedRun is typedRunFiles over a committed variant with its -wal; an error fails the test.
func typedRun(t *testing.T, variant string) *typedEmitter {
	t.Helper()
	e, err := typedRunFiles(t, variantFiles(t, variant, true))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TestTelegramIOSTypedPassChecksTheVersion (P8, ruling B4; extended in plan Task 10): the typed pass over tgios-v24,
// whose -wal holds deleted t7 rows, maps none of them: every delivered t7 row is unmapped with "Postbox version 24;
// only 25 is read"; over tgios-noversion (t0 without key 1, deleted t7 rows in its -wal) with "Postbox version
// undecided".
func TestTelegramIOSTypedPassChecksTheVersion(t *testing.T) {
	for variant, want := range map[string]string{
		"tgios-v24":       "Postbox version 24; only 25 is read",
		"tgios-noversion": "Postbox version undecided",
	} {
		e := typedRun(t, variant)
		if len(e.recs) != 0 {
			t.Errorf("%s: %d recovered records", variant, len(e.recs))
		}
		if len(e.reasons) == 0 {
			t.Fatalf("%s: no recovered t7 row was delivered", variant)
		}
		for _, r := range e.reasons {
			if r != want {
				t.Errorf("%s: unmapped reason %q, want %q", variant, r, want)
			}
		}
	}
}

// TestTelegramIOSTypedPassCheckIsKeyedToItsInput (final review F1, the androidtelegram precedent): the store check's
// kept answer is about the input it was computed for. One Mappings() slice driven over tgios-v24 and then over
// tgios-deleted refuses every recovered row of the first ("Postbox version 24") and maps the second's: a verdict about
// one store is never reused for another.
func TestTelegramIOSTypedPassCheckIsKeyedToItsInput(t *testing.T) {
	ms := iostelegram.Parser{}.Mappings()
	first, err := typedRunMappings(t, variantFiles(t, "tgios-v24", true), ms)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.recs) != 0 || len(first.reasons) == 0 {
		t.Fatalf("tgios-v24: %d records, %d unmapped rows; want 0 records and some unmapped rows", len(first.recs), len(first.reasons))
	}
	second, err := typedRunMappings(t, variantFiles(t, "tgios-deleted", true), ms)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.recs) == 0 {
		t.Errorf("tgios-deleted after tgios-v24 on the same mappings: no recovered record; unmapped %q", second.reasons)
	}
	for _, r := range second.reasons {
		if strings.Contains(r, "Postbox version") {
			t.Errorf("tgios-deleted: unmapped %q: the verdict about tgios-v24 was reused", r)
		}
	}
}
