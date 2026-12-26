package instagram

import (
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

const fakePath = "ios:x/DirectSQLiteDatabase/1001.db"

// checkMapped holds a mapping to its contract on any row, and to what Instagram's own rows allow: no direction without
// a readable message.
func checkMapped(t testing.TB, which byte, f parsertest.FakeRows) {
	t.Helper()
	android := map[string][]string{tblMessages: rowcell.Names(androidMessageSpecs()), tblThreads: rowcell.Names(androidThreadSpecs())}
	ios := map[string][]string{tblMessages: rowcell.Names(iosMessageSpecs()), tblThreads: rowcell.Names(iosThreadSpecs())}
	ms := slices.Concat(Android{}.Mappings(), IOS{}.Mappings())
	n := int(which) % len(ms)
	cols, content := android, "message"
	if n >= len(ms)/2 {
		cols, content = ios, "archive"
	}
	mp := ms[n]
	row, recs := parsertest.AssertMapsAnyRow(t, mp, fakePath, cols, f)
	if mp.Table != tblMessages {
		return
	}
	if len(recs) > 1 {
		t.Fatalf("%d records of one message", len(recs))
	}
	kind := row.Cells[slices.Index(cols[tblMessages], content)].Kind
	for _, r := range recs {
		if kind != parsertest.CellText && kind != parsertest.CellBlob && r.Payload["direction"] != "unknown" {
			t.Errorf("direction %v of a message that cannot be read", r.Payload["direction"])
		}
	}
}

func seeds() []string {
	return []string{
		"", "1001", "\xff\x00 bad", "[]", `{"user_id":"1001","item_type":"text","text":"hi"}`,
		`{"user_id":1001,"video_call_event":{"action":"video_call_ended","vc_id":7,"call_end_time":1700000000,"did_join":true},"item_type":"video_call_event"}`,
		`{"recipients":[{"id":"1","username":"a"},{"pk":2},3],"left_users":[{}],"inviter":{"id":"1"},"thread_title":"t","is_group":true}`,
	}
}

func TestEveryContentAndJoinStaysInTheContract(t *testing.T) {
	i, x, b := parsertest.CellInt, parsertest.CellText, parsertest.CellBlob
	for which := range byte(4) {
		for _, join := range []byte{0, 1 << 3, 2 << 3, 6 << 3, 7 << 3} {
			for _, body := range seeds() {
				for _, kinds := range [][]byte{{x, x, x, x, x, i, x, x, b}, {b}, {x}, {i}, {parsertest.CellNull, parsertest.CellFloat, x}} {
					checkMapped(t, which, parsertest.FakeRows{Join: join, Kinds: kinds, Nums: parsertest.FakeNums(1700000000000000, -1), Bodies: []byte(body)})
				}
			}
		}
	}
}

// FuzzMapInstagramRows gives every column of a row and of every joined row any storage class and value.
func FuzzMapInstagramRows(f *testing.F) {
	for i, s := range seeds() {
		f.Add(byte(i), byte(i<<3), i%2 == 0, []byte{parsertest.CellText, parsertest.CellBlob}, parsertest.FakeNums(1700000000000000), []byte(s))
	}
	f.Fuzz(func(t *testing.T, which, join byte, noID bool, kinds, nums, body []byte) {
		checkMapped(t, which, parsertest.FakeRows{Join: join, NoID: noID, Kinds: kinds, Nums: nums, Bodies: body})
	})
}

// The conversation of many messages is read once.
func TestAConversationIsReadOnce(t *testing.T) {
	e := &memo{}
	in := &parse.Input{}
	c := &countingCtx{in: in}
	for range 5 {
		if _, err := e.androidThread(c, "1001", "t1"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.iosThread(c, "t2"); err != nil {
			t.Fatal(err)
		}
	}
	if c.asked != 2 {
		t.Errorf("asked %d times, want 2", c.asked)
	}
}

type countingCtx struct {
	parse.MapContext
	in    *parse.Input
	asked int
}

func (c *countingCtx) Input() *parse.Input { return c.in }
func (c *countingCtx) Match(_, _ string, _ parse.JoinKey) ([]parse.Row, error) {
	c.asked++
	return nil, nil
}
