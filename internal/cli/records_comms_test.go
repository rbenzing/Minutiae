package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const hostileAddress = "evil\x1b[31m\u202eredrum"

// commsDataset is a closed case: "+15550100" (Ann) in two messages and one call, "b@x" and the hostile address in one
// group message each, all three in WhatsApp thread g1; plus a message whose parties are unknown.
func commsDataset(t *testing.T) string {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	at := func(m int) *records.Time { return &records.Time{T: time.Date(2026, 10, 4, 9, m, 0, 0, time.UTC)} }
	party := func(role, addr, name string) message.Participant {
		return message.Participant{Role: role, Address: addr, Name: name}
	}
	msg := func(m message.Message, tm *records.Time) records.Record {
		if m.Channel == "" {
			m.Channel = "sms"
		}
		m.Direction, m.Kind = "in", "text"
		return records.Record{Type: "message", ArtifactID: art.ID, Summary: "m", Time: tm, Payload: m.Payload()}
	}
	g1 := &message.Thread{ID: "g1"}
	recordstest.Ingest(t, c, recParser, []string{art.ID}, []records.Record{
		msg(message.Message{Participants: []message.Participant{party("from", "+15550100", "Ann")}}, at(0)),
		msg(message.Message{Channel: "whatsapp", Thread: g1, Participants: []message.Participant{party("from", "+15550100", "")}}, at(1)),
		msg(message.Message{Channel: "whatsapp", Thread: g1, Participants: []message.Participant{party("from", "b@x", "")}}, at(2)),
		msg(message.Message{Channel: "whatsapp", Thread: g1, Participants: []message.Participant{party("from", hostileAddress, "")}}, at(3)),
		msg(message.Message{ParticipantsUnknown: true}, at(4)),
		{Type: "call", ArtifactID: art.ID, Summary: "c", Time: at(5), Payload: validPayload("call", map[string]any{"address": "+15550100", "direction": "out", "outcome": "missed"})},
	})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return c.Dir
}

func commsText(t *testing.T, args ...string) string {
	t.Helper()
	code, out := run(t, Deps{}, append([]string{"records", "comms"}, args...)...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	return out
}

func TestRecordsCommsText(t *testing.T) {
	dir := commsDataset(t)
	out := commsText(t, "--case", dir)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.HasPrefix(lines[0], "+15550100  phone  messages 2 (from 2, to 0, member 0)  calls 1 (in 0, out 1, missed 1)  2026-10-04T09:00:00Z..2026-10-04T09:05:00Z  Ann (message, 1)") {
		t.Errorf("first line %q", lines[0])
	}
	for _, want := range []string{
		"# messages: 5", "# calls: 1", "# messages with no known parties: 1", "# calls with no address: 0",
		"# conversations too large to link: 0",
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("no line %q in\n%s", want, out)
		}
	}
	out = commsText(t, "--case", dir, "--limit", "1")
	if !strings.Contains(out, "# more addresses: 2\n") || strings.Contains(out, "b@x") {
		t.Errorf("--limit 1:\n%s", out)
	}
}

func TestRecordsCommsLinks(t *testing.T) {
	out := commsText(t, "--case", commsDataset(t), "--links", "--limit", "2")
	if !strings.HasPrefix(out, "+15550100  b@x  conversations 1\n") || !strings.Contains(out, "# more links: 1\n") {
		t.Errorf("links:\n%s", out)
	}
}

func TestRecordsCommsJSON(t *testing.T) {
	var got struct {
		Addresses []struct {
			Address  string `json:"address"`
			Messages int64  `json:"messages"`
			Calls    int64  `json:"calls"`
			Names    []struct {
				Text    string `json:"text"`
				Source  string `json:"source"`
				Records int64  `json:"records"`
			} `json:"names"`
			Channels []struct {
				Record  string  `json:"record"`
				Channel *string `json:"channel"`
				Count   int64   `json:"count"`
			} `json:"channels"`
		} `json:"addresses"`
		Links  []struct{ A, B string } `json:"links"`
		Totals struct {
			Addresses int64 `json:"addresses"`
			Links     int64 `json:"links"`
			Messages  int64 `json:"messages"`
		} `json:"totals"`
	}
	cliJSON(t, &got, "records", "comms", "--case", commsDataset(t), "--limit", "1")
	if len(got.Addresses) != 1 || len(got.Links) != 1 || got.Totals.Addresses != 3 || got.Totals.Links != 3 || got.Totals.Messages != 5 {
		t.Fatalf("%+v", got)
	}
	a := got.Addresses[0]
	if a.Address != "+15550100" || a.Messages != 2 || a.Calls != 1 || len(a.Names) != 1 || a.Names[0].Text != "Ann" || len(a.Channels) != 3 {
		t.Errorf("first address %+v", a)
	}
}

func TestRecordsCommsEscapesDeviceText(t *testing.T) {
	var errBuf bytes.Buffer
	code, out := run(t, Deps{Err: &errBuf}, "records", "comms", "--case", commsDataset(t))
	if code != 0 || strings.Contains(out, "\x1b") || strings.Contains(out, "\u202e") || !strings.Contains(out, "evil") {
		t.Fatalf("exit %d, device text not escaped:\n%q", code, out)
	}
}

// An address only a deleted message's thread names shows its thread-only message as not live, clipped on the line and
// whole in JSON; its link says it rests only on records that are not live.
func TestRecordsCommsThreadOnlyNotLiveAndClipped(t *testing.T) {
	long := strings.Repeat("x", 600) + "@x"
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	m := message.Message{
		Channel: "whatsapp", Direction: "in", Kind: "text", Thread: &message.Thread{ID: "g1", Members: []string{long}},
		Participants: []message.Participant{{Role: "from", Address: "a@x"}},
	}
	recordstest.Ingest(t, c, recParser, []string{art.ID}, []records.Record{
		{Type: "message", ArtifactID: art.ID, Summary: "m", Deleted: true, Time: &records.Time{T: time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)}, Payload: m.Payload()},
	})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	out := commsText(t, "--case", c.Dir)
	if strings.Contains(out, long) || !strings.Contains(out, " … (602 bytes)  ") {
		t.Errorf("the long address is not clipped:\n%s", out)
	}
	if !strings.Contains(out, "thread only 1") || !strings.Contains(out, "not live 1") {
		t.Errorf("no thread-only, not-live count:\n%s", out)
	}
	if links := commsText(t, "--case", c.Dir, "--links"); !strings.Contains(links, "conversations 1 (1 not live)") || strings.Contains(links, long) {
		t.Errorf("links:\n%s", links)
	}
	var got struct {
		Addresses []struct {
			Address    string `json:"address"`
			ThreadOnly int64  `json:"thread_only"`
			NotLive    int64  `json:"not_live"`
		} `json:"addresses"`
		Links []struct {
			NotLive int64 `json:"not_live"`
		} `json:"links"`
	}
	cliJSON(t, &got, "records", "comms", "--case", c.Dir)
	if len(got.Addresses) != 2 || len(got.Links) != 1 || got.Links[0].NotLive != 1 {
		t.Fatalf("%+v", got)
	}
	for _, a := range got.Addresses {
		if a.Address == long && (a.ThreadOnly != 1 || a.NotLive != 1) || a.Address != long && a.Address != "a@x" {
			t.Errorf("address %d bytes: thread only %d, not live %d", len(a.Address), a.ThreadOnly, a.NotLive)
		}
	}
}
