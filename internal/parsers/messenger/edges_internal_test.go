package messenger

import (
	"net/url"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func shared(inner string) parsertest.Vals {
	return parsertest.Vals{"shares": `[{"name":"A","href":"https://l.invalid/l.php?u=` + url.QueryEscape(inner) + `&h=x"}]`}
}

// Only a map link with two numbers is a place, and nothing in it says that the place is a live one.
func TestALinkIsAPlaceOnlyOnAMapWithNumbers(t *testing.T) {
	for inner, lat := range map[string]any{
		"https://maps.invalid/maps?q=52.5%2C13.4&hl=en":          52.5,
		"https://maps.invalid/?q=52.5,13.4":                      52.5,
		"https://www.invalid/search?q=cats%2Cdogs":               nil,
		"https://www.invalid/search?q=10,20":                     nil,
		"https://maps.invalid/?q=Example%20Street%201%2C%20Town": nil,
		"https://maps.invalid/?q=152.5,13.4":                     nil,
		"https://maps.invalid/?q=NaN,13.4":                       nil,
	} {
		r := mapOld(t, shared(inner), nil)
		places, _ := r.Payload["locations"].([]any)
		if lat == nil {
			if len(places) != 0 || stateOf(r, "content_state") != stateNotRead || r.Payload["kind"] != message.KindText {
				t.Errorf("%s: %v", inner, r.Payload)
			}
			continue
		}
		if len(places) != 1 {
			t.Errorf("%s: %v", inner, r.Payload)
			continue
		}
		if p, _ := places[0].(map[string]any); p["kind"] != message.LocationUnknown || p["latitude"] != lat || p["longitude"] != 13.4 {
			t.Errorf("%s: %v", inner, p)
		}
	}
}

// The number of a conversation stays when its row is gone: it is all that groups the messages of a deleted one.
func TestTheNumberOfAnEncryptedConversationStays(t *testing.T) {
	r := mapNew(t, tblClient, parsertest.Vals{"text": "hi", "thread_pk": int64(9)}, nil)
	if stateOf(r, "thread_pk") != int64(9) || stateOf(r, "thread_state") != stateNoThread {
		t.Errorf("message: %v", r.Payload)
	}
	for _, table := range []string{tblClientReactions, tblClientReactions2} {
		r = mapNew(t, table, parsertest.Vals{"thread_pk": int64(9), "message_pk": int64(88), "reaction": "x"}, nil)
		if stateOf(r, "thread_pk") != int64(9) || stateOf(r, "thread_state") != stateNoThread || stateOf(r, "target_state") != stateNoTarget {
			t.Errorf("%s: %v", table, r.Payload)
		}
	}
	r = mapNew(t, tblClientReactions2, parsertest.Vals{"thread_pk": []byte{1}, "message_pk": int64(88), "reaction": "x"}, nil)
	if got, _ := stateOf(r, "join_undecided").([]any); !slices.Contains(got, any(tblClientThreads)) {
		t.Errorf("unreadable: %v", r.Payload)
	}
}

// A group with one member left does not say who called.
func TestACallInAGroupOfOneOtherNamesNobody(t *testing.T) {
	for _, change := range []func(parsertest.Joins){
		func(j parsertest.Joins) { j[tblThreads][0]["thread_type"] = int64(2) },
		func(j parsertest.Joins) { delete(j, tblThreads) },
	} {
		for _, way := range []int64{callIn, callOut} {
			j := twoPeople()
			change(j)
			r := mapNew(t, tblCalls, parsertest.Vals{
				"thread_key": annID, "call_media_type": int64(callAudio), "call_state": int64(callMissed), "call_direction": way, "call_timestamp_ms": fakeStamp,
			}, j)
			want := map[int64]any{callIn: call.DirUnknown, callOut: call.DirOut}[way]
			if r.Payload["direction"] != want || r.Payload["address"] != nil || way == callIn && stateOf(r, "from") != nil {
				t.Errorf("%v", r.Payload)
			}
		}
	}
}

func TestAnUnreadableTypeOfACardIsNoZero(t *testing.T) {
	for _, bad := range []any{nil, []byte{1}} {
		j := twoPeople()
		j[tblClientAttachments] = []parsertest.Vals{{"pk": int64(1), "message_pk": int64(1), "attachment_type": int64(attachmentCard)}}
		j[tblClientCards] = []parsertest.Vals{{"attachment_pk": int64(1), "target_type": bad, "title_text": "T"}}
		r := mapNew(t, tblClient, parsertest.Vals{"message_content_type": int64(clientCard)}, j)
		cards, _ := stateOf(r, "attachment_details").([]any)
		if len(cards) != 1 {
			t.Fatalf("%v", r.Payload)
		}
		d, _ := cards[0].(map[string]any)
		if _, there := d["target_type"]; there || d["title_text"] != "T" || stateOf(r, "content_state") != stateNotRead {
			t.Errorf("%v: %v", bad, r.Payload)
		}
	}
}

func TestAMemberOfUnreadableTypeLeavesTheListOpen(t *testing.T) {
	member := func(id string, typ any) parsertest.Vals {
		return parsertest.Vals{"thread_key": pairKey, "user_key": "FACEBOOK:" + id, "type": typ}
	}
	for _, tc := range []struct {
		typ  any
		open bool
	}{{[]byte{1}, true}, {nil, true}, {"REQUEST", false}} {
		r := mapOld(t, nil, parsertest.Joins{tblOldMembers: {member("1001", "PARTICIPANT"), member("1002", "PARTICIPANT"), member("1003", tc.typ)}})
		if (r.Payload["participants_unknown"] == true) != tc.open {
			t.Errorf("%v: %v", tc.typ, r.Payload)
		}
	}
}

// A card can have several links. The one it names is its own; without a name different positions decide nothing.
func TestThePositionOfACardWithSeveralLinks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		want      any
		urls      [2]string
		lat       any
		undecided bool
	}{
		{"named", int64(2), [2]string{"1,1", "50,8"}, 50.0, false},
		{"named after another", int64(2), [2]string{"fb://a?b=c,d", "50,8"}, 50.0, false},
		{"not named and different", nil, [2]string{"1,1", "50,8"}, nil, true},
		{"not named and the same", nil, [2]string{"50,8", "50,8"}, 50.0, false},
		{"not named and one position", nil, [2]string{"fb://a?b=c,d", "50,8"}, 50.0, false},
	} {
		j := twoPeople()
		j[tblAttachments] = []parsertest.Vals{{"message_id": "mid.1", "attachment_type": int64(attachmentCard), "attachment_fbid": "9", "default_cta_type": "xma_live_location_sharing", "default_cta_id": tc.want}}
		for i, link := range tc.urls {
			j[tblLinks] = append(j[tblLinks], parsertest.Vals{"cta_id": int64(i + 1), "message_id": "mid.1", "attachment_fbid": "9", "native_url": link})
		}
		r := mapNew(t, tblMessages, openRow(nil), j)
		places, _ := r.Payload["locations"].([]any)
		if len(places) != 1 {
			t.Fatalf("%s: %v", tc.name, r.Payload)
		}
		p, _ := places[0].(map[string]any)
		got, _ := stateOf(r, "join_undecided").([]any)
		if p["latitude"] != tc.lat || slices.Contains(got, any(tblLinks)) != tc.undecided {
			t.Errorf("%s: %v, undecided %v", tc.name, p, got)
		}
	}
}

func TestAMediaMessageWithoutItsFileSaysSo(t *testing.T) {
	for typ, state := range map[int64]any{clientText: nil, clientMedia: stateNotRead, clientCard: stateNotRead} {
		r := mapNew(t, tblClient, parsertest.Vals{"text": "caption", "message_content_type": typ}, nil)
		if stateOf(r, "content_state") != state || r.Body != "caption" {
			t.Errorf("type %d: %v", typ, r.Payload)
		}
	}
}

func TestJSONOfAnotherShapeIsStated(t *testing.T) {
	if r := mapOld(t, parsertest.Vals{"sender": "[1]"}, nil); stateOf(r, "sender_state") != stateNotRead {
		t.Errorf("sender: %v", r.Payload)
	}
	r := mapOld(t, parsertest.Vals{"msg_type": int64(oldEvent), "generic_admin_message_extensible_data": "[]"}, nil)
	if stateOf(r, "generic_admin_message_extensible_data_state") != stateNotRead {
		t.Errorf("event: %v", r.Payload)
	}
	for value, want := range map[string][2]any{`"35"`: {nil, stateNotRead}, "-5": {int64(-5), nil}, "35": {int64(35), nil}, "null": {nil, nil}, "1.5": {nil, stateNotRead}} {
		r := mapOld(t, parsertest.Vals{"msg_type": int64(oldEvent), "generic_admin_message_extensible_data": `{"event":"one_on_one_call_ended","call_duration":` + value + `}`}, nil)
		if got := [2]any{stateOf(r, "call_duration"), stateOf(r, "call_duration_state")}; got != want || r.Type != call.Type {
			t.Errorf("%s: %v", value, r.Payload)
		}
	}
}

func TestAReactionWithoutAReactionSaysSo(t *testing.T) {
	r := mapNew(t, tblClientReactions2, parsertest.Vals{"reaction": nil, "authoritative_reaction": "y", "has_pending_optimistic_reaction": int64(1)}, nil)
	if stateOf(r, "content_state") != stateNotRead || stateOf(r, "authoritative_reaction") != "y" || stateOf(r, "has_pending_optimistic_reaction") != int64(1) {
		t.Errorf("%v", r.Payload)
	}
	r = mapNew(t, tblClientReactions2, parsertest.Vals{"reaction": "y", "authoritative_reaction": "y"}, nil)
	if stateOf(r, "content_state") != nil || stateOf(r, "authoritative_reaction") != nil {
		t.Errorf("%v", r.Payload)
	}
}
