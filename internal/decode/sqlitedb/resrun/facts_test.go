package resrun_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/sqlitefile/sqlitetest"
)

// Plan 4I6d preflight F11, P4: Locator restates sqlitedb.Row.Locator (frozen, in every SQLite parser's hash). Its
// sqlite:table=…;rowid=… prefix and ;wal_frame= suffix are pinned to Row.Locator of real rows, in the database file
// and in a WAL frame, for table names that need percent-encoding.
func TestResidueLocatorIsTheRowLocator(t *testing.T) {
	names := []string{"d", "a;b", "p%q", "café", "s p=c\"e"}
	b := sqlitetest.New(sqlitetest.Options{PageSize: 512})
	var tables []*sqlitetest.Table
	for _, n := range names {
		q := `"` + strings.ReplaceAll(n, `"`, `""`) + `"`
		tb := b.CreateTable(n, "CREATE TABLE "+q+"(id INTEGER PRIMARY KEY, block BLOB)")
		tb.Insert(3, nil, blob(8, 3))
		tables = append(tables, tb)
	}
	db := b.Bytes()
	snap := b.Snapshot()
	w := b.NewWAL(false, 0x61, 0x62, 0)
	for _, tb := range tables {
		tb.Insert(5, nil, blob(8, 5))
	}
	b.CommitTo(w, snap)
	wal := w.Bytes()
	for _, n := range names {
		r3 := liveRow(t, db, nil, n, 3)
		r5 := liveRow(t, db, wal, n, 5)
		for _, r := range []struct {
			rowid int64
			loc   func() (string, bool)
			role  parse.FileRole
			frame uint32
		}{
			{3, r3.Locator, parse.RoleDB, r3.Loc().Frame},
			{5, r5.Locator, parse.RoleWAL, r5.Loc().Frame},
		} {
			rowLoc, ok := r.loc()
			if !ok {
				t.Fatalf("%q rowid %d has no locator", n, r.rowid)
			}
			want := strings.Replace(rowLoc, ";rowid="+strconv.FormatInt(r.rowid, 10), ";rowid="+strconv.FormatInt(r.rowid, 10)+";blob_offset=17", 1)
			if r.role == parse.RoleWAL && !strings.HasSuffix(rowLoc, ";wal_frame="+strconv.FormatUint(uint64(r.frame), 10)) {
				t.Fatalf("%q rowid %d: the row is not in WAL frame %d: %q", n, r.rowid, r.frame, rowLoc)
			}
			if got := resrun.Locator(n, r.rowid, 17, r.role, r.frame); got != want {
				t.Errorf("Locator(%q, %d, 17, %s, %d) = %q, the row's locator gives %q", n, r.rowid, r.role, r.frame, got, want)
			}
		}
	}
	if got := resrun.Locator("d", 7, 4, parse.RoleDB, 9); got != "sqlite:table=d;rowid=7;blob_offset=4" {
		t.Errorf("a frame outside role wal is named: %q", got)
	}
}

// Plan 4I6d ruling Q2: the method table holds one method, at base confidence 50.
func TestResidueMethodTable(t *testing.T) {
	if c, ok := resrun.BaseConfidence(resrun.MethodFTS5SegmentResidue); !ok || c != 50 || resrun.MethodFTS5SegmentResidue != "fts5-segment-residue" {
		t.Errorf("%s: %d, %v", resrun.MethodFTS5SegmentResidue, c, ok)
	}
	for _, m := range []string{"", "made-up", "FTS5-segment-residue", "sqlite-wal-prior"} {
		if _, ok := resrun.BaseConfidence(m); ok {
			t.Errorf("method %q is in the table", m)
		}
	}
}
