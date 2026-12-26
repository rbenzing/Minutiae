package instagram

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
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

func date(sec float64) parsertest.Inst {
	return parsertest.Inst{Class: "NSDate", F: map[string]any{"NS.time": sec}}
}

func array(v ...any) parsertest.Inst {
	return parsertest.Inst{Class: "NSArray", F: map[string]any{"NS.objects": v}}
}

func user(id, name string) parsertest.Inst {
	return parsertest.Inst{Class: "IGUser", F: map[string]any{"pk": id, "fullName": name}}
}

func messageArchive(content parsertest.Inst, more map[string]any) string {
	f := map[string]any{
		"IGDirectPublishedMessageMetadata*metadata": parsertest.Inst{Class: "IGDirectPublishedMessageMetadata", F: map[string]any{"NSString*senderPk": "1001", "NSDate*serverTimestamp": date(700000000.5)}},
		"IGDirectPublishedMessageContent*content":   content,
	}
	maps.Copy(f, more)
	return string(parsertest.Archive(parsertest.Inst{Class: "IGDirectPublishedMessage", F: f}))
}

func content(sub string, more map[string]any) parsertest.Inst {
	f := map[string]any{"codedSubtype": sub}
	maps.Copy(f, more)
	return parsertest.Inst{Class: "IGDirectPublishedMessageContent", F: f}
}

func voip(f map[string]any) string {
	f["codedSubtype"] = "SUBTYPE_VOIP"
	return messageArchive(content("SUBTYPE_THREAD_ACTIVITY", map[string]any{
		"IGDirectThreadActivityAnnouncement*threadActivity": parsertest.Inst{Class: "IGDirectThreadActivityAnnouncement", F: f},
	}), nil)
}

func threadArchive(f map[string]any) string {
	return string(parsertest.Archive(parsertest.Inst{Class: "IGDirectThreadMetadata", F: f}))
}

const jsonMessage = `{"user_id":"1001","item_type":"text","text":"hi"}`

func textMessage() string {
	return messageArchive(content("SUBTYPE_TEXT", map[string]any{"NSString*string": "hi"}), nil)
}

func seeds() []string {
	return []string{
		textMessage(), voip(map[string]any{"NSString*videoCallId": "c", "IGDirectVideoCallEventTypevoipEventType": 4, "BOOLdidJoin": 1}),
		threadArchive(map[string]any{"NSArray<IGUser *>*users": array(user("2002", "Ann"), user("", "nobody")), "BOOLisGroup": 0}),
		"", "1001", "\xff\x00 bad", "[]", jsonMessage,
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

func columnsOf(ios bool) map[string][]string {
	if ios {
		return map[string][]string{tblMessages: rowcell.Names(iosMessageSpecs()), tblThreads: rowcell.Names(iosThreadSpecs())}
	}
	return map[string][]string{tblMessages: rowcell.Names(androidMessageSpecs()), tblThreads: rowcell.Names(androidThreadSpecs())}
}

// mapOne maps a message row beside these thread rows.
func mapOne(t *testing.T, ios bool, msg parsertest.Vals, threads ...parsertest.Vals) records.Record {
	t.Helper()
	mp := androidMessages(&memo{})
	if ios {
		mp = iosMessages(&memo{})
	}
	recs := parsertest.OneRow{Logical: fakePath, Columns: columnsOf(ios)}.Map(t, mp, msg, parsertest.Joins{tblThreads: threads})
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	return recs[0]
}

func androidMessage(more parsertest.Vals) parsertest.Vals {
	m := parsertest.Vals{"user_id": "1001", "server_item_id": "1", "thread_id": "501", "timestamp": int64(1700000000000000), "message_type": "text", "text": "hi", "message": []byte(jsonMessage)}
	maps.Copy(m, more)
	return m
}

func androidThreadRow(owner any) parsertest.Vals {
	return parsertest.Vals{"user_id": owner, "thread_id": "501", "thread_info": `{"recipients":[{"id":"2002","full_name":"Ann"}],"canonical":true}`}
}

// Which conversation a message is in is decided by one readable row of its account, and otherwise not at all.
func TestAThreadIsDecidedOrNot(t *testing.T) {
	own, blob := androidThreadRow("1001"), []byte{1}
	many := slices.Repeat([]parsertest.Vals{androidThreadRow("9")}, rowcell.MaxList+1)
	for _, tc := range []struct {
		name      string
		msg       parsertest.Vals
		threads   []parsertest.Vals
		undecided bool
		state     any
	}{
		{"one", nil, []parsertest.Vals{own, androidThreadRow("9")}, false, nil},
		{"none", nil, nil, false, stateNoThread},
		{"another account's", nil, []parsertest.Vals{androidThreadRow("9")}, false, stateNoThread},
		{"two of the account", nil, []parsertest.Vals{own, own}, true, nil},
		{"one whose account cannot be read", nil, []parsertest.Vals{own, androidThreadRow(blob)}, true, nil},
		{"more than are read", nil, many, true, nil},
		{"thread id unreadable", parsertest.Vals{"thread_id": blob}, []parsertest.Vals{own}, true, nil},
		{"account unreadable", map[string]any{"user_id": blob}, []parsertest.Vals{own}, true, nil},
		{"no thread id", parsertest.Vals{"thread_id": nil}, []parsertest.Vals{own}, false, stateNoThread},
	} {
		raw := parsertest.RawOf(mapOne(t, false, androidMessage(tc.msg), tc.threads...))
		if (raw["join_undecided"] != nil) != tc.undecided || raw["thread_state"] != tc.state {
			t.Errorf("%s: undecided %v, state %v", tc.name, raw["join_undecided"], raw["thread_state"])
		}
	}
	if raw := parsertest.RawOf(mapOne(t, true, parsertest.Vals{"message_id": "1", "thread_id": blob, "archive": []byte(textMessage())})); raw["join_undecided"] == nil || raw["thread_state"] != nil {
		t.Errorf("iOS: %v", raw)
	}
}

// A readable message has a direction: the contract test above would pass on a parser that reads nothing.
func TestAReadableMessageHasADirection(t *testing.T) {
	for name, r := range map[string]records.Record{
		"android": mapOne(t, false, androidMessage(nil), androidThreadRow("1001")),
		"ios":     mapOne(t, true, parsertest.Vals{"message_id": "1", "thread_id": "501", "archive": []byte(textMessage())}),
	} {
		if r.Payload["direction"] != "out" || r.Body != "hi" || parsertest.RawOf(r)["message_state"] != nil {
			t.Errorf("%s: %v", name, r.Payload)
		}
	}
}

// A key an archive lacks is not known: it is neither false nor an empty list.
func TestAMissingKeyIsNotAnAnswer(t *testing.T) {
	msg := parsertest.Vals{"message_id": "1", "thread_id": "501", "archive": []byte(textMessage())}
	th := func(f map[string]any) parsertest.Vals {
		return parsertest.Vals{"thread_id": "501", "viewer_id": "1001", "metadata": []byte(threadArchive(f))}
	}
	users := array(user("2002", "Ann"))
	for name, f := range map[string]map[string]any{"no group flag": {"NSArray<IGUser *>*users": users}, "no users": {"BOOLisGroup": 0}} {
		r := mapOne(t, true, msg, th(f))
		thread, _ := r.Payload["thread"].(map[string]any)
		if parsertest.RawOf(r)["thread_state"] != statePartly || (thread["group"] != nil) != (name == "no users") || (r.Payload["participants_unknown"] == true) != (name == "no users") {
			t.Errorf("%s: %v", name, r.Payload)
		}
	}
	msg["archive"] = []byte(voip(map[string]any{"NSString*videoCallId": "c", "IGDirectVideoCallEventTypevoipEventType": 1}))
	r := mapOne(t, true, msg, th(map[string]any{"BOOLisGroup": 0, "NSArray<IGUser *>*users": users}))
	raw := parsertest.RawOf(r)
	if r.Payload["kind"] != "unknown" || raw["did_join"] != nil || raw["audio_only"] != nil || raw["message_state"] != statePartly {
		t.Errorf("call: %v", r.Payload)
	}
	msg["archive"] = []byte(messageArchive(content("SUBTYPE_TEXT", nil), nil))
	if raw := parsertest.RawOf(mapOne(t, true, msg)); raw["content_state"] != stateNoText {
		t.Errorf("text: %v", raw)
	}
}

// One name shared by many users of a small archive is not copied into every record, and what was left out is counted.
func TestASharedNameStaysSmall(t *testing.T) {
	huge := strings.Repeat("n", 256<<10)
	var js strings.Builder
	js.WriteString(`{"recipients":[{"id":"1"}],"left_users":7,"inviter":{"full_name":"no id"},"thread_title":"` + huge + `"}`)
	one := parsertest.OneRow{Logical: fakePath, Columns: columnsOf(false)}
	row := androidThreadRow("1001")
	row["thread_info"] = js.String()
	recs := one.Map(t, androidThreads(), row, nil)
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	if raw := parsertest.RawOf(recs[0]); raw["unnamed_people"] != int64(1) || raw["thread_state"] != statePartly {
		t.Errorf("%v", raw)
	}

	shared := make([]any, 0, 1500)
	for i := range 1500 {
		shared = append(shared, user(strconv.Itoa(i+1), huge[:5<<10]))
	}
	one.Columns = columnsOf(true)
	recs = one.Map(t, iosThreads(), parsertest.Vals{
		"thread_id": "501", "viewer_id": "1001", "metadata": []byte(threadArchive(map[string]any{"BOOLisGroup": 1, "NSArray<IGUser *>*users": array(shared...)})),
	}, nil)
	if len(recs) != 1000 {
		t.Fatalf("%d records", len(recs))
	}
	name, _ := recs[0].Payload["display_name"].(string)
	if parsertest.RawOf(recs[0])["people_total"] != int64(1500) || len(name) != 4<<10 {
		t.Errorf("%d bytes of name, total %v", len(name), parsertest.RawOf(recs[0])["people_total"])
	}
}

// What the columns and the JSON text say of one thing is kept from both when it differs, and an event of a call that is
// not known by name keeps its name.
func TestConflictsAndUnknownEventsAreStated(t *testing.T) {
	raw := parsertest.RawOf(mapOne(t, false, androidMessage(parsertest.Vals{"text": "other", "message_type": "media"}), androidThreadRow("1001")))
	if raw["json_text"] != "hi" || raw["json_item_type"] != "text" || raw["content_state"] != stateNotRead {
		t.Errorf("%v", raw)
	}
	js := `{"user_id":18446744073709551615,"item_type":"video_call_event","video_call_event":{"action":"video_call_paused","vc_id":"c4"}}`
	r := mapOne(t, false, androidMessage(parsertest.Vals{"text": nil, "message_type": "video_call_event", "message": js}), androidThreadRow("1001"))
	from, _ := parsertest.RawOf(r)["from"].(map[string]any)
	if raw := parsertest.RawOf(r); raw["call_action"] != "video_call_paused" || raw["call_id"] != "c4" || from["id"] != "18446744073709551615" {
		t.Errorf("%v", raw)
	}
}

func TestReactionsAreBoundedAndCounted(t *testing.T) {
	bad := parsertest.Inst{Class: "IGDirectMessageReaction", F: map[string]any{"USER_BASED_REACTION_USER_ID": "7", "USER_BASED_REACTION_EMOJI_UNICODE": strings.Repeat("e", 200<<10), "USER_BASED_REACTION_SERVER_TIMESTAMP": date(1e300)}}
	msg := messageArchive(content("SUBTYPE_TEXT", map[string]any{"NSString*string": "hi"}), map[string]any{"NSArray<IGDirectMessageReaction *>*reactions": array(slices.Repeat([]any{bad}, 20)...)})
	raw := parsertest.RawOf(mapOne(t, true, parsertest.Vals{"message_id": "1", "thread_id": "501", "archive": []byte(msg)}))
	list, _ := raw["reactions"].([]any)
	if len(list) != 10 || raw["reactions_total"] != int64(20) {
		t.Fatalf("%d reactions of %v", len(list), raw["reactions_total"])
	}
	if first, _ := list[0].(map[string]any); first["time_status"] != "invalid" || first["time"] != nil {
		t.Errorf("time %v, status %v", first["time"], first["time_status"])
	}
}
