package gui

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// chat is a message of a thread between these addresses, the first the sender.
func chat(art, thread string, i int, people ...string) records.Record {
	m := message.Message{Channel: "sms", Direction: "in", Kind: "text", Thread: &message.Thread{ID: thread}}
	for n, a := range people {
		role := message.RoleTo
		if n == 0 {
			role = message.RoleFrom
		}
		m.Participants = append(m.Participants, message.Participant{Role: role, Address: a, Name: "Name of " + a})
	}
	return records.Record{Type: message.Type, ArtifactID: art, Time: &records.Time{T: time.Unix(1e9+int64(i), 0)}, Payload: m.Payload()}
}

var (
	spotOf = regexp.MustCompile(`<a class="spot[^>]*>`)
	lineOf = regexp.MustCompile(`<path class="link[^>]*><title>`)
)

func TestPeoplePages(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	long := strings.Repeat("9", 900)
	recs := []records.Record{
		chat(art.ID, "1", 1, "ann", "bob"), chat(art.ID, "2", 2, "bob", "ann", hostile), chat(art.ID, "3", 3, long, "ann"), chat(art.ID, "4", 4, "שלום", "ann"),
		{Type: call.Type, ArtifactID: art.ID, Payload: call.Call{Address: "ann", Direction: call.DirIn, Outcome: call.OutcomeMissed}.Payload()},
		{Type: call.Type, ArtifactID: art.ID, Payload: call.Call{Address: "alone", Direction: call.DirOut, Outcome: call.OutcomeUnknown}.Payload()},
	}
	gone := chat(art.ID, "5", 5, "ann", "zoe")
	gone.Deleted = true
	recordstest.Ingest(t, c, parser, []string{art.ID}, append(recs, gone))
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := comms.Build(context.Background(), r, records.Filter{}, comms.Options{})
	if err != nil {
		t.Fatal(err)
	}
	err = opened(t, c, func(address string) {
		b := open(t, address)
		page := b.must("/people")
		if got := strings.Count(page, `href="/person?no=`); got != len(sum.Addresses) {
			t.Errorf("%d addresses, want %d", got, len(sum.Addresses))
		}
		for _, want := range []string{present.Count(sum.Messages), present.Count(sum.Calls), "Name of ann", "message:sms=5"} {
			if !strings.Contains(page, want) {
				t.Errorf("the people do not say %q", want)
			}
		}
		graph := b.must("/graph")
		if s, l := len(spotOf.FindAllString(graph, -1)), len(lineOf.FindAllString(graph, -1)); s != 6 || l != len(sum.Links) {
			t.Errorf("the graph has %d addresses and %d links, want 6 and %d", s, l, len(sum.Links))
		}
		for _, want := range []string{"does not mean that they wrote to each other", "Name of zoe (zoe) [not live]</a>", "1 address without a link", "[not live]"} {
			if !strings.Contains(graph, want) {
				t.Errorf("the graph does not say %q", want)
			}
		}
		ann := b.must("/person?address=ann")
		if n := len(spotOf.FindAllString(ann, -1)); n != 5 {
			t.Errorf("ann has %d addresses around, want 5", n)
		}
		if talks := b.must("/person?address=ann&list=conversations"); strings.Count(talks, `href="/conversation?no=`) != 5 {
			t.Errorf("the conversations of ann: %s", talks)
		}
		if calls := b.must("/person?address=ann&list=calls"); len(listed(calls)) != 1 {
			t.Errorf("the calls of ann: %s", calls)
		}
		if page := b.must("/person?address=alone"); !strings.Contains(page, "No conversation with another address is known") || strings.Contains(page, "<svg") {
			t.Errorf("one without links: %s", page)
		}
		for i := range sum.Addresses {
			for _, list := range []string{"", "&list=conversations", "&list=calls"} {
				path := fmt.Sprintf("/person?no=%d%s", i+1, list)
				page := b.must(path)
				if strings.Contains(page, "<script") || strings.Contains(page, "\u202e") || strings.Contains(page, `" onmouseover="`) {
					t.Errorf("%s: text of the case is not inert", path)
				}
			}
		}
		for _, page := range []string{page, graph, ann, b.must("/conversation?no=1")} {
			if strings.Contains(page, "<script") || strings.Contains(page, "\u202e") || strings.Contains(page, `" onmouseover="`) {
				t.Error("text of the case is not inert")
			}
		}
		if !strings.Contains(b.must("/conversation?no=1"), `href="/person?address=ann"`) {
			t.Error("a conversation does not lead to its people")
		}
		if page := b.must("/person?address=" + url.QueryEscape(hostile)); !strings.Contains(page, "onmouseover") {
			t.Error("an address that is markup has no page")
		}
		for path, code := range map[string]int{
			"/person?address=nobody": http.StatusNotFound, "/person?no=99": http.StatusNotFound, "/person?no=x": http.StatusBadRequest, "/person": http.StatusBadRequest,
			"/person?no=1&address=ann": http.StatusBadRequest, "/person?no=1&list=x": http.StatusBadRequest, "/people?page=2": http.StatusNotFound,
		} {
			if got, _ := b.get(path); got != code {
				t.Errorf("%s: %d, want %d", path, got, code)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// What a drawing has no room for is counted, and the tables hold it.
func TestGraphOfMany(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	var recs []records.Record
	for i := range 60 {
		recs = append(recs, chat(art.ID, fmt.Sprint("t", i), i, "hub", fmt.Sprintf("p%02d", i)))
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	err := opened(t, c, func(address string) {
		b := open(t, address)
		graph := b.must("/graph")
		if n := len(spotOf.FindAllString(graph, -1)); n != 40 || !strings.Contains(graph, "21 more addresses with links") || !strings.Contains(graph, "21 more links") {
			t.Errorf("%d addresses: %s", n, graph)
		}
		if n := strings.Count(graph, `<tr><td dir="auto"><a href="/person`); n != 60 {
			t.Errorf("%d links in the table", n)
		}
		hub := b.must("/person?address=hub")
		if n := len(spotOf.FindAllString(hub, -1)); n != 40 || !strings.Contains(hub, "20 more") {
			t.Errorf("%d addresses around the hub", n)
		}
	})
	if err != nil {
		t.Error(err)
	}
	err = opened(t, recordstest.NewCase(t), func(address string) {
		b := open(t, address)
		for _, path := range []string{"/people", "/graph"} {
			if page := b.must(path); strings.Contains(page, "<svg") || !strings.Contains(page, map[string]string{"/people": "The case holds no", "/graph": "There is no link"}[path]) {
				t.Errorf("%s of an empty case: %s", path, page)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A conversation too large to link is said wherever its links are missed: on the page of who is in it, and on the others.
func TestLargeConversationIsSaid(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	many := make([]string, 300)
	for i := range many {
		many[i] = fmt.Sprintf("m%03d", i)
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{chat(art.ID, "big", 1, many...), chat(art.ID, "small", 2, "m001", "zed")})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for path, want := range map[string]string{
			"/person?address=m000": "It is in 1 conversation of more than 256 addresses", "/person?address=m001": "It is in 1 conversation of more than 256 addresses",
			"/graph": "1 conversation of more than 256 addresses", "/people": "1 conversation of more than 256 addresses",
		} {
			if page := b.must(path); !strings.Contains(page, want) || strings.Contains(page, "No conversation with") {
				t.Errorf("%s does not say %q: %s", path, want, page)
			}
		}
		if page := b.must("/person?address=zed"); strings.Contains(page, "more than 256") {
			t.Error("zed is in no large conversation")
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// Who is named only by records that are not live is marked in the drawings and the lists, and so is a name.
func TestNotLivePeopleAreMarked(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	gone := chat(art.ID, "g", 2, "ann", "zoe")
	gone.Deleted = true
	bare := message.Message{Channel: "sms", Direction: "in", Kind: "text", Thread: &message.Thread{ID: "g"}, Participants: []message.Participant{{Role: message.RoleFrom, Address: "ann"}, {Role: message.RoleTo, Address: "bob"}}}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{{Type: message.Type, ArtifactID: art.ID, Payload: bare.Payload()}, gone})
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for _, path := range []string{"/graph", "/person?address=bob"} {
			page := b.must(path)
			if strings.Count(page, `<a class="spot gone"`) != 1 || !strings.Contains(page, "Name of zoe (zoe) [not live]</a>") {
				t.Errorf("%s does not mark zoe: %s", path, page)
			}
			if !strings.Contains(page, "Name of ann (ann) [name not live]</a>") {
				t.Errorf("%s does not mark the name of ann: %s", path, page)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}
