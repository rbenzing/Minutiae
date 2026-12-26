package chat_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

type row struct{ parse.Row }

func at(sec int64) *records.Time { return &records.Time{T: time.Unix(sec, 0).UTC()} }

func base(locator string, sec int64) chat.Base {
	b := chat.Base{App: "app", Place: rowrun.Place{ArtifactID: "a", Locator: locator}, Row: row{}, Raw: map[string]any{}, Unknown: map[string]any{}}
	if sec > 0 {
		b.Time = at(sec)
	}
	return b
}

var (
	me  = chat.Person{ID: "1", IsOwner: true}
	ann = chat.Person{ID: "2", Name: "Ann", Username: "ann.ex"}
	bob = chat.Person{ID: "3", Username: "bob.ex"}
)

func participants(r records.Record) string {
	var out []string
	list, _ := r.Payload["participants"].([]any)
	for _, p := range list {
		m, _ := p.(map[string]any)
		out = append(out, m["role"].(string)+"="+m["address"].(string))
	}
	return strings.Join(out, " ")
}

// The direction rests on two known accounts; who else took part is stated only when the conversation is wholly known.
func TestMessageDirectionAndPeople(t *testing.T) {
	both := chat.Thread{ID: "t", People: []chat.Person{ann, bob}, Known: true}
	part := chat.Thread{ID: "t", People: []chat.Person{ann}}
	for _, tc := range []struct {
		name      string
		from      *chat.Person
		local     chat.Person
		thread    chat.Thread
		direction string
		people    string
		unknown   bool
		summary   string
	}{
		{"incoming", &ann, me, both, message.DirIn, "from=app:2 to=app:1", false, "Ann"},
		{"outgoing", &me, me, both, message.DirOut, "from=app:1 to=app:2 to=app:3", false, ""},
		{"outgoing, people not all known", &me, me, part, message.DirOut, "from=app:1 to=app:2", true, "Ann"},
		{"no sender", nil, me, both, message.DirUnknown, "", true, ""},
		{"no owner", &ann, chat.Person{}, both, message.DirUnknown, "from=app:2", true, "Ann"},
	} {
		r := chat.Message{Base: base("l", 5), Kind: message.KindText, From: tc.from, Owner: tc.local, Thread: tc.thread, Text: []byte("hi")}.Record()
		if err := message.Validate(r.Payload); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		unknown, _ := r.Payload["participants_unknown"].(bool)
		if r.Payload["direction"] != tc.direction || participants(r) != tc.people || unknown != tc.unknown || !strings.Contains(r.Summary, tc.summary) || r.Body != "hi" {
			t.Errorf("%s: %v %q unknown %v, %q", tc.name, r.Payload["direction"], participants(r), unknown, r.Summary)
		}
	}
}

// An identifier over the limit is stated, never cut: a cut one names another account.
func TestALongIdentifierNamesNobody(t *testing.T) {
	long := chat.Person{ID: strings.Repeat("9", rowcell.MaxAddr+1), Name: "X"}
	if a := long.Address("app"); a != "" {
		t.Errorf("address %q", a)
	}
	if _, ok := chat.Contact(base("l", 0), long); ok {
		t.Error("a contact without an identifier")
	}
	r := chat.Message{Base: base("l", 0), Kind: message.KindText, From: &long, Owner: me, GUID: long.ID, Thread: chat.Thread{ID: long.ID}}.Record()
	raw := r.Payload["raw"].(map[string]any)
	if raw["guid_state"] != rowcell.StateTooLong || raw["thread_id_state"] != rowcell.StateTooLong || r.Payload["participants_unknown"] != true || message.Validate(r.Payload) != nil {
		t.Errorf("%v", r.Payload)
	}
}

func TestPeopleAreBoundedAndCounted(t *testing.T) {
	th := chat.Thread{ID: "t", Known: true}
	for i := range 100 {
		th.People = append(th.People, chat.Person{ID: strconv.Itoa(i + 10)})
	}
	r := chat.Message{Base: base("l", 0), Kind: message.KindText, From: &me, Owner: me, Thread: th}.Record()
	raw := r.Payload["raw"].(map[string]any)
	if n := len(strings.Fields(participants(r))); n != 65 || raw["thread_people_total"] != int64(100) || r.Payload["participants_unknown"] != true {
		t.Errorf("%d people, %v", n, raw)
	}
}

type sink struct {
	parse.Emitter
	recs  []records.Record
	warns []string
	notes map[string]string
}

func (s *sink) Note(k, v string) { s.notes[k] = v }

func (s *sink) Emit(_ context.Context, r records.Record) error {
	s.recs = append(s.recs, r)
	return nil
}

func (s *sink) Warn(_ context.Context, _, m string) error { s.warns = append(s.warns, m); return nil }

func event(locator, id, ev, owner string, sec int64, from *chat.Person, joined bool) records.Record {
	b := base(locator, sec)
	b.Raw["owner"], b.Raw["did_join"] = owner, joined
	return chat.Call{Base: b, ID: id, Event: ev, Kind: call.KindVideo, Outcome: call.OutcomeUnknown, From: from, Owner: me, Thread: chat.Thread{ID: "t", People: []chat.Person{ann}, Known: true}}.Record()
}

func emit(t *testing.T, recs ...records.Record) *sink {
	t.Helper()
	s := &sink{notes: map[string]string{}}
	e := chat.NewEmitter(s)
	for _, r := range recs {
		if err := e.Emit(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.recs {
		if r.Type == call.Type {
			if err := call.Validate(r.Payload); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

// One start and one end with one id are one call, whichever row comes first. Anything else stays apart: which end belongs
// to which start would be a guess.
func TestCallsAreJoinedOnlyWhenTheIDDecides(t *testing.T) {
	s, e := chat.EventStart, chat.EventEnd
	for _, tc := range []struct {
		name    string
		recs    []records.Record
		want    int
		joined  bool
		outcome string
	}{
		{"incoming and joined", []records.Record{event("s", "c", s, "1", 10, &ann, false), event("e", "c", e, "1", 20, &ann, true)}, 1, true, call.OutcomeAnswered},
		{"the end comes first", []records.Record{event("e", "c", e, "1", 20, &ann, true), event("s", "c", s, "1", 10, &ann, false)}, 1, true, call.OutcomeAnswered},
		{"incoming, not joined", []records.Record{event("s", "c", s, "1", 10, &ann, false), event("e", "c", e, "1", 20, &ann, false)}, 1, true, call.OutcomeUnknown},
		{"outgoing: joining proves no answer", []records.Record{event("s", "c", s, "1", 10, &me, true), event("e", "c", e, "1", 20, &me, true)}, 1, true, call.OutcomeUnknown},
		{"end before start", []records.Record{event("s", "c", s, "1", 20, &ann, false), event("e", "c", e, "1", 10, &ann, true)}, 2, false, call.OutcomeUnknown},
		{"two starts", []records.Record{event("s", "c", s, "1", 10, &ann, false), event("s2", "c", s, "1", 11, &ann, false), event("e", "c", e, "1", 20, &ann, true)}, 3, false, call.OutcomeUnknown},
		{"another account", []records.Record{event("s", "c", s, "1", 10, &ann, false), event("e", "c", e, "7", 20, &ann, true)}, 2, false, call.OutcomeUnknown},
		{"no id", []records.Record{event("s", "", s, "1", 10, &ann, false), event("e", "", e, "1", 20, &ann, true)}, 2, false, call.OutcomeUnknown},
		{"no time", []records.Record{event("s", "c", s, "1", 0, &ann, false), event("e", "c", e, "1", 20, &ann, true)}, 2, false, call.OutcomeUnknown},
	} {
		got := emit(t, tc.recs...)
		var first records.Record
		for _, r := range got.recs {
			if r.Locator == "s" {
				first = r
			}
		}
		if s := strconv.Itoa(len(tc.recs) - tc.want); got.notes["joined_call_ends"] != s || len(got.recs) != tc.want || (first.TimeEnd != nil) != tc.joined || first.Payload["outcome"] != tc.outcome {
			t.Errorf("%s: %d records, end %v, %v", tc.name, len(got.recs), first.TimeEnd, first.Payload["outcome"])
		}
	}
}

// The end of a call without its start tells its time and not who called.
func TestAnEndAloneSaysWhatItsTimeIs(t *testing.T) {
	r := event("e", "c", chat.EventEnd, "1", 20, &ann, true)
	raw := r.Payload["raw"].(map[string]any)
	if r.Time == nil || r.TimeEnd != nil || raw["time_of"] != "end" || r.Payload["direction"] != call.DirUnknown || r.Payload["outcome"] != call.OutcomeUnknown {
		t.Errorf("%+v", r)
	}
}

func TestTooManyCallsAreStillWritten(t *testing.T) {
	var recs []records.Record
	for i := range 10_001 {
		recs = append(recs, event("s"+strconv.Itoa(i), strconv.Itoa(i), chat.EventStart, "1", 10, &ann, false))
	}
	if s := emit(t, recs...); len(s.recs) != len(recs) || len(s.warns) != 1 {
		t.Errorf("%d records, warnings %v", len(s.recs), s.warns)
	}
}

// A person is written once for each owner and each name they have.
func TestEqualContactsAreWrittenOnce(t *testing.T) {
	of := func(p chat.Person, owner string) records.Record {
		b := base("l", 0)
		b.Raw["owner"] = owner
		r, ok := chat.Contact(b, p)
		if err := contact.Validate(r.Payload); err != nil || !ok {
			t.Fatal(ok, err)
		}
		return r
	}
	renamed := ann
	renamed.Name = "Anna"
	if s := emit(t, of(ann, "1"), of(ann, "1"), of(renamed, "1"), of(ann, "7"), of(bob, "1")); len(s.recs) != 4 || s.notes["repeated_contacts"] != "1" {
		t.Errorf("%d contacts, want 4", len(s.recs))
	}
}

func TestDatabaseUser(t *testing.T) {
	for in, want := range map[string]string{
		"android:/data/data/x/databases/d.db": "0", "android:/data/user/10/x/d.db": "10", "android:/data/user/": "unknown",
		"android:/data/user/-1/x": "unknown", "android:/data/user/99999999999/x": "unknown", "android:/copy/d.db": "unknown",
	} {
		if got := chat.DatabaseUser(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
