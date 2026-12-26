package messenger

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	fakePath  = "/data/data/com.facebook.orca/databases/msys_database_1"
	ownerID   = int64(1001)
	annID     = int64(1002)
	fakeStamp = int64(1700000000000)
	pairKey   = "ONE_TO_ONE:1002:1001"
)

func newColumns() map[string][]string {
	return map[string][]string{
		tblMessages: rowcell.Names(messageSpecs()), tblReactions: rowcell.Names(reactionSpecs()), tblContacts: rowcell.Names(contactSpecs()), tblCalls: rowcell.Names(callSpecs()),
		tblClient: append([]string{"pk"}, rowcell.Names(clientSpecs())...), tblClientReactions: rowcell.Names(clientReactionSpecs()), tblClientReactions2: rowcell.Names(clientReactionSpecs()),
		tblUser: {"id", "facebook_user_id"}, tblThreads: {"thread_key", "thread_name", "thread_type"}, tblMembers: {"thread_key", "contact_id"},
		tblAttachments: {
			"message_id", "attachment_type", "attachment_fbid", "filename", "filesize", "playable_url_mime_type", "preview_url_mime_type", "playable_duration_ms", "preview_width",
			"preview_height", "default_cta_type", "default_cta_id", "title_text", "subtitle_text", "description_text",
		},
		tblLinks: {"cta_id", "message_id", "attachment_fbid", "native_url"}, tblClientThreads: {"pk", "persistent_id", "thread_name", "default_thread_name", "is_group_thread"},
		tblClientMembers: {"thread_pk", "contact_pk"}, tblClientAccounts: {"client_contact_pk", "server_contact_id"},
		tblClientAttachments: {"pk", "message_pk", "attachment_type", "persistent_id", "filename", "mime_type", "filesize", "width", "height", "playable_duration_ms"},
		tblClientCards:       {"attachment_pk", "target_type", "default_cta", "title_text", "subtitle_text"},
	}
}

func oldColumns() map[string][]string {
	return map[string][]string{
		tblMessages: rowcell.Names(oldSpecs()), tblUsers: rowcell.Names(userSpecs()), tblThreads: {"thread_key", "name"}, tblOldMembers: {"thread_key", "user_key", "type"},
	}
}

// each calls f with every mapping and the columns of its store.
func each(f func(which byte, mp parse.TableMapping, columns map[string][]string)) {
	n := byte(0)
	for _, mp := range (Messages{}).Mappings() {
		f(n, mp, newColumns())
		n++
	}
	for _, mp := range (Android{}).Mappings() {
		f(n, mp, oldColumns())
		n++
	}
}

func seeds() [][]byte {
	return [][]byte{
		[]byte("hi"), []byte("\xff\x00"), nil, []byte("52.5,13.25"), []byte("NaN,1e999"), []byte("xma_rtc_ended_audio"), []byte("xma_live_location_sharing"),
		[]byte("messenger://location_share?lat=1%2E5&long=%zz&"), []byte(pairKey), []byte("FACEBOOK:1002"), []byte("PARTICIPANT"),
		[]byte(`{"user_key":"FACEBOOK:1002","name":"Ann","event":"one_on_one_call_ended","video":true,"call_duration":5}`),
		[]byte(`[{"id":"1","filename":"a","file_size":-5,"href":"x?u=y%3Fq%3D1%252C2"},7,null,[[]]]`), []byte("[" + strings.Repeat("{},", 5000) + "{}]"),
	}
}

func checkMapped(t testing.TB, mp parse.TableMapping, columns map[string][]string, f parsertest.FakeRows) {
	t.Helper()
	if _, recs := parsertest.AssertMapsAnyRow(t, mp, fakePath, columns, f); len(recs) > 1 {
		t.Fatalf("%d records of one row", len(recs))
	}
}

func TestEveryRowAndJoinStaysInTheContract(t *testing.T) {
	i, x, b := parsertest.CellInt, parsertest.CellText, parsertest.CellBlob
	each(func(_ byte, mp parse.TableMapping, columns map[string][]string) {
		for _, join := range []byte{0, 1, 1 | 1<<3, 2 | 2<<3, 6 << 3, 7 | 7<<3} {
			for _, body := range seeds() {
				for _, kinds := range [][]byte{{x, i, x, x, i}, {i, i, x, x, i, x}, {i, x}, {b}, {x}, {i}, {parsertest.CellNull, parsertest.CellFloat, x}} {
					checkMapped(t, mp, columns, parsertest.FakeRows{Join: join, Kinds: kinds, Nums: parsertest.FakeNums(1, fakeStamp, 7, 2, -1), Bodies: body})
				}
			}
		}
	})
}

// FuzzMapMessengerRows gives every column of a row and of every joined row any storage class and value.
func FuzzMapMessengerRows(f *testing.F) {
	for i, s := range seeds() {
		f.Add(byte(i), byte(i|i<<3), i%2 == 0, []byte{parsertest.CellText, parsertest.CellInt, parsertest.CellBlob}, parsertest.FakeNums(fakeStamp, 7, 1), s)
	}
	f.Fuzz(func(t *testing.T, which, join byte, noID bool, kinds, nums, body []byte) {
		each(func(n byte, mp parse.TableMapping, columns map[string][]string) {
			if n == which%9 {
				checkMapped(t, mp, columns, parsertest.FakeRows{Join: join, NoID: noID, Kinds: kinds, Nums: nums, Bodies: body})
			}
		})
	})
}

func mapIn(t *testing.T, mps []parse.TableMapping, columns map[string][]string, table string, vals parsertest.Vals, joins parsertest.Joins) records.Record {
	t.Helper()
	i := slices.IndexFunc(mps, func(mp parse.TableMapping) bool { return mp.Table == table })
	recs := parsertest.OneRow{Logical: fakePath, Columns: columns}.Map(t, mps[i], vals, joins)
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	return recs[0]
}

func mapNew(t *testing.T, table string, vals parsertest.Vals, joins parsertest.Joins) records.Record {
	t.Helper()
	return mapIn(t, Messages{}.Mappings(), newColumns(), table, vals, joins)
}

func mapOld(t *testing.T, more parsertest.Vals, joins parsertest.Joins) records.Record {
	t.Helper()
	v := parsertest.Vals{
		"msg_id": "m_1", "thread_key": pairKey, "text": "hi", "sender": `{"user_key":"FACEBOOK:1002","name":"Ann"}`, "timestamp_ms": fakeStamp, "msg_type": int64(0),
	}
	return mapIn(t, Android{}.Mappings(), oldColumns(), tblMessages, with(v, more), joins)
}

func with(v, more parsertest.Vals) parsertest.Vals {
	for k, x := range more {
		v[k] = x
	}
	return v
}

func openRow(more parsertest.Vals) parsertest.Vals {
	return with(parsertest.Vals{"thread_key": annID, "timestamp_ms": fakeStamp, "message_id": "mid.1", "text": "hi", "sender_id": annID, "send_status_v2": int64(2)}, more)
}

// twoPeople is a conversation of the owner and Ann. The rows of contacts answer for whoever is asked: only names come from them.
func twoPeople() parsertest.Joins {
	return parsertest.Joins{
		tblUser: {{"id": int64(1), "facebook_user_id": ownerID}}, tblThreads: {{"thread_key": annID, "thread_type": int64(threadPair)}},
		tblMembers: {{"thread_key": annID, "contact_id": ownerID}, {"thread_key": annID, "contact_id": annID}},
	}
}

func stateOf(r records.Record, key string) any { return parsertest.RawOf(r)[key] }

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
		{"no account", nil, func(j parsertest.Joins) { delete(j, tblUser) }, nil, "unknown", true},
		{"unreadable account", nil, func(j parsertest.Joins) { j[tblUser][0]["facebook_user_id"] = blob }, nil, "unknown", true},
		{"unreadable member", nil, func(j parsertest.Joins) { j[tblMembers][1]["contact_id"] = blob }, nil, "in", true},
		{"the owner is no member", nil, func(j parsertest.Joins) { j[tblMembers] = j[tblMembers][1:] }, nil, "in", true},
		{"the owner alone", nil, func(j parsertest.Joins) { j[tblMembers] = j[tblMembers][:1] }, nil, "in", true},
		{"two rows of the conversation", nil, func(j parsertest.Joins) { j[tblThreads] = append(j[tblThreads], j[tblThreads]...) }, []any{tblThreads}, "in", false},
		{"unreadable conversation", parsertest.Vals{"thread_key": blob}, func(parsertest.Joins) {}, []any{tblThreads}, "in", true},
		{"a sender who is no member", parsertest.Vals{"sender_id": int64(77)}, func(parsertest.Joins) {}, nil, "in", true},
		{"no sender", parsertest.Vals{"sender_id": nil}, func(parsertest.Joins) {}, nil, "unknown", true},
	} {
		joins := twoPeople()
		tc.change(joins)
		r := mapNew(t, tblMessages, openRow(tc.row), joins)
		got, _ := stateOf(r, "join_undecided").([]any)
		if !slices.Equal(got, tc.undecided) || r.Payload["direction"] != tc.direction || (r.Payload["participants_unknown"] == true) != tc.partial || r.Body != "hi" {
			t.Errorf("%s: undecided %v, %v", tc.name, got, r.Payload)
		}
	}
}

// Only the types that were seen say that a conversation has two people.
func TestAnotherTypeOfConversationIsNoStatement(t *testing.T) {
	j := twoPeople()
	j[tblThreads][0]["thread_type"] = int64(2)
	r := mapNew(t, tblMessages, openRow(nil), j)
	th, _ := r.Payload["thread"].(map[string]any)
	if _, said := th["group"]; said || stateOf(r, "thread_type") != int64(2) {
		t.Errorf("%v", r.Payload)
	}
}

// Many rows can name one message. A few of its attachments are read; the others are counted.
func TestAttachmentsAreBoundedAndCounted(t *testing.T) {
	for table, of := range map[string]struct {
		joined string
		row    parsertest.Vals
		one    parsertest.Vals
	}{
		tblMessages: {tblAttachments, openRow(nil), parsertest.Vals{"message_id": "mid.1", "attachment_type": int64(attachmentImage), "attachment_fbid": "1"}},
		tblClient: {
			tblClientAttachments,
			parsertest.Vals{"text": "hi", "message_content_type": int64(clientMedia)},
			parsertest.Vals{"pk": int64(1), "message_pk": int64(1), "attachment_type": int64(attachmentImage), "persistent_id": "1"},
		},
	} {
		j := twoPeople()
		j[of.joined] = slices.Repeat([]parsertest.Vals{of.one}, 5000)
		r := mapNew(t, table, of.row, j)
		cards, _ := stateOf(r, "attachment_details").([]any)
		files, _ := r.Payload["attachments"].([]any)
		if len(cards) != maxFiles || len(files) != maxFiles || stateOf(r, "attachment_details_total") != int64(5000) {
			t.Errorf("%s: %d details, %d files, of %v", table, len(cards), len(files), stateOf(r, "attachment_details_total"))
		}
	}
	r := mapOld(t, parsertest.Vals{"attachments": "[" + strings.Repeat(`{"id":"1"},`, 4999) + `{"id":"1"}]`}, nil)
	if cards, _ := stateOf(r, "attachment_details").([]any); len(cards) != maxFiles || stateOf(r, "attachment_details_total") != int64(5000) {
		t.Errorf("old store: %d of %v", len(cards), stateOf(r, "attachment_details_total"))
	}
}

// A place is a position only when the link holds two numbers that can be one.
func TestAPlaceHasAPositionOrSaysWhyNot(t *testing.T) {
	for link, state := range map[string]any{"52.5,-13.25": nil, "152.5,13": message.CoordinatesInvalid, "here,there": message.CoordinatesInvalid, "": message.CoordinatesMissing, "NaN,1": message.CoordinatesInvalid} {
		j := twoPeople()
		j[tblAttachments] = []parsertest.Vals{{"message_id": "mid.1", "attachment_type": int64(attachmentCard), "attachment_fbid": "9", "default_cta_type": "xma_live_location_sharing"}}
		j[tblLinks] = []parsertest.Vals{{"message_id": "mid.1", "attachment_fbid": "8", "native_url": "1,1"}, {"message_id": "mid.1", "attachment_fbid": "9", "native_url": link}}
		r := mapNew(t, tblMessages, openRow(nil), j)
		places, _ := r.Payload["locations"].([]any)
		if len(places) != 1 {
			t.Fatalf("%q: %v", link, r.Payload)
		}
		p, _ := places[0].(map[string]any)
		if p["coordinate_state"] != state || state == nil && (p["latitude"] != 52.5 || p["longitude"] != -13.25) || state != nil && p["latitude"] != nil {
			t.Errorf("%q: %v", link, p)
		}
	}
}

// Who called is said only when the store says it, and a call without a duration has no time that is an end.
func TestCalls(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		direction, state, seconds  any
		change                     func(parsertest.Joins)
		wantWay, wantOutcome, from any
		end                        any
	}{
		{"out", int64(callOut), int64(callConnected), int64(5), nil, "out", call.OutcomeAnswered, "1001", "end"},
		{"in", int64(callIn), int64(callConnectedSafe), int64(5), nil, "in", call.OutcomeAnswered, "1002", "end"},
		{"missed", int64(callIn), int64(callMissed), int64(0), nil, "in", call.OutcomeMissed, "1002", nil},
		{"unanswered", int64(callOut), int64(callUnanswered), nil, nil, "out", call.OutcomeUnknown, "1001", nil},
		{"connected without a duration", int64(callOut), int64(callConnected), int64(0), nil, "out", call.OutcomeUnknown, "1001", nil},
		{"a duration that is none", int64(callOut), int64(callConnected), int64(-5), nil, "out", call.OutcomeUnknown, "1001", nil},
		{"in, from one of several", int64(callIn), int64(callConnected), int64(5), func(j parsertest.Joins) {
			j[tblMembers] = append(j[tblMembers], parsertest.Vals{"thread_key": annID, "contact_id": int64(1003)})
		}, "unknown", call.OutcomeAnswered, nil, "end"},
		{"whose store is unknown", int64(callOut), int64(callConnected), int64(5), func(j parsertest.Joins) { delete(j, tblUser) }, "unknown", call.OutcomeAnswered, nil, "end"},
		{"another direction", int64(9), int64(callMissed), nil, nil, "unknown", call.OutcomeUnknown, nil, nil},
	} {
		j := twoPeople()
		if tc.change != nil {
			tc.change(j)
		}
		r := mapNew(t, tblCalls, parsertest.Vals{
			"thread_key": annID, "call_media_type": int64(callVideo), "call_state": tc.state, "call_direction": tc.direction, "call_timestamp_ms": fakeStamp, "call_duration": tc.seconds,
		}, j)
		from, _ := stateOf(r, "from").(map[string]any)
		var id any
		if from != nil {
			id = from["id"]
		}
		if r.Payload["direction"] != tc.wantWay || r.Payload["outcome"] != tc.wantOutcome || id != tc.from || stateOf(r, "time_of") != tc.end || r.Payload["kind"] != call.KindVideo || r.TimeEnd != nil {
			t.Errorf("%s: from %v, %v", tc.name, id, r.Payload)
		}
	}
}

// The person of an encrypted message is found over a number of the phone. Without the account behind it nobody is named.
func TestAnEncryptedSenderWithoutAnAccountIsNobody(t *testing.T) {
	row := parsertest.Vals{"text": "hi", "sender_contact_pk": int64(2), "message_content_type": int64(clientText), "send_status": int64(2)}
	r := mapNew(t, tblClient, row, twoPeople())
	if stateOf(r, "sender_state") != statePerson || stateOf(r, "sender_contact_pk") != int64(2) || stateOf(r, "from") != nil || r.Payload["status"] != nil || r.Payload["direction"] != "unknown" {
		t.Errorf("no row: %v", r.Payload)
	}
	j := twoPeople()
	j[tblClientAccounts] = slices.Repeat([]parsertest.Vals{{"client_contact_pk": int64(2), "server_contact_id": annID}}, 2)
	r = mapNew(t, tblClient, row, j)
	if got, _ := stateOf(r, "join_undecided").([]any); !slices.Contains(got, any(tblClientAccounts)) || stateOf(r, "from") != nil {
		t.Errorf("two rows: %v", r.Payload)
	}
}

// A damaged list is no empty list, and does not cost the message.
func TestDamagedCellsOfTheOldStore(t *testing.T) {
	for _, tc := range []struct{ col, value, key, want string }{
		{"attachments", "[{", "attachments_state", "unreadable"},
		{"attachments", "{}", "attachments_state", stateNotRead},
		{"shares", "nope", "shares_state", "unreadable"},
		{"sender", "{", "sender_state", "unreadable"},
		{"coordinates", "{}", "coordinates_state", stateNotRead},
	} {
		if r := mapOld(t, parsertest.Vals{tc.col: tc.value}, nil); stateOf(r, tc.key) != tc.want || r.Body != "hi" {
			t.Errorf("%s = %s: %v", tc.col, tc.value, r.Payload)
		}
	}
	r := mapOld(t, parsertest.Vals{"msg_type": int64(oldEvent), "generic_admin_message_extensible_data": `{"event":`}, nil)
	if r.Type != message.Type || stateOf(r, "generic_admin_message_extensible_data_state") != "unreadable" || r.Body != "hi" {
		t.Errorf("%v", r.Payload)
	}
}

// A key that is no account names nobody, and only a conversation of two says whose the store is.
func TestTheOwnerOfTheOldStore(t *testing.T) {
	for key, want := range map[string]any{pairKey: "1001", "ONE_TO_ONE:1002": nil, "ONE_TO_ONE:x:1001": nil, "ONE_TO_ONE:1002:1001:7": nil, "GROUP:1001": nil, "": nil} {
		if r := mapOld(t, parsertest.Vals{"thread_key": key}, nil); stateOf(r, "owner") != want {
			t.Errorf("%q: owner %v, want %v", key, stateOf(r, "owner"), want)
		}
	}
	r := mapOld(t, parsertest.Vals{"sender": `{"user_key":"PHONE_CONTACT:7","name":"Somebody"}`}, nil)
	from, _ := stateOf(r, "from").(map[string]any)
	if from["id"] != nil || from["user_key"] != "PHONE_CONTACT:7" || r.Payload["direction"] != "unknown" {
		t.Errorf("%v", r.Payload)
	}
}

// The largest lists of the longest texts still fit in one record.
func TestTheLargestMessageFitsInARecord(t *testing.T) {
	wide := strings.Repeat("\x01", 300<<10)
	j := twoPeople()
	for i := range 100 {
		j[tblAttachments] = append(j[tblAttachments], parsertest.Vals{
			"message_id": "mid.1", "attachment_type": int64(1 + i%2*6), "attachment_fbid": strings.Repeat("\x01", 1000) + strconv.Itoa(i), "filename": wide, "playable_url_mime_type": wide,
			"default_cta_type": "xma_live_location_sharing", "title_text": wide, "subtitle_text": wide, "description_text": wide,
		})
	}
	j[tblThreads][0]["thread_name"] = wide
	parsertest.AssertStorable(t, mapNew(t, tblMessages, openRow(parsertest.Vals{"text": wide, "reply_message_text": wide, "offline_threading_id": wide}), j))
	item := `{"id":"` + strings.Repeat("a", 1000) + `","filename":"` + strings.Repeat("b", 5000) + `"},`
	parsertest.AssertStorable(t, mapOld(t, parsertest.Vals{"text": wide, "send_error": wide, "sticker_id": wide, "attachments": "[" + strings.Repeat(item, 100) + "{}]"}, nil))
}
