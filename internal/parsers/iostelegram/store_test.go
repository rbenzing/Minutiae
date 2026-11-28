package iostelegram_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// rangeReader records every byte range read.
type rangeReader struct {
	r  io.ReaderAt
	mu sync.Mutex
	rs [][2]int64
}

func (c *rangeReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.mu.Lock()
	c.rs = append(c.rs, [2]int64{off, off + int64(n)})
	c.mu.Unlock()
	return n, err
}

// touched says a read overlapped [from, to).
func (c *rangeReader) touched(from, to int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.rs {
		if r[0] < to && from < r[1] {
			return true
		}
	}
	return false
}

// goStore writes a small Postbox store with the engine (the pinned DDL of facts.tsv ddl.*, t16 WITHOUT ROWID), t0
// key 1 = version 25, then the extra statements, in a rollback journal (no WAL), and returns its bytes.
func goStore(t testing.TB, extra ...string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "store.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	stmts := append([]string{
		"PRAGMA page_size = 4096", "PRAGMA journal_mode = DELETE",
		"CREATE TABLE t0 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)",
		"CREATE TABLE t16 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID",
		"INSERT INTO t0 VALUES (1, X'19000000')",
	}, extra...)
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTelegramIOSPartialSchemaIsStated (fix round 1 I3, the androidcalendar I4 precedent): a store whose last schema
// cell is damaged is read in part. The notes say so (tables_state = incomplete), table_count is a lower bound, and the
// lost table is never listed, while the store itself (its signature is whole) still parses.
func TestTelegramIOSPartialSchemaIsStated(t *testing.T) {
	db := goStore(t, "CREATE TABLE t99 (key INTEGER PRIMARY KEY, value BLOB)") // no automatic index: t99 is the last schema cell
	if db[100] != 0x0d {
		t.Fatalf("page 1 is not a table leaf (%#x): the store needs a one-page schema", db[100])
	}
	whole := parseOf(t, map[string][]byte{"db": db}, appRemote, appLogical)
	if whole.Err != nil || whole.Notes["tables_state"] != "" || whole.Notes["table_count"] != "5" {
		t.Fatalf("whole schema: %v, notes %v", whole.Err, whole.Notes)
	}
	cells := int(binary.BigEndian.Uint16(db[103:]))
	last := 108 + 2*(cells-1)
	db[last], db[last+1] = 0xff, 0xff // the last schema cell (t99) points outside the page
	res := parseOf(t, map[string][]byte{"db": db}, appRemote, appLogical)
	if res.Err != nil {
		t.Fatalf("Parse: %v", res.Err)
	}
	if res.Notes["tables_state"] != "incomplete" {
		t.Errorf("tables_state %q, want incomplete (notes %v)", res.Notes["tables_state"], res.Notes)
	}
	if got := res.Notes["table_count"]; !strings.HasPrefix(got, ">=") {
		t.Errorf("table_count %q, want a lower bound", got)
	}
	if strings.Contains(res.Notes["unmapped_tables"], "t99") {
		t.Errorf("unmapped_tables %q names the lost table", res.Notes["unmapped_tables"])
	}
	if res.Notes["ft41_present"] != "undecided" {
		t.Errorf("ft41_present %q, want undecided", res.Notes["ft41_present"])
	}
}

// TestTelegramIOSMetaKeyTwoIsNeverRead (design 6, fix round 1 M5): t0 is read at key 1 only. A key-2 row whose value
// spans overflow pages with a broken chain changes nothing: Probe, Parse, the notes and the warnings are those of the
// same store without it, and neither Probe nor Parse reads a byte of those overflow pages.
func TestTelegramIOSMetaKeyTwoIsNeverRead(t *testing.T) {
	clean := goStore(t)
	planted := goStore(t, "INSERT INTO t0 VALUES (2, X'"+strings.Repeat("A5", 40000)+"')")
	var overflow []int64 // the offsets of the key-2 value's full overflow pages
	for off := 4096; off+4096 <= len(planted); off += 4096 {
		pg := planted[off : off+4096]
		if bytes.Count(pg[4:], []byte{0xA5}) == 4092 { // a full overflow page of the key-2 value
			binary.BigEndian.PutUint32(pg, 0xFFFFFFF0) // its next-page pointer leaves the file
			overflow = append(overflow, int64(off))
		}
	}
	if n := len(overflow); n < 2 {
		t.Fatalf("%d overflow pages broken, want the chain of the 40,000-byte value", n)
	}
	outcome := func(db []byte) []string {
		ap := probeOf(t, map[string][]byte{"db": db}, appRemote, appLogical)
		res := parseOf(t, map[string][]byte{"db": db}, appRemote, appLogical)
		out := []string{ap.Status, ap.Reason, errString(res.Err)}
		for k, v := range res.Notes {
			if k != "table_count" && !strings.HasPrefix(k, "rows.") {
				out = append(out, k+"="+v)
			}
		}
		for _, w := range res.Warnings {
			out = append(out, "warning "+w.Locator+": "+w.Reason)
		}
		slices.Sort(out[3:])
		return out
	}
	// no byte of an overflow page is read, by Probe or by Parse
	for _, forProbe := range []bool{true, false} {
		h := parsertest.NewHarness(t)
		p := iostelegram.Parser{}
		in := bundleOf(h, map[string][]byte{"db": planted}, appRemote, appLogical).Input(h, p, forProbe)
		rr := &rangeReader{r: in.Primary.R}
		in.Primary.R = rr
		art := in.Artifacts["db"]
		art.R = rr
		in.Artifacts["db"] = art
		if forProbe {
			if _, err := p.Probe(context.Background(), in); err != nil {
				t.Fatal(err)
			}
		} else if res := h.RunLenient(p, in); res.Err != nil {
			t.Fatal(res.Err)
		}
		for _, off := range overflow {
			if rr.touched(off, off+4096) {
				t.Errorf("probe %v: the overflow page at %d of t0 key 2 was read", forProbe, off)
			}
		}
	}
	a, b := outcome(clean), outcome(planted)
	if !slices.Equal(a, b) {
		t.Errorf("a broken t0 key-2 row changes the outcome:\n clean   %q\n planted %q", a, b)
	}
	if a[0] != "applicable" || a[2] != "" {
		t.Errorf("the clean store: %q", a)
	}
}
