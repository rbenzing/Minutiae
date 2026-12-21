package comms_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	_ "github.com/rbenzing/minutiae/internal/recordtypes/all" // the payload validators
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

var (
	ctx    = context.Background()
	parser = records.Parser{Name: "test-parser", Version: "1"}
	t0     = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

func at(d time.Duration) *records.Time { return &records.Time{T: t0.Add(d), Basis: records.BasisUTC} }

func from(a string) message.Participant {
	return message.Participant{Role: message.RoleFrom, Address: a}
}

func to(a string) message.Participant { return message.Participant{Role: message.RoleTo, Address: a} }

func member(a string) message.Participant {
	return message.Participant{Role: message.RoleMember, Address: a}
}

// msg is a message record of artifact art; blank channel, direction and kind take sms, unknown and text.
func msg(art string, m message.Message, tm *records.Time) records.Record {
	if m.Channel == "" {
		m.Channel = message.ChannelSMS
	}
	if m.Direction == "" {
		m.Direction = message.DirUnknown
	}
	if m.Kind == "" {
		m.Kind = message.KindText
	}
	return records.Record{Type: message.Type, ArtifactID: art, Time: tm, Payload: m.Payload()}
}

// phoneCall is a call record of artifact art; a blank direction or outcome takes unknown.
func phoneCall(art string, c call.Call, tm *records.Time) records.Record {
	if c.Direction == "" {
		c.Direction = call.DirUnknown
	}
	if c.Outcome == "" {
		c.Outcome = call.OutcomeUnknown
	}
	return records.Record{Type: call.Type, ArtifactID: art, Time: tm, Payload: c.Payload()}
}

// commsCase ingests the records build makes for one artifact and returns the case.
func commsCase(t *testing.T, build func(art string) []records.Record) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<16))
	recordstest.Ingest(t, c, parser, []string{art.ID}, build(art.ID))
	return c
}

func build(t *testing.T, c *evidence.Case, f records.Filter) comms.Summary {
	t.Helper()
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	s, err := comms.Build(ctx, r, f, comms.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func find(t *testing.T, s comms.Summary, addr string) comms.Address {
	t.Helper()
	for _, a := range s.Addresses {
		if a.Address == addr {
			return a
		}
	}
	t.Fatalf("no address %q in %v", addr, s.Addresses)
	return comms.Address{}
}

func secs(f float64) *float64 { return &f }

func TestBuildCountsMessagesAndCallsPerAddress(t *testing.T) {
	const ann = "+15550100"
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{
			msg(art, message.Message{Direction: message.DirIn, Participants: []message.Participant{from(ann)}}, at(0)),
			msg(art, message.Message{Direction: message.DirOut, Participants: []message.Participant{to(ann)}}, at(time.Minute)),
			msg(art, message.Message{Direction: message.DirIn, Participants: []message.Participant{from(ann), member(ann), member("+15550199")}}, at(2*time.Minute)),
			phoneCall(art, call.Call{Direction: call.DirIn, Outcome: call.OutcomeAnswered, Address: ann, DurationS: secs(60)}, at(3*time.Minute)),
			phoneCall(art, call.Call{Direction: call.DirOut, Outcome: call.OutcomeMissed, Address: ann}, at(4*time.Minute)),
		}
	})
	a := find(t, build(t, c, records.Filter{}), ann)
	got := []int64{a.Messages, a.From, a.To, a.Member, a.MessagesIn, a.MessagesOut, a.MessagesUnknownDir, a.Calls, a.CallsIn, a.CallsOut, a.CallsUnknownDir, a.CallsMissed, a.CallsNoDuration}
	want := []int64{3, 2, 1, 0, 2, 1, 0, 2, 1, 1, 0, 1, 1}
	if !slices.Equal(got, want) || a.CallSeconds != 60 || a.Kind != "phone" {
		t.Fatalf("got %v seconds %v kind %q, want %v, 60, phone", got, a.CallSeconds, a.Kind, want)
	}
}

func TestBuildNeverMergesSpellings(t *testing.T) {
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{
			msg(art, message.Message{Participants: []message.Participant{from("+1 555-0100")}}, at(0)),
			msg(art, message.Message{Participants: []message.Participant{from("+15550100")}}, at(0)),
		}
	})
	if s := build(t, c, records.Filter{}); len(s.Addresses) != 2 {
		t.Fatalf("%d addresses, want 2: %v", len(s.Addresses), s.Addresses)
	}
}

func TestBuildChannelsAndNames(t *testing.T) {
	const ann = "+15550100"
	named := func(n string) message.Participant { p := from(ann); p.Name = n; return p }
	c := commsCase(t, func(art string) []records.Record {
		recs := []records.Record{
			msg(art, message.Message{Participants: []message.Participant{named("Ann")}}, at(0)),
			msg(art, message.Message{Channel: "whatsapp", Participants: []message.Participant{named("Ann")}}, at(0)),
			phoneCall(art, call.Call{Address: ann, Service: "whatsapp", NameCached: "Annie"}, at(0)),
			phoneCall(art, call.Call{Address: ann}, at(0)),
		}
		for i := range 8 { // 8 more distinct names, each once: 10 names in all
			recs = append(recs, msg(art, message.Message{Participants: []message.Participant{named(fmt.Sprintf("n%d", i))}}, at(0)))
		}
		return recs
	})
	a := find(t, build(t, c, records.Filter{}), ann)
	wantCh := []comms.Channel{{Record: "message", Channel: "sms", Count: 9}, {Record: "call", Channel: "", Count: 1}, {Record: "call", Channel: "whatsapp", Count: 1}, {Record: "message", Channel: "whatsapp", Count: 1}}
	if !slices.Equal(a.Channels, wantCh) {
		t.Errorf("channels %v, want %v", a.Channels, wantCh)
	}
	if len(a.Names) != 8 || a.NamesMore != 2 {
		t.Fatalf("%d names and %d more, want 8 and 2: %v", len(a.Names), a.NamesMore, a.Names)
	}
	if a.Names[0] != (comms.Name{Text: "Ann", Source: "message", Records: 2}) || a.Names[1] != (comms.Name{Text: "Annie", Source: "call", Records: 1}) {
		t.Errorf("names %v: want Ann (message, 2) then Annie (call, 1)", a.Names)
	}
}

func TestBuildTimesAndState(t *testing.T) {
	const ann = "+15550100"
	p := []message.Participant{from(ann)}
	c := commsCase(t, func(art string) []records.Record {
		deleted := msg(art, message.Message{Participants: p}, at(time.Hour))
		deleted.Deleted = true
		return []records.Record{
			msg(art, message.Message{Participants: p}, at(0)),
			msg(art, message.Message{Participants: p}, &records.Time{T: t0.Add(5 * time.Hour), Basis: records.BasisLocalOffset, OffsetMin: 60}),
			msg(art, message.Message{Participants: p}, &records.Time{T: t0.Add(-48 * time.Hour), Basis: records.BasisLocalUnknown}),
			msg(art, message.Message{Participants: p}, nil),
			deleted,
			msg(art, message.Message{Participants: p, Snapshot: map[string]any{"name": "snap-1", "xid": int64(0)}}, at(time.Hour)),
		}
	})
	a := find(t, build(t, c, records.Filter{}), ann)
	if a.First == nil || !a.First.Equal(t0) || a.Last == nil || !a.Last.Equal(t0.Add(5*time.Hour)) {
		t.Errorf("first %v last %v, want %v and the local-offset instant 5 h later", a.First, a.Last, t0)
	}
	if a.UnplacedTimes != 1 || a.Untimed != 1 || a.NotLive != 2 {
		t.Errorf("unplaced %d untimed %d not live %d, want 1, 1, 2", a.UnplacedTimes, a.Untimed, a.NotLive)
	}
}

func TestBuildTotalsAndSelection(t *testing.T) {
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{
			msg(art, message.Message{ParticipantsUnknown: true}, at(0)),
			phoneCall(art, call.Call{}, at(0)),
			msg(art, message.Message{Participants: []message.Participant{from("bb")}}, at(0)),
			msg(art, message.Message{Participants: []message.Participant{from("aa")}}, at(0)),
			msg(art, message.Message{Participants: []message.Participant{from("cc")}}, at(0)),
			msg(art, message.Message{Participants: []message.Participant{from("cc")}}, at(0)),
			{Type: "note", ArtifactID: art, Payload: recordstest.ValidPayload("note")},
		}
	})
	s := build(t, c, records.Filter{})
	if s.Messages != 5 || s.Calls != 1 || s.MessagesNoParties != 1 || s.CallsNoAddress != 1 {
		t.Errorf("totals %+v", s)
	}
	var order []string
	for _, a := range s.Addresses {
		order = append(order, a.Address)
	}
	if !slices.Equal(order, []string{"cc", "aa", "bb"}) {
		t.Errorf("order %v, want busiest first then bytes", order)
	}
	if s := build(t, c, records.Filter{Types: []string{"contact"}}); len(s.Addresses) != 0 || s.Messages != 0 {
		t.Errorf("a filter of contacts only: %+v, want an empty summary", s)
	}
	r, _ := records.NewReader(c)
	if _, err := comms.Build(ctx, r, records.Filter{Text: &records.TextQuery{}}, comms.Options{}); !errors.Is(err, records.ErrInvalidFilter) {
		t.Errorf("a text query: %v, want ErrInvalidFilter", err)
	}
}

// A payload the validator would refuse can only come from an altered database.
func TestBuildRefusesAnUndecodablePayload(t *testing.T) {
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{msg(art, message.Message{Participants: []message.Participant{from("aa")}}, at(0))}
	})
	recordstest.SetRecordColumn(t, c.Dir, 1, "payload", `{"channel":"sms"}`)
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	_, err = comms.Build(ctx, r, records.Filter{}, comms.Options{})
	if !errors.Is(err, evidence.ErrIntegrity) || !strings.Contains(err.Error(), "record 1") {
		t.Fatalf("%v, want an integrity error naming record 1", err)
	}
}

func TestBuildBoundsAddresses(t *testing.T) {
	defer comms.SetBounds(2, 5_000_000, 10_000_000)()
	c := commsCase(t, func(art string) []records.Record {
		return []records.Record{msg(art, message.Message{Participants: []message.Participant{from("aa"), to("bb"), to("cc")}}, at(0))}
	})
	r, _ := records.NewReader(c)
	s, err := comms.Build(ctx, r, records.Filter{}, comms.Options{})
	if !errors.Is(err, comms.ErrTooLarge) || len(s.Addresses) != 0 || !strings.Contains(err.Error(), "2 addresses") {
		t.Fatalf("%v with %d addresses, want ErrTooLarge naming the bound of 2 addresses and no summary", err, len(s.Addresses))
	}
}
