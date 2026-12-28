package ask

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// These are mistakes a real model made because a result did not say enough.

const own = "+12025550100"

func sent(art, from, direction string, at time.Time, to ...string) records.Record {
	m := message.Message{Channel: "sms", Direction: direction, Kind: "text", Participants: []message.Participant{{Role: message.RoleFrom, Address: from}}}
	for _, a := range to {
		m.Participants = append(m.Participants, message.Participant{Role: message.RoleTo, Address: a})
	}
	return records.Record{Type: message.Type, ArtifactID: art, Time: utc(at), Summary: "hotel is booked", Body: "hotel is booked", Payload: m.Payload()}
}

func one(t *testing.T, m map[string]any, list string) map[string]any {
	t.Helper()
	l, _ := m[list].([]any)
	if len(l) != 1 {
		t.Fatalf("%s: %v", list, m)
	}
	return l[0].(map[string]any)
}

// Four people were named as the senders of one message.
func TestWhoSentIsSaid(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{sent(art, dana, "in", day, own, lee), inGroup(art, "", "in", lee), calls(art, dana, "in", day, 5), calls(art, dana, "out", day, 5), calls(art, dana, "unknown", day, 5)}
	})
	for id, want := range map[int]string{
		1: fmt.Sprintf(`"from":["%s"],"to":["%s","%s"]`, dana, own, lee),
		2: fmt.Sprintf(`"sender_unknown":true,"only_in_conversation":["%s"]`, lee),
		3: fmt.Sprintf(`"from":["%s"]`, dana),
		4: fmt.Sprintf(`"to":["%s"]`, dana),
		5: fmt.Sprintf(`"people":["%s"]`, dana),
	} {
		res := tools.Run(t.Context(), "get_record", json.RawMessage(fmt.Sprintf(`{"id":%d}`, id)))
		if !strings.Contains(string(res.JSON), want) {
			t.Errorf("record %d: %s\nlacks %s", id, res.JSON, want)
		}
	}
}

// "Nothing was found" for a number that is in the case, and an old message for the last one: the words of a record are not
// the people it is with. So the name or number alone is taken for the person, and the result says so.
func TestPersonAsText(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{
			calls(art, dana, "in", day, 5), card(art, "Dana Reyes", dana), card(art, "Jo Winter", "+13035550166"),
			says(art, lee, "Lee Park", "in", utc(day), "call 303-555-0166, Dana Reyes said"),
		}
	})
	for text, total := range map[string]float64{"(202) 555-0111": 2, "303-555-0166": 1, "Dana Reyes": 2, "jo winter": 1, "Lee Park": 1} {
		for _, tool := range []string{"search_records", "count_records"} {
			args, _ := json.Marshal(map[string]string{"text": text})
			_, m := ran(t, tools, tool, string(args))
			if m["total"] != total || !strings.Contains(fmt.Sprint(m["searched"]), `person "`+text) || m["note"] == nil {
				t.Errorf("%s %s: %v", tool, text, m)
			}
		}
	}
	if _, m := ran(t, tools, "count_records", `{"text":"Dana Reyes","sender":"Dana Reyes"}`); m["total"] != 1.0 {
		t.Errorf("said twice: %v", m)
	}
	if _, m := ran(t, tools, "count_records", `{"text":"Dana Reyes","sender":"Lee Park"}`); m["total"] != 1.0 || !strings.Contains(fmt.Sprint(m["searched"]), `text "Dana Reyes"`) {
		t.Errorf("words in what somebody else wrote: %v", m)
	}
	// in quotation marks it is meant as words
	for _, text := range []string{"303-555-0166", "Dana Reyes"} {
		args, _ := json.Marshal(map[string]any{"text": `"` + text + `"`, "types": []string{"message"}})
		if _, m := ran(t, tools, "search_records", string(args)); m["total"] != 1.0 {
			t.Errorf("%s: %v", text, m)
		}
	}
	for _, text := range []string{"(999) 555-0000", "Dana", "Dana Reyes said"} { // nobody's number, a word, more than a name
		args, _ := json.Marshal(map[string]string{"text": text})
		ran(t, tools, "count_records", string(args))
	}
}

// A number that is on a card only is somebody's, and the card can be cited.
func TestContactCardsCanBeCited(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{calls(art, dana, "in", day, 5), card(art, "Dana Reyes", "(202) 555-0111"), card(art, "Jo Winter", "+13035550166")}
	})
	for _, said := range []string{"Jo Winter", "303 555 0166"} {
		res, m := ran(t, tools, "list_people", `{"person":"`+said+`"}`)
		if x := one(t, m, "on_contact_cards"); x["name"] != "Jo Winter" || x["address"] != "+13035550166" || x["contact_id"] != 3.0 || !slices.Contains(res.Given, 3) {
			t.Errorf("%s: %v %v", said, m, res.Given)
		}
	}
	res, m := ran(t, tools, "list_people", `{}`)
	if x := one(t, m, "people"); x["contact_id"] != 2.0 || !slices.Contains(res.Given, 2) {
		t.Errorf("%v %v", m, res.Given)
	}
}

// The phone itself was named as the person with the most messages.
func TestOwnAddressIsApart(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{sent(art, own, "out", day, lee), sent(art, lee, "in", day, own), sent(art, dana, "in", day, own)}
	})
	_, m := ran(t, tools, "list_people", `{}`)
	if x := one(t, m, "own_addresses"); x["address"] != own || x["messages"] != 3.0 || m["total"] != 2.0 || strings.Contains(fmt.Sprint(m["people"]), own) {
		t.Errorf("%v", m)
	}
	if _, m = ran(t, tools, "list_people", `{"person":"`+own+`"}`); one(t, m, "own_addresses")["address"] != own || m["total"] != 0.0 {
		t.Errorf("asked for: %v", m)
	}
	_, m = ran(t, tools, "count_records", `{"by":"person"}`)
	if x := one(t, m, "own_addresses"); x["key"] != own || x["count"] != 3.0 || len(m["groups"].([]any)) != 2 {
		t.Errorf("%v", m)
	}
}

// One of sixty equal days was named as the busiest, and the busiest of many could be among those not shown.
func TestLargestGroupIsSaid(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		var l []records.Record
		for i := range 60 {
			l = append(l, calls(art, dana, "in", day.AddDate(0, 0, i), 5))
		}
		return append(l, calls(art, dana, "in", day.AddDate(0, 0, 58), 5))
	})
	_, m := ran(t, tools, "count_records", `{"by":"day"}`)
	if got := fmt.Sprint(m["largest"]); got != "map[count:2 groups:1 keys:[2026-04-30]]" {
		t.Error(got)
	}
	_, m = ran(t, tools, "count_records", `{"by":"day","to":"2026-04-20"}`)
	if got := fmt.Sprint(m["largest"]); got != "map[count:1 groups:49 keys:[2026-03-03 2026-03-04 2026-03-05]]" {
		t.Error(got)
	}
}

// Missed calls could only be guessed from those without a duration.
func TestCountByOutcome(t *testing.T) {
	missed := func(art, outcome string) records.Record {
		c := call.Call{Address: dana, Direction: "in", Outcome: outcome}
		return records.Record{Type: call.Type, ArtifactID: art, Time: utc(day), Summary: "call", Payload: c.Payload()}
	}
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{missed(art, "missed"), missed(art, "missed"), missed(art, "unknown"), calls(art, dana, "in", day, 5), card(art, "Dana", dana)}
	})
	_, m := ran(t, tools, "count_records", `{"by":"outcome"}`)
	got := map[string]any{}
	for _, g := range m["groups"].([]any) {
		g := g.(map[string]any)
		got[g["key"].(string)] = g["count"]
	}
	if fmt.Sprint(got) != "map[answered:1 missed:2 none:1 unknown:1]" {
		t.Errorf("%v", got)
	}
	if _, m = ran(t, tools, "get_record", `{"id":1}`); m["outcome"] != "missed" {
		t.Errorf("%v", m)
	}
}

// The day of the longest call was left out, and the first call was cited with an id nobody gave.
func TestCountNamesFirstLastAndLongest(t *testing.T) {
	tools, _ := toolsOf(t, standard)
	res, m := ran(t, tools, "count_records", `{"types":["call"]}`)
	for name, want := range map[string]string{"first": "1 2026-03-03T09:00:00Z", "last": "4 2026-03-04T09:00:00Z", "longest_call": "2 2026-03-03T18:00:00Z"} {
		x, _ := m[name].(map[string]any)
		if got := fmt.Sprint(x["id"], " ", x["time"]); got != want || !slices.Contains(res.Given, int64(x["id"].(float64))) {
			t.Errorf("%s: %s, want %s, given %v", name, got, want, res.Given)
		}
	}
	if _, m = ran(t, tools, "count_records", `{"types":["contact"]}`); m["first"] != nil || m["last"] != nil {
		t.Errorf("what has no time is neither first nor last: %v", m)
	}
	// what is told of them counts once they are cited, like that of any record
	search := wants("count_records", `{"types":["call"]}`)
	if a, _ := asked(t, search, tells("The longest was on 2026-03-03 at 18:00.")); len(a.Unchecked) != 2 {
		t.Errorf("without a citation: %q", a.Text)
	}
	if a, _ := asked(t, search, tells("The longest was on 2026-03-03 at 18:00 [2].")); len(a.Unchecked) != 0 || a.Struck != 0 {
		t.Errorf("cited: %q", a.Text)
	}
}

// The last of the records shown passed for the last there is.
func TestCutListNamesItsOtherEnd(t *testing.T) {
	tools, _ := toolsOf(t, standard)
	for args, want := range map[string][2]any{
		`{"types":["call"],"limit":2}`:                     {"last", 4.0},
		`{"types":["call"],"limit":2,"newest_first":true}`: {"first", 1.0},
	} {
		res, m := ran(t, tools, "search_records", args)
		x, _ := m[want[0].(string)].(map[string]any)
		if x["id"] != want[1] || !slices.Contains(res.Given, int64(want[1].(float64))) || m["shown"] != 2.0 {
			t.Errorf("%s: %v %v", args, m, res.Given)
		}
	}
	if _, m := ran(t, tools, "search_records", `{"types":["call"]}`); m["first"] != nil || m["last"] != nil {
		t.Errorf("all are shown: %v", m)
	}
}

// "How many did Robin send to the phone" was searched as sent to Robin, since "in" and "out" are seen from the phone.
func TestSenderAndRecipient(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{
			sent(art, own, "out", day, lee), sent(art, own, "out", day, dana), sent(art, own, "out", day, dana), sent(art, lee, "in", day, own),
			calls(art, lee, "in", day, 5), calls(art, lee, "in", day, 5),
		}
	})
	for args, want := range map[string]float64{
		`{"sender":"` + lee + `"}`:                                         3,
		`{"recipient":"` + lee + `"}`:                                      1,
		`{"person":"` + lee + `"}`:                                         4,
		`{"sender":"` + lee + `","recipient":"` + own + `"}`:               3, // the phone itself is no other person
		`{"sender":"` + own + `","recipient":"` + dana + `"}`:              2,
		`{"sender":"` + own + `"}`:                                         3,
		`{"recipient":"` + own + `"}`:                                      3,
		`{"person":"` + lee + `","direction":"in"}`:                        3,
		`{"person":"` + lee + `","sender":"` + lee + `","direction":"in"}`: 3,
		`{"person":"` + lee + `","direction":"unknown"}`:                   0,
	} {
		if _, m := ran(t, tools, "count_records", args); m["total"] != want {
			t.Errorf("%s: %v, want %v", args, m["total"], want)
		}
	}
	// both directions are told, so that their sum does not pass for one of them
	res, m := ran(t, tools, "count_records", `{"person":"`+lee+`"}`)
	if m["sent_by_them"] != 3.0 || m["sent_to_them"] != 1.0 || told(res, "sent by them") != 3 || told(res, "sent to them") != 1 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	_, m = ran(t, tools, "count_records", `{"by":"person"}`)
	for _, g := range m["groups"].([]any) {
		if g := g.(map[string]any); g["key"] == lee && (g["count"] != 4.0 || g["sent_by_them"] != 3.0 || g["sent_to_them"] != 1.0) {
			t.Errorf("%v", g)
		}
	}
}

// The records a result names beside its list are held to its bound too.
func TestNamedRecordsAreBounded(t *testing.T) {
	name := strings.Repeat("\u202e\x01<", 100)
	tools, _ := toolsOf(t, func(art string) []records.Record {
		var l []records.Record
		for i := range 30 {
			m := message.Message{Channel: "sms", Direction: "in", Kind: "text", Participants: []message.Participant{{Role: message.RoleFrom, Address: dana, Name: name}}}
			for j := range 8 {
				m.Participants = append(m.Participants, message.Participant{Role: message.RoleTo, Address: fmt.Sprint(name, j), Name: name})
			}
			l = append(l, records.Record{Type: message.Type, ArtifactID: art, Time: utc(day.AddDate(0, 0, i)), Summary: "x", Body: "x", Payload: m.Payload()})
		}
		return l
	})
	for _, x := range [][2]string{{"count_records", `{}`}, {"count_records", `{"by":"day"}`}, {"count_records", `{"by":"person"}`}, {"search_records", `{"limit":50}`}, {"search_records", `{"newest_first":true}`}, {"list_people", `{}`}} {
		res, m := ran(t, tools, x[0], x[1])
		if len(res.JSON) > maxResult {
			t.Errorf("%v: %d bytes", x, len(res.JSON))
		}
		for _, end := range []string{"first", "last"} {
			if r, ok := m[end].(map[string]any); ok && !slices.Contains(res.Given, int64(r["id"].(float64))) {
				t.Errorf("%v: %s is not given", x, end)
			}
		}
		if x[0] == "count_records" && (m["first"] == nil || m["last"] == nil) {
			t.Errorf("%v: the ends are missing", x)
		}
	}
}

// Only the notes were searched for what 35 messages said, and "nothing was found" passed for certain.
func TestNothingInOneTypeIsNotNothing(t *testing.T) {
	tools, _ := toolsOf(t, standard)
	res, m := ran(t, tools, "search_records", `{"text":"lake house","types":["note"]}`) // the others are shown instead
	if m["total"] != 2.0 || m["searched"] != `records, text "lake house"` || !strings.Contains(fmt.Sprint(m["note"]), "nothing in note") || !slices.Equal(res.Given, []int64{5, 8}) ||
		res.Counts[0] != (Count{`note, text "lake house"`, 0}) || told(res, "records, text") != 2 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	for _, tool := range []string{"search_records", "count_records"} {
		res, m := ran(t, tools, tool, `{"text":"lake house","types":["note"]}`)
		if tool == "count_records" && (m["total"] != 0.0 || m["found_in_other_types"] != 2.0 || res.Zero || told(res, "other types") != 2) {
			t.Errorf("%s: %v zero=%v %+v", tool, m, res.Zero, res.Counts)
		}
		if res, m = ran(t, tools, tool, `{"text":"sea side","types":["note"]}`); m["found_in_other_types"] != nil || !res.Zero {
			t.Errorf("%s: %v", tool, m)
		}
	}
	a, _ := asked(t, wants("count_records", `{"text":"lake house","types":["note"]}`), tells("Nothing was found."))
	if a.Supported {
		t.Error("a nothing that other records contradict is supported")
	}
	if a, _ = asked(t, wants("count_records", `{"text":"lake house","types":["note"]}`), tells("0 notes hold it.")); !a.Supported {
		t.Error("a count of ours is no support")
	}
}
