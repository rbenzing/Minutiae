package iostelegram_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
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
func (r fakeRow) Locator() (string, bool) { return "sqlite:table=" + r.table + ";rowid=1", true }

// fakeCtx is a MapContext whose t0 key 1 holds version (nil: no row); it counts the Gets. match answers Match (nil:
// an error that is not a join answer), reads answers a t14 Get (nil: an error that is not a lookup answer, plan 4I6b
// Task 10), and keys keeps every key Match was asked for.
type fakeCtx struct {
	version []byte
	gets    int
	match   func(table, col string, key parse.JoinKey) ([]parse.Row, error)
	reads   func(rowid int64) (parse.Row, bool, error)
	peers   func(rowid int64) (parse.Row, bool, error) // t2 by rowid (nil: an error)
	keys    []parse.JoinKey
	notes   [][2]string
	in      *parse.Input // made on the first Input call and kept: one input per context (final review F1)
}

func (c *fakeCtx) Input() *parse.Input {
	if c.in == nil {
		c.in = &parse.Input{Budget: parse.NewBudget(1 << 20).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}
	}
	return c.in
}

func (c *fakeCtx) Note(k, v string) { c.notes = append(c.notes, [2]string{k, v}) }

func (c *fakeCtx) Column(table, col string) int {
	switch {
	case table == "t0" && col == "value", table == "t7" && col == "value", table == "t6" && col == "value", table == "t14" && col == "value", table == "t4" && col == "value":
		return 1
	case col == "key":
		return 0
	case table == "ft41_content":
		return slices.Index([]string{"id", "c0", "c1", "c2", "c3"}, col)
	}
	return -1
}

func (c *fakeCtx) Get(table string, rowid int64) (parse.Row, bool, error) {
	c.gets++
	if table == "t14" && c.reads != nil {
		return c.reads(rowid)
	}
	if table == "t2" && c.peers != nil {
		return c.peers(rowid)
	}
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
// (reason, then the facts' locator and notes; and the table of each, plan 4I6c Task 8), the warnings and notes, and the
// count of live emits (which a typed pass never makes).
type typedEmitter struct {
	recs     []records.Record
	facts    []parse.RecoveredFacts
	unmapped []string
	reasons  []string
	utables  []string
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
	e.reasons, e.utables = append(e.reasons, reason), append(e.utables, f.Table)
	e.unmapped = append(e.unmapped, reason+" "+f.Locator+" "+strings.Join(f.Notes, ","))
	return nil
}

func (e *typedEmitter) Warn(_ context.Context, locator, reason string) error {
	e.warnings = append(e.warnings, locator, reason)
	return nil
}

// Note keeps the first value of a key, as the host's emitter does.
func (e *typedEmitter) Note(k, v string) {
	if _, ok := e.notes[k]; !ok {
		e.notes[k] = v
	}
}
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

// TestTelegramIOSTypedPassChecksTheVersion (P8, ruling B4; extended in plan Task 10 and plan 4I6b Task 1): the typed
// pass over tgios-v24, whose -wal holds deleted t7 rows, maps none of them: every delivered t7 row is unmapped with
// "Postbox version 24; only 25 is read"; over tgios-noversion (t0 without key 1, deleted t7 rows in its -wal) with
// "Postbox version undecided". A mapping context over tgios-deleted's files whose t0 key 1 answers 24 while the
// check's second view of the same input reads 25 is "Postbox version undecided": two reads of one store that
// disagree decide no version.
func TestTelegramIOSTypedPassChecksTheVersion(t *testing.T) {
	c := &liveCtx{fakeCtx: &fakeCtx{version: []byte{0x18, 0, 0, 0}}, files: variantFiles(t, "tgios-deleted", true)}
	entry := [][]byte{make([]byte, 20), {0, 1, 0, 0, 0}}
	errs, reads := iostelegram.MapTypedRows(c, []parse.Row{fakeRow{table: "t7", cells: entry}, fakeRow{table: "t7", cells: entry}})
	for i, err := range errs {
		var re *rowrun.RowError
		if !errors.As(err, &re) || re.Reason != "Postbox version undecided" {
			t.Errorf("t0 key 1 answers 24, the second view reads 25: row %d: %v, want the row error %q", i, err, "Postbox version undecided")
		}
	}
	if reads != 1 {
		t.Errorf("%d reads of t0 key 1, want 1", reads)
	}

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

// typedRunIn is the typed pass over files at a place with the given mappings and, when budget is not nil, that
// budget: the emitter, the input (its budget is the run's) and the run's error.
func typedRunIn(t *testing.T, files map[string][]byte, remote, logical string, ms []parse.TableMapping, budget *parse.BudgetView) (*typedEmitter, *parse.Input, error) {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, files, remote, logical).Input(h, p, false)
	if budget != nil {
		in.Budget = budget
	}
	e := &typedEmitter{notes: map[string]string{}}
	_, err := recrun.Run(t.Context(), in, e, ms, p.Meta().Claims)
	if e.live != 0 {
		t.Errorf("the typed pass emitted %d live records", e.live)
	}
	return e, in, err
}

// deletedStore is a Go-built store holding the tables of ddl (t0 key 1 = version 25) and three t7 rows of tgios-main
// (none of the secret dialog) that were inserted and then deleted, with secure delete off. With wal the main file
// holds the tables only and the WAL holds, in a first committed frame set, the rows and, in a second, the same pages
// after they were deleted: the rows lie only in WAL frames. Without it (rollback journal) the rows lie in the main
// file's free space. Either way the typed pass recovers them. The engine writes it; the files are read while the
// connection is open (the -wal still exists).
func deletedStore(t *testing.T, wal bool, ddl ...string) map[string][]byte {
	t.Helper()
	src := openVariant(t, "tgios-main")
	secret := binary.BigEndian.AppendUint64(nil, 3<<32|4000001)
	type kv struct{ k, v []byte }
	var msgs []kv
	rows, err := src.Query("select key, value from t7 order by key")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() && len(msgs) < 3 {
		var r kv
		if err := rows.Scan(&r.k, &r.v); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		if !bytes.HasPrefix(r.k, secret) {
			msgs = append(msgs, r)
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 {
		t.Fatalf("tgios-main gave %d t7 rows, want 3", len(msgs))
	}
	p := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("PRAGMA page_size = 4096")
	exec("PRAGMA secure_delete = OFF")
	if wal {
		exec("PRAGMA journal_mode = WAL")
		exec("PRAGMA wal_autocheckpoint = 0")
	} else {
		exec("PRAGMA journal_mode = DELETE")
	}
	for _, s := range ddl {
		exec(s)
	}
	exec("INSERT INTO t0 VALUES (1, X'19000000')")
	if wal {
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if _, err := tx.Exec("INSERT INTO t7 VALUES (?, ?)", m.k, m.v); err != nil {
			t.Fatal(err)
		}
	}
	if !wal {
		// copies under other message ids, so t7 spans leaf pages that the delete frees to the freelist
		for i := range 300 {
			m := msgs[i%len(msgs)]
			k := binary.BigEndian.AppendUint32(append([]byte(nil), m.k[:len(m.k)-4]...), uint32(100000+i)) //nolint:gosec // G115: small ids
			if _, err := tx.Exec("INSERT INTO t7 VALUES (?, ?)", k, m.v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM t7")
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	main := read(p)
	if !wal {
		if !bytes.Contains(main, msgs[0].v) {
			t.Fatal("the main file's free space holds no deleted t7 row: the store proves nothing")
		}
		return map[string][]byte{"db": main}
	}
	w := read(p + "-wal")
	if len(w) == 0 {
		t.Fatal("the engine left an empty WAL")
	}
	for _, m := range msgs {
		if bytes.Contains(main, m.v) {
			t.Fatal("the main file holds a t7 row: it must lie only in WAL frames")
		}
	}
	return map[string][]byte{"db": main, "wal": w}
}

// TestTelegramIOSTypedPassChecksTheSignature (plan 4I6b Task 1, design 6.1, rulings Q3, F11): the typed pass checks
// the table signature of its input through a second view, as Parse does, before any row is decoded. A Go-built store
// whose live t7 is WITHOUT ROWID beside deleted t7 rows in its -wal gives no typed record: every delivered row (at
// least one) is unmapped with exactly the reason Probe gives for that main file without its WAL at the same place,
// at the app path and elsewhere (B6); likewise a store whose t2 is WITHOUT ROWID and a store with no t2. tgios-v24
// is refused by the second view first ("Postbox version 24; only 25 is read" with no read of t0 key 1 through the
// mapping context); tgios-deleted is mapped as before, and its input's budget is back at its start value after the
// run. Under a budget that admits the runner's own open but not the second view, the run fails with the budget error
// (wrapped with the parser's name): no row is typed or unmapped. The limits are scanned over a pinned store without a
// WAL whose deleted t7 rows lie on freelist pages: with a WAL the gate's own WAL scan needs at least what the second
// view's open needs, so the gate would refuse first at every limit.
func TestTelegramIOSTypedPassChecksTheSignature(t *testing.T) {
	const (
		t0  = "CREATE TABLE t0 (key INTEGER PRIMARY KEY, value BLOB)"
		t2  = "CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB)"
		t7  = "CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)"
		t16 = "CREATE TABLE t16 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"
	)
	stores := []struct {
		name string
		ddl  []string
		want string // the start of the Probe reason, which every row must carry whole
	}{
		{"t7 WITHOUT ROWID", []string{t0, t2, "CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID", t16}, "Postbox table t7 differs from the pinned definition: "},
		{"t2 WITHOUT ROWID", []string{t0, "CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB) WITHOUT ROWID", t7, t16}, "Postbox table t2 differs from the pinned definition: "},
		{"no t2", []string{t0, t7, t16}, "Postbox table t2 differs from the pinned definition: the table is absent"},
	}
	for _, s := range stores {
		files := deletedStore(t, true, s.ddl...)
		for _, pl := range [][2]string{{appRemote, appLogical}, {otherRemote, otherLogical}} {
			probe := probeOf(t, map[string][]byte{"db": files["db"]}, pl[0], pl[1])
			if !strings.HasPrefix(probe.Reason, s.want) {
				t.Fatalf("%s at %s: Probe of the main file %+v, want a reason starting %q", s.name, pl[1], probe, s.want)
			}
			e, _, err := typedRunIn(t, files, pl[0], pl[1], iostelegram.Parser{}.Mappings(), nil)
			if err != nil {
				t.Fatalf("%s at %s: %v", s.name, pl[1], err)
			}
			if len(e.recs) != 0 {
				t.Errorf("%s at %s: %d typed records", s.name, pl[1], len(e.recs))
			}
			if len(e.reasons) == 0 {
				t.Errorf("%s at %s: no recovered t7 row was delivered", s.name, pl[1])
			}
			for _, r := range e.reasons {
				if r != probe.Reason {
					t.Errorf("%s at %s: unmapped reason %q, want Probe's %q", s.name, pl[1], r, probe.Reason)
				}
			}
		}
	}

	ms, reads := iostelegram.TypedMappings()
	v24, _, err := typedRunIn(t, variantFiles(t, "tgios-v24", true), appRemote, appLogical, ms, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(v24.recs) != 0 || len(v24.reasons) == 0 {
		t.Errorf("tgios-v24: %d records, %d unmapped rows; want 0 records and some unmapped rows", len(v24.recs), len(v24.reasons))
	}
	for _, r := range v24.reasons {
		if r != "Postbox version 24; only 25 is read" {
			t.Errorf("tgios-v24: unmapped reason %q", r)
		}
	}
	if n := reads(); n != 0 {
		t.Errorf("tgios-v24: %d reads of t0 key 1 through the mapping context, want 0 (the second view refuses first)", n)
	}

	deleted := variantFiles(t, "tgios-deleted", true)
	bud := parse.NewBudget(parse.DefaultLimits().MemBudget).View()
	start := bud.Used()
	ctl, in, err := typedRunIn(t, deleted, appRemote, appLogical, iostelegram.Parser{}.Mappings(), bud)
	if err != nil {
		t.Fatal(err)
	}
	if len(ctl.recs) == 0 {
		t.Errorf("tgios-deleted: no typed record; unmapped %q", ctl.reasons)
	}
	if got := in.Budget.Used(); got != start {
		t.Errorf("tgios-deleted: budget used %d after the run, want %d", got, start)
	}

	journal := deletedStore(t, false, t0, t2, t7, t16)
	inCheck := 0
	for limit := int64(16 << 10); limit <= 64<<20; limit += limit / 8 {
		e, _, err := typedRunIn(t, journal, appRemote, appLogical, iostelegram.Parser{}.Mappings(), parse.NewBudget(limit).View())
		for _, r := range e.reasons {
			if strings.Contains(r, parse.ErrBudget.Error()) {
				t.Errorf("limit %d: unmapped row %q: a budget failure is fatal, never an unmapped row", limit, r)
			}
		}
		if !iostelegram.IsSecondViewError(err) {
			continue // the runner's own open failed first, or the run fit
		}
		inCheck++
		if !errors.Is(err, parse.ErrBudget) {
			t.Errorf("limit %d: the check failed with %v, want the budget error", limit, err)
		}
		if len(e.recs) != 0 || len(e.reasons) != 0 {
			t.Errorf("limit %d: %v, yet %d records and unmapped %q: a failed check must be fatal", limit, err, len(e.recs), e.reasons)
		}
	}
	if inCheck == 0 {
		t.Error("no budget limit failed in the second view's open: the test proves nothing")
	}
}
