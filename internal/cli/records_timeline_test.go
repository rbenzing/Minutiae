package cli

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

const hostileSummary = "evil\x1b[31m\u202eredrum"

// tlDataset is a closed case whose placed timeline is, in order: 1 time:sent, 1 time, 1 time:time, 2 time:read, 6 time;
// its one unplaced event is the main time of record 2; records 3, 4 and 5 have no time.
func tlDataset(t *testing.T) string {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize))
	at := func(h, m int) records.Time { return records.Time{T: time.Date(2026, 10, 4, h, m, 0, 0, time.UTC)} }
	t1, t2, t3, t4, t6 := at(9, 0), at(8, 59), at(9, 5), at(9, 30), at(11, 0)
	recordstest.Ingest(t, c, recParser, []string{art.ID}, []records.Record{
		{
			Type: "message", ArtifactID: art.ID, Summary: "hello", Time: &t1, Payload: validPayload("message", nil),
			Times: []records.NamedTime{{Kind: "sent", Time: t2}, {Kind: "time", Time: t3}},
		},
		{
			Type: "call", ArtifactID: art.ID, Summary: "a call", Payload: validPayload("call", nil),
			Time:  &records.Time{T: time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC), Basis: records.BasisLocalUnknown},
			Times: []records.NamedTime{{Kind: "read", Time: t4}},
		},
		{Type: "note", ArtifactID: art.ID, Summary: "untimed one", Payload: map[string]any{}},
		{Type: "note", ArtifactID: art.ID, Summary: "untimed two", Payload: map[string]any{}},
		{Type: "note", ArtifactID: art.ID, Summary: "untimed three", Payload: map[string]any{}},
		{
			Type: "note", ArtifactID: art.ID, Summary: hostileSummary, Time: &t6, Payload: map[string]any{},
			Deleted: true, Recovery: "carve", Confidence: rptr(40),
		},
	})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return c.Dir
}

type jsonEvent struct {
	Time *struct {
		UnixMicro int64  `json:"unix_us"`
		Basis     string `json:"basis"`
		Display   string `json:"display"`
	} `json:"time"`
	Named  bool      `json:"named"`
	Kind   string    `json:"kind"`
	End    *struct{} `json:"end"`
	Record jsonRow   `json:"record"`
}

type jsonTimeline struct {
	Events         []jsonEvent `json:"events"`
	NextCursor     string      `json:"next_cursor"`
	UntimedRecords int64       `json:"untimed_records"`
	UntimedCapped  bool        `json:"untimed_capped"`
	UnplacedEvents int64       `json:"unplaced_events"`
	UnplacedCapped bool        `json:"unplaced_capped"`
}

// tlEvents names the events of a timeline as "<id> <kind as shown>".
func tlEvents(t *testing.T, args ...string) []string {
	t.Helper()
	var l jsonTimeline
	cliJSON(t, &l, append([]string{"records", "timeline"}, args...)...)
	var out []string
	for _, e := range l.Events {
		k := "time"
		if e.Named {
			k = "time:" + e.Kind
		}
		out = append(out, strings.Join([]string{strconv.FormatInt(e.Record.ID, 10), k}, " "))
	}
	return out
}

func TestRecordsTimelineTextAndJSON(t *testing.T) {
	dir := tlDataset(t)
	code, out := run(t, Deps{}, "records", "timeline", "--case", dir)
	if code != 0 {
		t.Fatalf("timeline: %d %s", code, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	want := []struct{ time, kind, id, typ string }{
		{"2026-10-04T08:59:00Z", "time:sent", "#1", "message"},
		{"2026-10-04T09:00:00Z", "time", "#1", "message"},
		{"2026-10-04T09:05:00Z", "time:time", "#1", "message"},
		{"2026-10-04T09:30:00Z", "time:read", "#2", "call"},
		{"2026-10-04T11:00:00Z", "time", "#6", "note"},
	}
	if len(lines) != len(want)+2 {
		t.Fatalf("%d lines:\n%s", len(lines), out)
	}
	for i, w := range want {
		f := strings.Fields(lines[i])
		if len(f) < 5 || f[0] != w.time || f[1] != w.kind || f[2] != w.id || f[3] != w.typ {
			t.Errorf("line %d = %q, want %v", i, lines[i], w)
		}
	}
	if !strings.Contains(lines[4], "[deleted] [recovered:carve] [conf 40]") {
		t.Errorf("marks missing: %q", lines[4])
	}
	if lines[5] != "# records with no time: 3" || lines[6] != "# events of unknown zone not shown: 1 (list them with --zone unknown)" {
		t.Errorf("trailer:\n%s\n%s", lines[5], lines[6])
	}

	var l jsonTimeline
	cliJSON(t, &l, "records", "timeline", "--case", dir)
	if len(l.Events) != 5 || l.NextCursor != "" || l.UntimedRecords != 3 || l.UntimedCapped || l.UnplacedEvents != 1 || l.UnplacedCapped {
		t.Fatalf("json: %+v", l)
	}
	if e := l.Events[0]; !e.Named || e.Kind != "sent" || e.Record.ID != 1 || e.Time == nil || e.Time.Basis != "utc" || e.End != nil {
		t.Fatalf("first event: %+v", e)
	}
	if e := l.Events[1]; e.Named || e.Kind != "" || e.Record.ID != 1 {
		t.Fatalf("second event: %+v", e)
	}
}

func TestRecordsTimelineKindTimeIsNotNamed(t *testing.T) {
	dir := tlDataset(t)
	if got, want := tlEvents(t, "--case", dir, "--kind", "time"), []string{"1 time", "6 time"}; !slices.Equal(got, want) {
		t.Fatalf("--kind time = %v, want %v", got, want)
	}
	if got, want := tlEvents(t, "--case", dir, "--kind", "time:time"), []string{"1 time:time"}; !slices.Equal(got, want) {
		t.Fatalf("--kind time:time = %v, want %v", got, want)
	}
	if got, want := tlEvents(t, "--case", dir, "--kind", "read", "--kind", "time:sent"), []string{"1 time:sent", "2 time:read"}; !slices.Equal(got, want) {
		t.Fatalf("--kind read --kind time:sent = %v, want %v", got, want)
	}
	for _, bad := range []string{"time:", "Bad", ""} {
		if code, out := run(t, Deps{}, "records", "timeline", "--case", dir, "--kind", bad); code != 2 {
			t.Errorf("--kind %q: exit %d, want 2: %s", bad, code, out)
		}
	}
}

func TestRecordsTimelinePaginationAndZone(t *testing.T) {
	dir := tlDataset(t)
	var got []string
	cur := ""
	for pages := 0; ; pages++ {
		args := []string{"records", "timeline", "--case", dir, "--limit", "1"}
		if cur != "" {
			args = append(args, "--cursor", cur)
		}
		var l jsonTimeline
		cliJSON(t, &l, args...)
		for _, e := range l.Events {
			got = append(got, strconv.FormatInt(e.Record.ID, 10)+" "+e.Kind)
		}
		if cur = l.NextCursor; cur == "" || pages > 10 {
			break
		}
	}
	if want := []string{"1 sent", "1 ", "1 time", "2 read", "6 "}; !slices.Equal(got, want) {
		t.Fatalf("pages = %q, want %q", got, want)
	}
	if got, want := tlEvents(t, "--case", dir, "--sort", "-ts"), []string{"6 time", "2 time:read", "1 time:time", "1 time", "1 time:sent"}; !slices.Equal(got, want) {
		t.Fatalf("--sort -ts = %v, want %v", got, want)
	}
	code, out := run(t, Deps{}, "records", "timeline", "--case", dir, "--zone", "unknown")
	if code != 0 {
		t.Fatalf("--zone unknown: %d %s", code, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "2026-10-04T10:00:00~local  time  #2  call") || lines[1] != "# records with no time: 3" {
		t.Fatalf("--zone unknown:\n%s", out)
	}
	for _, args := range [][]string{
		{"--zone", "unknown", "--from", "2026-10-04T00:00:00Z"},
		{"--zone", "other"},
		{"--sort", "id"},
		{"--limit", "0"},
		{"--cursor", "e1.bogus"},
	} {
		if code, out := run(t, Deps{}, append([]string{"records", "timeline", "--case", dir}, args...)...); code != 2 {
			t.Errorf("%v: exit %d, want 2: %s", args, code, out)
		}
	}
}

func TestRecordsTimelineEscapesEvidenceText(t *testing.T) {
	dir := tlDataset(t)
	code, out := run(t, Deps{}, "records", "timeline", "--case", dir, "--kind", "time")
	if code != 0 {
		t.Fatalf("timeline: %d %s", code, out)
	}
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Fatalf("raw control or bidi character in the text output: %q", out)
	}
	var l jsonTimeline
	cliJSON(t, &l, "records", "timeline", "--case", dir, "--kind", "time")
	if len(l.Events) != 2 || l.Events[1].Record.Summary != hostileSummary {
		t.Fatalf("json summary = %q, want it as given", l.Events[1].Record.Summary)
	}
}

func TestRecordsTimelineCountCapIsShown(t *testing.T) {
	dir := tlDataset(t)
	old := timelineCountLimit
	timelineCountLimit = 2
	defer func() { timelineCountLimit = old }()
	code, out := run(t, Deps{}, "records", "timeline", "--case", dir)
	if code != 0 || !strings.Contains(out, "# records with no time: at least 2\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	var l jsonTimeline
	cliJSON(t, &l, "records", "timeline", "--case", dir)
	if l.UntimedRecords != 2 || !l.UntimedCapped {
		t.Fatalf("json counts: %+v", l)
	}
}
