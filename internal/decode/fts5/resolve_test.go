package fts5

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// ---- engine helpers -------------------------------------------------------------------------

// maxTestRowid bounds the rowids the engine tests ask CurrentEntries for: every test store holds
// fewer rows.
const maxTestRowid = 200

func rowidsUpTo(n int64) []int64 {
	out := make([]int64, 0, n)
	for id := int64(1); id <= n; id++ {
		out = append(out, id)
	}
	return out
}

// resolveRows resolves the structure of rows with a fresh budget, checks that the result holds
// exactly its charge, releases it and checks that nothing stays charged.
func resolveRows(t *testing.T, rows map[int64][]byte) Result {
	t.Helper()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil {
		t.Fatalf("structure: %v", err)
	}
	b := &testBudget{}
	res, err := Resolve(context.Background(), st, pagesOf(rows), Opts{Columns: 4, Budget: b})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if b.used != res.Charged() {
		t.Fatalf("the budget holds %d after Resolve, the result %d", b.used, res.Charged())
	}
	res.Release(b)
	if b.used != 0 || res.Charged() != 0 {
		t.Fatalf("after Release the budget holds %d, the result %d", b.used, res.Charged())
	}
	return res
}

// currentOf is every position of the current entries of rowids 1..maxTestRowid, by
// CurrentEntries, flattened and sorted as the engine's instance view.
func currentOf(t *testing.T, rows map[int64][]byte) []inst {
	t.Helper()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil {
		t.Fatalf("structure: %v", err)
	}
	b := &testBudget{}
	ids := rowidsUpTo(maxTestRowid)
	m, err := CurrentEntries(context.Background(), st, pagesOf(rows), ids, Opts{Columns: 4, Budget: b})
	if err != nil {
		t.Fatalf("CurrentEntries: %v", err)
	}
	if len(m) != len(ids) {
		t.Fatalf("CurrentEntries: %d rowids, %d asked for", len(m), len(ids))
	}
	var flat []inst
	for id, es := range m {
		for i, e := range es {
			if e.Rowid != id || len(e.Pos) == 0 || i > 0 && bytes.Compare(es[i-1].Term, e.Term) >= 0 {
				t.Fatalf("CurrentEntries rowid %d entry %d: %+v (want the rowid, positions, term order)", id, i, copyEntry(e))
			}
			for _, p := range e.Pos {
				flat = append(flat, inst{string(e.Term), e.Rowid, p.Col, p.Off})
			}
		}
	}
	if b.used == 0 && len(flat) > 0 {
		t.Fatal("CurrentEntries charged nothing for its entries")
	}
	ReleaseEntries(b, m)
	if b.used != 0 {
		t.Fatalf("after ReleaseEntries the budget holds %d", b.used)
	}
	sortInst(flat)
	return flat
}

// checkAgainstEngine compares the current set and Result.Current with the engine's instance view
// and returns the resolution.
func checkAgainstEngine(t *testing.T, name string, s *engineStore) Result {
	t.Helper()
	rows := s.rows()
	want := s.instance()
	diffInst(t, name, currentOf(t, rows), want)
	res := resolveRows(t, rows)
	// every term with a superseded column-1 entry, with the engine's column-1 rowids of it
	terms := map[string][]int64{}
	for _, v := range res.Residue {
		for _, e := range v.Entries {
			if hasColumn(e.Pos, 1) {
				terms[string(e.Term)] = []int64{}
			}
		}
	}
	for _, i := range want {
		if ids, ok := terms[i.term]; ok && i.col == 1 && !slices.Contains(ids, i.rowid) {
			terms[i.term] = append(ids, i.rowid)
		}
	}
	if !reflect.DeepEqual(res.Current, terms) {
		t.Fatalf("%s: Current %v, from the engine %v", name, res.Current, terms)
	}
	return res
}

func residueRowids(res Result) []int64 {
	var out []int64
	for _, v := range res.Residue {
		out = append(out, v.Rowid)
	}
	return out
}

// Design 6.2, plan Task 6: the current set (term, rowid, column, offset) of CurrentEntries equals
// the engine's fts5vocab instance view after the design's P2 and P4 sequences, a tag change, an
// edit, a reused rowid, a crisismerge and an annihilating merge; Result.Current names the
// engine's column-1 rowids; the residue is present before the merge and gone after it.
func TestFTS5CurrentMatchesEngine(t *testing.T) {
	cases := []struct {
		name    string
		steps   func(s *engineStore)
		residue []int64 // the rowids of the residue versions before the merge, one per version
		after   func(t *testing.T, s *engineStore)
	}{
		{"P2: two rows, one deleted", func(s *engineStore) {
			s.insert("p5a0b1", "hello world")
			s.insert("p5a0b2", "other words")
			s.remove("p5a0b1")
		}, []int64{1}, nil},
		{"P4: five rows, one deleted, nine more", func(s *engineStore) {
			for k := 1; k <= 5; k++ {
				s.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
			}
			s.remove("p4000002a0b2")
			for k := 6; k <= 14; k++ {
				s.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
			}
		}, []int64{2}, nil},
		{"a tag change", func(s *engineStore) {
			s.insertRow("p4000002a0b1", "alpha bravo", "t1")
			s.remove("p4000002a0b1")
			s.insertRow("p4000002a0b1", "alpha bravo", "t1 t2")
		}, []int64{1}, nil},
		// the only row is removed and re-added each time, so the engine reuses rowid 1: two
		// versions of rowid 1, one per segment, never merged (plan Review Focus 3)
		{"an edit, then another", func(s *engineStore) {
			s.insert("p4000002a0b1", "first text")
			s.remove("p4000002a0b1")
			s.insert("p4000002a0b1", "second text")
			s.remove("p4000002a0b1")
			s.insert("p4000002a0b1", "third text")
		}, []int64{1, 1}, nil},
		{"a reused rowid", func(s *engineStore) {
			s.insert("p4000002a0b1", "one")
			s.insert("p4000002a0b2", "two")
			s.insert("p4000002a0b3", "three removed")
			s.remove("p4000002a0b3")
			s.insert("p4000002a0b4", "four reuses")
		}, []int64{3}, nil},
		// a delete and a reinsert of the same rowid in one transaction: the pending hash writes
		// one entry per term with the delete flag and the new positions, which is current (its
		// positions are live)
		{"a delete and reinsert of one rowid in one transaction", func(s *engineStore) {
			s.insertRow("p4000002a0b1", "alpha bravo", "t1")
			s.tx(func() {
				s.remove("p4000002a0b1")
				s.exec("INSERT INTO ft41 (rowid, collectionId, itemId, contents, tags) VALUES(1, 'p4000002', 'p4000002a0b1', 'alpha charlie', 't1')")
			})
		}, []int64{1}, func(t *testing.T, s *engineStore) {
			rows := s.rows()
			st, err := ParseStructure(rows[RowidStructure])
			if err != nil {
				t.Fatal(err)
			}
			b := &testBudget{}
			m, err := CurrentEntries(context.Background(), st, pagesOf(rows), []int64{1}, Opts{Columns: 4, Budget: b})
			if err != nil {
				t.Fatal(err)
			}
			flagged := 0
			for _, e := range m[1] {
				if e.Delete && len(e.Pos) > 0 {
					flagged++
				}
			}
			if flagged == 0 {
				t.Fatalf("no current entry of rowid 1 carries the delete flag and positions: %+v", m[1])
			}
			ReleaseEntries(b, m)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newEngineStore(t)
			c.steps(s)
			res := checkAgainstEngine(t, "before the merge", s)
			got := residueRowids(res)
			for _, id := range c.residue {
				i := slices.Index(got, id)
				if i < 0 {
					t.Fatalf("before the merge: residue rowids %v, want %v among them", residueRowids(res), c.residue)
				}
				got = slices.Delete(got, i, i+1)
			}
			if len(got) != 0 {
				t.Fatalf("before the merge: residue rowids %v, want exactly %v", residueRowids(res), c.residue)
			}
			if c.after != nil {
				c.after(t, s)
			}
			s.exec("INSERT INTO ft41(ft41) VALUES('optimize')")
			res = checkAgainstEngine(t, "after optimize", s)
			if len(res.Residue) != 0 || res.MarkerOnly != 0 {
				t.Fatalf("after the annihilating merge: residue %+v, %d marker-only groups", res.Residue, res.MarkerOnly)
			}
		})
	}

	// P4 past the crisismerge: at 16 level-0 segments the level is merged into the oldest level
	// and the deleted row's words and markers are gone
	t.Run("P4: a crisismerge", func(t *testing.T) {
		s := newEngineStore(t)
		for k := 1; k <= 5; k++ {
			s.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
		}
		s.remove("p4000002a0b2")
		for k := 6; k <= 9; k++ {
			s.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
		}
		res := checkAgainstEngine(t, "N=4", s)
		if !slices.Contains(residueRowids(res), 2) {
			t.Fatalf("N=4: residue rowids %v, want 2", residueRowids(res))
		}
		for k := 10; k <= 30; k++ {
			s.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
		}
		res = checkAgainstEngine(t, "N=25", s)
		if slices.Contains(residueRowids(res), 2) {
			t.Fatalf("N=25: the deleted rowid 2 is still residue after the crisismerge")
		}
	})
}

// Plan Review Focus 1, P13: a store stopped mid-merge with ('merge', 1) lists a segment 0,0; it
// reads nothing, every other segment resolves and the current set equals the engine's.
func TestFTS5EmptySegmentMidMerge(t *testing.T) {
	s := newEngineStore(t)
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('pgsz', 64)")
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('automerge', 0)")
	for k := range 40 {
		s.insert(fmt.Sprintf("p4000002a0b%d", 10+k), strings.Repeat("common ", 20)+fmt.Sprintf("word%d", k))
	}
	// a row of terms that sort first: the merge moves all of it, and trims its segment to 0,0
	s.exec("INSERT INTO ft41 (collectionId, itemId, contents, tags) VALUES('a1', 'a2', 'a3', 'a4')")
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('merge', 1)")
	rows := s.rows()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil {
		t.Fatal(err)
	}
	merging, empty := false, false
	for _, l := range st.Levels {
		merging = merging || l.Merge > 0
		for _, sg := range l.Segments {
			empty = empty || sg.Empty()
		}
	}
	if !merging || !empty {
		t.Fatalf("structure %+v: want a merge in progress and a segment listed 0,0", st)
	}
	checkAgainstEngine(t, "mid-merge", s)
}

// ---- the oracle ----------------------------------------------------------------------------

// pythonCommand finds a Python 3.8+ interpreter (python3, python or py -3), as archtest's test
// does (a per-package copy).
func pythonCommand() ([]string, bool) {
	for _, c := range [][]string{{"python3"}, {"python"}, {"py", "-3"}} {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		args := append(append([]string(nil), c[1:]...), "-I", "-c", "import sys; sys.exit(0 if sys.version_info >= (3, 8) else 1)")
		if exec.Command(path, args...).Run() == nil { //nolint:gosec // path comes from LookPath
			return append([]string{path}, c[1:]...), true
		}
	}
	return nil, false
}

// oracleNoFTS5Exit is the oracle's --self-test exit when the host's sqlite3 has no FTS5 (ruling
// T4b): the one outcome that skips.
const oracleNoFTS5Exit = 3

// runOracle runs tools/fixtures/fts5_oracle.py with args, its temporary files under tmp.
func runOracle(t *testing.T, py []string, tmp string, args ...string) ([]byte, error) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "tools", "fixtures", "fts5_oracle.py"))
	if err != nil {
		t.Fatal(err)
	}
	full := append(append(append([]string(nil), py[1:]...), "-I", "-B", script), args...)
	cmd := exec.Command(py[0], full...) //nolint:gosec // py comes from LookPath; the script is this repository's own
	cmd.Env = append(os.Environ(), "TMP="+tmp, "TEMP="+tmp, "TMPDIR="+tmp)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("%w\nstdout: %s\nstderr: %s", err, out.Bytes(), errOut.Bytes())
	}
	return out.Bytes(), nil
}

// oracleEntry and oracleVersion are the oracle's --resolve JSON residue (keys as it prints them).
type oracleEntry struct {
	Term   string   `json:"term"`
	Delete bool     `json:"delete"`
	Pos    [][2]int `json:"pos"`
	Leaf   int64    `json:"leaf"`
	Offset int      `json:"offset"`
}

type oracleVersion struct {
	Segment uint32        `json:"segment"`
	Level   int           `json:"level"`
	AgeRank int           `json:"age_rank"`
	Rowid   int64         `json:"rowid"`
	Entries []oracleEntry `json:"entries"`
}

type oracleResult struct {
	State      string          `json:"state"`
	Error      string          `json:"error"`
	Current    [][4]any        `json:"current"`
	Residue    []oracleVersion `json:"residue"`
	MarkerOnly int             `json:"marker_only"`
}

// asOracle writes a resolution in the oracle's form: terms hex with the '0' byte.
func asOracle(res Result) []oracleVersion {
	out := []oracleVersion{}
	for _, v := range res.Residue {
		ov := oracleVersion{v.Segment, v.Level, v.AgeRank, v.Rowid, []oracleEntry{}}
		for _, e := range v.Entries {
			oe := oracleEntry{hex.EncodeToString(append([]byte("0"), e.Term...)), e.Delete, [][2]int{}, e.Leaf, e.Offset}
			for _, p := range e.Pos {
				oe.Pos = append(oe.Pos, [2]int{p.Col, p.Off})
			}
			ov.Entries = append(ov.Entries, oe)
		}
		out = append(out, ov)
	}
	return out
}

// oracleCurrent is the oracle's current set as instance rows.
func oracleCurrent(t *testing.T, o oracleResult) []inst {
	t.Helper()
	var out []inst
	for _, c := range o.Current {
		term, err := hex.DecodeString(c[0].(string))
		if err != nil || len(term) == 0 || term[0] != '0' {
			t.Fatalf("oracle current term %v", c[0])
		}
		out = append(out, inst{string(term[1:]), int64(c[1].(float64)), int(c[2].(float64)), int(c[3].(float64))})
	}
	sortInst(out)
	return out
}

// Design 6.2, plan F6: over every store of the oracle's self-test and the design's P2 and P4
// stores, Resolve's residue (segment, level, age rank, rowid, entries) and MarkerOnly equal the
// oracle's --resolve JSON, and so do the current set and Result.Current. Skipped without Python
// 3 and when the oracle reports the host's sqlite3 has no FTS5.
func TestFTS5ResidueMatchesOracle(t *testing.T) {
	py, ok := pythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	tmp := t.TempDir()
	dir := filepath.Join(t.TempDir(), "stores")
	if out, err := runOracle(t, py, tmp, "--self-test", "--keep-stores", dir); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == oracleNoFTS5Exit {
			t.Skipf("--self-test: %s", bytes.TrimSpace(out))
		}
		t.Fatalf("--self-test: %v", err)
	}
	stores, err := filepath.Glob(filepath.Join(dir, "*.db"))
	if err != nil || len(stores) != 7 {
		t.Fatalf("--keep-stores left %v (%v), want the seven self-test stores", stores, err)
	}

	// the design's P2 (two rows, one deleted) and P4 (five rows, one deleted, nine more) stores
	p2 := newEngineStore(t)
	p2.insert("p5a0b1", "hello world")
	p2.insert("p5a0b2", "other words")
	p2.remove("p5a0b1")
	p2.close()
	p4 := newEngineStore(t)
	for k := 1; k <= 5; k++ {
		p4.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
	}
	p4.remove("p4000002a0b2")
	for k := 6; k <= 14; k++ {
		p4.insert(fmt.Sprintf("p4000002a0b%d", k), fmt.Sprintf("common word%d", k))
	}
	p4.close()
	stores = append(stores, p2.path, p4.path)

	sawResidue, sawMarkers := false, false
	for _, path := range stores {
		name := filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
		raw, err := runOracle(t, py, tmp, "--resolve", path)
		if err != nil {
			t.Fatalf("%s: --resolve: %v", name, err)
		}
		var o oracleResult
		if err := json.Unmarshal(raw, &o); err != nil || o.State != "read" {
			t.Fatalf("%s: --resolve: %v, state %q %s", name, err, o.State, o.Error)
		}
		rows := storeRows(t, path)
		res := resolveRows(t, rows)
		if got := asOracle(res); !reflect.DeepEqual(got, append([]oracleVersion{}, o.Residue...)) {
			t.Errorf("%s: residue differs from the oracle's\n got %+v\nwant %+v", name, got, o.Residue)
		}
		if res.MarkerOnly != o.MarkerOnly {
			t.Errorf("%s: %d marker-only groups, the oracle %d", name, res.MarkerOnly, o.MarkerOnly)
		}
		want := oracleCurrent(t, o)
		diffInst(t, name+" current", currentOf(t, rows), want)
		// Result.Current: every term with a superseded column-1 entry, its column-1 current rowids
		terms := map[string][]int64{}
		for _, v := range o.Residue {
			for _, e := range v.Entries {
				for _, p := range e.Pos {
					if p[0] == 1 {
						b, _ := hex.DecodeString(e.Term)
						terms[string(b[1:])] = []int64{}
					}
				}
			}
		}
		for _, i := range want {
			if ids, ok := terms[i.term]; ok && i.col == 1 && !slices.Contains(ids, i.rowid) {
				terms[i.term] = append(ids, i.rowid)
			}
		}
		if !reflect.DeepEqual(res.Current, terms) {
			t.Errorf("%s: Current %v, from the oracle %v", name, res.Current, terms)
		}
		sawResidue = sawResidue || len(o.Residue) > 0
		sawMarkers = sawMarkers || o.MarkerOnly > 0
	}
	if !sawResidue || !sawMarkers {
		t.Fatalf("no store with residue (%v) or marker-only groups (%v): the comparison is empty", sawResidue, sawMarkers)
	}
}

// storeRows reads the %_data rows of a store file through the engine.
func storeRows(t *testing.T, path string) map[int64][]byte {
	t.Helper()
	s := openEngineStore(t, path)
	defer s.close()
	return s.rows()
}

// ---- all or nothing, limits ----------------------------------------------------------------

// cancelPages cancels its context at the n-th leaf lookup.
type cancelPages struct {
	p      Pages
	n      int
	cancel context.CancelFunc
}

func (c *cancelPages) Leaf(ctx context.Context, rowid int64) ([]byte, bool, error) {
	c.n--
	if c.n == 0 {
		c.cancel()
	}
	return c.p.Leaf(ctx, rowid)
}

// residueStore is an engine store whose oldest segment spans several leaves and holds the words
// of a deleted row (pgsz 64).
func residueStore(t *testing.T) (Structure, map[int64][]byte, Segment) {
	t.Helper()
	s := newEngineStore(t)
	s.exec("INSERT INTO ft41(ft41, rank) VALUES('pgsz', 64)")
	s.tx(func() {
		for k := range 6 {
			s.insert(fmt.Sprintf("p4000002a0b%d", k), strings.Repeat(fmt.Sprintf("word%d ", k), 12))
		}
	})
	s.remove("p4000002a0b1")
	rows := s.rows()
	st, err := ParseStructure(rows[RowidStructure])
	if err != nil || len(st.Levels) != 1 || len(st.Levels[0].Segments) != 2 {
		t.Fatalf("structure %+v (%v): want one level of two segments", st, err)
	}
	oldest := st.Levels[0].Segments[0]
	if oldest.Last-oldest.First < 2 {
		t.Fatalf("the oldest segment %+v spans fewer than three leaves", oldest)
	}
	if res := resolveRows(t, rows); len(res.Residue) == 0 {
		t.Fatal("the store has no residue")
	}
	return st, rows, oldest
}

// Design 6.2: any error leaves the whole result undecided: a missing leaf in the oldest segment,
// a context cancelled mid-merge and a panicking page source give an error and the zero Result,
// with every charge freed.
func TestFTS5ResolveAllOrNothing(t *testing.T) {
	st, rows, oldest := residueStore(t)
	o := func(b *testBudget) Opts { return Opts{Columns: 4, Budget: b} }

	missing := map[int64][]byte{}
	for k, v := range rows {
		missing[k] = v
	}
	delete(missing, LeafRowid(oldest.ID, oldest.Last))
	b := &testBudget{}
	res, err := Resolve(context.Background(), st, pagesOf(missing), o(b))
	var fe *Error
	if !errors.As(err, &fe) || !errors.Is(err, ErrPage) || fe.Rowid != LeafRowid(oldest.ID, oldest.Last) {
		t.Errorf("a missing last leaf of the oldest segment: %v, want ErrPage at its rowid", err)
	}
	if !reflect.DeepEqual(res, Result{}) || b.used != 0 {
		t.Errorf("a missing leaf: result %+v, %d bytes charged; want the zero Result and none", res, b.used)
	}
	if m, err := CurrentEntries(context.Background(), st, pagesOf(missing), []int64{1, 2}, o(b)); !errors.Is(err, ErrPage) || m != nil || b.used != 0 {
		t.Errorf("CurrentEntries with a missing leaf: %v, %v, %d bytes charged", m, err, b.used)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cp := &cancelPages{p: pagesOf(rows), n: 3, cancel: cancel}
	res, err = Resolve(ctx, st, cp, o(b))
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(res, Result{}) || b.used != 0 {
		t.Errorf("cancelled mid-merge: %v, result %+v, %d bytes charged; want context.Canceled and the zero Result", err, res, b.used)
	}
	if cp.n > 0 {
		t.Errorf("the context was never cancelled (%d lookups left)", cp.n)
	}

	res, err = Resolve(context.Background(), st, panicPages{}, o(b))
	if !errors.Is(err, ErrInternal) || !reflect.DeepEqual(res, Result{}) || b.used != 0 {
		t.Errorf("a panicking page source: %v, result %+v, %d bytes charged", err, res, b.used)
	}

	// a context cancelled at the last lookup before the merge starts
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	res, err = Resolve(ctx, handSt, &cancelPages{p: pagesOf(handRows), n: 2, cancel: cancel}, o(b))
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(res, Result{}) || b.used != 0 {
		t.Errorf("cancelled before the merge: %v, result %+v, %d bytes charged", err, res, b.used)
	}

	// a refused budget at any point is ErrNoBudget and the zero Result (every charge of the hand
	// vectors in turn, and a sample of the engine store's)
	refused := func(name string, limit int64, err error, zero bool, used int64) bool {
		t.Helper()
		if err == nil {
			return false
		}
		if !errors.Is(err, ErrNoBudget) || !zero || used != 0 {
			t.Fatalf("%s, budget %d: %v, zero result %v, %d bytes charged", name, limit, err, zero, used)
		}
		return true
	}
	n := 0
	for limit := int64(1); limit < 3000; limit++ {
		rb := &testBudget{limit: limit}
		res, err := Resolve(context.Background(), handSt, pagesOf(handRows), o(rb))
		if refused("Resolve", limit, err, reflect.DeepEqual(res, Result{}), rb.used) {
			n++
		}
		res.Release(rb)
		m, err := CurrentEntries(context.Background(), Structure{Levels: []Level{{Segments: []Segment{{1, 1, 1}}}}}, pagesOf(handRows), []int64{2, 3, 3}, o(rb))
		refused("CurrentEntries", limit, err, m == nil, rb.used)
		ReleaseEntries(rb, m)
	}
	if n == 0 {
		t.Fatal("no budget limit refused the hand vectors")
	}
	for limit := int64(1); limit < 4000; limit += 97 {
		rb := &testBudget{limit: limit}
		res, err := Resolve(context.Background(), st, pagesOf(rows), o(rb))
		refused("the engine store", limit, err, reflect.DeepEqual(res, Result{}), rb.used)
	}
}

// hand vectors of a resolution: segment 1 is `one` (ab: rowid 3 positions, rowid 5 a marker; ac:
// rowid 2 in column 1); segment 2, newer in the same level, holds markers of (ab, 3) and (ac, 2).
var (
	markers  = page(0, cat(hx("03"), []byte("0ab"), hx("03 01"), hx("02 01"), []byte("c"), hx("02 01")), 4, 10)
	handSt   = Structure{Levels: []Level{{Segments: []Segment{{1, 1, 1}, {2, 1, 1}}}}}
	handRows = map[int64][]byte{leaf(1, 1): one, leaf(2, 1): markers}
)

// Design 6.1 limits, plan F5: the residue entry limit is ErrLimit (a cap, not hostile input), the
// step limit ErrSteps, a limit above its constant and a structure ParseStructure never returns
// ErrInternal; each with the zero Result.
func TestFTS5ResolveLimits(t *testing.T) {
	ctx := context.Background()
	b := &testBudget{}
	res, err := Resolve(ctx, handSt, pagesOf(handRows), Opts{Columns: 4, Budget: b, EntryLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []Version{
		{Segment: 1, Level: 0, AgeRank: 1, Rowid: 2, Entries: []Entry{{Term: []byte("ac"), Rowid: 2, Pos: []Pos{{1, 0}}, Leaf: leaf(1, 1), Offset: 20}}},
		{Segment: 1, Level: 0, AgeRank: 1, Rowid: 3, Entries: []Entry{{Term: []byte("ab"), Rowid: 3, Pos: []Pos{{0, 0}, {2, 1}, {2, 4}}, Leaf: leaf(1, 1), Offset: 8}}},
	}
	if !reflect.DeepEqual(res.Residue, want) || res.MarkerOnly != 0 || !reflect.DeepEqual(res.Current, map[string][]int64{"ac": {}}) || res.Steps != 15 {
		t.Fatalf("the hand vectors: %+v\nwant residue %+v, no marker-only group, Current {ac: []}, 15 steps", res, want)
	}
	res.Release(b)

	cases := []struct {
		name string
		st   Structure
		o    Opts
		err  error
	}{
		{"entry limit 1 with two residue entries", handSt, Opts{EntryLimit: 1}, ErrLimit},
		{"step limit 10", handSt, Opts{StepLimit: 10}, ErrSteps},
		{"an entry limit above MaxResidueEntries", handSt, Opts{EntryLimit: MaxResidueEntries + 1}, ErrInternal},
		{"a step limit above MaxSteps", handSt, Opts{StepLimit: MaxSteps + 1}, ErrInternal},
		{"a segment listed twice", Structure{Levels: []Level{{Segments: []Segment{{1, 1, 1}, {1, 1, 1}}}}}, Opts{}, ErrInternal},
		{"segment id 0", Structure{Levels: []Level{{Segments: []Segment{{0, 1, 1}}}}}, Opts{}, ErrInternal},
		{"more than MaxSegments segments", Structure{Levels: []Level{{Segments: make([]Segment, MaxSegments+1)}}}, Opts{}, ErrInternal},
		{"more than MaxLevels levels", Structure{Levels: make([]Level, MaxLevels+1)}, Opts{}, ErrInternal},
	}
	for _, c := range cases {
		c.o.Columns, c.o.Budget = 4, b
		res, err := Resolve(ctx, c.st, pagesOf(handRows), c.o)
		var fe *Error
		if !errors.As(err, &fe) || !errors.Is(err, c.err) || !reflect.DeepEqual(res, Result{}) {
			t.Errorf("Resolve, %s: %v, %+v; want an *Error wrapping %v and the zero Result", c.name, err, res, c.err)
		}
		if c.err != ErrLimit { //nolint:errorlint // a sentinel compared by identity
			m, err := CurrentEntries(ctx, c.st, pagesOf(handRows), []int64{2, 3}, c.o)
			if !errors.Is(err, c.err) || m != nil {
				t.Errorf("CurrentEntries, %s: %v, %v; want %v", c.name, err, m, c.err)
			}
		}
	}
	// ruling T6a: delete markers count toward the entry limit, so marker-only groups past it are
	// the cap (ErrLimit), never only the budget: with segment 1 (`one`) newer than the marker
	// page, the markers of (ab, 3) and (ac, 2) are two superseded marker-only groups
	markerSt := Structure{Levels: []Level{{Segments: []Segment{{2, 1, 1}, {1, 1, 1}}}}}
	res, err = Resolve(ctx, markerSt, pagesOf(handRows), Opts{Columns: 4, Budget: b, EntryLimit: 2})
	if err != nil || res.MarkerOnly != 2 || len(res.Residue) != 0 {
		t.Fatalf("two marker-only groups, entry limit 2: %v, %+v", err, res)
	}
	res.Release(b)
	res, err = Resolve(ctx, markerSt, pagesOf(handRows), Opts{Columns: 4, Budget: b, EntryLimit: 1})
	if !errors.Is(err, ErrLimit) || errors.Is(err, ErrNoBudget) || !reflect.DeepEqual(res, Result{}) {
		t.Errorf("two marker-only groups, entry limit 1: %v, %+v; want ErrLimit and the zero Result", err, res)
	}
	if res, err := Resolve(ctx, handSt, nil, Opts{Columns: 4, Budget: b}); !errors.Is(err, ErrInternal) || !reflect.DeepEqual(res, Result{}) {
		t.Errorf("no page source: %v, %+v; want ErrInternal", err, res)
	}
	// CurrentEntries keeps at most EntryLimit entries: over segment 1 alone, rowids 2 and 3 have
	// two live entries
	m, err := CurrentEntries(ctx, Structure{Levels: []Level{{Segments: []Segment{{1, 1, 1}}}}}, pagesOf(handRows), []int64{2, 3}, Opts{Columns: 4, Budget: b, EntryLimit: 1})
	if !errors.Is(err, ErrLimit) || m != nil {
		t.Errorf("CurrentEntries over two live entries with entry limit 1: %v, %v", m, err)
	}
	if b.used != 0 {
		t.Errorf("%d bytes charged after the limit cases", b.used)
	}
}
