package comms_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// A conversation is a thread that one parser found in one artifact, whatever the channels of its messages: a phone keeps
// the texts and the pictures sent to a person in one. Every message is in exactly one, in the order of the list,
// and messages that name no thread are kept apart, never put into a conversation by a guess.
func TestConversations(t *testing.T) {
	c := recordstest.NewCase(t)
	one, two := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16)).ID, recordstest.AddArtifact(t, c, "b.db", make([]byte, 1<<16)).ID
	th := func(id, title string, who ...string) *message.Thread {
		return &message.Thread{ID: id, Title: title, Members: who}
	}
	named := from("+1")
	named.Name = "Ann"
	msg := func(art string, m message.Message, tm *records.Time) records.Record {
		m.ParticipantsUnknown = len(m.Participants) == 0
		return msg(art, m, tm)
	}
	recs := []records.Record{
		msg(one, message.Message{Thread: th("7", "Trip"), Participants: []message.Participant{named}}, at(2*time.Minute)), // 1
		msg(one, message.Message{Thread: th("7", "Holiday", "+1", "+2")}, at(time.Minute)),                                // 2
		msg(two, message.Message{Thread: th("7", "")}, at(9*time.Minute)),                                                 // 3
		msg(one, message.Message{Thread: th("7", ""), Channel: message.ChannelMMS}, nil),                                  // 4
		msg(one, message.Message{Participants: []message.Participant{to("+3")}}, at(time.Hour)),                           // 5
		msg(one, message.Message{Thread: th("7", ""), Deleted: map[string]any{"source": "flag"}}, at(3*time.Minute)),      // 6
		msg(one, message.Message{}, at(0)), // 7
	}
	for i := range 9 { // 8 to 16
		recs = append(recs, msg(two, message.Message{Thread: th("9", strconv.Itoa(i))}, at(-time.Hour)))
	}
	recordstest.Ingest(t, c, parser, []string{one, two}, recs)
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := comms.Conversations(ctx, r, records.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var ids [][]int64
	for _, x := range got {
		ids = append(ids, x.Records)
	}
	want := [][]int64{{7, 5}, {3}, {2, 1, 6, 4}, {8, 9, 10, 11, 12, 13, 14, 15, 16}} // the latest first
	if !slices.EqualFunc(ids, want, slices.Equal) {
		t.Fatalf("conversations of %v, want %v", ids, want)
	}
	x := got[2]
	if x.Artifact != one || !slices.Equal(x.Channels, []string{message.ChannelSMS, message.ChannelMMS}) || x.Untimed != 1 || x.Thread != "7" || !slices.Equal(x.Titles, []string{"Holiday", "Trip"}) || x.NotLive != 1 ||
		x.First == nil || !x.First.Equal(t0.Add(time.Minute)) || x.Last == nil || !x.Last.Equal(t0.Add(3*time.Minute)) {
		t.Errorf("%+v", x)
	}
	if !slices.Equal(x.Members, []comms.Member{{Address: "+1", Name: "Ann"}, {Address: "+2"}}) {
		t.Errorf("members %+v", x.Members)
	}
	if got[0].Thread != "" || x.TitlesCut || !got[3].TitlesCut || len(got[3].Titles) != 8 {
		t.Errorf("%+v, %+v", got[0], got[3])
	}
	// what the recovery pass of the parser finds stands in the chat it was deleted from
	again := parser
	again.Name += ".recover"
	recordstest.Ingest(t, c, again, []string{one}, []records.Record{msg(one, message.Message{Thread: th("7", "")}, at(4*time.Minute))}) // 17
	if got, err = comms.Conversations(ctx, r, records.Filter{}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || !slices.Equal(got[2].Records, []int64{2, 1, 6, 17, 4}) || got[2].Parser != parser.Name {
		t.Errorf("with a recovered message: %+v", got)
	}
	defer comms.SetBounds(1, 1, 1)()
	if _, err := comms.Conversations(ctx, r, records.Filter{}); !errors.Is(err, comms.ErrTooLarge) {
		t.Errorf("past the bound: %v", err)
	}
}
