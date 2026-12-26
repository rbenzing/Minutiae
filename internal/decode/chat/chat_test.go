package chat_test

import (
	"context"
	"errors"
	"io"
	"slices"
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
	b := chat.Base{App: "app", Owner: "1", Place: rowrun.Place{ArtifactID: "a", Locator: locator}, Row: row{}, Raw: map[string]any{}, Unknown: map[string]any{}}
	if sec > 0 {
		b.Time = at(sec)
	}
	return b
}

var (
	me  = chat.Person{ID: "1"}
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

// Two ids that differ only in bytes that are no text would become one: neither names anybody.
func TestIDsThatAreNoTextAreNobody(t *testing.T) {
	b := base("l", 0)
	b.Owner = "own\xff"
	r := chat.Message{Base: b, Kind: message.KindText, From: &chat.Person{ID: "own\xfe"}, GUID: "g\xff", Thread: chat.Thread{ID: "t\xff"}}.Record()
	raw := r.Payload["raw"].(map[string]any)
	from := raw["from"].(map[string]any)
	if r.Payload["direction"] != message.DirUnknown || raw["owner_state"] != chat.StateAltered || from["id_state"] != chat.StateAltered || raw["guid_state"] != chat.StateAltered || raw["thread_id_state"] != chat.StateAltered {
		t.Errorf("%v", r.Payload)
	}
}

// The direction rests on two known accounts; who else took part is stated only when the conversation is wholly known.
func TestMessageDirectionAndPeople(t *testing.T) {
	both := chat.Thread{ID: "t", People: []chat.Person{ann, bob}, Known: true}
	part := chat.Thread{ID: "t", People: []chat.Person{ann}}
	for _, tc := range []struct {
		name      string
		from      *chat.Person
		owner     string
		thread    chat.Thread
		direction string
		people    string
		unknown   bool
		summary   string
	}{
		{"incoming", &ann, "1", both, message.DirIn, "from=app:2 to=app:1", false, "Ann"},
		{"outgoing", &me, "1", both, message.DirOut, "from=app:1 to=app:2 to=app:3", false, ""},
		{"outgoing, people not all known", &me, "1", part, message.DirOut, "from=app:1 to=app:2", true, "Ann"},
		{"incoming, people not all known", &ann, "1", part, message.DirIn, "from=app:2 to=app:1", true, "Ann"},
		{"no sender", nil, "1", both, message.DirUnknown, "", true, ""},
		{"no owner", &ann, "", both, message.DirUnknown, "from=app:2", true, "Ann"},
	} {
		b := base("l", 5)
		b.Owner = tc.owner
		r := chat.Message{Base: b, Kind: message.KindText, From: tc.from, Thread: tc.thread, Text: []byte("hi")}.Record()
		if err := message.Validate(r.Payload); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		unknown, _ := r.Payload["participants_unknown"].(bool)
		if raw := r.Payload["raw"].(map[string]any); (raw["owner"] != nil) != (tc.owner != "") {
			t.Errorf("%s: owner %v", tc.name, raw["owner"])
		}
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
	r := chat.Message{Base: base("l", 0), Kind: message.KindText, From: &long, GUID: long.ID, Thread: chat.Thread{ID: long.ID}}.Record()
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
	r := chat.Message{Base: base("l", 0), Kind: message.KindText, From: &me, Thread: th}.Record()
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
	b.Owner, b.Raw["did_join"] = owner, joined
	return chat.Call{Base: b, ID: id, Event: ev, Kind: call.KindVideo, Outcome: call.OutcomeUnknown, From: from, Thread: chat.Thread{ID: "t", People: []chat.Person{ann}, Known: true}}.Record()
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
	if err := e.Close(context.Background(), nil); err != nil {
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
	other, damaged := event("e", "c", e, "1", 20, &ann, true), event("e", "c", e, "1", 20, &ann, true)
	other.Payload["raw"].(map[string]any)["thread"] = map[string]any{"id": "another"}
	damaged.Payload["raw"].(map[string]any)[chat.RawState] = "partly-decoded"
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
		{"no account", []records.Record{event("s", "c", s, "", 10, &ann, false), event("e", "c", e, "", 20, &ann, true)}, 2, false, call.OutcomeUnknown},
		{"another conversation", []records.Record{event("s", "c", s, "1", 10, &ann, false), other}, 2, false, call.OutcomeUnknown},
		{"an end that is not wholly read", []records.Record{event("s", "c", s, "1", 10, &ann, false), damaged}, 1, true, call.OutcomeUnknown},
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

// The record of a joined call has all its end states, and only what the two rows say.
func TestAJoinedCallKeepsItsEnd(t *testing.T) {
	start, end := event("s", "c", chat.EventStart, "1", 10, &ann, false), event("e", "c", chat.EventEnd, "1", 10, &ann, true)
	start.Time.T = start.Time.T.Add(300 * time.Millisecond) // the end is in whole seconds: how long the call was is not known
	last := end.Payload["raw"].(map[string]any)
	last["audio_only"], last["anything"] = true, "x"
	end.Payload["kind"] = call.KindVoice
	got := emit(t, start, end)
	if len(got.recs) != 1 {
		t.Fatalf("%d records", len(got.recs))
	}
	r := got.recs[0]
	raw := r.Payload["raw"].(map[string]any)
	kept, _ := raw["end"].(map[string]any)
	if r.TimeEnd != nil || r.Payload["kind"] != call.KindVoice || kept["anything"] != "x" || kept["did_join"] != true || kept["thread"] != nil || raw["end_locator"] != "e" || raw["thread"] == nil {
		t.Errorf("%v end %v, %v", r.Payload["kind"], r.TimeEnd, raw)
	}
}

// With more events than are kept, any call could have another start or end: none is joined, and every event is written.
func TestTooManyCallsAreWrittenApart(t *testing.T) {
	pair := func(i int, more string) []records.Record {
		id := strconv.Itoa(i)
		out := []records.Record{event("s"+id, id, chat.EventStart, "1", 10, &ann, false), event("e"+id, id, chat.EventEnd, "1", 20, &ann, false)}
		for _, r := range out {
			r.Payload["raw"].(map[string]any)["description"] = more
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		pairs int
		more  string
	}{{"number", 25_001, ""}, {"bytes", 150, strings.Repeat("x", 256<<10)}} {
		var recs []records.Record
		for i := range tc.pairs {
			recs = append(recs, pair(i, tc.more)...)
		}
		if s := emit(t, recs...); len(s.recs) != len(recs) || len(s.warns) != 1 || s.notes["joined_call_ends"] != "0" {
			t.Errorf("%s: %d records of %d, warnings %v", tc.name, len(s.recs), len(recs), s.warns)
		}
	}
}

// A run that fails keeps the calls that were read, and its error.
func TestAFailedRunKeepsItsCalls(t *testing.T) {
	s := &sink{notes: map[string]string{}}
	e := chat.NewEmitter(s)
	for _, r := range []records.Record{event("s", "c", chat.EventStart, "1", 10, &ann, false), event("e", "c", chat.EventEnd, "1", 20, &ann, true)} {
		if err := e.Emit(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(context.Background(), io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) || len(s.recs) != 2 {
		t.Errorf("%v, %d records", err, len(s.recs))
	}
}

// A name is in every record of a conversation: a long one is cut and flagged, and a conversation is cleaned once.
func TestNamesAreCutAndPeopleKeptOnce(t *testing.T) {
	huge := strings.Repeat("n", 256<<10)
	var r chat.Roster
	for i := range 3000 {
		r.Add(chat.Person{ID: strconv.Itoa(i % 1500), Name: huge})
	}
	r.Add(chat.Person{Name: "nobody"})
	if r.Total != 1500 || r.Unnamed != 1 || len(r.People) != 1000 || len(r.People[0].Name) != 4<<10 {
		t.Errorf("%d of %d people, %d unnamed", len(r.People), r.Total, r.Unnamed)
	}
	th := chat.Thread{ID: "t", Title: huge, People: r.People, Total: r.Total, Known: true}.Clean()
	if th.Size() > 6<<20 {
		t.Errorf("%d bytes kept", th.Size())
	}
	n := testing.AllocsPerRun(1, func() {
		chat.Message{Base: base("l", 0), Kind: message.KindText, From: th.Sender("7"), Thread: th}.Record()
	})
	rec := chat.Message{Base: base("l", 0), Kind: message.KindText, From: th.Sender("7"), Thread: th}.Record()
	raw := rec.Payload["raw"].(map[string]any)
	from, _ := raw["from"].(map[string]any)
	flags, _ := raw["text_flags"].([]any)
	if n > 3000 || len(from["name"].(string)) != 4<<10 || len(flags) != 2 || raw["thread_people_total"] != int64(1500) || message.Validate(rec.Payload) != nil {
		t.Errorf("%v allocations, flags %v, total %v", n, flags, raw["thread_people_total"])
	}
}

func TestAttachmentsAreBoundedAndCounted(t *testing.T) {
	long := message.Attachment{SourceRef: strings.Repeat("u", 256<<10)}
	m := chat.Message{Base: base("l", 0), Kind: message.KindMedia, Attachments: slices.Repeat([]message.Attachment{long}, 100)}
	r := m.Record()
	list, _ := r.Payload["attachments"].([]any)
	if len(list) != 8 || r.Payload["raw"].(map[string]any)["attachments_total"] != int64(100) {
		t.Errorf("%d attachments", len(list))
	}
}

// A person is written once for each owner and each name they have.
func TestEqualContactsAreWrittenOnce(t *testing.T) {
	of := func(p chat.Person, owner string) records.Record {
		b := base("l", 0)
		b.Owner = owner
		r, ok := chat.Contact(b, p)
		if err := contact.Validate(r.Payload); err != nil || !ok {
			t.Fatal(ok, err)
		}
		return r
	}
	cut := of(ann, "1")
	cut.Payload["raw"].(map[string]any)["thread_state"] = "partly-decoded"
	renamed := ann
	renamed.Name = "Anna"
	if s := emit(t, of(ann, "1"), of(ann, "1"), of(renamed, "1"), of(ann, "7"), of(bob, "1"), cut); len(s.recs) != 5 || s.notes["repeated_contacts"] != "1" {
		t.Errorf("%d contacts, want 5", len(s.recs))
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

func TestPhonesOfAContact(t *testing.T) {
	p := ann
	p.Phones = []string{"+1 555 0100", "", strings.Repeat("9", 2000)}
	r, ok := chat.Contact(base("l", 0), p)
	phones, _ := r.Payload["phones"].([]any)
	if err := contact.Validate(r.Payload); err != nil || !ok || len(phones) != 1 || !strings.Contains(r.Body, "+1 555 0100") || r.Payload["raw"].(map[string]any)["phones_total"] != int64(3) {
		t.Errorf("%v %v: %v", ok, err, r.Payload)
	}
}

// What is kept between rows is bounded in bytes too, and belongs to one job.
func TestTheCacheIsBounded(t *testing.T) {
	var c chat.Cache[int]
	in := &parse.Input{}
	kept := func(n int) (out int) {
		for i := range n {
			if _, ok := c.Get(in, strconv.Itoa(i)); ok {
				out++
			}
		}
		return out
	}
	for i := range 1025 {
		c.Get(in, "")
		c.Put(strconv.Itoa(i), i, 0)
	}
	if n := kept(1025); n != 1 {
		t.Errorf("%d values kept after the limit", n)
	}
	for i := range 9 {
		c.Put(strconv.Itoa(i), i, 1<<20)
	}
	if n := kept(9); n != 2 {
		t.Errorf("%d values of 1 MiB kept", n)
	}
	if _, ok := c.Get(&parse.Input{}, "8"); ok {
		t.Error("a value of another job")
	}
}
