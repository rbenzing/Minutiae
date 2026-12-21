package comms_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func card(art, name string, deleted bool, phones ...string) records.Record {
	c := contact.Contact{DisplayName: name}
	for _, p := range phones {
		c.Phones = append(c.Phones, contact.Value{Value: p})
	}
	return records.Record{Type: contact.Type, ArtifactID: art, Deleted: deleted, Payload: c.Payload()}
}

// A contact names an address only when one of its values is the address, byte for byte, whatever the record filter
// but its run part.
func TestBuildContactNamesExactValuesOnly(t *testing.T) {
	c := recordstest.NewCase(t)
	msgs := recordstest.AddArtifact(t, c, "sms.db", make([]byte, 1<<16))
	book := recordstest.AddArtifact(t, c, "contacts.db", make([]byte, 1<<16))
	recordstest.Ingest(t, c, parser, []string{msgs.ID}, []records.Record{
		msg(msgs.ID, message.Message{Participants: []message.Participant{from("+15550100")}}, at(0)),
	})
	recordstest.Ingest(t, c, records.Parser{Name: "book", Version: "1"}, []string{book.ID}, []records.Record{
		card(book.ID, "Ann Lee", false, "+15550100"),
		card(book.ID, "Bob", false, "555-0100"),
		card(book.ID, "Old Ann", true, "+15550100"),
		card(book.ID, "Nobody", false, "+15559999"),
	})
	for _, f := range []records.Filter{{}, {ArtifactIDs: []string{msgs.ID}}} {
		s := build(t, c, f)
		if len(s.Addresses) != 1 {
			t.Fatalf("filter %+v: %d addresses, want 1 (contacts add none)", f, len(s.Addresses))
		}
		want := []comms.Name{{Text: "Ann Lee", Source: "contact", Records: 1}, {Text: "Old Ann", Source: "contact", Records: 1, NotLive: 1}}
		if got := s.Addresses[0].Names; !slices.Equal(got, want) {
			t.Errorf("filter %+v: names %v, want %v", f, got, want)
		}
	}
}

func TestBuildLinksSharedConversations(t *testing.T) {
	c := recordstest.NewCase(t)
	a1 := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16))
	a2 := recordstest.AddArtifact(t, c, "b.db", make([]byte, 1<<16))
	thread := func(id string, members ...string) *message.Thread { return &message.Thread{ID: id, Members: members} }
	wa := func(art string, th *message.Thread, p ...message.Participant) records.Record {
		return msg(art, message.Message{Channel: "whatsapp", Thread: th, Participants: p}, at(0))
	}
	recordstest.Ingest(t, c, parser, []string{a1.ID, a2.ID}, []records.Record{
		wa(a1.ID, thread("g1"), from("a@x")),
		wa(a1.ID, thread("g1"), from("b@x")),
		wa(a1.ID, thread("g1", "a@x", "b@x", "c@x"), from("a@x")),
		wa(a1.ID, thread("g2"), from("a@x")),
		wa(a1.ID, thread("g2"), from("b@x")),
		wa(a2.ID, thread("g1"), from("a@x"), to("b@x")), // the same id in another artifact: another conversation
		wa(a1.ID, nil, from("a@x"), to("c@x")),          // no thread: a conversation of its own
		msg(a1.ID, message.Message{Thread: thread("g1"), Participants: []message.Participant{from("d@x")}}, at(0)), // sms g1 is not whatsapp g1
	})
	got := build(t, c, records.Filter{}).Links
	want := []comms.Link{{A: "a@x", B: "b@x", Conversations: 3}, {A: "a@x", B: "c@x", Conversations: 2}, {A: "b@x", B: "c@x", Conversations: 1}}
	if !slices.Equal(got, want) {
		t.Fatalf("links %v, want %v", got, want)
	}
}

func TestBuildLargeConversationGivesNoLinks(t *testing.T) {
	members := make([]string, 257)
	for i := range members {
		members[i] = fmt.Sprintf("m%03d@x", i)
	}
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{msg(art, message.Message{Thread: &message.Thread{ID: "big", Members: members}, Participants: []message.Participant{from("m000@x")}}, at(0))}
	})
	s := build(t, c, records.Filter{})
	if len(s.Links) != 0 || s.LargeConversations != 1 || len(s.Addresses) != 257 {
		t.Fatalf("%d links, %d large, %d addresses; want 0, 1, 257", len(s.Links), s.LargeConversations, len(s.Addresses))
	}
}

func TestBuildBoundsLinksAndMemberships(t *testing.T) {
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{msg(art, message.Message{Participants: []message.Participant{from("aa"), to("bb"), to("cc"), to("dd")}}, at(0))}
	})
	r, _ := records.NewReader(c)
	for name, bounds := range map[string][3]int{"links": {1_000_000, 2, 10_000_000}, "memberships": {1_000_000, 5_000_000, 3}} {
		restore := comms.SetBounds(bounds[0], bounds[1], bounds[2])
		s, err := comms.Build(ctx, r, records.Filter{}, comms.Options{})
		restore()
		if !errors.Is(err, comms.ErrTooLarge) || len(s.Addresses) != 0 {
			t.Errorf("%s: %v, %d addresses; want ErrTooLarge and no summary", name, err, len(s.Addresses))
		}
	}
}

// A member only a message's thread names counts that message as ThreadOnly, in its state and its times; a link says
// how many of its conversations rest on records that are none of them live.
func TestBuildNotLiveThreadMembersAndLinks(t *testing.T) {
	thread := func(id string, members ...string) *message.Thread { return &message.Thread{ID: id, Members: members} }
	c := commsCase(t, func(art string) []records.Record {
		gone := msg(art, message.Message{Channel: "whatsapp", Thread: thread("g1", "a@x", "x@x"), Participants: []message.Participant{from("a@x")}}, at(time.Hour))
		gone.Deleted = true
		live := msg(art, message.Message{Channel: "whatsapp", Thread: thread("g2", "a@x", "y@x", "y@x"), Participants: []message.Participant{from("a@x")}}, at(0))
		gone2 := msg(art, message.Message{Channel: "whatsapp", Thread: thread("g2", "y@x"), Participants: []message.Participant{from("a@x")}}, at(2*time.Hour))
		gone2.Deleted = true
		return []records.Record{gone, live, gone2}
	})
	s := build(t, c, records.Filter{})
	x := find(t, s, "x@x")
	if x.Messages != 0 || x.ThreadOnly != 1 || x.NotLive != 1 || x.First == nil || !x.First.Equal(t0.Add(time.Hour)) || !x.Last.Equal(*x.First) {
		t.Errorf("x@x = messages %d, thread only %d, not live %d, first %v, last %v; want 0, 1, 1, t0+1h twice", x.Messages, x.ThreadOnly, x.NotLive, x.First, x.Last)
	}
	if y := find(t, s, "y@x"); y.ThreadOnly != 2 || y.NotLive != 1 {
		t.Errorf("y@x = thread only %d, not live %d; want 2, 1", y.ThreadOnly, y.NotLive)
	}
	if a := find(t, s, "a@x"); a.Messages != 3 || a.ThreadOnly != 0 || a.NotLive != 2 {
		t.Errorf("a@x = messages %d, thread only %d, not live %d; want 3, 0, 2", a.Messages, a.ThreadOnly, a.NotLive)
	}
	want := []comms.Link{{A: "a@x", B: "x@x", Conversations: 1, NotLive: 1}, {A: "a@x", B: "y@x", Conversations: 1}}
	if !slices.Equal(s.Links, want) {
		t.Fatalf("links %v, want %v", s.Links, want)
	}
}

// Clip leaves text of at most 512 bytes alone and cuts longer text on a rune boundary, saying how long it was.
func TestClipMarksLongText(t *testing.T) {
	for _, s := range []string{"", "+15550100", strings.Repeat("a", 512)} {
		if got := comms.Clip(s); got != s {
			t.Errorf("Clip(%d bytes) = %q, want it unchanged", len(s), got)
		}
	}
	long := strings.Repeat("é", 300) // 600 bytes, two to a rune
	got := comms.Clip(long)
	head, marker, ok := strings.Cut(got, " … (")
	if !ok || marker != "600 bytes)" || len(head) > 512 || !utf8.ValidString(head) || !strings.HasPrefix(long, head) || len(head) < 510 {
		t.Errorf("Clip(600 bytes) = %d bytes head, marker %q; want a valid prefix of 511..512 bytes and \"600 bytes)\"", len(head), marker)
	}
}
