package iostelegram_test

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The fixtures are written by tools/fixtures/telegram_ios.py (plan 4I6 Task 4); every test here reads
// them as committed files, on temp copies for the engine.

const factsPath = "../../../tools/fixtures/schemas/telegram-ios/facts.tsv"

var engineVariants = []string{"tgios-main", "tgios-deleted", "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch", "tgios-hostile"}

func gunzip(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return b
}

// openVariant copies the variant's files to a temp directory and opens them in the engine.
func openVariant(t *testing.T, name string) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "store.db")
	if err := os.WriteFile(p, gunzip(t, filepath.Join("testdata", name+".db.gz")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("testdata", name+".db-wal.gz")); err == nil {
		if err := os.WriteFile(p+"-wal", gunzip(t, filepath.Join("testdata", name+".db-wal.gz")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// ddlForms reads the ddl.* rows of facts.tsv with "IF NOT EXISTS" removed (SQLite stores the statement without it).
func ddlForms(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	forms := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) > 1 && strings.HasPrefix(f[0], "ddl.") {
			forms[strings.TrimPrefix(f[0], "ddl.")] = strings.ReplaceAll(f[1], " IF NOT EXISTS", "")
		}
	}
	return forms
}

func masterSQL(t *testing.T, db *sql.DB, table string) (string, bool) {
	t.Helper()
	var s string
	err := db.QueryRow("select sql from sqlite_master where name = ?", table).Scan(&s)
	if err == sql.ErrNoRows {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, true
}

func blobRows(t *testing.T, db *sql.DB, q string) [][]byte {
	t.Helper()
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out [][]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestTelegramIOSFixtureSchemas pins the stores' shapes (design 15; ruling C6: the pin's DDL; the key material of
// design 12 sits in the two tables the parser never requests).
func TestTelegramIOSFixtureSchemas(t *testing.T) {
	forms := ddlForms(t)
	for _, v := range engineVariants {
		t.Run(v, func(t *testing.T) {
			db := openVariant(t, v)
			want := map[string]string{"t0": forms["int64"], "t2": forms["int64"], "t7": forms["binary"], "t16": forms["binary.compact"]}
			if v == "tgios-sigmismatch" {
				want["t7"] = forms["binary.compact"] // created against its pin
			}
			for tab, form := range want {
				if v == "tgios-nosig" && tab == "t7" {
					continue
				}
				got, ok := masterSQL(t, db, tab)
				if !ok {
					t.Fatalf("%s is missing", tab)
				}
				if exp := strings.ReplaceAll(form, "t<id>", tab); got != exp {
					t.Errorf("%s: sqlite_master SQL %q, want %q", tab, got, exp)
				}
			}
			if _, ok := masterSQL(t, db, "t7"); v == "tgios-nosig" && ok {
				t.Error("tgios-nosig has a t7")
			}
			ver := blobRows(t, db, "select value from t0 where key = 1")
			switch v {
			case "tgios-noversion":
				if len(ver) != 0 {
					t.Errorf("t0 key 1 is present: %x", ver)
				}
			case "tgios-v24":
				if len(ver) != 1 || !bytes.Equal(ver[0], []byte{0x18, 0, 0, 0}) {
					t.Errorf("t0 key 1 = %x, want 18000000", ver)
				}
			default:
				if len(ver) != 1 || !bytes.Equal(ver[0], []byte{0x19, 0, 0, 0}) {
					t.Errorf("t0 key 1 = %x, want 19000000", ver)
				}
			}
			// K1 and K2 (design 12): key material in t1 and t13 of every store
			a5 := bytes.Repeat([]byte{0xA5}, 32)
			for tab, n := range map[string]string{"t1": "1", "t13": "2"} {
				rows := blobRows(t, db, "select value from "+tab)
				if len(rows) == 0 {
					t.Fatalf("%s holds no rows", tab)
				}
				if !bytes.Contains(rows[0], []byte("TGIOS-KEYMATERIAL-"+n)) || !bytes.Contains(rows[0], a5) {
					t.Errorf("%s: no pattern %s with a 32-byte 0xA5 key in its first row", tab, n)
				}
			}
		})
	}
}

type noBudget struct{}

func (noBudget) Alloc(int64) error { return nil }
func (noBudget) Free(int64)        {}

// TestTelegramIOSFixtureValuesDecode: the values the encoder wrote (from the facts) are accepted by the Go reader
// (written independently from the facts): every t7 entry reads whole, every attribute and media item and every t2
// value checks, with the sealed classes of the facts never walked.
func TestTelegramIOSFixtureValuesDecode(t *testing.T) {
	sealed := map[uint32]bool{}
	for _, n := range []string{
		"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
		"AuthorizedAccountState", "UnauthorizedAccountState",
	} {
		sealed[postbox.TypeHash(n)] = true
	}
	o := postbox.Opts{Budget: noBudget{}, Sealed: func(h uint32) bool { return sealed[h] }}
	db := openVariant(t, "tgios-main")
	entries := blobRows(t, db, "select value from t7")
	if len(entries) != 30 {
		t.Fatalf("t7 holds %d rows, want 30 (M1-M24, C1-C6)", len(entries))
	}
	for i, v := range entries {
		e, err := postbox.ReadMessageEntry(v, o)
		if err != nil || e.Done != postbox.FEnd {
			t.Fatalf("t7 row %d: done %v, err %v", i, e.Done, err)
		}
		for _, item := range append(append([][]byte{}, e.Attributes...), e.Media...) {
			if _, _, err := postbox.ReadRoot(item, o); err != nil {
				t.Errorf("t7 row %d: an embedded object does not check: %v", i, err)
			}
		}
	}
	peers := blobRows(t, db, "select value from t2")
	if len(peers) != 11 {
		t.Fatalf("t2 holds %d rows, want 11", len(peers))
	}
	for i, v := range peers {
		if _, root, err := postbox.ReadRoot(v, o); err != nil || root.Flags&postbox.FlagTrailingBytes != 0 {
			t.Errorf("t2 row %d: %v (flags %v)", i, err, root.Flags)
		}
	}
}

// TestTelegramIOSHostileRowsAreCutAtEveryBoundary: X101... are strict prefixes of X100 (M13's entry), one per field
// boundary and one inside each multi-byte field.
func TestTelegramIOSHostileRowsAreCutAtEveryBoundary(t *testing.T) {
	const cuts = 21 // the 12 field starts and 9 inside cuts of M13's entry (field_offsets of the encoder)
	db := openVariant(t, "tgios-hostile")
	rows, err := db.Query("select key, value from t7 order by rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var full []byte
	var cut [][]byte
	for rows.Next() {
		var k, v []byte
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		if len(k) != 20 {
			continue
		}
		id := int32(binary.BigEndian.Uint32(k[16:])) //nolint:gosec // G115: the wire int32
		switch {
		case id == 100:
			full = v
		case id > 100:
			cut = append(cut, v)
		}
	}
	if len(cut) != cuts {
		t.Fatalf("%d cut rows, want %d", len(cut), cuts)
	}
	last := -1
	for i, c := range cut {
		if !bytes.HasPrefix(full, c) || len(c) >= len(full) || len(c) <= last {
			t.Errorf("cut %d (%d bytes) is not a longer strict prefix of the %d-byte entry", i, len(c), len(full))
		}
		last = len(c)
	}
}

func entropy(b []byte) float64 {
	var n [256]float64
	for _, c := range b {
		n[c]++
	}
	h := 0.0
	for _, c := range n {
		if c > 0 {
			p := c / float64(len(b))
			h -= p * math.Log2(p)
		}
	}
	return h
}

// TestTelegramIOSHeaderFixturesHaveTheirShape (design 5, plan scenario; ruling B14: synthetic shapes only).
func TestTelegramIOSHeaderFixturesHaveTheirShape(t *testing.T) {
	magic := []byte("SQLite format 3\x00")
	load := func(n string) []byte { return gunzip(t, filepath.Join("testdata", "headers", n+".bin.gz")) }
	frac := func(b []byte) bool { return b[21] == 64 && b[22] == 32 && b[23] == 32 }
	zero := func(b []byte) bool {
		for _, c := range b[72:92] {
			if c != 0 {
				return false
			}
		}
		return true
	}
	pageType := func(b byte) bool { return b == 0x02 || b == 0x05 || b == 0x0A || b == 0x0D }
	plain := load("plaintext")

	type shape struct {
		magic bool
		check func(t *testing.T, b []byte)
	}
	cipher := func(reserve byte, b100 func(byte) bool) func(*testing.T, []byte) {
		return func(t *testing.T, b []byte) {
			if b[20] != reserve || !frac(b) || zero(b) || !b100(b[100]) {
				t.Errorf("byte 20 %d, fractions %v, bytes 72-91 zero %v, byte 100 %#x", b[20], frac(b), zero(b), b[100])
			}
			if !bytes.Equal(b[:20], plain[:20]) || !bytes.Equal(b[21:32], plain[21:32]) {
				t.Error("bytes 0-31 are not the plaintext store's (byte 20 apart)")
			}
		}
	}
	notPage := func(b byte) bool { return !pageType(b) }
	shapes := map[string]shape{
		"plaintext": {true, func(t *testing.T, b []byte) {
			if b[20] != 0 || !frac(b) || !zero(b) || (b[100] != 0x0D && b[100] != 0x05) {
				t.Errorf("not a plaintext page 1: byte 20 %d, byte 100 %#x", b[20], b[100])
			}
		}},
		"cipher":            {true, cipher(80, notPage)},
		"cipher-pagetype":   {true, cipher(80, func(b byte) bool { return b == 0x0D })},
		"cipher-odd-size":   {true, cipher(80, notPage)},
		"cipher-reserve-12": {true, cipher(12, notPage)},
		"bad-pagesize": {true, func(t *testing.T, b []byte) {
			if ps := int(binary.BigEndian.Uint16(b[16:])); ps == 1 || (ps >= 512 && ps&(ps-1) == 0) {
				t.Errorf("page size %d is valid", ps)
			}
			onlyDiffers(t, b, plain, 16, 18) // bytes 0-15, 20, 21-23, 72-91, 100 and the size are the plaintext store's
		}},
		"bad-fractions": {true, func(t *testing.T, b []byte) {
			if frac(b) {
				t.Error("the payload fractions are valid")
			}
			onlyDiffers(t, b, plain, 21, 22)
		}},
		"mixed-high-entropy": {true, func(t *testing.T, b []byte) {
			ps := int(binary.BigEndian.Uint16(b[16:]))
			enc, schema := binary.BigEndian.Uint32(b[56:]), binary.BigEndian.Uint32(b[44:])
			if !frac(b) || schema < 1 || schema > 4 || enc < 1 || enc > 3 || !zero(b) || b[100] != 0x0D || int(b[20]) <= ps-480 {
				t.Errorf("not the mixed shape (H1-H3, P1-P4 hold, P5 fails): page size %d, reserve %d", ps, b[20])
			}
			if len(b)%ps != 0 || entropy(b[101:]) < 7.9 {
				t.Errorf("size %d, entropy %.2f", len(b), entropy(b[101:]))
			}
		}},
		"random": {false, func(t *testing.T, b []byte) {
			if entropy(b) < 7.9 {
				t.Errorf("entropy %.2f", entropy(b))
			}
		}},
		"text": {false, func(t *testing.T, b []byte) {
			if entropy(b) > 5 {
				t.Errorf("entropy %.2f", entropy(b))
			}
			for i, c := range b {
				if c < 0x20 || c > 0x7e {
					t.Fatalf("byte %d is %#x, not printable ASCII", i, c)
				}
			}
		}},
		"short": {true, func(t *testing.T, b []byte) {
			if len(b) != 100 || !bytes.Equal(b, plain[:100]) {
				t.Errorf("size %d, want the plaintext store's first 100 bytes", len(b))
			}
		}},
	}
	// the size of every shape (Task 4 review, carried to Task 5: asserted for each, not only the cipher shapes)
	sizes := map[string]int{
		"plaintext": len(plain), "cipher": 5 * 4096, "cipher-pagetype": 5 * 4096, "cipher-odd-size": 5*4096 - 77,
		"cipher-reserve-12": 5 * 4096, "bad-pagesize": len(plain), "bad-fractions": len(plain), "mixed-high-entropy": 4 * 4096,
		"random": 4 * 4096, "text": 6000, "short": 100,
	}
	files, err := filepath.Glob("testdata/headers/*.bin.gz")
	if err != nil || len(files) != len(shapes) {
		t.Fatalf("%d header fixtures on disk, %d described (%v)", len(files), len(shapes), err)
	}
	for name, s := range shapes {
		t.Run(name, func(t *testing.T) {
			b := load(name)
			if hasMagic := bytes.HasPrefix(b, magic); hasMagic != s.magic {
				t.Errorf("magic present %v, want %v", hasMagic, s.magic)
			}
			if want, ok := sizes[name]; !ok || len(b) != want {
				t.Errorf("size %d, want %d", len(b), want)
			}
			switch name {
			case "cipher", "cipher-pagetype", "cipher-reserve-12", "plaintext":
				if len(b)%4096 != 0 {
					t.Errorf("size %d is not a multiple of 4096", len(b))
				}
			case "cipher-odd-size":
				if len(b)%4096 == 0 {
					t.Errorf("size %d is a multiple of 4096", len(b))
				}
			}
			s.check(t, b)
		})
	}
}

// onlyDiffers fails unless b has plain's size and bytes everywhere but [from, to).
func onlyDiffers(t *testing.T, b, plain []byte, from, to int) {
	t.Helper()
	if len(b) != len(plain) || !bytes.Equal(b[:from], plain[:from]) || !bytes.Equal(b[to:], plain[to:]) || bytes.Equal(b[from:to], plain[from:to]) {
		t.Errorf("not the plaintext store with bytes %d-%d changed (size %d, plaintext %d)", from, to-1, len(b), len(plain))
	}
}

// TestTelegramIOSWALOnlyHoldsPageOne (B8): a zero-byte main file and a WAL with a committed frame of page 1.
func TestTelegramIOSWALOnlyHoldsPageOne(t *testing.T) {
	if main := gunzip(t, "testdata/tgios-walonly.db.gz"); len(main) != 0 {
		t.Fatalf("the main file holds %d bytes", len(main))
	}
	wal := gunzip(t, "testdata/tgios-walonly.db-wal.gz")
	scan, err := sqlitefile.ScanWAL(bytes.NewReader(wal), int64(len(wal)), 0, sqlitefile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !scan.Info.HeaderValid {
		t.Fatalf("WAL header invalid: %s", scan.Info.HeaderProblem)
	}
	found := false
	for _, f := range scan.Frames {
		if f.Page == 1 && f.State == sqlitefile.FrameCommitted {
			found = true
		}
		if f.State != sqlitefile.FrameCommitted {
			t.Errorf("slot %d is %s", f.Slot, f.State)
		}
	}
	if !found {
		t.Error("no committed frame of page 1")
	}
}

// TestTelegramIOSHostilePeerKeys: X9's key peer is non-canonical (7<<32 splits to namespace 7 id 0, which packs back as
// the .max value), X10 is .max, X16 is the canonical namespace-7 edge (0x7fffffff<<32|9); the plan's vocabulary
// (raw.peer_state non-canonical) needs a fixture for the first.
func TestTelegramIOSHostilePeerKeys(t *testing.T) {
	db := openVariant(t, "tgios-hostile")
	rows, err := db.Query("select key from t7")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[int32]postbox.PeerID{}
	for rows.Next() {
		var k []byte
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		if len(k) == 20 {
			id := int32(binary.BigEndian.Uint32(k[16:]))                     //nolint:gosec // G115: the wire int32
			got[id] = postbox.SplitPeerID(int64(binary.BigEndian.Uint64(k))) //nolint:gosec // G115: the wire int64
		}
	}
	if p, ok := got[9]; !ok || p.Canonical || p.Namespace != 7 || p.Max {
		t.Errorf("X9: %+v, want a non-canonical namespace-7 peer", p)
	}
	if p, ok := got[10]; !ok || !p.Max || !p.Canonical {
		t.Errorf("X10: %+v, want the canonical .max peer", p)
	}
	if p, ok := got[16]; !ok || !p.Canonical || p.Namespace != 7 || p.Max {
		t.Errorf("X16: %+v, want a canonical namespace-7 peer", p)
	}
}
