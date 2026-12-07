package fts5

// The engine oracle of the segment reader. The modernc driver is imported in test files only and
// only ever opens stores the tests write to their own temporary directory; the decoder reads the
// %_data blobs those stores hold, and the engine's fts5vocab 'instance' view is the expected
// answer.

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the oracle engine (tests only)
)

// ft41DDL is the app's table as the engine stores it (facts ddl.fts.stored, <id> = 41).
const ft41DDL = "CREATE VIRTUAL TABLE ft41 USING fts5(collectionId, itemId, contents, tags)"

var ft41Columns = map[string]int{"collectionId": 0, "itemId": 1, "contents": 2, "tags": 3}

type engineStore struct {
	t    *testing.T
	db   *sql.DB
	path string // the store file, a rollback-journal database
}

func newEngineStore(t *testing.T) *engineStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fts.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	s := &engineStore{t, db, path}
	s.exec(ft41DDL)
	return s
}

// openEngineStore opens an existing store file.
func openEngineStore(t *testing.T, path string) *engineStore {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return &engineStore{t, db, path}
}

// close closes the store, so another reader (the oracle) sees the whole file.
func (s *engineStore) close() {
	s.t.Helper()
	if err := s.db.Close(); err != nil {
		s.t.Fatal(err)
	}
}

// remove deletes an item by its itemId, the app's statement (PB/SqliteValueBox.swift:1602).
func (s *engineStore) remove(item string) {
	s.t.Helper()
	s.exec("DELETE FROM ft41 WHERE itemId=?", item)
}

// insertRow inserts one row with every column given.
func (s *engineStore) insertRow(item, contents, tags string) {
	s.t.Helper()
	s.exec("INSERT INTO ft41 (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)", "p4000002", item, contents, tags)
}

func (s *engineStore) exec(q string, args ...any) {
	s.t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		s.t.Fatalf("%s: %v", q, err)
	}
}

func (s *engineStore) insert(item, contents string) {
	s.t.Helper()
	s.exec("INSERT INTO ft41 (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)", "p4000002", item, contents, "t1")
}

// tx runs fn in one transaction, so its writes flush as one segment (facts fts5: the pending
// hash is flushed at sync).
func (s *engineStore) tx(fn func()) {
	s.t.Helper()
	s.exec("BEGIN")
	fn()
	s.exec("COMMIT")
}

// rows is every %_data row by rowid.
func (s *engineStore) rows() map[int64][]byte {
	s.t.Helper()
	r, err := s.db.Query("SELECT id, block FROM ft41_data")
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	out := map[int64][]byte{}
	for r.Next() {
		var id int64
		var b []byte
		if err := r.Scan(&id, &b); err != nil {
			s.t.Fatal(err)
		}
		out[id] = b
	}
	if err := r.Err(); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// inst is one row of the engine's instance view: a term (without the '0' byte), rowid, column
// and offset.
type inst struct {
	term     string
	rowid    int64
	col, off int
}

func sortInst(v []inst) {
	slices.SortFunc(v, func(a, b inst) int {
		return strings.Compare(fmt.Sprintf("%s\x00%020d\x00%04d\x00%010d", a.term, a.rowid, a.col, a.off),
			fmt.Sprintf("%s\x00%020d\x00%04d\x00%010d", b.term, b.rowid, b.col, b.off))
	})
}

// instance is the engine's fts5vocab 'instance' view of ft41, sorted.
func (s *engineStore) instance() []inst {
	s.t.Helper()
	s.exec("CREATE VIRTUAL TABLE IF NOT EXISTS temp.ft41_inst USING fts5vocab(main, ft41, 'instance')")
	r, err := s.db.Query("SELECT term, doc, col, offset FROM temp.ft41_inst")
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var out []inst
	for r.Next() {
		var i inst
		var col string
		if err := r.Scan(&i.term, &i.rowid, &col, &i.off); err != nil {
			s.t.Fatal(err)
		}
		c, ok := ft41Columns[col]
		if !ok {
			s.t.Fatalf("instance view column %q", col)
		}
		i.col = c
		out = append(out, i)
	}
	if err := r.Err(); err != nil {
		s.t.Fatal(err)
	}
	sortInst(out)
	return out
}

// segments is every non-empty segment the structure record lists.
func segmentsOf(t *testing.T, rows map[int64][]byte) (Structure, []Segment) {
	t.Helper()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil {
		t.Fatalf("the engine's structure record: %v", err)
	}
	var out []Segment
	for _, l := range st.Levels {
		for _, s := range l.Segments {
			if !s.Empty() {
				out = append(out, s)
			}
		}
	}
	return st, out
}

// readEngineSegment reads one segment of an engine store and flattens its positions.
func readEngineSegment(t *testing.T, rows map[int64][]byte, s Segment) ([]got, []inst) {
	t.Helper()
	g, _, err := readAll(t, s, pagesOf(rows), Opts{Columns: 4})
	if err != nil {
		t.Fatalf("segment %+v: %v", s, err)
	}
	var flat []inst
	for _, e := range g {
		for _, p := range e.Pos {
			flat = append(flat, inst{e.Term, e.Rowid, p.Col, p.Off})
		}
	}
	sortInst(flat)
	return g, flat
}

// onlySegment optimizes the store into one segment and reads it.
func onlySegment(t *testing.T, s *engineStore) ([]got, []inst) {
	t.Helper()
	s.exec("INSERT INTO ft41(ft41) VALUES('optimize')")
	rows := s.rows()
	_, segs := segmentsOf(t, rows)
	if len(segs) != 1 {
		t.Fatalf("after optimize: %d segments, want 1", len(segs))
	}
	return readEngineSegment(t, rows, segs[0])
}

func diffInst(t *testing.T, name string, got, want []inst) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	n := min(len(got), len(want))
	for i := range n {
		if got[i] != want[i] {
			t.Fatalf("%s: %d decoded positions, %d engine rows; first difference at %d: decoded %+v, engine %+v", name, len(got), len(want), i, got[i], want[i])
		}
	}
	t.Fatalf("%s: %d decoded positions, %d engine rows", name, len(got), len(want))
}

// Plan Review Focus 2 (facts fts5.poslist.split): a 3,000-token message whose poslist spans many
// leaves is one entry with every position, equal to the engine's instance rows.
func TestFTS5PoslistSplitAcrossLeaves(t *testing.T) {
	s := newEngineStore(t)
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('pgsz', 64)")
	s.insert("p4000002a0b1", strings.TrimSpace(strings.Repeat("w ", 3000)))
	rows := s.rows()
	_, segs := segmentsOf(t, rows)
	if len(segs) != 1 || segs[0].Last-segs[0].First < 10 {
		t.Fatalf("segments %+v: want one segment of many leaves", segs)
	}
	g, flat := readEngineSegment(t, rows, segs[0])
	var w *got
	for i := range g {
		if k, seg, _, _ := ClassifyRowid(g[i].Leaf); k != KindLeaf || seg != segs[0].ID {
			t.Fatalf("entry %+v: its leaf is not a leaf of segment %d", g[i], segs[0].ID)
		}
		if g[i].Term == "w" {
			if w != nil {
				t.Fatal("two entries for the term w")
			}
			w = &g[i]
		}
	}
	if w == nil || len(w.Pos) != 3000 || w.Rowid != 1 {
		t.Fatalf("the entry of w: %+v", w)
	}
	for i, p := range w.Pos {
		if p != (Pos{2, i}) {
			t.Fatalf("position %d of w: %+v", i, p)
		}
	}
	want := s.instance()
	diffInst(t, "3,000-token message", flat, want)
}

// Design 6.1 and P13: every entry ReadSegment returns for one engine-built segment equals the
// engine's instance view (a fresh table, the delete of probe P2, a doclist-index doclist); delete
// markers are entries with Delete and no position.
func TestFTS5SegmentsMatchEngine(t *testing.T) {
	t.Run("fresh table", func(t *testing.T) {
		s := newEngineStore(t)
		s.tx(func() {
			s.insert("p4000002a0b1", "alpha bravo charlie")
			s.insert("p4000002a0b2", "delta echo uniquefoxtrot echo")
			s.insert("p4000002a0b3", "golf hotel alpha")
		})
		rows := s.rows()
		_, segs := segmentsOf(t, rows)
		if len(segs) != 1 {
			t.Fatalf("one transaction: %d segments", len(segs))
		}
		g, flat := readEngineSegment(t, rows, segs[0])
		for _, e := range g {
			if e.Delete {
				t.Fatalf("a delete flag in a fresh table: %+v", e)
			}
		}
		diffInst(t, "fresh table", flat, s.instance())
	})

	t.Run("the delete of probe P2", func(t *testing.T) {
		s := newEngineStore(t)
		s.tx(func() {
			s.insert("p5a0b1", "hello world")
			s.insert("p5a0b2", "other words")
		})
		before := s.instance()
		s.exec("DELETE FROM ft41 WHERE itemId=?", "p5a0b1")
		rows := s.rows()
		st, segs := segmentsOf(t, rows)
		if len(st.Levels) != 1 || len(segs) != 2 {
			t.Fatalf("structure %+v: want one level of two segments", st)
		}
		// the older segment still holds the deleted row's words with their positions
		_, flat := readEngineSegment(t, rows, segs[0])
		diffInst(t, "the older segment", flat, before)
		// the newer one holds one delete marker per term of rowid 1, no position
		g, _ := readEngineSegment(t, rows, segs[1])
		var terms []string
		for _, e := range g {
			if !e.Delete || len(e.Pos) != 0 || e.Rowid != 1 {
				t.Fatalf("newer segment entry %+v: want a delete marker of rowid 1", e)
			}
			terms = append(terms, e.Term)
		}
		if want := []string{"hello", "p4000002", "p5a0b1", "t1", "world"}; !slices.Equal(terms, want) {
			t.Fatalf("marker terms %q, want %q", terms, want)
		}
		_, flat = onlySegment(t, s)
		diffInst(t, "after optimize", flat, s.instance())
	})

	t.Run("a doclist-index doclist", func(t *testing.T) {
		s := newEngineStore(t)
		s.exec("INSERT INTO ft41(ft41, rank) VALUES('pgsz', 64)")
		s.exec("INSERT INTO ft41(ft41, rank) VALUES('automerge', 0)")
		for k := range 40 {
			s.insert(fmt.Sprintf("p4000002a0b%d", 10+k), strings.Repeat("common ", 20)+fmt.Sprintf("word%d", k))
		}
		g, flat := onlySegment(t, s)
		dlidx := 0
		for id := range s.rows() {
			if k, _, _, _ := ClassifyRowid(id); k == KindDlidx {
				dlidx++
			}
		}
		if dlidx == 0 {
			t.Fatal("the store holds no doclist-index row")
		}
		if len(g) == 0 {
			t.Fatal("no entries")
		}
		diffInst(t, "dlidx store", flat, s.instance())
	})
}

// Design 6.1: the structure record of an engine store names exactly the leaf rows the table
// holds.
func TestFTS5StructureNamesTheEngineLeaves(t *testing.T) {
	s := newEngineStore(t)
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('pgsz', 64)")
	for k := range 6 {
		s.insert(fmt.Sprintf("p4000002a0b%d", k), strings.Repeat(fmt.Sprintf("word%d ", k), 30))
	}
	rows := s.rows()
	_, segs := segmentsOf(t, rows)
	listed := map[int64]bool{}
	for _, sg := range segs {
		for pg := sg.First; pg <= sg.Last; pg++ {
			if _, ok := rows[LeafRowid(sg.ID, pg)]; !ok {
				t.Fatalf("segment %+v page %d is not in ft41_data", sg, pg)
			}
			listed[LeafRowid(sg.ID, pg)] = true
		}
		if _, _, err := readAll(t, sg, pagesOf(rows), Opts{}); err != nil {
			t.Fatalf("segment %+v: %v", sg, err)
		}
	}
	for id := range rows {
		if k, _, _, _ := ClassifyRowid(id); k == KindLeaf && !listed[id] {
			t.Fatalf("leaf row %d is in no listed segment", id)
		}
	}
}
