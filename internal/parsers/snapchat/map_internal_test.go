package snapchat

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

const (
	fakePath  = "/data/data/com.snapchat.android/databases/x.db"
	ownerID   = "1a2b3c4d-0000-4000-8000-000000000001"
	annID     = "1a2b3c4d-0000-4000-8000-000000000002"
	fakeConv  = "c0000000-0000-4000-8000-000000000001"
	fakeStamp = int64(1700000000000)
)

func columns() map[string][]string {
	return map[string][]string{
		tblMessage: rowcell.Names(messageSpecs()), tblMembers: {"user_id", "client_conversation_id", "conversation_type"}, tblValues: {"key", "value"},
		tblFeed: {"client_conversation_id", "conversation_title", "conversation_type"}, tblFriend: rowcell.Names(friendSpecs()), tblOld: rowcell.Names(oldSpecs()),
		tblOldThread: {"key", "specifiedName", "friendRowId", "kind"}, tblSnapchatter: rowcell.Names(snapchatterSpecs()),
	}
}

func mappings() []parse.TableMapping {
	return slices.Concat(Messages{}.Mappings(), Android{}.Mappings(), IOS{}.Mappings())
}

// pb is body in the nested messages of path.
func pb(body []byte, path ...uint64) []byte {
	for _, f := range slices.Backward(path) {
		body = append(binary.AppendUvarint(binary.AppendUvarint(nil, f<<3|2), uint64(len(body))), body...)
	}
	return body
}

func number(field, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(nil, field<<3), v)
}

func account(n byte) []byte {
	return []byte{0x1a, 0x2b, 0x3c, 0x4d, 0, 0, 0x40, 0, 0x80, 0, 0, 0, 0, 0, 0, n}
}

// textFrom is a text message; more is added to the message, beside its sender and content.
func textFrom(n byte, text string, more ...byte) []byte {
	return slices.Concat(pb(account(n), 2, 1), pb(slices.Concat(number(2, 1), pb([]byte(text), 4, 2, 1)), 4), more)
}

// flatText is a FlatBuffer whose table has one text, field 0.
func flatText(s string) []byte {
	b := []byte{12, 0, 0, 0, 6, 0, 8, 0, 4, 0, 0, 0, 8, 0, 0, 0, 4, 0, 0, 0}
	return append(append(binary.LittleEndian.AppendUint32(b, uint32(len(s))), s...), 0) //nolint:gosec // a short text
}

func seeds() [][]byte {
	media := pb(slices.Concat(number(2, 1), pb([]byte("k"), 4), pb(slices.Concat(number(1, 3), number(2, 4)), 5), pb([]byte("u"), 6, 2, 1)), 4, 4, 3, 3, 5, 1, 1)
	return [][]byte{
		textFrom(1, "hi"), textFrom(2, "\xff", pb(account(1), 6, 14, 1, 1)...), slices.Concat(pb(account(1), 2, 1), media, pb([]byte("m"), 4, 5, 1, 3, 2, 2)),
		slices.Concat(pb(account(1), 2, 1), pb(number(2, 6), 4), pb(account(1), 4, 4, 8, 5, 1, 1)), pb(slices.Repeat(pb(account(1), 4, 1), 150), 6),
		flatText("hi"), nil, []byte("USERID"), []byte("a~b"), []byte(annID), []byte("\xff\x00"), []byte("media_v4"), []byte("text"),
	}
}

func checkMapped(t testing.TB, which byte, f parsertest.FakeRows) {
	t.Helper()
	ms := mappings()
	mp := ms[int(which)%len(ms)]
	if _, recs := parsertest.AssertMapsAnyRow(t, mp, fakePath, columns(), f); len(recs) > 1 {
		t.Fatalf("%d records of one row", len(recs))
	}
}

func TestEveryContentAndJoinStaysInTheContract(t *testing.T) {
	i, x, b := parsertest.CellInt, parsertest.CellText, parsertest.CellBlob
	for which := range mappings() {
		for _, join := range []byte{0, 1, 1 | 1<<3, 2 | 2<<3, 6 << 3, 7 | 7<<3} {
			for _, body := range seeds() {
				for _, kinds := range [][]byte{{x, i, b, x, i}, {x, x, x, i, i, i, i, i}, {b}, {x}, {i}, {x, b}, {parsertest.CellNull, parsertest.CellFloat, x}} {
					checkMapped(t, byte(which), parsertest.FakeRows{Join: join, Kinds: kinds, Nums: parsertest.FakeNums(fakeStamp, 1, -1), Bodies: body})
				}
			}
		}
	}
}

// FuzzMapSnapchatRows gives every column of a row and of every joined row any storage class and value.
func FuzzMapSnapchatRows(f *testing.F) {
	for i, s := range seeds() {
		f.Add(byte(i), byte(i|i<<3), i%2 == 0, []byte{parsertest.CellText, parsertest.CellInt, parsertest.CellBlob}, parsertest.FakeNums(fakeStamp, 1), s)
	}
	f.Fuzz(func(t *testing.T, which, join byte, noID bool, kinds, nums, body []byte) {
		checkMapped(t, which, parsertest.FakeRows{Join: join, NoID: noID, Kinds: kinds, Nums: nums, Bodies: body})
	})
}

func mapOne(t *testing.T, table string, vals parsertest.Vals, joins parsertest.Joins) records.Record {
	t.Helper()
	for _, mp := range mappings() {
		if mp.Table != table {
			continue
		}
		recs := parsertest.OneRow{Logical: fakePath, Columns: columns()}.Map(t, mp, vals, joins)
		if len(recs) != 1 {
			t.Fatalf("%d records", len(recs))
		}
		return recs[0]
	}
	t.Fatalf("no mapping of %s", table)
	return records.Record{}
}

func pair() parsertest.Joins {
	member := func(id any) parsertest.Vals {
		return parsertest.Vals{"user_id": id, "client_conversation_id": fakeConv, "conversation_type": int64(0)}
	}
	return parsertest.Joins{
		tblValues: {{"key": "USERID", "value": ownerID}}, tblMembers: {member(ownerID), member(annID)},
		tblFeed: {{"client_conversation_id": fakeConv, "conversation_type": int64(0)}},
	}
}

func messageRow(content []byte, more parsertest.Vals) parsertest.Vals {
	v := parsertest.Vals{
		"client_conversation_id": fakeConv, "client_message_id": int64(1), "server_message_id": int64(7), "message_content": content,
		"message_state_type": "COMMITTED", "creation_timestamp": fakeStamp, "sender_id": annID, "content_type": int64(1),
	}
	for k, x := range more {
		v[k] = x
	}
	return v
}

// Which account and which conversation a message belongs to is decided by one readable row, and otherwise not at all.
func TestJoinsAreDecidedOrNot(t *testing.T) {
	blob := []byte{1}
	for _, tc := range []struct {
		name      string
		row       parsertest.Vals
		change    func(parsertest.Joins)
		undecided []any
		direction string
		partial   bool // the participants are not all known
	}{
		{"all there", nil, func(parsertest.Joins) {}, nil, "in", false},
		{"two accounts", nil, func(j parsertest.Joins) { j[tblValues] = append(j[tblValues], j[tblValues]...) }, []any{tblValues}, "unknown", true},
		{"no account", nil, func(j parsertest.Joins) { delete(j, tblValues) }, nil, "unknown", true},
		{"unreadable account", nil, func(j parsertest.Joins) { j[tblValues][0]["value"] = blob }, nil, "unknown", true},
		{"unreadable member", nil, func(j parsertest.Joins) { j[tblMembers][1]["user_id"] = blob }, nil, "in", true},
		{"the owner is no member", nil, func(j parsertest.Joins) { j[tblMembers] = j[tblMembers][1:] }, nil, "in", true},
		{"two feed rows", nil, func(j parsertest.Joins) { j[tblFeed] = append(j[tblFeed], j[tblFeed]...) }, []any{tblFeed}, "in", false},
		{"unreadable conversation", parsertest.Vals{"client_conversation_id": blob}, func(parsertest.Joins) {}, []any{tblMembers}, "in", true},
	} {
		joins := pair()
		tc.change(joins)
		r := mapOne(t, tblMessage, messageRow(textFrom(2, "hi"), tc.row), joins)
		got, _ := parsertest.RawOf(r)["join_undecided"].([]any)
		if !slices.Equal(got, tc.undecided) || r.Payload["direction"] != tc.direction || (r.Payload["participants_unknown"] == true) != tc.partial || r.Body != "hi" {
			t.Errorf("%s: undecided %v, %v", tc.name, got, r.Payload)
		}
	}
}

// Lists have an end, and say how long they were.
func TestListsAreBoundedAndCounted(t *testing.T) {
	many := pb(slices.Repeat(pb(account(1), 4, 1), 5000), 6)
	raw := parsertest.RawOf(mapOne(t, tblMessage, messageRow(textFrom(2, "hi", many...), nil), pair()))
	list, _ := raw["opened_by"].([]any)
	if len(list) != rowcell.MaxList || raw["opened_by_total"] != int64(5000) {
		t.Errorf("%d of %v", len(list), raw["opened_by_total"])
	}
	var layers []byte
	for range 5000 {
		layers = append(layers, pb([]byte(strings.Repeat("c", 100)), 1, 3, 2, 1)...)
	}
	r := mapOne(t, tblMessage, messageRow(slices.Concat(pb(account(2), 2, 1), pb(layers, 4, 4, 3, 3, 5)), parsertest.Vals{"content_type": int64(0)}), pair())
	if len(r.Body) != 100 { // one caption, said many times
		t.Errorf("a caption of %d bytes", len(r.Body))
	}
}

// More captions than are kept are counted: a text that lacks some says so.
func TestCaptionsThatAreLeftOutAreCounted(t *testing.T) {
	var layers []byte
	for i := range 70 {
		layers = append(layers, pb(bytes.Repeat([]byte{'c'}, i+1), 1, 3, 2, 1)...)
	}
	raw := parsertest.RawOf(mapOne(t, tblMessage, messageRow(slices.Concat(pb(account(2), 2, 1), pb(layers, 4, 4, 3, 3, 5)), parsertest.Vals{"content_type": int64(0)}), pair()))
	if raw["captions_total"] != int64(70) {
		t.Errorf("%v", raw["captions_total"])
	}
}

func oldRow(more parsertest.Vals) parsertest.Vals {
	v := parsertest.Vals{"key": "m", "feedRowId": int64(1), "timestamp": fakeStamp, "senderId": int64(2), "type": "text", "content": flatText("hi"), "clientStatus": "OK"}
	for k, x := range more {
		v[k] = x
	}
	return v
}

// The older store does not say whose it is. Only a key of two names, one of them the friend's, tells it.
func TestTheOwnerOfTheOldStore(t *testing.T) {
	friendRow := parsertest.Vals{"userId": annID, "username": "ann"}
	for _, tc := range []struct {
		names string
		want  any
	}{{"ann~olive", annID}, {"olive~ann", annID}, {"olive~bob", nil}, {"ann~ann", nil}, {"ann", nil}, {"ann~olive~x", nil}, {"", nil}} {
		// Every join of the test gives the one Friend row: an owner that was looked up at all is annID.
		r := mapOne(t, tblOld, oldRow(nil), parsertest.Joins{tblFriend: {friendRow}, tblOldThread: {{"key": tc.names, "friendRowId": int64(2), "kind": int64(0)}}})
		if got := parsertest.RawOf(r)["owner"]; got != tc.want || r.Body != "hi" {
			t.Errorf("%q: owner %v, want %v", tc.names, got, tc.want)
		}
	}
}
