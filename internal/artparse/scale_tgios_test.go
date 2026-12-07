//go:build scale

package artparse_test

// The iOS Telegram scale phases (plan 4I6b Task 12, design 9, rulings B6, Q17): tgios-gen writes a Postbox db_sqlite of
// 1,000,000 t7 messages through the engine, with values from this file's own Postbox writer, built from the design's
// byte layouts and the pinned facts of tools/fixtures/schemas/telegram-ios (it imports neither the parser nor
// decode/postbox); tgios-decode parses it with MemBudget 1 GiB.

import (
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

const (
	// tgiosRemotePath is the store as extracted from an app group container (the host names it ios:HomeDomain/...).
	tgiosRemotePath = "/private/var/mobile/Containers/Shared/AppGroup/7C1D2E3F-0000-4000-8000-00000000B001/telegram-data/account-1234567890/postbox/db/db_sqlite"
	tgiosMessages   = 1_000_000 // exactly the t7.key index cap (decode/sqlitedb defaultIndexLimit, ruling B6)
	tgiosDialogs    = 1000      // half user dialogs, a quarter groups, a quarter channels
	tgiosUsers      = 10_000
	tgiosBudget     = 1024 * scaleMiB // MemBudget of tgios-decode
	tgiosSizeCap    = 2048 * scaleMiB // the database file plus the peak resident set must stay within 2 GiB
	tgiosBase       = 1_600_000_000   // the first message's timestamp (seconds)
)

// tgiosGen is what tgios-gen records about the store it wrote: its bytes and the rows of each table.
type tgiosGen = calGen

// The Postbox field types (design 4.5 of plan 4I6, tools/fixtures/telegram_postbox_encode.py TYPE_CODE).
const (
	pbI32   = 0
	pbI64   = 1
	pbBool  = 2
	pbStr   = 4
	pbObj   = 5
	pbObjs  = 8
	pbBytes = 10
)

// The type hashes of the classes written (tools/fixtures/schemas/telegram-ios/typehashes.tsv).
const (
	hTelegramUser        = 0x9e68a52b
	hTelegramGroup       = 0x66a17d51
	hTelegramChannel     = 0x636b11da
	hMediaImage          = 0x8bae2094
	hImageRepresentation = 0x69c9877e
	hMediaFile           = 0x27ae4838
	hFileAttribute       = 0x729529e7
	hCloudFileResource   = 0xdfdbbb5c
	hReactionsAttribute  = 0x0c936946
	hReactionRecentPeer  = 0xd030eed5
	hMessageReaction     = 0xc654877c
	hTextEntitiesAttr    = 0xf0ebb0e3
	hMessageTextEntity   = 0x7d520d1e
	hCachedUserData      = 0x761f9d91
	hMediaPoll           = 0xf61ea3d6
	hPollKind            = 0xea08a254
	hPollOption          = 0x5d8130f7
	hPollOptionVoters    = 0x3fe29b70
	hPollResults         = 0x37f0f990
)

// The pinned table definitions (facts.tsv ddl.int64, ddl.binary, ddl.binary.compact).
const (
	tgiosDDLInt64   = "CREATE TABLE IF NOT EXISTS t%d (key INTEGER PRIMARY KEY, value BLOB)"
	tgiosDDLBinary  = "CREATE TABLE IF NOT EXISTS t%d (key BLOB PRIMARY KEY, value BLOB)"
	tgiosDDLCompact = "CREATE TABLE IF NOT EXISTS t%d (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"
)

// pbObject builds one Postbox object body: fields in order, each a one-byte key length, the key, the type and the
// value; values little-endian.
type pbObject struct{ b []byte }

func (o *pbObject) head(key string, typ byte) *pbObject {
	o.b = append(append(append(o.b, byte(len(key))), key...), typ)
	return o
}

func (o *pbObject) i32(key string, v int32) *pbObject {
	o.head(key, pbI32).b = binary.LittleEndian.AppendUint32(o.b, uint32(v))
	return o
}

func (o *pbObject) i64(key string, v int64) *pbObject {
	o.head(key, pbI64).b = binary.LittleEndian.AppendUint64(o.b, uint64(v))
	return o
}

func (o *pbObject) boolean(key string, v bool) *pbObject {
	c := byte(0)
	if v {
		c = 1
	}
	o.head(key, pbBool).b = append(o.b, c)
	return o
}

func (o *pbObject) str(key, v string) *pbObject {
	o.head(key, pbStr).b = append(binary.LittleEndian.AppendUint32(o.b, uint32(len(v))), v...)
	return o
}

func (o *pbObject) bytes(key string, v []byte) *pbObject {
	o.head(key, pbBytes).b = append(binary.LittleEndian.AppendUint32(o.b, uint32(len(v))), v...)
	return o
}

func (o *pbObject) obj(key string, hash uint32, v *pbObject) *pbObject {
	o.head(key, pbObj).b = pbWire(o.b, hash, v)
	return o
}

// objs writes an object array of elements of one class (hash).
func (o *pbObject) objs(key string, hash uint32, els ...*pbObject) *pbObject {
	o.head(key, pbObjs).b = binary.LittleEndian.AppendUint32(o.b, uint32(len(els)))
	for _, e := range els {
		o.b = pbWire(o.b, hash, e)
	}
	return o
}

// pbWire appends an object's hash, its body length and its body.
func pbWire(b []byte, hash uint32, o *pbObject) []byte {
	b = binary.LittleEndian.AppendUint32(b, hash)
	return append(binary.LittleEndian.AppendUint32(b, uint32(len(o.b))), o.b...)
}

// pbRoot is a root object: the field "_" of type Object.
func pbRoot(hash uint32, o *pbObject) []byte {
	return pbWire(append([]byte{1, '_'}, pbObj), hash, o)
}

// tgiosPeer packs a PeerId of namespace ns and a 32-bit id (the low id bits at bit 0, the namespace at bit 32).
func tgiosPeer(ns, id int64) int64 { return ns<<32 | id }

// tgiosMediaID is a MediaId inside a value (facts.tsv layout.media_id): namespace int32, id int64, little-endian.
func tgiosMediaID(ns int32, id int64) []byte {
	return binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(nil, uint32(ns)), uint64(id))
}

// tgiosMediaKey is the 12-byte t6 key (facts.tsv layout.t6.key): namespace int32, id int64, big-endian.
func tgiosMediaKey(ns int32, id int64) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, uint32(ns)), uint64(id))
}

// tgiosMsg is the place of message i of the store: its dialog's peer, its id within the dialog and its timestamp.
type tgiosMsg struct {
	peer      int64
	id, ts    int32
	incoming  bool
	peerClass int // 0 user, 1 group, 2 channel
}

// tgiosAt places message i (0-based) of a store of dialogs dialogs: the dialogs in turn, the first half user dialogs
// (users 1..dialogs/2), then groups and channels a quarter each; every 4th message outgoing.
func tgiosAt(i, dialogs int) tgiosMsg {
	d := i % dialogs
	m := tgiosMsg{id: int32(i/dialogs + 1), ts: int32(tgiosBase + i), incoming: i%4 != 0}
	switch half, quarter := dialogs/2, dialogs/4; {
	case d < half:
		m.peer = tgiosUserPeer(d + 1)
	case d < half+quarter:
		m.peer, m.peerClass = tgiosPeer(1, int64(2_000_001+d-half)), 1
	default:
		m.peer, m.peerClass = tgiosPeer(2, int64(3_000_001+d-half-quarter)), 2
	}
	return m
}

func tgiosUserPeer(u int) int64 { return tgiosPeer(0, int64(1_000_000+u)) }

// tgiosKey is the 20-byte t7 key: peer int64, namespace, timestamp, id int32, big-endian (namespace 0, Cloud).
func tgiosKey(m tgiosMsg) []byte {
	b := binary.BigEndian.AppendUint64(nil, uint64(m.peer))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, uint32(m.ts))
	return binary.BigEndian.AppendUint32(b, uint32(m.id))
}

// tgiosFile is the TelegramMediaFile of message i's medium: MediaId (0, i), application/octet-stream, 1024 bytes,
// named f<i>.bin.
func tgiosFile(i int) []byte {
	at := (&pbObject{}).i32("t", 0).str("fn", fmt.Sprintf("f%d.bin", i))
	f := (&pbObject{}).bytes("i", tgiosMediaID(0, int64(i))).str("mt", "application/octet-stream").i64("s64", 1024).objs("at", hFileAttribute, at)
	return pbRoot(hMediaFile, f)
}

// tgiosImage is an embedded TelegramMediaImage of MediaId (1, i) with two representations, each with a cloud resource
// (never read: only its presence).
func tgiosImage(i int) []byte {
	rep := func(w, h int32) *pbObject {
		return (&pbObject{}).i32("dx", w).i32("dy", h).boolean("hv", false).boolean("ip", false).obj("r", hCloudFileResource, (&pbObject{}).i32("d", 2))
	}
	img := (&pbObject{}).bytes("i", tgiosMediaID(1, int64(i))).objs("r", hImageRepresentation, rep(90, 90), rep(1280, 960)).i32("fl", 0)
	return pbRoot(hMediaImage, img)
}

// tgiosReactions is a ReactionsMessageAttribute with two results (an emoji, a custom emoji) and one recent peer, peer
// (the author, or the dialog's peer for an outgoing message: plan 4I6c design 6.8).
func tgiosReactions(peer int64, ts int32) []byte {
	r1 := (&pbObject{}).str("v", "\U0001F44D").i32("c", 3).i32("cord", 0)
	r2 := (&pbObject{}).i64("cfid", 5_000_000_001).i32("c", 1)
	rp := (&pbObject{}).str("v", "\U0001F44D").i32("l", 0).i32("u", 0).i32("my", 0).i64("p", peer).i32("ts", ts)
	a := (&pbObject{}).boolean("vl", false).boolean("tg", false).objs("r", hMessageReaction, r1, r2).objs("rp", hReactionRecentPeer, rp)
	return pbRoot(hReactionsAttribute, a)
}

// tgiosEntities is a TextEntitiesMessageAttribute of three entities (Bold, Italic, Code) inside the first 15 bytes.
func tgiosEntities() []byte {
	ent := func(start, end, kind int32) *pbObject {
		return (&pbObject{}).i32("start", start).i32("end", end).i32("_rawValue", kind)
	}
	a := (&pbObject{}).objs("entities", hMessageTextEntity, ent(0, 3, 6), ent(4, 8, 7), ent(10, 15, 8))
	return pbRoot(hTextEntitiesAttr, a)
}

// tgiosPoll is an embedded TelegramMediaPoll of MediaId (2, i) (plan 4I6c design 6.6, 6.8): anonymous, kind poll of
// one answer, a question, two options (Yes, No; opaque ids 1 and 2), open, and results of four voters, one entry per
// option (3 and 1 voters).
func tgiosPoll(i int) []byte {
	opt := func(text string, id byte) *pbObject { return (&pbObject{}).str("t", text).bytes("i", []byte{id}) }
	votes := func(id byte, c int32) *pbObject { return (&pbObject{}).bytes("i", []byte{id}).i32("c", c).i32("s", 0) }
	rs := (&pbObject{}).objs("v", hPollOptionVoters, votes(1, 3), votes(2, 1)).i32("t", 4)
	p := (&pbObject{}).bytes("i", tgiosMediaID(2, int64(i))).i32("pb", 0).obj("kn", hPollKind, (&pbObject{}).i32("_v", 0).i32("m", 0)).
		str("t", fmt.Sprintf("Question %d?", i)).objs("os", hPollOption, opt("Yes", 1), opt("No", 2)).i32("ic", 0).obj("rs", hPollResults, rs)
	return pbRoot(hMediaPoll, p)
}

// tgiosCachedUser is the t18 CachedUserData of user u (plan 4I6c design 6.7, 6.8): with an about text a on even user
// indexes, none on odd ones.
func tgiosCachedUser(u int64) []byte {
	o := &pbObject{}
	if u%2 == 0 {
		o.str("a", fmt.Sprintf("About user %d", u))
	}
	return pbRoot(hCachedUserData, o)
}

// tgiosEntry is the t7 value of message i (design 4.7 of plan 4I6): type 0, stable id and version, no data flags, the
// flags (bit 2 Incoming), tags 0, no forward, the author, the text, the attributes, the media and the media refs,
// integers little-endian; no custom-tags tail.
func tgiosEntry(i int, m tgiosMsg, author int64, text []byte) []byte {
	var attrs, media [][]byte
	var refs []int64
	switch r := i % 10; {
	case r < 3:
		media = append(media, tgiosImage(i))
		if i%100 == 2 { // message i+1 refers to this message's file through a t6 Reference
			media = append(media, tgiosFile(i+1))
		}
	case r == 3:
		refs = append(refs, int64(i))
	case r == 4:
		rp := author
		if rp == 0 { // an outgoing message has no author: its recent peer is the dialog's (plan 4I6c design 6.8)
			rp = m.peer
		}
		attrs = append(attrs, tgiosReactions(rp, m.ts))
	case r == 5:
		attrs = append(attrs, tgiosEntities())
	case i%1000 == 7:
		media = append(media, tgiosPoll(i))
	}
	flags := uint32(0)
	if m.incoming {
		flags = 4
	}
	b := []byte{0}
	b = binary.LittleEndian.AppendUint32(b, uint32(i+1)) // stable id
	b = binary.LittleEndian.AppendUint32(b, 1)           // stable version
	b = append(b, 0)                                     // data flags: none of the optional fields
	b = binary.LittleEndian.AppendUint32(b, flags)
	b = binary.LittleEndian.AppendUint32(b, 0) // tags
	b = append(b, 0)                           // no forward info
	if author != 0 {
		b = binary.LittleEndian.AppendUint64(append(b, 1), uint64(author))
	} else {
		b = append(b, 0)
	}
	b = append(binary.LittleEndian.AppendUint32(b, uint32(len(text))), text...)
	for _, list := range [][][]byte{attrs, media} {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(list)))
		for _, o := range list {
			b = append(binary.LittleEndian.AppendUint32(b, uint32(len(o))), o...)
		}
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(refs)))
	for _, id := range refs {
		b = binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(b, 0), uint64(id))
	}
	return b
}

// tgiosAuthor is the author of an incoming message: the dialog's user, a user of the store in a group, the channel
// itself in a channel; an outgoing message has none.
func tgiosAuthor(i int, m tgiosMsg, users int) int64 {
	switch {
	case !m.incoming:
		return 0
	case m.peerClass == 0:
		return m.peer
	case m.peerClass == 1:
		return tgiosUserPeer(i%users + 1)
	}
	return m.peer
}

// tgiosPerDialog is the number of messages of dialog d in a store of n messages over dialogs dialogs.
func tgiosPerDialog(d, n, dialogs int) int {
	c := n / dialogs
	if d < n%dialogs {
		c++
	}
	return c
}

// tgiosTableRows are the rows of each table of a store of the given size: one t7 and one t4 row per message, one t6
// row per tenth message (one in ten of them a Reference), one t14 row per dialog, a t2 row per user, group and channel,
// a t18 row per user.
func tgiosTableRows(messages, dialogs, users int) map[string]int64 {
	return map[string]int64{
		"t7": int64(messages), "t4": int64(messages), "t6": int64((messages + 6) / 10), "t14": int64(dialogs),
		"t2": int64(users + dialogs - dialogs/2), "t18": int64(users), "users": int64(users),
		"dialogs": int64(dialogs),
	}
}

// genTelegramIOS writes a Postbox db_sqlite (version 25) through the engine: the pinned tables t0 (key 1, the
// version), t2 (users users, then one row per group and channel dialog), t4 (one index row per message), t6 (a Direct
// TelegramMediaFile for every message i with i%10 == 3, or for i%100 == 3 a Reference to message i-1, which embeds
// that file beside its photo), t7 (messages messages over dialogs dialogs; by i: i%10 < 3 an embedded photo, == 3 a
// media ref (0, i), == 4 reactions, == 5 entities, i%1000 == 7 an embedded poll), t14 (one id-based read state of
// namespace 0 per dialog, the incoming and outgoing marks at the dialog's middle message), an empty t16 and t18 (one
// CachedUserData per user, with an about text on even user indexes).
func genTelegramIOS(path string, messages, dialogs, users int) (genInfo, error) {
	db, err := openGen(path)
	if err != nil {
		return genInfo{}, err
	}
	fail := func(err error) (genInfo, error) { _ = db.Close(); return genInfo{}, err }
	for _, s := range []string{
		fmt.Sprintf(tgiosDDLInt64, 0), fmt.Sprintf(tgiosDDLInt64, 2), fmt.Sprintf(tgiosDDLCompact, 4),
		fmt.Sprintf(tgiosDDLBinary, 6), fmt.Sprintf(tgiosDDLBinary, 7), fmt.Sprintf(tgiosDDLInt64, 14),
		fmt.Sprintf(tgiosDDLCompact, 16), fmt.Sprintf(tgiosDDLInt64, 18),
	} {
		if _, err := db.Exec(s); err != nil {
			return fail(err)
		}
	}
	if _, err := db.Exec("INSERT INTO t0 (key, value) VALUES (1, ?)", binary.LittleEndian.AppendUint32(nil, 25)); err != nil {
		return fail(err)
	}
	if err := genRows(db, int64(users), "INSERT INTO t2 (key, value) VALUES (?,?)", func(id int64) []any {
		p := tgiosUserPeer(int(id))
		u := (&pbObject{}).i64("i", p).str("fn", fmt.Sprintf("User %d", id)).str("p", fmt.Sprintf("1555%07d", id)).i32("fl", 0)
		return []any{p, pbRoot(hTelegramUser, u)}
	}); err != nil {
		return fail(err)
	}
	if err := genRows(db, int64(users), "INSERT INTO t18 (key, value) VALUES (?,?)", func(id int64) []any {
		return []any{tgiosUserPeer(int(id)), tgiosCachedUser(id)}
	}); err != nil {
		return fail(err)
	}
	half := dialogs / 2
	if err := genRows(db, int64(dialogs-half), "INSERT INTO t2 (key, value) VALUES (?,?)", func(id int64) []any {
		m := tgiosAt(half+int(id)-1, dialogs)
		if m.peerClass == 1 {
			g := (&pbObject{}).i64("i", m.peer).str("t", fmt.Sprintf("Group %d", id)).i32("pc", 3).i32("m", 0).i32("d", tgiosBase-5000)
			return []any{m.peer, pbRoot(hTelegramGroup, g)}
		}
		c := (&pbObject{}).i64("i", m.peer).str("t", fmt.Sprintf("Channel %d", id)).str("un", fmt.Sprintf("channel_%d", id)).i32("d", tgiosBase-4000).i32("ps", 0).i32("fl", 0)
		return []any{m.peer, pbRoot(hTelegramChannel, c)}
	}); err != nil {
		return fail(err)
	}
	if err := genRows(db, int64(dialogs), "INSERT INTO t14 (key, value) VALUES (?,?)", func(id int64) []any {
		d := int(id) - 1
		n := tgiosPerDialog(d, messages, dialogs)
		mid := int32(max(n/2, 1))
		b := binary.LittleEndian.AppendUint32(nil, 1) // one namespace state
		b = append(binary.LittleEndian.AppendUint32(b, 0), 0)
		for _, v := range []int32{mid, mid, int32(n), int32(n) - mid, 0} { // max in, max out, max known, count, flags
			b = binary.LittleEndian.AppendUint32(b, uint32(v))
		}
		return []any{tgiosAt(d, dialogs).peer, b}
	}); err != nil {
		return fail(err)
	}
	if err := genRows(db, int64(messages), "INSERT INTO t4 (key, value) VALUES (?,?)", func(id int64) []any {
		m := tgiosAt(int(id)-1, dialogs)
		k := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint64(nil, uint64(m.peer)), 0), uint32(m.id))
		fl := byte(0)
		if m.incoming {
			fl = 2
		}
		return []any{k, binary.LittleEndian.AppendUint32([]byte{fl}, uint32(m.ts))}
	}); err != nil {
		return fail(err)
	}
	t6 := tgiosTableRows(messages, dialogs, users)["t6"]
	if err := genRows(db, t6, "INSERT INTO t6 (key, value) VALUES (?,?)", func(id int64) []any {
		i := int(id-1)*10 + 3
		if i%100 == 3 { // a Reference to message i-1: peer int64, namespace, id, timestamp int32, little-endian
			e := tgiosAt(i-1, dialogs)
			v := binary.LittleEndian.AppendUint64([]byte{1}, uint64(e.peer))
			v = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(v, 0), uint32(e.id))
			return []any{tgiosMediaKey(0, int64(i)), binary.LittleEndian.AppendUint32(v, uint32(e.ts))}
		}
		f := tgiosFile(i)
		v := append(binary.LittleEndian.AppendUint32([]byte{0}, uint32(len(f))), f...)
		return []any{tgiosMediaKey(0, int64(i)), binary.LittleEndian.AppendUint32(v, 1)} // one message refers to it
	}); err != nil {
		return fail(err)
	}
	pool := bodyPool()
	if err := genRows(db, int64(messages), "INSERT INTO t7 (key, value) VALUES (?,?)", func(id int64) []any {
		i := int(id) - 1
		m := tgiosAt(i, dialogs)
		off := (i * 97) % (len(pool) - 100)
		text := pool[off : off+20+i%60]
		return []any{tgiosKey(m), tgiosEntry(i, m, tgiosAuthor(i, m, users), text)}
	}); err != nil {
		return fail(err)
	}
	if err := db.Close(); err != nil {
		return genInfo{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return genInfo{}, err
	}
	return genInfo{Bytes: st.Size(), Rows: int64(messages)}, nil
}

// runGenTelegramIOS is the tgios-gen phase: the 1,000,000-message store under MINUTIAE_SCALE_DIR/input. Under -short it
// skips.
func runGenTelegramIOS(t *testing.T, e scaleEnv) {
	t.Helper()
	if testing.Short() {
		t.Skip("tgios-gen writes a database of several hundred MiB: skipped under -short")
	}
	if err := os.MkdirAll(filepath.Join(e.dir, "input"), 0o750); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	gi, err := genTelegramIOS(genPath(e, "tgios-1m.db"), tgiosMessages, tgiosDialogs, tgiosUsers)
	if err != nil {
		t.Fatalf("gen tgios-1m.db: %v", err)
	}
	g := tgiosGen{Bytes: gi.Bytes, Rows: tgiosTableRows(tgiosMessages, tgiosDialogs, tgiosUsers)}
	t.Logf("gen tgios-1m.db: %d bytes, rows %v in %s", g.Bytes, g.Rows, time.Since(start).Round(time.Second))
	b, _ := json.MarshalIndent(g, "", "  ")
	if err := os.WriteFile(genPath(e, "tgios-gen.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	writeResult(t, e, phaseResult{Phase: "tgios-gen", Outcome: "generated", InputBytes: g.Bytes, Rows: g.Rows["t7"], TableRows: g.Rows})
}

// tgiosCheckWriter is countWriter that also counts what tgios-decode asserts: the records of each type, every state
// value in raw (any key ending in "state", at any depth) by key and value, the message records with media refs and
// their media_ref_state and each ref's state, the attachments (and those with a name), the records with entities and with reactions, and
// the incoming messages and those whose read is decided.
type tgiosCheckWriter struct {
	countWriter
	types                       map[string]int64
	states                      map[string]int64 // "<key>=<value>"
	budget                      int64            // state values "budget", at any depth
	refStates                   map[string]int64 // raw.media_ref_state
	refEntries                  map[string]int64 // raw.media_refs[i].state
	attachments, named          int64
	entities, reactions         int64
	incoming, readDecided, read int64
	recentPeers, recentZero     int64 // raw.reactions_recent entries, and those whose peer is user:0 or packed 0
	abouts, aboutAbsent         int64 // contacts with raw.about, and with raw.about_state absent
	polls                       int64 // records with a raw.media entry of options_total 2
}

// tgiosInt is a payload number as an int64 (false for any other value).
func tgiosInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), float64(int64(n)) == n
	}
	return 0, false
}

func (w *tgiosCheckWriter) Add(ctx context.Context, r records.Record) error {
	if w.types == nil {
		w.types, w.states, w.refStates, w.refEntries = map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	}
	w.types[r.Type]++
	if raw, ok := r.Payload["raw"].(map[string]any); ok {
		w.walk(raw)
		if s, ok := raw["media_ref_state"].(string); ok {
			w.refStates[s]++
		}
		refs, _ := raw["media_refs"].([]any)
		for _, e := range refs {
			s, _ := e.(map[string]any)["state"].(string)
			w.refEntries[s]++
		}
		if _, ok := raw["entities"]; ok {
			w.entities++
		}
		if _, ok := raw["reactions_results"]; ok {
			w.reactions++
		}
		recent, _ := raw["reactions_recent"].([]any)
		for _, e := range recent {
			w.recentPeers++
			rp, _ := e.(map[string]any)
			if p, ok := tgiosInt(rp["peer_packed"]); rp["peer"] == "user:0" || ok && p == 0 {
				w.recentZero++
			}
		}
		media, _ := raw["media"].([]any)
		for _, e := range media {
			me, _ := e.(map[string]any)
			if n, ok := tgiosInt(me["options_total"]); ok && n == 2 {
				w.polls++
				break
			}
		}
		if r.Type == "contact" {
			if _, ok := raw["about"].(string); ok {
				w.abouts++
			}
			if raw["about_state"] == "absent" {
				w.aboutAbsent++
			}
		}
	}
	if r.Type == "message" && r.Payload["direction"] == "in" {
		w.incoming++
		if v, ok := r.Payload["read"].(bool); ok {
			w.readDecided++
			if v {
				w.read++
			}
		}
	}
	if atts, ok := r.Payload["attachments"].([]any); ok {
		for _, a := range atts {
			w.attachments++
			if am, ok := a.(map[string]any); ok {
				if n, _ := am["name"].(string); n != "" {
					w.named++
				}
			}
		}
	}
	return w.countWriter.Add(ctx, r)
}

// walk counts every string value of a key ending in "state" in v, at any depth.
func (w *tgiosCheckWriter) walk(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok && strings.HasSuffix(k, "state") {
				w.states[k+"="+s]++
				if s == "budget" {
					w.budget++
				}
				continue
			}
			w.walk(e)
		}
	case []any:
		for _, e := range x {
			w.walk(e)
		}
	}
}

// undecided are the state values "undecided" counted, by key.
func (w *tgiosCheckWriter) undecided() map[string]int64 {
	out := map[string]int64{}
	for k, n := range w.states {
		if strings.HasSuffix(k, "=undecided") {
			out[k] = n
		}
	}
	return out
}

// telegramIOSDecode is the tgios-decode phase: the 1,000,000-message store parsed with MemBudget 1 GiB. Under -short it
// skips.
func telegramIOSDecode(t *testing.T, e scaleEnv) {
	t.Helper()
	if testing.Short() {
		t.Skip("tgios-decode parses a database of several hundred MiB with a 1 GiB budget: skipped under -short")
	}
	telegramIOSDecodeRun(t, e)
}

// telegramIOSDecodeRun is the body of tgios-decode on whatever store tgios-gen.json describes (TestScaleParseSmoke runs
// it on a small one, under -short too). The parser is registered under a synthetic source hash, as the other Telegram
// phases. The phase fails on any budget state, any undecided state, a media_ref_state other than resolved, refs other
// than resolved-direct (messages/10 - messages/100) and resolved-embedded (messages/100), attachments
// other than one per file message and one per embedding message (messages/10 + messages/100), entities or reactions
// on other than messages/10 records, an incoming message whose read is not decided, a reaction recent peer that is
// user:0 or packed 0, a user contact with neither about nor about_state absent (or other than half with about), poll
// detail of options_total 2 on other than messages/1000 records (plan 4I6c design 6.8), or when the database file plus
// the peak resident set exceed 2 GiB. The peak heap objects and the peak live heap are logged; with
// MINUTIAE_SCALE_HEAPPROFILE=1 the heap profiles are written under MINUTIAE_SCALE_DIR (sampleTGIOSHeap) and must read
// as gzip.
func telegramIOSDecodeRun(t *testing.T, e scaleEnv) {
	t.Helper()
	b, err := os.ReadFile(genPath(e, "tgios-gen.json")) //nolint:gosec // the operator's work directory
	if err != nil {
		t.Fatalf("run the tgios-gen phase first: %v", err)
	}
	var g tgiosGen
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	c := newScaleCase(t, filepath.Join(e.dir, "cases"), "TGIOSDECODE")
	captureExtract(t, c, tgiosRemotePath, genPath(e, "tgios-1m.db"))
	reg, err := artparse.Register(iostelegram.Parser{}, parsertest.FakeHash(iostelegram.Name))
	if err != nil {
		t.Fatal(err)
	}
	// the parser claims t7 and t4: a claiming parser needs a recovery identity
	if reg, err = reg.WithRecoveryHash(parsertest.FakeHash(iostelegram.Name + ".recover")); err != nil {
		t.Fatal(err)
	}
	lim := parse.DefaultLimits()
	lim.MemBudget = tgiosBudget
	opt := artparse.Options{Limits: lim}
	w := &tgiosCheckWriter{}
	artparse.WithNewWriter(&opt, func(*evidence.Case, records.Parser, records.WriterOptions) (artparse.IngestWriter, error) {
		return w, nil
	})
	h, err := artparse.New(c, []artparse.Registered{reg}, opt)
	if err != nil {
		t.Fatal(err)
	}
	debug.FreeOSMemory() // hand back the garbage of the setup (generation, capture) before the measured run
	// the collector's memory limit as the CLI sets it: twice the budget
	prev := debug.SetMemoryLimit(min(debug.SetMemoryLimit(-1), 2*lim.MemBudget))
	defer debug.SetMemoryLimit(prev)
	profile := os.Getenv("MINUTIAE_SCALE_HEAPPROFILE") == "1"
	stop := sampleTGIOSHeap(e.dir, profile)
	start := time.Now()
	sum, err := h.Run(context.Background(), artparse.RunOptions{})
	wall := time.Since(start)
	peaks := stop()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	rss, ok := peakRSS()
	t.Logf("tgios-decode: peak heap objects %d MiB, peak live heap %d MiB, peak Go-mapped memory %d MiB (runtime/metrics, sampled every 50 ms)",
		peaks.Objects/scaleMiB, peaks.Live/scaleMiB, peaks.Total/scaleMiB)
	if profile {
		checkTGIOSProfiles(t, e.dir, peaks)
	}
	n := g.Rows["t7"]
	res := phaseResult{Phase: "tgios-decode", MemBudget: tgiosBudget, InputBytes: g.Bytes, Rows: n, PeakRSSLimit: tgiosSizeCap - g.Bytes, TableRows: g.Rows}
	fillResult(&res, sum, wall, rss, ok)
	res.Streamed = streamedOf(t, c)
	writeResult(t, e, res)
	t.Logf("tgios-decode: records by type %v, media_ref_state %v, attachments %d (named %d), entities %d, reactions %d, incoming %d (read decided %d, read %d), budget states %d, recent peers %d (user:0 or packed 0: %d), about %d (absent %d), polls %d",
		w.types, w.refStates, w.attachments, w.named, w.entities, w.reactions, w.incoming, w.readDecided, w.read, w.budget,
		w.recentPeers, w.recentZero, w.abouts, w.aboutAbsent, w.polls)
	t.Logf("tgios-decode: states %v", w.states)
	if len(sum.Jobs) != 1 {
		t.Fatalf("%d jobs, want 1", len(sum.Jobs))
	}
	t.Logf("tgios-decode: notes %v", sum.Jobs[0].Notes)
	if res.Outcome != artparse.OutcomeComplete {
		t.Errorf("outcome %s (%s), want complete", res.Outcome, res.Reason)
	}
	if w.types["message"] != n || w.types["contact"] != g.Rows["users"] || res.Records != n+g.Rows["users"] {
		t.Errorf("records %v (%d in all), want one message per t7 row (%d) and one contact per t2 user (%d)", w.types, res.Records, n, g.Rows["users"])
	}
	if res.Warnings != 0 {
		t.Errorf("%d warnings, want none", res.Warnings)
	}
	if w.budget != 0 {
		t.Errorf("%d states budget: a decode's charge outlived its row (F8)", w.budget)
	}
	if u := w.undecided(); len(u) != 0 {
		t.Errorf("undecided states %v, want none: every join of a store of at most 1,000,000 messages is decided (B6)", u)
	}
	if want := (n + 6) / 10; w.refStates["resolved"] != want || int64(len(w.refStates)) != 1 {
		t.Errorf("media_ref_state %v, want resolved on all %d messages with a media ref", w.refStates, want)
	}
	// i%10 == 3 names one ref: a Direct file, or for i%100 == 3 a Reference to message i-1, which embeds the file
	if emb := (n + 96) / 100; w.refEntries["resolved-direct"] != (n+6)/10-emb || w.refEntries["resolved-embedded"] != emb || len(w.refEntries) != 2 {
		t.Errorf("media_refs states %v, want resolved-direct %d and resolved-embedded %d", w.refEntries, (n+6)/10-emb, emb)
	}
	if want := (n+6)/10 + (n+97)/100; w.attachments != want || w.named != want { // i%10 == 3 refers to a file; i%100 == 2 embeds one
		t.Errorf("%d attachments (%d named), want %d: one per file message and one per embedding message", w.attachments, w.named, want)
	}
	if want := (n + 4) / 10; w.entities != want {
		t.Errorf("%d records with raw.entities, want %d", w.entities, want)
	}
	if want := (n + 5) / 10; w.reactions != want {
		t.Errorf("%d records with raw.reactions_results, want %d", w.reactions, want)
	}
	if want := n - (n+3)/4; w.incoming != want || w.readDecided != want {
		t.Errorf("%d incoming messages, %d with read decided, want %d each", w.incoming, w.readDecided, want)
	}
	// plan 4I6c (design 6.8): every recent peer is the author or the dialog's peer, never the outgoing author 0
	if w.recentZero != 0 || w.recentPeers != (n+5)/10 {
		t.Errorf("%d reaction recent peers, %d of them user:0 or packed 0; want %d and none", w.recentPeers, w.recentZero, (n+5)/10)
	}
	// every user has a t18 row, with a on even user indexes (design 6.7, 6.8)
	if u := g.Rows["users"]; w.abouts != u/2 || w.aboutAbsent != u-u/2 {
		t.Errorf("%d contacts with about, %d with about_state absent; want %d and %d", w.abouts, w.aboutAbsent, u/2, u-u/2)
	}
	if want := (n + 992) / 1000; w.polls != want { // i%1000 == 7 embeds a poll of two options
		t.Errorf("%d records with a poll of options_total 2, want %d", w.polls, want)
	}
	if got := sum.Jobs[0].Notes["t6_unreferenced"]; got != "0" {
		t.Errorf("note t6_unreferenced %q, want 0: every t6 row is named by a message", got)
	}
	checkRSS(t, res) // the file plus the peak resident set within 2 GiB; skips where the platform cannot read it
}

// heapPeaks are the highest values tgios-decode's sampler saw (runtime/metrics): the heap objects
// (/memory/classes/heap/objects:bytes, the live objects plus those allocated since the last collection), the live heap
// (/gc/heap/live:bytes, what the last collection kept: plan 4I6c BC5) and the memory the Go runtime had mapped
// (/memory/classes/total:bytes); Err is the first heap profile that could not be written.
type heapPeaks struct {
	Objects, Live, Total int64
	Err                  error
}

// sampleTGIOSHeap samples runtime/metrics every 50 ms until the returned stop is called and gives the peaks seen
// (plan 4I6c P10; sampleHeap is unchanged). With profile, at each sample whose live heap is at least 1.10 times the
// live heap of the last profile (the first sample included), it forces a collection and writes the in-use heap
// profile to dir/heap-inuse.pb.gz, replacing the last; stop writes dir/allocs.pb.gz. A profile that cannot be written
// ends the profiling and is Err. The forced collections perturb the run: its timing is taken from a run without
// profile (ruling C5).
func sampleTGIOSHeap(dir string, profile bool) (stop func() heapPeaks) {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/total:bytes"}}
	done, out := make(chan struct{}), make(chan heapPeaks)
	go func() {
		var p heapPeaks
		var profiled int64 // the live heap of the last profile
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			metrics.Read(samples)
			v := [3]int64{}
			for i, s := range samples {
				if s.Value.Kind() == metrics.KindUint64 {
					v[i] = int64(s.Value.Uint64()) //nolint:gosec // G115: a heap size
				}
			}
			p.Objects, p.Live, p.Total = max(p.Objects, v[0]), max(p.Live, v[1]), max(p.Total, v[2])
			if profile && p.Err == nil && v[1] > 0 && v[1]*10 >= profiled*11 {
				runtime.GC()
				metrics.Read(samples[1:2])
				profiled = int64(samples[1].Value.Uint64()) //nolint:gosec // G115: a heap size
				p.Live = max(p.Live, profiled)
				p.Err = writeTGIOSProfile(dir, tgiosHeapProfile, "heap")
			}
			select {
			case <-done:
				out <- p
				return
			case <-tick.C:
			}
		}
	}()
	return func() heapPeaks {
		close(done)
		p := <-out
		if profile && p.Err == nil {
			p.Err = writeTGIOSProfile(dir, tgiosAllocsProfile, "allocs")
		}
		return p
	}
}

// checkTGIOSProfiles fails unless both heap profiles were written under dir and read as gzip.
func checkTGIOSProfiles(t *testing.T, dir string, p heapPeaks) {
	t.Helper()
	if p.Err != nil {
		t.Errorf("heap profile: %v", p.Err)
	}
	for _, name := range []string{tgiosHeapProfile, tgiosAllocsProfile} {
		f, err := os.Open(filepath.Join(dir, name)) //nolint:gosec // the operator's work directory
		if err != nil {
			t.Errorf("heap profile %s: %v", name, err)
			continue
		}
		zr, err := gzip.NewReader(f)
		if err == nil {
			// read whole (its checksum checked at the end), within 1 GiB: a profile is never that large
			if _, err = io.CopyN(io.Discard, zr, 1<<30); err == nil {
				err = fmt.Errorf("larger than 1 GiB unpacked")
			} else if errors.Is(err, io.EOF) {
				err = nil
			}
		}
		_ = f.Close()
		if err != nil {
			t.Errorf("heap profile %s does not read as gzip: %v", name, err)
		}
	}
}

// The heap profiles of tgios-decode under MINUTIAE_SCALE_HEAPPROFILE=1, written under MINUTIAE_SCALE_DIR (never in the
// repository): the in-use heap at the last new peak, and the allocations at the phase end.
const (
	tgiosHeapProfile   = "heap-inuse.pb.gz"
	tgiosAllocsProfile = "allocs.pb.gz"
)

// writeTGIOSProfile writes the runtime/pprof profile kind (heap or allocs) to dir/name, replacing it whole: written
// beside it first, then renamed over it.
func writeTGIOSProfile(dir, name, kind string) error {
	tmp := filepath.Join(dir, name+".tmp")
	f, err := os.Create(tmp) //nolint:gosec // the operator's work directory
	if err != nil {
		return err
	}
	err = pprof.Lookup(kind).WriteTo(f, 0)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, name))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("%s profile %s: %w", kind, name, err)
	}
	return nil
}
