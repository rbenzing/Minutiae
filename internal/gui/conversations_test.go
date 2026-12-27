package gui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// A conversation shows all its messages in order over its pages, each with its sender, its state and its files; what is
// not known of a message is said.
func TestConversationPages(t *testing.T) {
	c := recordstest.NewCase(t)
	db := recordstest.AddArtifact(t, c, "d.db", make([]byte, 64)).ID
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg")).ID
	msg := func(i int, body string, m message.Message) records.Record {
		m.Channel, m.Kind, m.ParticipantsUnknown = message.ChannelSMS, message.KindText, len(m.Participants) == 0
		if m.Direction == "" {
			m.Direction = message.DirUnknown
		}
		r := note(db, "sum of "+body, time.Unix(int64(1e9+i), 0))
		r.Type, r.Body, r.Payload = message.Type, body, m.Payload()
		return r
	}
	trip := func() *message.Thread { return &message.Thread{ID: "7", Title: "Trip" + hostile} }
	recs := []records.Record{
		msg(0, "hello there", message.Message{Thread: trip(), Direction: message.DirIn, Participants: []message.Participant{{Role: message.RoleFrom, Address: "+15550100", Name: "Ann"}}}),
		msg(1, "my answer", message.Message{Thread: trip(), Direction: message.DirOut, Attachments: []message.Attachment{{Name: "a.jpg", ArtifactID: photo}}}),
		msg(2, "gone", message.Message{Thread: trip(), Deleted: map[string]any{"source": "flag"}}),
		msg(3, "alone", message.Message{}),
	}
	for i := range 200 {
		recs = append(recs, msg(10+i, fmt.Sprintf("number %d", i), message.Message{Thread: trip()}))
	}
	recordstest.Ingest(t, c, parser, []string{db}, recs)
	next := regexp.MustCompile(`<a rel="next" href="([^"]+)"`)
	err := opened(t, c, func(address string) {
		b := open(t, address)
		list := b.must("/conversations")
		contains(t, "the list", list, "2 rows", "203", "Trip", "Ann", "Messages that name no conversation", "1 not live")
		m := regexp.MustCompile(`href="(/conversation\?no=\d+)"`).FindAllStringSubmatch(list, -1)
		if len(m) != 2 {
			t.Fatalf("%d links", len(m))
		}
		var got []int
		pages := 0
		for path := m[0][1]; path != ""; pages++ {
			page := b.must(path)
			if pages == 0 {
				contains(t, "the conversation", page, "hello there", "Ann (&#43;15550100)", "my answer", `src="/file?id=`+photo+`"`, `class="msg out"`, `class="msg in"`, "sender unknown", "carries a deletion mark")
			}
			if strings.Contains(page, "alone") || strings.Contains(page, "<script>alert") || strings.Contains(page, "<img src=x") {
				t.Errorf("a page holds what it should not:\n%s", page)
			}
			got = append(got, listed(page)...)
			path = ""
			if x := next.FindStringSubmatch(page); x != nil {
				path = strings.ReplaceAll(x[1], "&amp;", "&")
			}
		}
		if pages != 3 || len(got) != 203 || !slices.IsSorted(got) || len(slices.Compact(got)) != 203 {
			t.Errorf("%d pages, %d messages", pages, len(got))
		}
		contains(t, "the messages without one", b.must(m[1][1]), "alone", "name no conversation")
		for path, want := range map[string]int{"/conversation": 400, "/conversation?no=0": 404, "/conversation?no=3": 404, "/conversation?no=1&page=9": 404, "/conversations?page=x": 400, "/conversation?no=1&x=1": 400} {
			if code, _ := b.get(path); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}
