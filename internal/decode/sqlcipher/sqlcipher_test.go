package sqlcipher

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

type fixture struct {
	Key  string  `json:"key"`
	Rows [][]any `json:"rows"`
	db   []byte
	wal  []byte
}

func fixtures(t testing.TB) map[string]fixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/expect.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]fixture
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for name, f := range out {
		if f.db, err = os.ReadFile("testdata/" + name + ".db"); err != nil {
			t.Fatal(err)
		}
		if f.wal, err = os.ReadFile("testdata/" + name + ".db-wal"); err != nil {
			t.Fatal(err)
		}
		out[name] = f
	}
	if len(out) != 2 {
		t.Fatalf("%d fixtures, want 2", len(out))
	}
	return out
}

func mustOpen(t testing.TB, db []byte, key string) *DB {
	t.Helper()
	k, err := ParseKey([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(bytes.NewReader(db), int64(len(db)), k)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func decryptMain(t testing.TB, d *DB) ([]byte, Stats) {
	t.Helper()
	var b bytes.Buffer
	st, err := d.DecryptMain(context.Background(), &b)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), st
}

func decryptWAL(t testing.TB, d *DB, wal []byte) ([]byte, Stats) {
	t.Helper()
	var b bytes.Buffer
	st, err := d.DecryptWAL(context.Background(), bytes.NewReader(wal), int64(len(wal)), &b)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), st
}

// An independent SQL engine reads from the copy, log applied, what the encrypting library read itself.
func TestDecryptedCopyEqualsTheLibrarysOwnReading(t *testing.T) {
	for name, f := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			d := mustOpen(t, f.db, f.Key)
			if d.Profile() != name {
				t.Errorf("profile %q, want %q", d.Profile(), name)
			}
			main, st := decryptMain(t, d)
			wal, wst := decryptWAL(t, d, f.wal)
			if len(main) != len(f.db) || len(wal) != len(f.wal) {
				t.Fatalf("sizes %d and %d, want %d and %d", len(main), len(wal), len(f.db), len(f.wal))
			}
			if st.Failed != 0 || wst.Failed != 0 || st.Pages != int64(len(f.db)/PageSize) || wst.Pages != 6 {
				t.Errorf("stats %+v, log %+v", st, wst)
			}
			path := filepath.Join(t.TempDir(), "c.db")
			for p, b := range map[string][]byte{path: main, path + "-wal": wal} {
				if err := os.WriteFile(p, b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			con, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = con.Close() }()
			var check string
			if err := con.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
				t.Fatalf("integrity check %q, %v", check, err)
			}
			rows, err := con.Query("SELECT id, body FROM note ORDER BY id")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var got [][]any
			for rows.Next() {
				var id float64
				var body string
				if err := rows.Scan(&id, &body); err != nil {
					t.Fatal(err)
				}
				got = append(got, []any{id, body})
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(f.Rows) {
				t.Errorf("%d rows differ from the %d of the library", len(got), len(f.Rows))
			}
		})
	}
}

func frameStates(t *testing.T, wal []byte) (out []string) {
	t.Helper()
	s, err := sqlitefile.ScanWAL(bytes.NewReader(wal), int64(len(wal)), PageSize, sqlitefile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range s.Frames {
		out = append(out, fmt.Sprint(f.Page, f.State, f.Linked, f.Generation))
	}
	return out
}

// Old frames stay old and committed frames stay committed.
func TestLogFramesKeepTheirState(t *testing.T) {
	for name, f := range fixtures(t) {
		wal, _ := decryptWAL(t, mustOpen(t, f.db, f.Key), f.wal)
		before, after := frameStates(t, f.wal), frameStates(t, wal)
		if fmt.Sprint(before) != fmt.Sprint(after) {
			t.Errorf("%s: states %v, want %v", name, after, before)
		}
		if s := fmt.Sprint(before); !strings.Contains(s, "stale") || !strings.Contains(s, "committed") {
			t.Errorf("%s: the fixture has no stale or no committed frame: %v", name, before)
		}
	}
}

func TestWrongKeyGivesNothing(t *testing.T) {
	for name, f := range fixtures(t) {
		wrong := strings.Replace(f.Key, f.Key[:2], "ff", 1)
		k, err := ParseKey([]byte(wrong))
		if err != nil {
			t.Fatal(err)
		}
		if d, err := Open(bytes.NewReader(f.db), int64(len(f.db)), k); !errors.Is(err, ErrKeyMismatch) || d != nil {
			t.Errorf("%s: %v, %v", name, d, err)
		}
		plain, _ := decryptMain(t, mustOpen(t, f.db, f.Key))
		if _, err := Open(bytes.NewReader(plain), int64(len(plain)), k); !errors.Is(err, ErrNotEncrypted) {
			t.Errorf("%s: a plain database: %v", name, err)
		}
		// byte 100 is ciphertext and may look like a b-tree page: that says nothing about encryption
		for _, b := range []byte{0x05, 0x0d} {
			odd := bytes.Clone(f.db)
			odd[100] = b
			if _, err := Open(bytes.NewReader(odd), int64(len(odd)), k); !errors.Is(err, ErrKeyMismatch) {
				t.Errorf("%s: byte 100 is %#x: %v", name, b, err)
			}
		}
	}
}

// A page that fails its check is zeros and is named; its neighbours are untouched.
func TestDamagedPageIsNamedAndNeverShownAsRead(t *testing.T) {
	for name, f := range fixtures(t) {
		clean, _ := decryptMain(t, mustOpen(t, f.db, f.Key))
		bad := bytes.Clone(f.db)
		bad[2*PageSize+100] ^= 1
		got, st := decryptMain(t, mustOpen(t, bad, f.Key))
		if st.Failed != 1 || len(st.FailedRuns) != 1 || st.FailedRuns[0] != (PageRun{First: 3, Count: 1}) {
			t.Fatalf("%s: %+v", name, st)
		}
		if !bytes.Equal(got[2*PageSize:3*PageSize], make([]byte, PageSize)) {
			t.Errorf("%s: the damaged page is not zeros", name)
		}
		if !bytes.Equal(got[:2*PageSize], clean[:2*PageSize]) || !bytes.Equal(got[3*PageSize:], clean[3*PageSize:]) {
			t.Errorf("%s: another page changed", name)
		}
	}
}

func TestZeroPageAndCutTail(t *testing.T) {
	for name, f := range fixtures(t) {
		in := bytes.Clone(f.db)
		clear(in[3*PageSize : 4*PageSize])
		in = append(in, 1, 2, 3)
		got, st := decryptMain(t, mustOpen(t, in, f.Key))
		if st.Zero != 1 || st.Failed != 1 || st.TailBytes != 3 || len(got) != len(in) {
			t.Errorf("%s: %+v, %d bytes", name, st, len(got))
		}
		if !bytes.Equal(got[len(got)-3:], []byte{0, 0, 0}) {
			t.Errorf("%s: the cut page shows encrypted bytes", name)
		}
	}
}

// A damaged frame is never applied by a reader of the copy.
func TestDamagedLogFrameIsNotLinked(t *testing.T) {
	for name, f := range fixtures(t) {
		bad := bytes.Clone(f.wal)
		bad[32+24+200] ^= 1
		// A forger can repair the public checksum of the log; the MAC still fails.
		c1, c2 := sqlitefile.WALChecksum(bad[32:40], false, binary.BigEndian.Uint32(bad[24:]), binary.BigEndian.Uint32(bad[28:]))
		c1, c2 = sqlitefile.WALChecksum(bad[56:56+PageSize], false, c1, c2)
		binary.BigEndian.PutUint32(bad[48:], c1)
		binary.BigEndian.PutUint32(bad[52:], c2)
		got, st := decryptWAL(t, mustOpen(t, f.db, f.Key), bad)
		if st.Failed != 1 || st.FailedRuns[0] != (PageRun{First: 1, Count: 1}) {
			t.Fatalf("%s: %+v", name, st)
		}
		if s := frameStates(t, got); !strings.Contains(s[0], "broken") {
			t.Errorf("%s: %v", name, s)
		}
	}
}

func TestLogOfAnotherDatabaseIsRefused(t *testing.T) {
	fx := fixtures(t)
	a, b := fx["passphrase-v3"], fx["rawkey-v4"]
	d := mustOpen(t, a.db, a.Key)
	for name, wal := range map[string][]byte{
		"another key": b.wal, "not a log": a.db, "short": a.wal[:31],
		"page size": append(append(bytes.Clone(a.wal[:8]), 0, 0, 8, 0), a.wal[12:]...),
	} {
		var out bytes.Buffer
		if _, err := d.DecryptWAL(context.Background(), bytes.NewReader(wal), int64(len(wal)), &out); !errors.Is(err, ErrLogMismatch) || out.Len() != 0 {
			t.Errorf("%s: %v, %d bytes written", name, err, out.Len())
		}
	}
	if out, st := decryptWAL(t, d, nil); len(out) != 0 || st.Pages != 0 {
		t.Errorf("an empty log: %d bytes, %+v", len(out), st)
	}
}

func TestParseKeyFormsAndSecrecy(t *testing.T) {
	hex64, hex96 := strings.Repeat("aB", 32), strings.Repeat("0c", 48)
	for _, s := range []string{hex64, hex96, hex96 + "\r\n", "  " + hex64 + "\n", "x'" + hex96 + "'", "\ufeff" + hex64} {
		k, err := ParseKey([]byte(s))
		if err != nil {
			t.Errorf("%q: %v", s, err)
		}
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			if out := strings.ToLower(fmt.Sprintf(verb, k) + fmt.Sprintf(verb, &k)); strings.Contains(out, "abab") || strings.Contains(out, "0c0c") || strings.Contains(out, "171 171") || strings.Contains(out, "12 12") {
				t.Errorf("%s shows the key: %s", verb, out)
			}
		}
		if j, err := json.Marshal(k); err != nil || strings.Contains(strings.ToLower(string(j)), "abab") {
			t.Errorf("JSON shows the key: %s, %v", j, err)
		}
	}
	for _, s := range []string{"", "SECRETSECRET", hex64[:62], hex64 + "zz", hex64 + " " + hex64, strings.Repeat("g", 64), "x'" + hex96, strings.Repeat("a", 5000)} {
		_, err := ParseKey([]byte(s))
		if !errors.Is(err, ErrBadKey) {
			t.Fatalf("%.20q: %v", s, err)
		}
		if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "gg") {
			t.Errorf("the error quotes the key: %v", err)
		}
	}
}

type failReader struct {
	io.ReaderAt
	from int64
}

var errDisk = errors.New("disk")

func (f failReader) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.from {
		return 0, errDisk
	}
	return f.ReaderAt.ReadAt(p, off)
}

func TestReadErrorCancelAndHostileSizes(t *testing.T) {
	f := fixtures(t)["rawkey-v4"]
	k, err := ParseKey([]byte(f.Key))
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{-1, 0, 1, PageSize - 1} {
		if _, err := Open(bytes.NewReader(f.db), size, k); err == nil {
			t.Errorf("size %d is accepted", size)
		}
	}
	d, err := Open(failReader{bytes.NewReader(f.db), 2 * PageSize}, int64(len(f.db)), k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecryptMain(context.Background(), io.Discard); !errors.Is(err, errDisk) {
		t.Errorf("a read error is lost: %v", err)
	}
	if d, err = Open(bytes.NewReader(f.db), math.MaxInt64, k); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecryptMain(context.Background(), io.Discard); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a declared size beyond the file: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mustOpen(t, f.db, f.Key).DecryptMain(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
}

func FuzzDecrypt(f *testing.F) {
	for _, x := range fixtures(f) {
		f.Add(x.db[:2*PageSize], x.wal, len(x.Key) == 96)
	}
	fx := fixtures(f)
	f.Fuzz(func(t *testing.T, db, wal []byte, raw bool) {
		x := fx["passphrase-v3"]
		if raw {
			x = fx["rawkey-v4"]
		}
		k, err := ParseKey([]byte(x.Key))
		if err != nil {
			t.Fatal(err)
		}
		if d, err := Open(bytes.NewReader(db), int64(len(db)), k); err == nil {
			if out, _ := decryptMain(t, d); len(out) != len(db) {
				t.Fatalf("%d bytes from %d", len(out), len(db))
			}
		}
		var out bytes.Buffer
		if _, err := mustOpen(t, x.db, x.Key).DecryptWAL(context.Background(), bytes.NewReader(wal), int64(len(wal)), &out); err == nil && out.Len() != len(wal) {
			t.Fatalf("log of %d bytes from %d", out.Len(), len(wal))
		}
	})
}

// The plain header of rawkey-v4 is outside every MAC: damage there is reported, not repaired and not hidden.
func TestDamagedPlainHeaderIsReported(t *testing.T) {
	f := fixtures(t)["rawkey-v4"]
	if _, st := decryptMain(t, mustOpen(t, f.db, f.Key)); st.BadHeader {
		t.Error("a sound header is reported")
	}
	for _, at := range []int{0, 16, 20, 21} {
		bad := bytes.Clone(f.db)
		bad[at] ^= 0xff
		got, st := decryptMain(t, mustOpen(t, bad, f.Key))
		if !st.BadHeader || st.Failed != 0 || got[at] != bad[at] {
			t.Errorf("byte %d: %+v, copied as %#x", at, st, got[at])
		}
	}
}
