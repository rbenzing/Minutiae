package iostelegram_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// rawOfPayload is payload.raw (nil when absent).
func rawOfPayload(p map[string]any) map[string]any {
	raw, _ := p["raw"].(map[string]any)
	return raw
}

// rawOf is a record's payload.raw.
func rawOf(r records.Record) map[string]any { return rawOfPayload(r.Payload) }

// rowidOf is the rowid a record's locator names (-1 when it names none).
func rowidOf(r records.Record) int64 {
	_, rest, ok := strings.Cut(r.Locator, ";rowid=")
	if !ok {
		return -1
	}
	num, _, _ := strings.Cut(rest, ";")
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// runVariant is Parse of a committed variant with its -wal at the app path (account-9876543210).
func runVariant(t *testing.T, variant string) parsertest.Result {
	t.Helper()
	res := parseOf(t, variantFiles(t, variant, true), appRemote, appLogical)
	if res.Err != nil {
		t.Fatalf("%s: Parse: %v", variant, res.Err)
	}
	return res
}

// byRowid is the t7 record of rowid in res; it fails the test when there is none.
func byRowid(t *testing.T, res parsertest.Result, rowid int64) records.Record {
	t.Helper()
	for _, r := range res.Records {
		if strings.HasPrefix(r.Locator, "sqlite:table=t7;") && rowidOf(r) == rowid {
			return r
		}
	}
	t.Fatalf("no t7 record of rowid %d", rowid)
	return records.Record{}
}

// itemsOf is raw.<key> as a list of objects.
func itemsOf(t *testing.T, raw map[string]any, key string) []map[string]any {
	t.Helper()
	list, _ := raw[key].([]any)
	out := make([]map[string]any, len(list))
	for i, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			t.Fatalf("raw.%s[%d] is %T", key, i, e)
		}
		out[i] = m
	}
	return out
}

// TestTelegramIOSScheduledMessagesAreLabelled (Review Focus 5, design 4.4): M22, an outgoing message of namespace 3,
// is kept; raw.namespace_label names the namespace from facts.tsv, raw.time_basis says its key timestamp is a schedule
// time, and its status is queued, never sent.
func TestTelegramIOSScheduledMessagesAreLabelled(t *testing.T) {
	r := byRowid(t, runVariant(t, "tgios-main"), 27) // M22, in the WAL
	raw := rawOf(r)
	if r.Type != "message" || raw["namespace"] != int64(3) {
		t.Fatalf("rowid 27 is %s of namespace %v, want M22's message", r.Type, raw["namespace"])
	}
	if raw["namespace_label"] != "scheduled-cloud" || raw["time_basis"] != "scheduled" {
		t.Errorf("namespace_label %v, time_basis %v", raw["namespace_label"], raw["time_basis"])
	}
	if r.Payload["direction"] != "out" || r.Payload["status"] != "queued" {
		t.Errorf("direction %v, status %v, want out and queued", r.Payload["direction"], r.Payload["status"])
	}
	if r.Payload["guid"] != "3:1" {
		t.Errorf("guid %v, want 3:1", r.Payload["guid"])
	}
}

// TestTelegramIOSUnknownClassIsStated (design 8, ruling Q6): M17's four attributes are a hash outside the table, a
// historical class, a nested-unverified hash and a Codable-adapter attribute: the first and third are unknown-class with
// their hash and no class, the others are named and decoded; the entry is partial; no item is named by its keys.
func TestTelegramIOSUnknownClassIsStated(t *testing.T) {
	raw := rawOf(byRowid(t, runVariant(t, "tgios-main"), 17))
	items := itemsOf(t, raw, "attributes")
	want := []struct{ hash, class, state string }{
		{"0x0badc0de", "", "unknown-class"},
		{"0x3d99cd20", "WasScheduledMessageAttribute", "decoded"},
		{"0xe80f77d9", "", "unknown-class"},
		{"0xc6c667fd", "ViewCountMessageAttribute", "decoded"},
	}
	if len(items) != len(want) {
		t.Fatalf("%d attributes, want %d", len(items), len(want))
	}
	for i, w := range want {
		cls, named := items[i]["class"]
		if items[i]["hash"] != w.hash || items[i]["state"] != w.state || (w.class == "" && named) || (w.class != "" && cls != w.class) {
			t.Errorf("attribute %d = %v, want hash %s class %q state %s", i, items[i], w.hash, w.class, w.state)
		}
	}
	if raw["entry_state"] != "partial" {
		t.Errorf("entry_state %v, want partial", raw["entry_state"])
	}
}

// TestTelegramIOSWorkCounters (design 16, ruling Q14; plan Task 7, extended in Task 8): Parse of tgios-main hands the
// decoder each t7 entry once: entryDecodes equals the rows of t7.
func TestTelegramIOSWorkCounters(t *testing.T) {
	f := parsertest.LoadFixture(t, "testdata", "tgios-main")
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, variantFiles(t, "tgios-main", true), appRemote, appLogical).Input(h, p, false)
	out := &noteEmitter{notes: map[string]string{}}
	n, err := iostelegram.ParseCounters(context.Background(), in, out)
	if err != nil {
		t.Fatal(err)
	}
	if want := f.Expect.Notes["rows.t7"]; strconv.FormatInt(n, 10) != want || out.records != 30 {
		t.Errorf("entryDecodes %d, %d records; t7 holds %s rows", n, out.records, want)
	}
}

// noteEmitter counts the records and keeps the notes.
type noteEmitter struct {
	records int
	notes   map[string]string
}

func (e *noteEmitter) Emit(context.Context, records.Record) error { e.records++; return nil }
func (e *noteEmitter) Warn(context.Context, string, string) error { return nil }
func (e *noteEmitter) Note(k, v string)                           { e.notes[k] = v }
func (e *noteEmitter) Progress(int64, int64)                      {}
