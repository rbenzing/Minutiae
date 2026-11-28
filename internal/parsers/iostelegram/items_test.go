package iostelegram_test

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// A minimal PostboxEncoder writer for Go-built entries (design 4.5, 4.7): every value the tests below store.

func le32(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) } //nolint:gosec // G115: test sizes

func le64(n int64) []byte { return binary.LittleEndian.AppendUint64(nil, uint64(n)) } //nolint:gosec // G115: the bits

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// pbField is one field: key length, key, type byte, value.
func pbField(key string, t postbox.Type, v []byte) []byte {
	return cat([]byte{byte(len(key))}, []byte(key), []byte{byte(t)}, v)
}

func pbI32(key string, n int) []byte   { return pbField(key, postbox.TInt32, le32(n)) }
func pbI64(key string, n int64) []byte { return pbField(key, postbox.TInt64, le64(n)) }
func pbStr(key, s string) []byte       { return pbField(key, postbox.TString, cat(le32(len(s)), []byte(s))) }

// pbObj is an object of class (hash, body length, body).
func pbObj(class string, fields ...[]byte) []byte {
	body := cat(fields...)
	return cat(le32(int(postbox.TypeHash(class))), le32(len(body)), body)
}

// pbArray is an ObjectArray field of objs.
func pbArray(key string, objs ...[]byte) []byte {
	return pbField(key, postbox.TObjectArray, cat(le32(len(objs)), cat(objs...)))
}

// pbRoot is a stored value: the root field "_" of type Object.
func pbRoot(obj []byte) []byte { return cat([]byte{1, '_', byte(postbox.TObject)}, obj) }

// pbEntry is a t7 entry (design 4.7): stable id and version 1, no data flags, flags, tags 0, the forward bytes
// (nil: none), no author, the text, the attributes and media, no media refs, then tail (nil: no custom-tag tail).
func pbEntry(flags uint32, fwd []byte, text string, attrs, media [][]byte, tail []byte) []byte {
	if fwd == nil {
		fwd = []byte{0}
	}
	items := func(list [][]byte) []byte {
		out := le32(len(list))
		for _, it := range list {
			out = cat(out, le32(len(it)), it)
		}
		return out
	}
	return cat([]byte{0}, le32(1), le32(1), []byte{0}, le32(int(flags)), le32(0), fwd, []byte{0},
		le32(len(text)), []byte(text), items(attrs), items(media), le32(0), tail)
}

// msgKey is a t7 key: peer, namespace 0, timestamp D+id, id.
func msgKey(peer int64, id int) []byte {
	k := binary.BigEndian.AppendUint64(nil, uint64(peer)) //nolint:gosec // G115: the bits
	k = binary.BigEndian.AppendUint32(k, 0)
	k = binary.BigEndian.AppendUint32(k, uint32(1700000000+id)) //nolint:gosec // G115: test ids
	return binary.BigEndian.AppendUint32(k, uint32(id))         //nolint:gosec // G115: test ids
}

// insertT7 is the statement storing value (SQL literal) at key.
func insertT7(key []byte, value string) string {
	return "INSERT INTO t7 VALUES (X'" + hex.EncodeToString(key) + "', " + value + ")"
}

func blobLit(b []byte) string { return "X'" + hex.EncodeToString(b) + "'" }

// goRecords is Parse of a Go-built store holding the t7 rows of stmts, by key id.
func goRecords(t *testing.T, stmts ...string) (map[int64]records.Record, parsertest.Result) {
	t.Helper()
	res := parseOf(t, map[string][]byte{"db": goStore(t, stmts...)}, appRemote, appLogical)
	if res.Err != nil {
		t.Fatalf("Parse: %v", res.Err)
	}
	out := map[int64]records.Record{}
	for _, r := range res.Records {
		if id, ok := asInt(rawOf(r)["id"]); ok {
			out[id] = r
		}
	}
	return out, res
}

const peerUser = 1000002

// TestTelegramIOSValueCellIsStated (ruling T7a, fix round 1 I1): a t7 value cell that is NULL or of another class is
// stated in raw.entry_state (null, type-mismatch), with entry_len and entry_sha256 whenever its bytes were read, and
// is counted in the entry_states note and the telegram-ios-entry-undecoded warning, never cut silently.
func TestTelegramIOSValueCellIsStated(t *testing.T) {
	recs, res := goRecords(t,
		insertT7(msgKey(peerUser, 1), "NULL"),
		insertT7(msgKey(peerUser, 2), "'abc'"),
		insertT7(msgKey(peerUser, 3), blobLit(pbEntry(0, nil, "ok", nil, nil, nil))),
	)
	null, text := rawOf(recs[1]), rawOf(recs[2])
	if null["entry_state"] != "null" || null["entry_len"] != nil || null["entry_sha256"] != nil {
		t.Errorf("NULL value: entry_state %v, entry_len %v, entry_sha256 %v", null["entry_state"], null["entry_len"], null["entry_sha256"])
	}
	if n, _ := asInt(text["entry_len"]); text["entry_state"] != "type-mismatch" || n != 3 ||
		text["entry_sha256"] != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("text value: entry_state %v, entry_len %v, entry_sha256 %v", text["entry_state"], text["entry_len"], text["entry_sha256"])
	}
	for _, raw := range []map[string]any{null, text} {
		if _, ok := raw["value_cell_state"]; ok {
			t.Error("value_cell_state is stated (ruling T7a drops it)")
		}
	}
	if got := res.Notes["entry_states"]; got != "decoded:1,null:1,type-mismatch:1" {
		t.Errorf("entry_states %q", got)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || strings.Contains(w.Reason, "telegram-ios-entry-undecoded: t7: 2 records (null:1,type-mismatch:1)")
	}
	if !found {
		t.Errorf("no counted warning for the two value cells: %v", res.Warnings)
	}
}

// TestTelegramIOSEntryTailIsStated (ruling T7c): bytes after the custom tags are raw.entry_tail_state undecided.
func TestTelegramIOSEntryTailIsStated(t *testing.T) {
	recs, _ := goRecords(t,
		insertT7(msgKey(peerUser, 1), blobLit(pbEntry(0, nil, "x", nil, nil, cat(le32(0), []byte{9})))),
		insertT7(msgKey(peerUser, 2), blobLit(pbEntry(0, nil, "x", nil, nil, le32(0)))),
	)
	if raw := rawOf(recs[1]); raw["entry_tail_state"] != "undecided" || raw["entry_flags"] != nil {
		t.Errorf("tail: entry_tail_state %v, entry_flags %v", raw["entry_tail_state"], raw["entry_flags"])
	}
	if raw := rawOf(recs[2]); raw["entry_tail_state"] != nil {
		t.Errorf("no tail: entry_tail_state %v", raw["entry_tail_state"])
	}
}

// fileWith is a TelegramMediaFile whose at list holds attrs.
func fileWith(attrs ...[]byte) []byte {
	return pbRoot(pbObj("TelegramMediaFile", pbStr("mt", "text/plain"), pbArray("at", attrs...)))
}

func fileNameAttr(fields ...[]byte) []byte { return pbObj("TelegramMediaFileAttribute", fields...) }

// TestTelegramIOSFileNameStates (fix round 1 I3, ruling T7d a): a file name the at list cannot give is stated on the
// file's own item entry, never absent without a state: a sealed element is undecided (its body never read), a
// FileName attribute whose t or fn has another wire type is type-mismatch; two names are conflict; a second file's
// name stands beside a first file's state.
func TestTelegramIOSFileNameStates(t *testing.T) {
	sealed := pbObj("SecretFileEncryptionKey", pbStr("k", "TGIOS-KEYMATERIAL-9"))
	recs, _ := goRecords(t,
		insertT7(msgKey(peerUser, 1), blobLit(pbEntry(4, nil, "", nil, [][]byte{fileWith(sealed)}, nil))),
		insertT7(msgKey(peerUser, 2), blobLit(pbEntry(4, nil, "", nil, [][]byte{fileWith(fileNameAttr(pbStr("t", "0"), pbStr("fn", "a.txt")))}, nil))),
		insertT7(msgKey(peerUser, 3), blobLit(pbEntry(4, nil, "", nil, [][]byte{fileWith(fileNameAttr(pbI32("t", 0), pbI32("fn", 1)))}, nil))),
		insertT7(msgKey(peerUser, 4), blobLit(pbEntry(4, nil, "", nil, [][]byte{
			fileWith(fileNameAttr(pbI32("t", 0), pbStr("fn", "a.txt")), fileNameAttr(pbI32("t", 0), pbStr("fn", "b.txt"))),
			fileWith(fileNameAttr(pbI32("t", 0), pbStr("fn", "c.txt"))),
		}, nil))),
	)
	for id, want := range map[int64]string{1: "undecided", 2: "type-mismatch", 3: "type-mismatch", 4: "conflict"} {
		raw := rawOf(recs[id])
		media := itemsOf(t, raw, "media")
		if len(media) == 0 || media[0]["file_name_state"] != want || media[0]["name"] != nil {
			t.Errorf("row %d: media %v, want file_name_state %s on the item", id, media, want)
		}
		if _, ok := raw["file_name_state"]; ok {
			t.Errorf("row %d: file_name_state at the top of raw", id)
		}
		if strings.Contains(raw2s(raw), "TGIOS-KEYMATERIAL") {
			t.Errorf("row %d: a sealed body reached raw", id)
		}
	}
	if media := itemsOf(t, rawOf(recs[4]), "media"); len(media) != 2 || media[1]["name"] != "c.txt" || media[1]["file_name_state"] != nil {
		t.Errorf("row 4: the second file %v", media)
	}
}

func raw2s(raw map[string]any) string {
	var sb strings.Builder
	for k, v := range raw {
		sb.WriteString(k)
		sb.WriteString(strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(fmtAny(v), "\n", ""), "\t", "")))
	}
	return sb.String()
}

func fmtAny(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		return raw2s(x)
	case []any:
		var sb strings.Builder
		for _, e := range x {
			sb.WriteString(fmtAny(e))
		}
		return sb.String()
	}
	return ""
}

// TestTelegramIOSItemStatesStayOnTheirItem (ruling T7d a): the states of one media item (action_state, mime_state)
// are on that item's entry, so a second item never overwrites the first's.
func TestTelegramIOSItemStatesStayOnTheirItem(t *testing.T) {
	action := pbRoot(pbObj("TelegramMediaAction", pbStr("_rawValue", "11")))
	longMime := pbRoot(pbObj("TelegramMediaFile", pbStr("mt", strings.Repeat("m", 1100))))
	plain := pbRoot(pbObj("TelegramMediaFile", pbStr("mt", "text/plain")))
	recs, _ := goRecords(t, insertT7(msgKey(peerUser, 1), blobLit(pbEntry(4, nil, "", nil, [][]byte{action, longMime, plain}, nil))))
	raw := rawOf(recs[1])
	media := itemsOf(t, raw, "media")
	if len(media) != 3 {
		t.Fatalf("%d media items", len(media))
	}
	if media[0]["action_state"] != "type-mismatch" || media[0]["action"] != nil {
		t.Errorf("action item %v", media[0])
	}
	if n, _ := asInt(media[1]["mime_len"]); media[1]["mime_state"] != "too-long" || n != 1100 || media[1]["mime_sha256"] == nil || media[1]["mime"] != nil {
		t.Errorf("long mime item %v", media[1])
	}
	if media[2]["mime"] != "text/plain" || media[2]["mime_state"] != nil {
		t.Errorf("plain item %v", media[2])
	}
	for _, k := range []string{"action_state", "mime_state", "mime_len", "mime_sha256"} {
		if _, ok := raw[k]; ok {
			t.Errorf("raw holds %s at its top", k)
		}
	}
}

// TestTelegramIOSAttributeCopiesAreNeverPicked (fix round 1 I4, rulings Q13, T2c1): when an attribute of a mapped
// class is not decoded, its value is undecided: raw.<key>_state undecided and no value (no Times.edited), never the
// decoded copy's; two decoded copies that differ are conflict.
func TestTelegramIOSAttributeCopiesAreNeverPicked(t *testing.T) {
	reply := func(id int64) []byte {
		return pbRoot(pbObj("ReplyMessageAttribute", pbI64("i", id<<32), pbI64("p", peerUser)))
	}
	edited := pbRoot(pbObj("EditedMessageAttribute", pbI32("d", 1700000060), pbI32("h", 0)))
	cut := func(b []byte) []byte { return b[:len(b)-3] }
	recs, _ := goRecords(t,
		insertT7(msgKey(peerUser, 1), blobLit(pbEntry(4, nil, "", [][]byte{reply(1), cut(reply(2))}, nil, nil))),
		insertT7(msgKey(peerUser, 2), blobLit(pbEntry(4, nil, "", [][]byte{edited, cut(edited)}, nil, nil))),
		insertT7(msgKey(peerUser, 3), blobLit(pbEntry(4, nil, "", [][]byte{reply(1), reply(2)}, nil, nil))),
		insertT7(msgKey(peerUser, 4), blobLit(pbEntry(4, nil, "", [][]byte{reply(1), reply(1), edited}, nil, nil))),
	)
	if raw := rawOf(recs[1]); raw["reply_to_state"] != "undecided" || raw["reply_to"] != nil {
		t.Errorf("reply with a cut copy: state %v, reply_to %v", raw["reply_to_state"], raw["reply_to"])
	}
	if r := recs[2]; rawOf(r)["edit_date_state"] != "undecided" || rawOf(r)["edit_date"] != nil || len(r.Times) != 0 {
		t.Errorf("edit with a cut copy: state %v, edit_date %v, times %v", rawOf(r)["edit_date_state"], rawOf(r)["edit_date"], r.Times)
	}
	if raw := rawOf(recs[3]); raw["reply_to_state"] != "conflict" || raw["reply_to"] != nil {
		t.Errorf("two differing replies: state %v, reply_to %v", raw["reply_to_state"], raw["reply_to"])
	}
	if r := recs[4]; rawOf(r)["reply_to"] == nil || rawOf(r)["reply_to_state"] != nil || len(r.Times) != 1 {
		t.Errorf("agreeing replies and one edit: %v, times %v", rawOf(r), r.Times)
	}
}

// TestTelegramIOSUnaddressedPeersAreKept (ruling T7d b): a forward or reply peer that has no address keeps its packed
// id with the plan's peer-state words, never dropped.
func TestTelegramIOSUnaddressedPeersAreKept(t *testing.T) {
	const maxPeer, nonCanon = int64(0x7fffffff) << 32, int64(7) << 32
	fwd := cat([]byte{2}, le64(maxPeer), le32(1699999900), le64(nonCanon)) // author .max, source non-canonical
	reply := pbRoot(pbObj("ReplyMessageAttribute", pbI64("i", 1<<32), pbI64("p", int64(4)<<32|5)))
	recs, _ := goRecords(t, insertT7(msgKey(peerUser, 1), blobLit(pbEntry(4, fwd, "", [][]byte{reply}, nil, nil))))
	raw := rawOf(recs[1])
	f, _ := raw["forward"].(map[string]any)
	a, _ := asInt(f["author_packed"])
	s, _ := asInt(f["source_packed"])
	if a != maxPeer || f["author_peer_state"] != "max" || s != nonCanon || f["source_peer_state"] != "non-canonical" ||
		f["author"] != nil || f["source"] != nil {
		t.Errorf("forward %v", f)
	}
	rt, _ := raw["reply_to"].(map[string]any)
	if p, _ := asInt(rt["peer_packed"]); p != int64(4)<<32|5 || rt["peer_state"] != "unknown-namespace" || rt["peer"] != nil {
		t.Errorf("reply_to %v", rt)
	}
}
