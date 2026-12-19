package iostelegram_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The reasons of a recovered ft41_content row (plan 4I6d "State vocabularies", ruling T1a), pinned literally.
const (
	reasonContentUnread   = "text-index content row: the item identifier could not be read"
	reasonContentNotText  = "text-index content row: the item identifier is not text"
	reasonContentForm     = "text-index content row: the item identifier is not the pinned form"
	reasonContentEqual    = "text-index content equal to the live item's (a tag change)"
	reasonContentRelation = "text-index content row: relation undecided"
	reasonContentT4       = "text-index content row: live-undecided (t4.key)"
	reasonContentItem     = "text-index content row: live-undecided (ft41_content.c1)"
)

var contentReasonPrefixes = []string{
	reasonContentUnread, reasonContentNotText, reasonContentForm, reasonContentEqual, reasonContentRelation, reasonContentT4, reasonContentItem,
	reasonTextDiffers, reasonTextUnreadable,
}

// The notes of the content claim (plan 4I6d P1).
const (
	noteContentT4   = "live_key_undecided.t4.key"
	noteContentItem = "live_index_undecided.ft41_content.c1"
	textContentT4   = "t4 is WITHOUT ROWID: the mapping context has no key lookup for it"
)

// itemID is the identifier of message id of peer in namespace 0, as the app writes it.
func itemID(peer int64, id int) string { return fmt.Sprintf("p%da0b%d", uint64(peer), id) } //nolint:gosec // G115: the app's unsigned form

// contentMapped is what the ft41_content mapping returned for one delivered row, before the host.
type contentMapped struct {
	item, contents string
	rowid          int64
	relation       sqlitefile.Relation
	recs           []records.Record
	err            error
}

// contentRun is the typed pass over files with the parser's mappings, its ft41_content mapping wrapped so that what it
// returns for each delivered row is kept.
func contentRun(t *testing.T, files map[string][]byte) (*typedEmitter, []contentMapped) {
	t.Helper()
	var got []contentMapped
	ms := iostelegram.Parser{}.Mappings()
	for i := range ms {
		if ms[i].Table != "ft41_content" {
			continue
		}
		inner := ms[i].Map
		ms[i].Map = func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
			recs, err := inner(m, row)
			c := contentMapped{recs: recs, err: err}
			item, _ := row.Text(m.Column("ft41_content", "c1"))
			contents, _ := row.Text(m.Column("ft41_content", "c2"))
			c.item, c.contents = string(item), string(contents)
			c.rowid, _ = row.Rowid()
			c.relation, _ = iostelegram.RelationOf(row)
			got = append(got, c)
			return recs, err
		}
	}
	e, err := typedRunMappings(t, files, ms)
	if err != nil {
		t.Fatal(err)
	}
	return e, got
}

// TestTelegramIOSContentClaim (plan 4I6d design 6.5 as ruling T1a amends it: no recovered content row is a record, for
// the typed pass cannot decide whether its message is live): over tgios-fts-wal every recovered ft41_content row of W1-W6
// is unmapped with its row's reason, beside the db_row the generic run keeps: W1 and W6 (removed), W2 (an older text) and
// W4 (removed, its rowid then taken by another item: the live row of that rowid is not this item's) live-undecided; W3,
// whose live row holds the same contents, equal; W5, never committed, relation undecided. Why t4 cannot be asked is noted
// once.
func TestTelegramIOSContentClaim(t *testing.T) {
	e, got := contentRun(t, variantFiles(t, "tgios-fts-wal", true))
	want := map[int]struct {
		contents, reason string
		relation         sqlitefile.Relation // "": any
	}{
		1: {"vanished note", reasonContentT4, sqlitefile.RelAbsentFromLive},
		2: {"early plan", reasonContentT4, ""},
		3: {"green door", reasonContentEqual, ""},
		4: {"last in main", reasonContentT4, sqlitefile.RelSupersededVersion},
		5: {"never committed", reasonContentRelation, sqlitefile.RelUncommitted},
		6: {"kestrel nest", reasonContentT4, sqlitefile.RelAbsentFromLive},
	}
	seen := map[int]int{}
	for _, g := range got {
		n := 0
		for i := range want {
			if g.item == itemID(itSecret, i) {
				n = i
			}
		}
		w, ok := want[n]
		if !ok {
			t.Errorf("a delivered row of item %q, none of W1-W6", g.item)
			continue
		}
		seen[n]++
		if g.contents != w.contents || reasonOf(g.err) != w.reason || len(g.recs) != 0 || (w.relation != "" && g.relation != w.relation) {
			t.Errorf("W%d: contents %q, relation %s, %d records, error %v; want %q, %s, none and %q", n, g.contents, g.relation, len(g.recs), g.err, w.contents, w.relation, w.reason)
		}
	}
	for n := range want {
		if seen[n] == 0 {
			t.Errorf("W%d: no row was delivered", n)
		}
	}
	for i := range e.recs {
		if e.facts[i].Table == "ft41_content" {
			t.Errorf("%s: a typed ft41_content record", e.facts[i].Locator)
		}
	}
	if e.notes[noteContentT4] != textContentT4 {
		t.Errorf("note %s = %q, want %q", noteContentT4, e.notes[noteContentT4], textContentT4)
	}
	if v, ok := e.notes[noteContentItem]; ok {
		t.Errorf("note %s = %q, want none: every lookup by item answered", noteContentItem, v)
	}
}

// TestTelegramIOSContentReasonsAreNamed (plan 4I6d "State vocabularies"): every unmapped ft41_content row of
// tgios-fts-wal carries a reason of the vocabulary, and unmapped_recovered.ft41_content equals their count.
func TestTelegramIOSContentReasonsAreNamed(t *testing.T) {
	e, _ := contentRun(t, variantFiles(t, "tgios-fts-wal", true))
	n := 0
	for i, r := range e.reasons {
		if e.utables[i] != "ft41_content" {
			continue
		}
		n++
		if !slices.ContainsFunc(contentReasonPrefixes, func(p string) bool { return strings.HasPrefix(r, p) }) {
			t.Errorf("unmapped ft41_content reason %q starts with none of the vocabulary's prefixes", r)
		}
	}
	if c := e.notes["unmapped_recovered.ft41_content"]; n == 0 || c != strconv.Itoa(n) {
		t.Errorf("unmapped_recovered.ft41_content = %q, want %d (above 0)", c, n)
	}
}

// contentRow is a fake ft41_content row: its cells id, c0, c1, c2 and c3, each nil (NULL), a string (TEXT), a []byte
// (BLOB), an int64 or a float64. It carries no recovery label, so its relation cannot be read.
type contentRow []any

func (contentRow) Table() string           { return "ft41_content" }
func (contentRow) Rowid() (int64, bool)    { return 1, true }
func (r contentRow) IsNull(c int) bool     { return r[c] == nil }
func (contentRow) Locator() (string, bool) { return "sqlite:table=ft41_content;rowid=1", true }

func (r contentRow) Int(c int) (int64, bool) {
	v, ok := r[c].(int64)
	return v, ok
}

func (r contentRow) Float(c int) (float64, bool) {
	v, ok := r[c].(float64)
	return v, ok
}

func (r contentRow) Text(c int) ([]byte, bool) {
	v, ok := r[c].(string)
	return []byte(v), ok
}

func (r contentRow) Blob(c int) ([]byte, bool) {
	v, ok := r[c].([]byte)
	return v, ok
}

func (contentRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 1}, parse.FileRole("db")
}

// TestTelegramIOSContentIdentityAndEquality (plan 4I6d design 6.5 steps 1-2, P10, P11; the states no fixture row of this
// table reaches are Go-only): the identity of a content row is its c1 cell, a TEXT of the pinned form; its contents equal
// the live item's when any live row of that item holds the same value of the same class in c2, NULL included; a fake
// row's relation cannot be read, so a row that differs is relation undecided, never live-undecided and never a record.
// Every lookup asks for the item as stored, in ft41_content's c1.
func TestTelegramIOSContentIdentityAndEquality(t *testing.T) {
	const item = "p5a0b1"
	row := func(c1, c2 any) contentRow { return contentRow{int64(1), "p5", c1, c2, "t1"} }
	for _, c := range []struct {
		name string
		row  contentRow
		live []parse.Row
		want string
	}{
		{"a BLOB identifier", row([]byte(item), "text"), nil, reasonContentNotText},
		{"a NULL identifier", row(nil, "text"), nil, reasonContentNotText},
		{"another form", row("p05a0b1", "text"), nil, reasonContentForm},
		{"equal text", row(item, "text"), []parse.Row{row(item, "text")}, reasonContentEqual},
		{"equal to the second live row", row(item, "text"), []parse.Row{row(item, "other"), row(item, "text")}, reasonContentEqual},
		{"equal NULL", row(item, nil), []parse.Row{row(item, nil)}, reasonContentEqual},
		{"equal BLOB", row(item, []byte("b")), []parse.Row{row(item, []byte("b"))}, reasonContentEqual},
		{"equal integer", row(item, int64(7)), []parse.Row{row(item, int64(7))}, reasonContentEqual},
		{"equal float", row(item, 1.5), []parse.Row{row(item, 1.5)}, reasonContentEqual},
		{"another text", row(item, "text"), []parse.Row{row(item, "texts")}, reasonContentRelation},
		{"another class", row(item, "text"), []parse.Row{row(item, []byte("text"))}, reasonContentRelation},
		{"NULL and empty text", row(item, nil), []parse.Row{row(item, "")}, reasonContentRelation},
		{"empty text and NULL", row(item, ""), []parse.Row{row(item, nil)}, reasonContentRelation},
		{"integer and float", row(item, int64(1)), []parse.Row{row(item, 1.0)}, reasonContentRelation},
		{"no live item", row(item, "text"), nil, reasonContentRelation},
	} {
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(table, col string, _ parse.JoinKey) ([]parse.Row, error) {
			if table != "ft41_content" || col != "c1" {
				t.Errorf("%s: a lookup in %s.%s", c.name, table, col)
			}
			return c.live, nil
		}}
		recs, errs := iostelegram.MapContentRows(m, []parse.Row{c.row})
		if reasonOf(errs[0]) != c.want || len(recs[0]) != 0 {
			t.Errorf("%s: %d records, error %v; want the row error %q", c.name, len(recs[0]), errs[0], c.want)
		}
		for _, k := range m.keys {
			if want := (parse.JoinKey{Kind: parse.JoinText, S: item, Class: parse.ClassBlob}); k != want {
				t.Errorf("%s: lookup of %+v, want %+v", c.name, k, want)
			}
		}
	}
}

// TestTelegramIOSContentLiveItemUndecided (plan 4I6d P1, ruling T1a; Go-only, stated in the limitation item): a lookup by
// item that fails (the index over its cap) leaves the row live-undecided (ft41_content.c1), never "no live item", and is
// noted once for three rows; a refused budget is the run's error wrapping parse.ErrBudget, with no state and no note.
func TestTelegramIOSContentLiveItemUndecided(t *testing.T) {
	rows := []parse.Row{
		contentRow{int64(1), "p5", "p5a0b1", "a", ""}, contentRow{int64(2), "p5", "p5a0b2", "b", ""}, contentRow{int64(3), "p5", "p5a0b3", "c", ""},
	}
	run := func(err error) (*fakeCtx, [][]records.Record, []error) {
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) { return nil, err }}
		recs, errs := iostelegram.MapContentRows(m, rows)
		return m, recs, errs
	}
	m, recs, errs := run(sqlitedb.ErrIndexLimit)
	for i := range rows {
		if reasonOf(errs[i]) != reasonContentItem || len(recs[i]) != 0 {
			t.Errorf("row %d: %d records, error %v; want the row error %q", i, len(recs[i]), errs[i], reasonContentItem)
		}
	}
	if len(m.notes) != 1 || m.notes[0][0] != noteContentItem || !strings.Contains(m.notes[0][1], sqlitedb.ErrIndexLimit.Error()) {
		t.Errorf("notes %q, want one %s naming %q", m.notes, noteContentItem, sqlitedb.ErrIndexLimit)
	}
	for _, refused := range []error{parse.ErrBudget, sqlitefile.ErrBudget, sqlitedb.ErrNoBudget} {
		m, recs, errs := run(refused)
		var re *rowrun.RowError
		if !errors.Is(errs[0], parse.ErrBudget) || !errors.Is(errs[0], refused) || errors.As(errs[0], &re) || len(recs[0]) != 0 || len(m.notes) != 0 {
			t.Errorf("a budget refused with %v: %d records, error %v, notes %q; want a fatal error wrapping parse.ErrBudget", refused, len(recs[0]), errs[0], m.notes)
		}
	}
}

// deletedContent writes the version, three t7 and three t4 rows (deletedIndexRows), and a content row that is removed in
// the WAL; cols are the columns the row fills.
func deletedContent(t *testing.T, exec func(string, ...any), cols string) {
	t.Helper()
	deletedIndexRows(t, exec)
	exec("INSERT INTO ft41_content (" + cols + ") VALUES (1, 'p5', 'p5a0b1', 'gone', 't1')")
	exec("DELETE FROM ft41_content")
}

// TestTelegramIOSContentTableDiffers (plan 4I6d design 6.4.1, 6.5, P15, F12; Go-only, stated in the limitation item):
// over a Go-built store whose ft41_content is not the engine's (a declared type, a fifth column, WITHOUT ROWID), whose
// ft41 has an option or whose ft41 is gone (ruling T9g), every recovered content row is unmapped with the differs reason
// that names the object and the difference, while the deleted t7 rows are mapped as before.
func TestTelegramIOSContentTableDiffers(t *testing.T) {
	const t4 = "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"
	for _, c := range []struct{ name, ddl, want string }{
		{"a declared type", "CREATE TABLE ft41_content (id INTEGER PRIMARY KEY, c0, c1, c2 TEXT, c3)", `ft41_content: c2 is declared "TEXT", the pin declares no type`},
		{"a fifth column", "CREATE TABLE ft41_content (id INTEGER PRIMARY KEY, c0, c1, c2, c3, c4)", "ft41_content: columns (id, c0, c1, c2, c3, c4), the pin creates (id, c0, c1, c2, c3)"},
		{"WITHOUT ROWID", "CREATE TABLE ft41_content (id INTEGER PRIMARY KEY, c0, c1, c2, c3) WITHOUT ROWID", "ft41_content: id is not the rowid alias; WITHOUT ROWID, the pin creates a rowid table"},
		{"no ft41 beside it", "CREATE TABLE ft41_content (id INTEGER PRIMARY KEY, c0, c1, c2, c3)", "ft41: the table is absent"},
		{"an option of ft41", strings.Replace(storedFTS, "tags)", "tags, tokenize='porter')", 1), "ft41: its stored statement is not the pinned one"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, got := contentRun(t, indexStoreWith(t, append(slices.Clone(signatureDDL), t4, c.ddl), func(exec func(string, ...any)) {
				deletedContent(t, exec, "id, c0, c1, c2, c3")
			}))
			if len(got) == 0 {
				t.Fatal("no ft41_content row was delivered")
			}
			for _, g := range got {
				if reasonOf(g.err) != reasonTextDiffers+c.want || len(g.recs) != 0 {
					t.Errorf("%d records, error %v; want the row error %q", len(g.recs), g.err, reasonTextDiffers+c.want)
				}
			}
			if t7 := slices.ContainsFunc(e.facts, func(f parse.RecoveredFacts) bool { return f.Table == "t7" }); !t7 {
				t.Error("no t7 row was mapped")
			}
		})
	}
}

// TestTelegramIOSContentTableUnreadable (plan 4I6d design 6.5; Go-only, stated in the limitation item): a store whose
// ft41_content names a root page that cannot be a b-tree root maps no content row, with the could-not-be-read reason,
// while the t7 mapping of the same Mappings() still maps.
func TestTelegramIOSContentTableUnreadable(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE ft41_content (id INTEGER PRIMARY KEY, c0, c1, c2, c3)"), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	})
	files["db"] = rootToPageOne(t, files["db"], "ft41_content")
	ms := iostelegram.Parser{}.Mappings()
	c := &liveCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) { return nil, nil }}, files: files}
	mapped := 0
	for _, m := range ms {
		switch m.Table {
		case "ft41_content":
			recs, err := m.Map(c, contentRow{int64(1), "p5", "p5a0b1", "gone", "t1"})
			if want := reasonTextUnreadable + "ft41_content"; len(recs) != 0 || reasonOf(err) != want {
				t.Errorf("%d records, error %v; want the row error %q", len(recs), err, want)
			}
			mapped++
		case "t7":
			if recs, err := m.Map(c, locRow{fakeRow{table: "t7", cells: [][]byte{make([]byte, 20), {0}}}}); err != nil || len(recs) != 1 {
				t.Errorf("t7: %d records, error %v", len(recs), err)
			}
			mapped++
		}
	}
	if mapped != 2 {
		t.Errorf("%d of the t7 and ft41_content mappings found", mapped)
	}
}

// breakOverflow breaks the one overflow chain of db whose payload is a run of fill: the pointer at the end of the run in
// the b-tree page, to a page that starts with more of it, then names a page past the file.
func breakOverflow(t *testing.T, db []byte, fill byte) []byte {
	t.Helper()
	const page = 4096
	run := bytes.Repeat([]byte{fill}, 16)
	out, broken := bytes.Clone(db), 0
	for o := len(run); o+4 <= len(db); o++ {
		n := int(binary.BigEndian.Uint32(db[o:]))
		if n < 2 || n > len(db)/page || !bytes.Equal(db[o-len(run):o], run) || !bytes.HasPrefix(db[(n-1)*page+4:], run) {
			continue
		}
		binary.BigEndian.PutUint32(out[o:], 1<<31)
		broken++
	}
	if broken != 1 {
		t.Fatalf("%d overflow pointers found, want 1", broken)
	}
	return out
}

// TestTelegramIOSContentItemUnread (plan 4I6d Task 10 review, the rule that unknown is never stated as a fact; Go-only,
// stated in the limitation item): a recovered content row whose identifier lies in a broken overflow chain is unmapped as
// an identifier that could not be read, never as one that is not text.
func TestTelegramIOSContentItemUnread(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), storedFTS), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41_content VALUES (1, ?, 'p5a0b1', 'gone', 't1')", strings.Repeat("x", 9000))
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM ft41_content")
	})
	files["db"] = breakOverflow(t, files["db"], 'x')
	_, got := contentRun(t, files)
	if len(got) == 0 {
		t.Fatal("no ft41_content row was delivered")
	}
	for _, g := range got {
		if reasonOf(g.err) != reasonContentUnread || len(g.recs) != 0 {
			t.Errorf("%d records, error %v; want the row error %q", len(g.recs), g.err, reasonContentUnread)
		}
	}
}

// TestTelegramIOSContentTextIndexUnread (plan 4I6d Task 10 review; Go-only, stated in the limitation item): a store whose
// ft41 statement lies in a broken overflow chain maps no content row because the text index could not be read, never
// because it differs; the same store unbroken is as pinned.
func TestTelegramIOSContentTextIndexUnread(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID", strings.Replace(storedFTS, "tags)", "tags"+strings.Repeat(" ", 9000)+")", 1)), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("INSERT INTO ft41_content VALUES (1, 'p5', 'p5a0b1', 'gone', 't1')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM ft41_content")
	})
	broken := maps.Clone(files)
	broken["db"] = breakOverflow(t, files["db"], ' ')
	for _, c := range []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"whole", files, reasonContentT4},
		{"broken", broken, reasonTextUnreadable + "ft41: its stored statement could not be read"},
	} {
		_, got := contentRun(t, c.files)
		if len(got) == 0 {
			t.Fatalf("%s: no ft41_content row was delivered", c.name)
		}
		for _, g := range got {
			if reasonOf(g.err) != c.want {
				t.Errorf("%s: error %v, want the row error %q", c.name, g.err, c.want)
			}
		}
	}
}
