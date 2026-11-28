package iostelegram

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// FuzzTelegramIOSGate (design 5, 14; plan P6): judgePage1 over random page-1 images and main-file sizes never panics,
// and its verdict agrees with the rules restated here from design 5 (not from gate.go): plaintext only when H1-H3 and
// P1-P5 all hold, encrypted only when H1-H3 and E1-E3 hold, not-sqlite exactly when the image is short or H1 fails,
// undecided with the failed rules (names of the eleven, in table order) otherwise. Seeds are the header shapes.
func FuzzTelegramIOSGate(f *testing.F) {
	names, err := filepath.Glob(filepath.Join("testdata", "headers", "*.bin.gz"))
	if err != nil || len(names) < 10 {
		f.Fatalf("%d header seeds: %v", len(names), err)
	}
	for _, n := range names {
		raw, err := os.ReadFile(n)
		if err != nil {
			f.Fatal(err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			f.Fatal(err)
		}
		b, err := io.ReadAll(zr)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:min(len(b), gateBytes)], int64(len(b)))
	}
	f.Fuzz(func(t *testing.T, p []byte, size int64) {
		g := judgePage1(p, size)
		magic := len(p) >= 112 && string(p[:16]) == "SQLite format 3\x00"
		if g.Verdict == vNotSQLite {
			if magic {
				t.Fatalf("not-sqlite for a %d-byte image with the magic", len(p))
			}
			return
		}
		if !magic {
			t.Fatalf("verdict %s for an image without the magic or shorter than 112 bytes", g.Verdict)
		}
		raw := binary.BigEndian.Uint16(p[16:])
		ps := 0
		switch {
		case raw == 1:
			ps = 65536
		case raw >= 512 && raw <= 32768 && raw&(raw-1) == 0:
			ps = int(raw)
		}
		h := ps != 0 && p[21] == 64 && p[22] == 32 && p[23] == 32
		zero := true
		for i := 72; i < 92; i++ {
			zero = zero && p[i] == 0
		}
		res := int(p[20])
		schema, enc := binary.BigEndian.Uint32(p[44:]), binary.BigEndian.Uint32(p[56:])
		plain := h && schema >= 1 && schema <= 4 && enc >= 1 && enc <= 3 && zero && (p[100] == 0x0D || p[100] == 0x05) && res <= ps-480
		page := p[100] == 0x02 || p[100] == 0x05 || p[100] == 0x0A || p[100] == 0x0D
		encr := h && res >= 16 && res%16 == 0 && !zero && !page && size%int64(ps) == 0
		switch g.Verdict {
		case vPlaintext:
			if !plain {
				t.Fatal("plaintext while a P rule fails")
			}
		case vEncrypted:
			if !encr || plain {
				t.Fatalf("encrypted while an E rule fails (or every P rule holds: %v)", plain)
			}
		case vUndecided:
			if plain || encr || len(g.Failed) == 0 {
				t.Fatalf("undecided with plaintext %v, encrypted %v, failed %v", plain, encr, g.Failed)
			}
			all := ruleNames()
			last := -1
			for _, r := range g.Failed {
				i := slices.Index(all[:], r)
				if i <= last {
					t.Fatalf("failed rules %v are not rule names in table order", g.Failed)
				}
				last = i
			}
		default:
			t.Fatalf("verdict %q", g.Verdict)
		}
	})
}

// fuzzRow is a t7 row of two cells (nil: NULL) with a locator.
type fuzzRow struct{ key, value []byte }

func (r fuzzRow) Table() string         { return tableMessages }
func (r fuzzRow) Rowid() (int64, bool)  { return 1, true }
func (r fuzzRow) IsNull(c int) bool     { return r.cell(c) == nil }
func (r fuzzRow) Int(int) (int64, bool) { return 0, false }
func (r fuzzRow) Float(int) (float64, bool) {
	return 0, false
}
func (r fuzzRow) Text(int) ([]byte, bool) { return nil, false }
func (r fuzzRow) Blob(c int) ([]byte, bool) {
	b := r.cell(c)
	return b, b != nil
}

func (r fuzzRow) cell(c int) []byte {
	switch c {
	case 0:
		return r.key
	case 1:
		return r.value
	}
	return nil
}

func (r fuzzRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 1}, parse.FileRole("db")
}
func (fuzzRow) Locator() (string, bool) { return "sqlite:table=t7;rowid=1", true }

// fuzzCtx is a MapContext over one input: every t2 Get answers a row holding peer (or none when peer is nil), and
// Match answers by mode: a hit, a miss, or sqlitedb.ErrKeyUndecidable.
type fuzzCtx struct {
	in   *parse.Input
	peer []byte
	mode byte
}

func (c *fuzzCtx) Input() *parse.Input { return c.in }
func (c *fuzzCtx) Note(string, string) {}
func (c *fuzzCtx) Column(_, col string) int {
	switch col {
	case "key":
		return 0
	case "value":
		return 1
	}
	return -1
}

func (c *fuzzCtx) Get(table string, _ int64) (parse.Row, bool, error) {
	if table != tablePeers || c.peer == nil {
		return nil, false, nil
	}
	return fuzzRow{key: []byte{1}, value: c.peer}, true, nil
}

func (c *fuzzCtx) Match(string, string, parse.JoinKey) ([]parse.Row, error) {
	switch c.mode % 3 {
	case 0:
		return []parse.Row{fuzzRow{}}, nil
	case 1:
		return nil, nil
	}
	return nil, sqlitedb.ErrKeyUndecidable
}

// FuzzMapIOSTelegramRows (design 14): mapMessage over random keys, values and t2 peer values, live (an env with its
// peer cache) and in the typed pass (no env), never panics; it gives one message or call record (or a *rowrun.RowError),
// whose raw states entry_state, entry_len whenever the value is a BLOB, and, in the typed pass only, live_key_state;
// every charge of the decode is given back (the budget holds nothing once the mapping returned and the env's cache was
// released).
func FuzzMapIOSTelegramRows(f *testing.F) {
	key := binary.BigEndian.AppendUint64(nil, 1000002)
	key = binary.BigEndian.AppendUint32(key, 0)
	key = binary.BigEndian.AppendUint32(key, 1700000001)
	key = binary.BigEndian.AppendUint32(key, 1)
	entry := []byte{0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 0, 0, 0, 'H', 'e', 'l', 'l', 'o', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	f.Add(key, entry, []byte(nil), false, byte(0))
	f.Add(key, entry, []byte{1, '_', 19}, true, byte(1))
	f.Add(key[:19], []byte{0}, []byte(nil), false, byte(2))
	f.Add([]byte(nil), []byte(nil), []byte(nil), true, byte(0))
	f.Fuzz(func(t *testing.T, k, v, peer []byte, live bool, mode byte) {
		b := parse.NewBudget(1 << 24).View()
		c := &fuzzCtx{in: &parse.Input{Budget: b, Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}, peer: peer, mode: mode}
		var e *env
		if live {
			e = newEnv("1", b)
		}
		recs, err := mapMessage(c, fuzzRow{key: k, value: v}, e, newTypeTable(), newStoreCheck(c.in))
		if e != nil {
			e.peers.release()
		}
		if used := b.Used(); used != 0 {
			t.Fatalf("the budget holds %d bytes after the mapping", used)
		}
		if err != nil {
			var re *rowrun.RowError
			if !errors.As(err, &re) {
				t.Fatalf("error %v", err)
			}
			return
		}
		if len(recs) != 1 || (recs[0].Type != message.Type && recs[0].Type != call.Type) {
			t.Fatalf("%d records", len(recs))
		}
		raw, _ := recs[0].Payload["raw"].(map[string]any)
		if raw["entry_state"] == nil || (v != nil && raw["entry_len"] == nil) {
			t.Fatalf("entry_state %v, entry_len %v", raw["entry_state"], raw["entry_len"])
		}
		if _, has := raw["live_key_state"]; has == live {
			t.Fatalf("live %v: live_key_state %v", live, raw["live_key_state"])
		}
	})
}
