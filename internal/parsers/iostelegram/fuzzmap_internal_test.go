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

	"github.com/rbenzing/minutiae/internal/decode/postbox"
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

// fuzzTextRow is an ft41_content row (plan 4I6d Task 10): its item identifier and contents as TEXT (nil: NULL).
type fuzzTextRow struct{ item, contents []byte }

func (fuzzTextRow) Table() string             { return tableTextContent }
func (fuzzTextRow) Rowid() (int64, bool)      { return 1, true }
func (r fuzzTextRow) IsNull(c int) bool       { return fuzzRow{r.item, r.contents}.cell(c) == nil }
func (fuzzTextRow) Int(int) (int64, bool)     { return 0, false }
func (fuzzTextRow) Float(int) (float64, bool) { return 0, false }
func (fuzzTextRow) Blob(int) ([]byte, bool)   { return nil, false }
func (r fuzzTextRow) Text(c int) ([]byte, bool) {
	b := fuzzRow{r.item, r.contents}.cell(c)
	return b, b != nil
}

func (fuzzTextRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 1}, parse.FileRole("db")
}

// fuzzCtx is a MapContext over one input: every t2 Get answers a row holding peer (or none when peer is nil), every
// t14 Get answers by rmode (plan 4I6b Task 10: a row holding reads, a clean miss, a missing table or a damaged table),
// every t18 Get by amode the same way (plan 4I6c Task 11: a row holding about),
// and Match answers by mode, a t7 lookup by its low nibble and a t6 lookup by its high one (plan 4I6b Task 6): a hit
// (t7: the mapped row itself; t6: a row holding media), a clean miss, a missing table, a damaged table, two rows, or
// sqlitedb.ErrKeyUndecidable.
type fuzzCtx struct {
	in         *parse.Input
	peer       []byte
	mode       byte
	key, value []byte // the mapped row: a t7 hit answers it
	media      []byte // the value of a t6 hit
	reads      []byte // the value of a t14 hit
	rmode      byte
	about      []byte // the value of a t18 hit (plan 4I6c Task 11)
	amode      byte
}

func (c *fuzzCtx) Input() *parse.Input { return c.in }
func (c *fuzzCtx) Note(string, string) {}
func (c *fuzzCtx) Column(_, col string) int {
	switch col {
	case contentItem:
		return 0
	case contentText:
		return 1
	case "key":
		return 0
	case "value":
		return 1
	}
	return -1
}

func (c *fuzzCtx) Get(table string, _ int64) (parse.Row, bool, error) {
	if table == tableReadState {
		switch c.rmode % 4 {
		case 0:
			return fuzzRow{key: []byte{1}, value: c.reads}, true, nil
		case 1:
			return nil, false, nil
		case 2:
			return nil, false, sqlitedb.ErrNoSuchTable
		}
		return nil, false, sqlitedb.ErrCorrupt
	}
	if table == tableCachedPeer {
		switch c.amode % 4 {
		case 0:
			return fuzzRow{key: []byte{1}, value: c.about}, true, nil
		case 1:
			return nil, false, nil
		case 2:
			return nil, false, sqlitedb.ErrNoSuchTable
		}
		return nil, false, sqlitedb.ErrCorrupt
	}
	if table != tablePeers || c.peer == nil {
		return nil, false, nil
	}
	return fuzzRow{key: []byte{1}, value: c.peer}, true, nil
}

func (c *fuzzCtx) Match(table, _ string, k parse.JoinKey) ([]parse.Row, error) {
	mode, hit := c.mode&0xf, parse.Row(fuzzRow{key: c.key, value: c.value})
	switch table {
	case tableMedia:
		mode, hit = c.mode>>4, fuzzRow{key: []byte(k.S), value: c.media}
	case tableTextContent:
		hit = fuzzTextRow{item: []byte(k.S), contents: c.media}
	}
	switch mode % 6 {
	case 0:
		return []parse.Row{hit}, nil
	case 1:
		return nil, nil
	case 2:
		return nil, sqlitedb.ErrNoSuchTable
	case 3:
		return nil, sqlitedb.ErrCorrupt
	case 4:
		return []parse.Row{hit, hit}, nil
	}
	return nil, sqlitedb.ErrKeyUndecidable
}

// FuzzMapIOSTelegramRows (design 14; extended in plan 4I6b Task 6 with t6 and embedding t7 answers, Task 10 with t14
// answers): mapMessage over random keys, values, t2 peer values, t6 values and t14 values, live (an env with its peer,
// media and read caches) and in the typed pass (no env), with the t6 and t7 lookups answered by mode (a hit, a clean
// miss, a missing table, a damaged table, two rows, an undecidable key) and the t14 Get by rmode, never panics; it
// gives one message or call record (or a *rowrun.RowError), whose raw states entry_state, entry_len whenever the value
// is a BLOB, and, in the typed pass only, live_key_state; every media ref of a message has a state; a message's read
// or read_by_peer stands only beside read_basis, and a message of the typed pass states read_state
// not-joined-recovered; every charge of the decode is given back (the budget holds nothing once the mapping returned
// and the env's caches were released). Plan 4I6d Task 10: an ft41_content row gives one named row error and no record.
func FuzzMapIOSTelegramRows(f *testing.F) {
	key := binary.BigEndian.AppendUint64(nil, 1000002)
	key = binary.BigEndian.AppendUint32(key, 0)
	key = binary.BigEndian.AppendUint32(key, 1700000001)
	key = binary.BigEndian.AppendUint32(key, 1)
	entry := []byte{0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 0, 0, 0, 'H', 'e', 'l', 'l', 'o', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	// the same entry with one media ref (0, 555), and t6 values: a Direct medium and a Reference to the row itself
	refs := append(append(append([]byte{}, entry[:len(entry)-4]...), 1, 0, 0, 0, 0, 0, 0, 0), binary.LittleEndian.AppendUint64(nil, 555)...)
	file := []byte{1, '_', byte(postbox.TObject)}
	file = binary.LittleEndian.AppendUint32(file, postbox.TypeHash(classFile))
	file = binary.LittleEndian.AppendUint32(file, 0)
	direct := binary.LittleEndian.AppendUint32([]byte{0}, uint32(len(file))) //nolint:gosec // G115: a short seed
	direct = binary.LittleEndian.AppendUint32(append(direct, file...), 1)
	self := binary.LittleEndian.AppendUint64([]byte{1}, 1000002)
	self = binary.LittleEndian.AppendUint32(self, 0)
	self = binary.LittleEndian.AppendUint32(self, 1)
	self = binary.LittleEndian.AppendUint32(self, 1700000001)
	// t14 values: one id-based state of namespace 0 (read up to id 1), one index-based state, a count past its bytes
	// and a kind no writer writes
	st0 := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), 0)
	st0 = append(st0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	st1 := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), 0)
	st1 = append(append(st1, 1), make([]byte, 48)...)
	bad := append(binary.LittleEndian.AppendUint32(nil, 1), 0, 0, 0, 0, 2)
	// t4 cells (plan 4I6c Task 8): a 16-byte key and a 5-byte entry, incoming
	k4 := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint64(nil, 1000002), 0), 1)
	v4 := binary.LittleEndian.AppendUint32([]byte{2}, 1700000001)
	f.Add(key, entry, []byte(nil), []byte(nil), false, byte(0), []byte(nil), byte(1), k4, v4, []byte(nil), byte(0))
	f.Add(key, entry, []byte{1, '_', 19}, []byte(nil), true, byte(1), []byte(nil), byte(1), k4[:15], append(v4[:5:5], 0xa5), []byte(nil), byte(0))
	f.Add(key[:19], []byte{0}, []byte(nil), []byte(nil), false, byte(2), []byte(nil), byte(1), k4, v4, []byte(nil), byte(0))
	f.Add([]byte(nil), []byte(nil), []byte(nil), []byte(nil), true, byte(0), []byte(nil), byte(1), k4[:15], append(v4[:5:5], 0xa5), []byte(nil), byte(0))
	for _, mode := range []byte{0x00, 0x10, 0x20, 0x30, 0x40, 0x50, 0x01, 0x02, 0x03, 0x04, 0x05} {
		f.Add(key, refs, []byte(nil), direct, true, mode, st0, byte(0), k4, v4, []byte(nil), byte(0))
		f.Add(key, refs, []byte(nil), self, true, mode, st0, byte(1), k4[:15], append(v4[:5:5], 0xa5), []byte(nil), byte(0))
	}
	f.Add(key, refs, []byte(nil), direct, false, byte(0), st0, byte(0), k4, v4, []byte(nil), byte(0))
	for rmode, reads := range [][]byte{st0, st1, st0[:20], bad, nil, st0, st0} {
		f.Add(key, entry, []byte(nil), []byte(nil), true, byte(1), reads, byte(rmode%4), k4[:15], append(v4[:5:5], 0xa5), []byte(nil), byte(0))
	}
	f.Add(k4, v4, []byte(nil), []byte(nil), false, byte(1), []byte(nil), byte(1), k4, []byte{1, 0, 0, 0, 0}, []byte(nil), byte(0))
	f.Add(k4, v4, []byte(nil), []byte(nil), false, byte(1), []byte(nil), byte(1), []byte("TGIOS-IT16-KEY16"), v4[:4], []byte(nil), byte(0))
	// plan 4I6c Task 10: entries holding a poll (M48's shape: kn, options matched to results entries by opaque id, recent
	// voters), live and typed, and the poll as a t6 Direct medium of the ref (0, 555)
	for i, poll := range fuzzPolls() {
		items, vals := readItems([][]byte{poll}, newTypeTable(), postboxOpts(parse.NewBudget(1<<24).View()))
		d, rows, fatal := mediumDetail(items[0], detailCtx{tab: newTypeTable(), s: newSiteTable(), raw: map[string]any{}, b: parse.NewBudget(1 << 24).View()})
		for _, v := range vals {
			v.Release()
		}
		if d["poll_id"] != int64(900) || len(rows.Options) != 2 || fatal != nil {
			f.Fatalf("poll seed %d: detail %v, %d options, error %v", i, d, len(rows.Options), fatal)
		}
		pe := fuzzEntry("Poll", poll)
		f.Add(key, pe, []byte(nil), []byte(nil), true, byte(1), st0, byte(0), k4, v4, []byte(nil), byte(0))
		f.Add(key, pe, []byte(nil), []byte(nil), false, byte(1), []byte(nil), byte(1), k4, v4, []byte(nil), byte(0))
		pd := binary.LittleEndian.AppendUint32([]byte{0}, uint32(len(poll))) //nolint:gosec // G115: a short seed
		f.Add(key, refs, []byte(nil), binary.LittleEndian.AppendUint32(append(pd, poll...), 1), true, byte(0x00), st0, byte(0), k4, v4, []byte(nil), byte(0))
	}
	// plan 4I6d Task 10: text-index content rows (the cells k4, v4 as TEXT), the live item's contents given by media: equal,
	// other contents, no row, a failed lookup; and identifiers that are not the pinned form
	for _, mode := range []byte{0, 1, 2, 4, 5} {
		f.Add(key, entry, []byte(nil), []byte("harbor lantern"), false, mode, []byte(nil), byte(1), []byte("p12888901890a0b7"), []byte("harbor lantern"), []byte(nil), byte(0))
		f.Add(key, entry, []byte(nil), []byte("other"), false, mode, []byte(nil), byte(1), []byte("p18446744073709551615a4294967295b0"), []byte("harbor"), []byte(nil), byte(0))
	}
	f.Add(key, entry, []byte(nil), []byte(nil), false, byte(0), []byte(nil), byte(1), []byte("p01a0b7"), []byte(nil), []byte(nil), byte(0))
	// plan 4I6c Task 11: a TelegramUser t2 row and the t18 roots its about is read from (a string a, a Nil a, a root of
	// another class, a root cut short)
	user := slices.Concat([]byte{1, '_', byte(postbox.TObject)}, fuzzObj(classUser, fuzzField("fn", postbox.TString, slices.Concat(fuzzLen(1), []byte("A")))))
	cached := func(class string, fields ...[]byte) []byte {
		return slices.Concat([]byte{1, '_', byte(postbox.TObject)}, fuzzObj(class, fields...))
	}
	aboutText := cached(classCachedUser, fuzzField("a", postbox.TString, slices.Concat(fuzzLen(5), []byte("hello"))))
	nilAbout := cached(classCachedUser, fuzzField("a", postbox.TNil, nil))
	for amode, ab := range [][]byte{aboutText, nilAbout, cached(classGroup), aboutText[:len(aboutText)-3]} {
		f.Add(key, entry, user, []byte(nil), true, byte(1), []byte(nil), byte(1), k4, v4, ab, byte(0))
		f.Add(key, entry, user, []byte(nil), false, byte(1), []byte(nil), byte(1), k4, v4, ab, byte(amode))
	}
	f.Fuzz(func(t *testing.T, k, v, peer, media []byte, live bool, mode byte, reads []byte, rmode byte, k4, v4, about []byte, amode byte) {
		b := parse.NewBudget(1 << 24).View()
		in := &parse.Input{Budget: b, Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}
		c := &fuzzCtx{in: in, peer: peer, mode: mode, key: k, value: v, media: media, reads: reads, rmode: rmode, about: about, amode: amode}
		// the t4 mapping over the cells k4, v4 (plan 4I6c Task 8), after a store check that passed for in: a fake row
		// is no sqlitedb.Row, so its relation cannot be read and it reaches at most the undecided step (ruling C7: the
		// other relation branches are reached by concrete rows of Go-built stores, TestTelegramIOSIndexLiveState and
		// TestTelegramIOSIndexTraceT7LookupOverCap, and of the fixtures, TestTelegramIOSIndexTraces); every outcome is
		// one named row error, never a record, a panic or a charge left on the budget
		recs4, err4 := mapIndexTrace(c, fuzzRow{key: k4, value: v4}, &storeCheck{in: in, done: true})
		var re4 *rowrun.RowError
		if len(recs4) != 0 || !errors.As(err4, &re4) || !fuzzIndexReason(re4.Reason) {
			t.Fatalf("t4 row: %d records, error %v", len(recs4), err4)
		}
		if used := b.Used(); used != 0 {
			t.Fatalf("the budget holds %d bytes after the t4 mapping", used)
		}
		// the ft41_content mapping over the same cells as TEXT (plan 4I6d Task 10): one named row error, never a record, and
		// equal only when the live row holds the same contents
		recsF, errF := contentMapping(&storeCheck{in: in, done: true}).Map(c, fuzzTextRow{item: k4, contents: v4})
		var reF *rowrun.RowError
		if len(recsF) != 0 || !errors.As(errF, &reF) || !slices.Contains([]string{
			reasonContentUnread, reasonContentNotText, reasonContentForm, reasonContentEqual, reasonContentRelation, reasonContentNoItem,
		}, reF.Reason) {
			t.Fatalf("ft41_content row: %d records, error %v", len(recsF), errF)
		}
		if reF.Reason == reasonContentEqual && !bytes.Equal(v4, media) {
			t.Fatalf("contents %q are called equal to the live %q", v4, media)
		}
		if used := b.Used(); used != 0 {
			t.Fatalf("the budget holds %d bytes after the ft41_content mapping", used)
		}
		// the t2 row as a contact with its about text (plan 4I6c Task 11): a TelegramUser root of the peer cell, whose
		// about is looked up in t18 by amode (a row holding about, a clean miss, a missing table, a damaged table); every
		// outcome is a row error or one contact that states about or an about_state, never both, never neither, and no
		// charge is left on the budget
		ae := newEnv("1", b, defaultMediaCap)
		recsA, errA := mapPeer(c, fuzzRow{key: []byte{1}, value: peer}, ae, newTypeTable())
		ae.release()
		if used := b.Used(); used != 0 {
			t.Fatalf("the budget holds %d bytes after the about mapping", used)
		}
		var reA *rowrun.RowError
		if errA != nil && !errors.As(errA, &reA) {
			t.Fatalf("about: error %v", errA)
		}
		for _, r := range recsA {
			rawA, _ := r.Payload["raw"].(map[string]any)
			_, hasText := rawA["about"]
			if hasText == (rawA["about_state"] != nil) {
				t.Fatalf("about %v beside about_state %v: want exactly one", rawA["about"], rawA["about_state"])
			}
		}
		var e *env
		if live {
			e = newEnv("1", b, defaultMediaCap)
		}
		recs, err := mapMessage(c, fuzzRow{key: k, value: v}, e, newTypeTable(), newSiteTable(), newStoreCheck(c.in))
		if e != nil {
			e.release()
		}
		if used := b.Used(); used != 0 {
			t.Fatalf("the budget holds %d bytes after the mapping", used)
		}
		if err != nil {
			// a row error, or a budget refusal of the media ref check or the read states (fatal to a run, ruling T6c)
			var re *rowrun.RowError
			if !errors.As(err, &re) && !errors.Is(err, parse.ErrBudget) && !errors.Is(err, postbox.ErrNoBudget) {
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
		list, _ := raw["media_refs"].([]any)
		for i, r := range list {
			if m, _ := r.(map[string]any); m == nil || m["state"] == nil {
				t.Fatalf("media ref %d states nothing: %v", i, r)
			}
		}
		if len(list) > 0 && raw["media_ref_state"] == nil {
			t.Fatal("media refs without media_ref_state")
		}
		if recs[0].Type != message.Type {
			return
		}
		_, read := recs[0].Payload["read"]
		_, byPeer := raw["read_by_peer"]
		if (read || byPeer) && (raw["read_basis"] != readBasisPeer || raw["read_state"] != nil) {
			t.Fatalf("read %v, read_by_peer %v beside read_basis %v, read_state %v", recs[0].Payload["read"], raw["read_by_peer"], raw["read_basis"], raw["read_state"])
		}
		if !live && raw["read_state"] != joinNotJoined {
			t.Fatalf("typed pass: read_state %v", raw["read_state"])
		}
	})
}

// fuzzIndexReason says reason is one a fake t4 row may end in (design 6.3.2 steps 1-4, ruling C7): the key, value and
// entry-type reasons, or the undecided live index state its relation leaves.
func fuzzIndexReason(reason string) bool {
	switch reason {
	case "message-index row: the key is not a 16-byte BLOB; it names no message",
		"message-index row: the value is not a 5-byte index entry",
		"message-index entry type 1 is not a message entry of the pinned writer",
		"message-index row: live index state undecided":
		return true
	}
	return false
}

// fuzzField is one PostboxEncoder field: key length, key, type byte, value.
func fuzzField(key string, t postbox.Type, v []byte) []byte {
	return slices.Concat([]byte{byte(len(key))}, []byte(key), []byte{byte(t)}, v)
}

// fuzzObj is an object of class (hash, body length, body) whose body is fields.
func fuzzObj(class string, fields ...[]byte) []byte {
	body := slices.Concat(fields...)
	return slices.Concat(binary.LittleEndian.AppendUint32(nil, postbox.TypeHash(class)), binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body) //nolint:gosec // G115: a short seed
}

// fuzzLen is a little-endian 32-bit length or count.
func fuzzLen(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) } //nolint:gosec // G115: a short seed

// fuzzI32 and fuzzBytes are an Int32 and a Bytes field; fuzzObjs an ObjectArray field.
func fuzzI32(key string, n int) []byte { return fuzzField(key, postbox.TInt32, fuzzLen(n)) }

func fuzzBytes(key string, b []byte) []byte {
	return fuzzField(key, postbox.TBytes, slices.Concat(fuzzLen(len(b)), b))
}

func fuzzObjs(key string, objs ...[]byte) []byte {
	return fuzzField(key, postbox.TObjectArray, slices.Concat(fuzzLen(len(objs)), slices.Concat(objs...)))
}

// fuzzPolls are stored TelegramMediaPoll roots (plan 4I6c Task 10 seeds): M48's shape, and one whose two options share
// an id and whose results entry's i is an Int32.
func fuzzPolls() [][]byte {
	id := slices.Concat(fuzzLen(0), binary.LittleEndian.AppendUint64(nil, 900))
	kn := fuzzField("kn", postbox.TObject, fuzzObj("TelegramMediaPollKind", fuzzI32("_v", 0), fuzzI32("m", 1)))
	rv := fuzzField("rv", postbox.TInt64Array, slices.Concat(fuzzLen(2), binary.LittleEndian.AppendUint64(nil, 1000002),
		binary.LittleEndian.AppendUint64(nil, 7<<32)))
	opt := func(t string, oid string) []byte {
		return fuzzObj("TelegramMediaPollOption", fuzzField("t", postbox.TString, slices.Concat(fuzzLen(len(t)), []byte(t))),
			fuzzBytes("i", []byte(oid)), fuzzField("ab", postbox.TInt64, binary.LittleEndian.AppendUint64(nil, 1000003)))
	}
	voters := func(i []byte) []byte {
		return fuzzObj("TelegramMediaPollOptionVoters", i, fuzzI32("c", 3), fuzzI32("s", 1))
	}
	root := func(fields ...[]byte) []byte {
		return slices.Concat([]byte{1, '_', byte(postbox.TObject)}, fuzzObj("TelegramMediaPoll", slices.Concat(fuzzBytes("i", id), slices.Concat(fields...))))
	}
	return [][]byte{
		root(fuzzI32("pb", 1), kn, fuzzObjs("os", opt("Yes", "TGIOS-OPT-1"), opt("No", "TGIOS-OPT-2")),
			fuzzField("rs", postbox.TObject, fuzzObj("TelegramMediaPollResults", fuzzObjs("v", voters(fuzzBytes("i", []byte("TGIOS-OPT-1")))),
				fuzzI32("t", 4), rv))),
		root(fuzzI32("pb", 5), kn, kn, fuzzObjs("os", opt("A", "TGIOS-OPT-1"), opt("B", "TGIOS-OPT-1")),
			fuzzField("rs", postbox.TObject, fuzzObj("TelegramMediaPollResults", fuzzObjs("v", voters(fuzzI32("i", 1)))))),
	}
}

// fuzzEntry is a t7 entry (design 4.7) of text holding the one medium value: stable id and version 1, no data flags,
// flags 0, tags 0, no forward, no author, no attribute, no media ref, no custom-tag tail.
func fuzzEntry(text string, medium []byte) []byte {
	return slices.Concat([]byte{0}, fuzzLen(1), fuzzLen(1), []byte{0}, fuzzLen(0), fuzzLen(0), []byte{0}, []byte{0},
		fuzzLen(len(text)), []byte(text), fuzzLen(0), fuzzLen(1), fuzzLen(len(medium)), medium, fuzzLen(0))
}
