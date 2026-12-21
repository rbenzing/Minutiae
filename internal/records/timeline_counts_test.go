package records_test

import (
	"errors"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

func TestTimelineCountsUntimedAndUnplaced(t *testing.T) {
	unknown := records.Time{T: tl0, Basis: records.BasisLocalUnknown}
	r := timelineCase(t, []records.Record{
		{}, // no time at all
		{Times: []records.NamedTime{named("sent", *tlAt(0))}},                         // no main time, one placed named time
		{Time: &unknown, Times: []records.NamedTime{named("read", unknown)}},          // two unplaced events
		{Time: tlAt(time.Second), Times: []records.NamedTime{named("sent", unknown)}}, // placed main, unplaced named
	})
	got, err := r.TimelineCounts(ctx, records.TimelineQuery{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (records.TimelineCounts{Untimed: 1, Unplaced: 3}); got != want {
		t.Fatalf("every kind: got %+v, want %+v", got, want)
	}
	got, err = r.TimelineCounts(ctx, records.TimelineQuery{Kinds: []records.EventKind{{}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (records.TimelineCounts{Untimed: 1, Unplaced: 1}); got != want {
		t.Fatalf("main events: got %+v, want %+v", got, want)
	}
}

func TestTimelineCountsCap(t *testing.T) {
	r := timelineCase(t, []records.Record{{}, {}, {}, {}, {}})
	got, err := r.TimelineCounts(ctx, records.TimelineQuery{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !got.UntimedCapped || got.Untimed != 3 {
		t.Fatalf("got %+v, want 3 capped", got)
	}
	if _, err := r.TimelineCounts(ctx, records.TimelineQuery{}, -1); !errors.Is(err, records.ErrInvalidPage) {
		t.Fatalf("limit -1: %v, want ErrInvalidPage", err)
	}
	unknown := records.Time{T: tl0, Basis: records.BasisLocalUnknown}
	r = timelineCase(t, []records.Record{
		{Time: &unknown, Times: []records.NamedTime{named("aa", unknown), named("bb", unknown)}},
		{Time: &unknown, Times: []records.NamedTime{named("aa", unknown)}},
	})
	got, err = r.TimelineCounts(ctx, records.TimelineQuery{}, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unplaced != 4 || !got.UnplacedCapped {
		t.Fatalf("unplaced over the streams: got %+v, want 4 capped", got)
	}
	got, err = r.TimelineCounts(ctx, records.TimelineQuery{}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unplaced != 5 || got.UnplacedCapped {
		t.Fatalf("unplaced at the cap: got %+v, want 5 exact", got)
	}
}

func TestTimelineCountsIgnoreTheEventWindow(t *testing.T) {
	unknown := records.Time{T: tl0, Basis: records.BasisLocalUnknown}
	r := timelineCase(t, []records.Record{
		{Type: "note"},
		{Type: "note", Time: &unknown},
		{Type: "message", Payload: recordstest.ValidPayload("message"), Time: &unknown},
	})
	from, to := tl0.Add(time.Hour), tl0.Add(2*time.Hour)
	got, err := r.TimelineCounts(ctx, records.TimelineQuery{From: &from, To: &to}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (records.TimelineCounts{Untimed: 1, Unplaced: 2}); got != want {
		t.Fatalf("with a window: got %+v, want %+v", got, want)
	}
	got, err = r.TimelineCounts(ctx, records.TimelineQuery{Records: records.Filter{Types: []string{"message"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := (records.TimelineCounts{Untimed: 0, Unplaced: 1}); got != want {
		t.Fatalf("type message: got %+v, want %+v", got, want)
	}
}

func TestCountEventsMatchesTheTimeline(t *testing.T) {
	unknown := records.Time{T: tl0, Basis: records.BasisLocalUnknown}
	r := timelineCase(t, []records.Record{
		{Time: tlAt(0), Times: []records.NamedTime{named("sent", *tlAt(time.Second)), named("read", unknown)}},
		{Time: &unknown, Times: []records.NamedTime{named("sent", *tlAt(time.Hour))}},
		{},
	})
	from := tl0.Add(time.Second)
	for name, q := range map[string]records.TimelineQuery{
		"placed":    {},
		"unplaced":  {Unplaced: true},
		"window":    {From: &from},
		"kind sent": {Kinds: []records.EventKind{{Named: true, Kind: "sent"}}},
	} {
		n, capped, err := r.CountEvents(ctx, q, 0)
		if err != nil {
			t.Fatal(err)
		}
		if want := len(walkTimeline(t, r, q, false, 100)); n != int64(want) || capped {
			t.Errorf("%s: counted %d (capped %v), the timeline lists %d", name, n, capped, want)
		}
	}
	if n, capped, err := r.CountEvents(ctx, records.TimelineQuery{}, 2); err != nil || n != 2 || !capped {
		t.Errorf("capped: %d %v %v, want 2 capped", n, capped, err)
	}
	if _, _, err := r.CountEvents(ctx, records.TimelineQuery{}, -1); !errors.Is(err, records.ErrInvalidPage) {
		t.Errorf("limit -1: %v, want ErrInvalidPage", err)
	}
}
