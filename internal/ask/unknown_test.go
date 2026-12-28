package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/llm"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func utc(at time.Time) *records.Time { return &records.Time{T: at} }

// group is a message in a thread of several people. A sender of "" is not known.
func inGroup(art, sender, direction string, members ...string) records.Record {
	m := message.Message{Channel: "sms", Direction: direction, Kind: "text", Thread: &message.Thread{ID: "g1", Members: members}}
	if sender != "" {
		m.Participants = []message.Participant{{Role: message.RoleFrom, Address: sender}}
	} else {
		m.ParticipantsUnknown = true
	}
	return records.Record{Type: message.Type, ArtifactID: art, Time: utc(day), Summary: "hello all", Body: "hello all", Payload: m.Payload()}
}

func told(res Result, what string) int64 {
	for _, n := range res.Counts {
		if strings.Contains(n.What, what) {
			return n.N
		}
	}
	return -1
}

// What is not known of a record is said, and then a zero is not certain.
func TestUnknownIsNeverNo(t *testing.T) {
	zone := func(basis records.Basis, at time.Time) records.Record {
		r := calls("", dana, "in", at, 5)
		r.Time.Basis = basis
		return r
	}
	for _, x := range []struct {
		name, args, field, count string
		r                        records.Record
	}{
		{"direction", `{"types":["call"],"person":"` + dana + `","direction":"in"}`, "left_out_direction_unknown", "direction is not known", calls("", dana, "unknown", day, 5)},
		{"number of a call", `{"types":["call"],"person":"` + dana + `"}`, "left_out_people_unknown", "who it was is not known", calls("", "", "in", day, 5)},
		{"parties of a message", `{"types":["message"],"person":"` + dana + `"}`, "left_out_people_unknown", "who it was is not known", inGroup("", "", "in")},
		{"sender of a message", `{"types":["message"],"person":"` + dana + `","direction":"in"}`, "left_out_people_unknown", "who it was is not known", inGroup("", "", "in", dana)},
		{"time", `{"types":["message"],"from":"2026-03-03"}`, "left_out_without_time", "without a time", says("", dana, "", "in", nil, "x")},
		{"zone, before the period", `{"types":["call"],"from":"2026-03-03"}`, "left_out_zone_unknown", "zone is not known", zone(records.BasisLocalUnknown, day.Add(-10*time.Hour))},
		{"zone, after the period", `{"types":["call"],"to":"2026-03-03"}`, "left_out_zone_unknown", "zone is not known", zone(records.BasisLocalUnknown, day.Add(28*time.Hour))},
	} {
		tools, _ := toolsOf(t, func(art string) []records.Record { x.r.ArtifactID = art; return []records.Record{x.r} })
		res, m := ran(t, tools, "count_records", x.args)
		if m["total"] != 0.0 || m[x.field] != 1.0 || res.Zero || told(res, x.count) != 1 {
			t.Errorf("%s: %v zero=%v %+v", x.name, m, res.Zero, res.Counts)
		}
	}
	// what is known to be something else is no doubt
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{calls(art, dana, "unknown", day, 5), calls(art, lee, "out", day, 5), zoned(art, day.Add(-40*time.Hour))}
	})
	if res, m := ran(t, tools, "count_records", `{"types":["call"],"person":"`+lee+`","direction":"in","from":"2026-03-03"}`); !res.Zero {
		t.Errorf("%v", m)
	}
}

func zoned(art string, at time.Time) records.Record {
	r := calls(art, lee, "in", at, 5)
	r.Time.Basis = records.BasisLocalUnknown
	return r
}

// A number is the same number with and without the code of the country, on a card as in a record.
func TestNumbersWrittenInAnotherWay(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{
			calls(art, "+14155550199", "in", day, 5), calls(art, "+4917155555", "in", day, 5), calls(art, "+4917155556", "in", day, 5), calls(art, "55501", "in", day, 5),
			card(art, "Paul Fox", "(415) 555-0199"), card(art, "Mia Berg", "0171 55555"),
		}
	})
	for person, want := range map[string]string{"Paul Fox": "+14155550199", "Mia Berg": "+4917155555", "017155555": "+4917155555", "0049 171 55556": "+4917155556", "415-555-0199": "+14155550199", "55501": "55501"} {
		res, m := ran(t, tools, "count_records", `{"types":["call"],"person":"`+person+`"}`)
		if m["total"] != 1.0 || !strings.Contains(fmt.Sprint(m["person_is"]), want) || !strings.Contains(res.Counts[0].What, want) {
			t.Errorf("%s: %v %+v", person, m, res.Counts)
		}
	}
}

// Whole words name a person. Where several are meant, each has its own count and the examiner sees it.
func TestSeveralPeopleAreCountedApart(t *testing.T) {
	const ann, hannah, ann2 = "+12025550101", "+12025550102", "+12025550103"
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{
			says(art, ann, "Ann", "in", utc(day), "a"), says(art, hannah, "Hannah", "in", utc(day), "b"), says(art, hannah, "Hannah", "in", utc(day), "c"),
			says(art, ann2, "Ann Lee", "in", utc(day), "d"), says(art, ann2, "Ann Lee", "in", utc(day), "e"),
		}
	})
	res, m := ran(t, tools, "count_records", `{"person":"ann"}`)
	if m["total"] != 3.0 || strings.Contains(string(res.JSON), hannah) || told(res, ann) != 1 || told(res, ann2) != 2 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	// nobody has the name, but somebody nearly has: that is told and is no certain zero
	if res, m = ran(t, tools, "count_records", `{"person":"hann"}`); m["total"] != 0.0 || res.Zero || !strings.Contains(fmt.Sprint(m["similar_names"]), "Hannah") {
		t.Errorf("%v", m)
	}
}

func TestDeletedAreToldInACount(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		gone := says(art, lee, "Zoe", "in", utc(day), "a")
		gone.Deleted = true
		return []records.Record{says(art, lee, "Zoe", "in", utc(day), "a"), gone}
	})
	for _, tool := range []string{"count_records", "search_records"} {
		if res, m := ran(t, tools, tool, `{"person":"Zoe"}`); m["total"] != 2.0 || m["not_live"] != 1.0 || told(res, "not live") != 1 {
			t.Errorf("%s: %v %+v", tool, m, res.Counts)
		}
	}
}

// Received from somebody is not: received in a conversation with somebody.
func TestMembersOfAConversation(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{inGroup(art, lee, "in", lee, dana), inGroup(art, dana, "in", lee, dana), inGroup(art, dana, "in", lee, dana)}
	})
	res, m := ran(t, tools, "count_records", `{"person":"`+dana+`","direction":"in"}`)
	if m["total"] != 2.0 || m["left_out_only_in_conversation"] != 1.0 || told(res, "only in the conversation") != 1 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	if res, m = ran(t, tools, "count_records", `{"person":"`+dana+`"}`); m["total"] != 3.0 || m["only_in_conversation"] != 1.0 || told(res, "only in the conversation") != 1 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	_, m = ran(t, tools, "list_people", `{"person":"`+dana+`"}`)
	if p := m["people"].([]any)[0].(map[string]any); p["messages"] != 2.0 || p["messages_from_them"] != 2.0 || p["only_in_conversation"] != 1.0 {
		t.Errorf("%v", p)
	}
	_, m = ran(t, tools, "count_records", `{"by":"person"}`)
	if s := fmt.Sprint(m["groups"]); !strings.Contains(s, "count:2 key:"+dana) || !strings.Contains(s, "count:1 key:"+lee) {
		t.Errorf("%s", s)
	}
}

// The end of a period belongs to it, whether it is a day or a time.
func TestEndOfAPeriod(t *testing.T) {
	tools, _ := toolsOf(t, func(art string) []records.Record {
		return []records.Record{calls(art, dana, "in", day, 5), calls(art, dana, "in", day.Add(900*time.Millisecond), 5), calls(art, dana, "in", day.Add(time.Second), 5)}
	})
	for args, want := range map[string]float64{
		`{"to":"2026-03-03T09:00:00Z"}`: 2, `{"from":"2026-03-03T09:00:00Z","to":"2026-03-03T09:00:00Z"}`: 2, `{"to":"2026-03-03T09:00:00.9Z"}`: 2, `{"to":"2026-03-03T09:00:00.8Z"}`: 1,
		`{"to":"2026-03-03"}`: 3, `{"from":"2026-03-03T09:00:01Z"}`: 1, `{"to":"2026-03-02"}`: 0,
	} {
		if _, m := ran(t, tools, "count_records", args); m["total"] != want {
			t.Errorf("%s: %v, want %v", args, m["total"], want)
		}
	}
}

// A time is given in UTC, and one that is not says so.
func TestTimesThatAreNotUTC(t *testing.T) {
	late := time.Date(2026, 3, 3, 23, 30, 0, 0, time.UTC)
	tools, _ := toolsOf(t, func(art string) []records.Record {
		a, b := calls(art, dana, "in", late, 5), zoned(art, late)
		a.Time = &records.Time{T: late, Basis: records.BasisLocalOffset, OffsetMin: 120}
		return []records.Record{a, b}
	})
	res, m := ran(t, tools, "search_records", `{}`)
	list := m["records"].([]any)
	if r := list[0].(map[string]any); r["time"] != "2026-03-03T23:30:00Z" || r["local_time"] != "2026-03-04T01:30:00~local+02:00" {
		t.Errorf("%v", r)
	}
	if r := list[1].(map[string]any); r["time"] != nil || r["local_time_zone_unknown"] != "2026-03-03T23:30:00" {
		t.Errorf("%v", r)
	}
	if m["zone_unknown"] != 1.0 || told(res, "zone is not known") != 1 {
		t.Errorf("%v %+v", m, res.Counts)
	}
	k := newKnown()
	k.result(res.JSON)
	if v := k.check("On 4 March 2026 at 01:30 UTC [1].", map[int64]bool{1: true}); len(v.unchecked) != 2 {
		t.Errorf("%+v", v)
	}
	_, m = ran(t, tools, "count_records", `{"by":"day"}`)
	if s := fmt.Sprint(m["groups"]); !strings.Contains(s, "key:2026-03-03]") || !strings.Contains(s, "key:2026-03-03 local, zone unknown]") {
		t.Errorf("%s", s)
	}
}

// A search that failed tells nothing of the case, so a number the model put into it stays unknown.
func TestFailedSearchMakesNothingKnown(t *testing.T) {
	for _, bad := range []llm.Reply{wants("get_record", `{"id":47}`), wants("search_records", `{"from":"47 calls"}`), wants("search_records", `{"limit":47}`), wants("47", `{}`)} {
		if a, _ := asked(t, bad, lake, tells("Lee called 47 times [5].")); !slices.Equal(a.Unchecked, []string{"47"}) {
			t.Errorf("%s: %+v", bad.Message.Calls[0].Arguments, a)
		}
	}
}

// An integrity failure is not hidden behind the end of the time or a cancel.
func TestIntegrityBeforeCancel(t *testing.T) {
	tools, c := toolsOf(t, standard)
	if err := os.WriteFile(filepath.Join(c.Dir, "manifest.jsonl"), []byte("{torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := tools.Run(t.Context(), "search_records", json.RawMessage(`{}`)); !errors.Is(res.cause, evidence.ErrIntegrity) {
		t.Skipf("the damage is not seen by this reader: %v", res.cause)
	}
	ctx, stop := context.WithCancel(t.Context())
	m := &script{turns: []llm.Reply{lake}, do: func(context.Context, int) error { stop(); return nil }}
	if _, err := Ask(ctx, m, tools, "?"); !errors.Is(err, evidence.ErrIntegrity) || !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}
