package report

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// commsReportCase: "a@x" (named nameA) and "b@x" in WhatsApp group g1, "a@x" in one sms, and a contact card.
func commsReportCase(t *testing.T, nameA string) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	msg := func(ch string, th *message.Thread, p message.Participant) records.Record {
		m := message.Message{Channel: ch, Direction: "in", Kind: "text", Thread: th, Participants: []message.Participant{p}}
		return records.Record{Type: "message", ArtifactID: art.ID, Summary: "m", Time: tlAt(0), Payload: m.Payload()}
	}
	g1 := &message.Thread{ID: "g1"}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{
		msg("whatsapp", g1, message.Participant{Role: "from", Address: "a@x", Name: nameA}),
		msg("whatsapp", g1, message.Participant{Role: "from", Address: "b@x"}),
		msg("sms", nil, message.Participant{Role: "from", Address: "a@x"}),
		{Type: "contact", ArtifactID: art.ID, Summary: "card", Payload: recordstest.ValidPayload("contact")},
	})
	return c
}

func TestReportCommsPagesAndTables(t *testing.T) {
	dir, _ := mustCreate(t, commsReportCase(t, "Ann"), Options{})
	files := tree(t, dir)
	for _, rel := range []string{"comms/addresses-0001.html", "comms/links-0001.html", "csv/comms-addresses.csv", "csv/comms-links.csv"} {
		if files[rel] == "" {
			t.Fatalf("%s is missing", rel)
		}
		if sums := read(t, dir, sumsName); !strings.Contains(sums, files[rel]+"  "+rel+"\n") {
			t.Errorf("%s is not in the hash list", rel)
		}
	}
	rows := rowsOf(t, dir, "csv/comms-addresses.csv")
	if got := column(rows, "address"); !slices.Equal(got, []string{"a@x", "b@x"}) {
		t.Fatalf("addresses %v", got)
	}
	a := rows[0]
	if a["messages"] != "2" || a["from"] != "2" || a["channels"] != "message:sms=1; message:whatsapp=1" || a["names"] != "Ann (message, 1)" || a["not live"] != "0" || a["first"] != "2026-10-04T09:00:00Z" {
		t.Errorf("first row %v", a)
	}
	links := rowsOf(t, dir, "csv/comms-links.csv")
	if len(links) != 1 || links[0]["address a"] != "a@x" || links[0]["address b"] != "b@x" || links[0]["conversations"] != "1" {
		t.Errorf("links %v", links)
	}
	checkInert(t, "addresses-0001.html", read(t, dir, "comms/addresses-0001.html"))
	checkInert(t, "links-0001.html", read(t, dir, "comms/links-0001.html"))
	ov := read(t, dir, "report.html")
	for _, want := range []string{`href="comms/addresses-0001.html"`, `href="csv/comms-addresses.csv"`, `href="comms/links-0001.html"`, `href="csv/comms-links.csv"`, "<h2>Communications</h2>"} {
		if !strings.Contains(ov, want) {
			t.Errorf("the overview lacks %s", want)
		}
	}
}

func TestReportCommsFollowsTheReportFilter(t *testing.T) {
	dir, _ := mustCreate(t, commsReportCase(t, "Ann"), Options{Filter: records.Filter{Types: []string{"contact"}}})
	files := tree(t, dir)
	if files["comms/addresses-0001.html"] != "" || len(rowsOf(t, dir, "csv/comms-addresses.csv")) != 0 {
		t.Fatal("a report of contacts only has communication entries")
	}
	if ov := read(t, dir, "report.html"); !strings.Contains(ov, "<td>Addresses</td><td>0</td>") {
		t.Errorf("the overview does not show the empty summary as such")
	}
}

func TestReportCommsTooLarge(t *testing.T) {
	defer func(b func(context.Context, *records.Reader, records.Filter, comms.Options) (comms.Summary, error)) {
		buildComms = b
	}(buildComms)
	buildComms = func(context.Context, *records.Reader, records.Filter, comms.Options) (comms.Summary, error) {
		return comms.Summary{}, fmt.Errorf("%w: more than 1000000 addresses", comms.ErrTooLarge)
	}
	dir, _ := mustCreate(t, commsReportCase(t, "Ann"), Options{})
	files := tree(t, dir)
	for rel := range files {
		if strings.HasPrefix(rel, "comms/") || strings.HasPrefix(rel, "csv/comms-") {
			t.Errorf("%s was written for a summary that was not made", rel)
		}
	}
	if ov := read(t, dir, "report.html"); !strings.Contains(ov, "The communication summary was not made") || !strings.Contains(ov, "more than 1000000 addresses") {
		t.Errorf("the overview does not say the summary was not made and why")
	}
}

func TestReportCommsEscapesEvidenceText(t *testing.T) {
	dir, _ := mustCreate(t, commsReportCase(t, "<script>alert(1)</script>"), Options{})
	page := read(t, dir, "comms/addresses-0001.html")
	checkInert(t, "addresses-0001.html", page)
	if strings.Contains(page, "<script>alert") {
		t.Fatal("a name from the device is not escaped")
	}
}

// An address only a deleted message's thread names is clipped on the page and whole in the table, with its
// thread-only message counted not live; its link says it rests only on records that are not live.
func TestReportCommsThreadOnlyNotLiveAndClipped(t *testing.T) {
	long := strings.Repeat("x", 600) + "@x"
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	m := message.Message{
		Channel: "whatsapp", Direction: "in", Kind: "text", Thread: &message.Thread{ID: "g1", Members: []string{long}},
		Participants: []message.Participant{{Role: "from", Address: "a@x"}},
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, []records.Record{
		{Type: "message", ArtifactID: art.ID, Summary: "m", Deleted: true, Time: tlAt(0), Payload: m.Payload()},
	})
	dir, _ := mustCreate(t, c, Options{})
	if page := read(t, dir, "comms/addresses-0001.html"); strings.Contains(page, long) || !strings.Contains(page, " … (602 bytes)") {
		t.Error("the page does not clip the long address")
	}
	rows := rowsOf(t, dir, "csv/comms-addresses.csv")
	var found bool
	for _, r := range rows {
		if r["address"] == long {
			found = true
			if r["thread only"] != "1" || r["not live"] != "1" || r["messages"] != "0" {
				t.Errorf("long address row %v", r)
			}
		}
	}
	if !found {
		t.Errorf("the table does not hold the whole address: %d rows", len(rows))
	}
	if links := rowsOf(t, dir, "csv/comms-links.csv"); len(links) != 1 || links[0]["not live"] != "1" || links[0]["conversations"] != "1" {
		t.Errorf("links %v", links)
	}
}
