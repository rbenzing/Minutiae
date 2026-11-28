package iostelegram_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// TestTelegramIOSCapsAreCountedNeverSilent (design 14, plan "Notes, warnings, reasons"; unknown is never absent): every
// cap is counted. X6 (65 attributes) lists 64 with raw.attributes_total 65 and raw.attributes_truncated; 65 distinct
// classes give a classes_seen note of at most 64 named classes then other:<n>, whose counts add up to every item, within
// the note's 1,000 bytes and never cut without its count; 1,001 undecoded entries give one counted warning, never 1,001.
func TestTelegramIOSCapsAreCountedNeverSilent(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	raw := rawOf(byRowid(t, res, 6))
	if n, _ := asInt(raw["attributes_total"]); n != 65 || raw["attributes_truncated"] != true || len(itemsOf(t, raw, "attributes")) != 64 {
		t.Errorf("X6: attributes_total %v, attributes_truncated %v, %d listed", raw["attributes_total"], raw["attributes_truncated"], len(itemsOf(t, raw, "attributes")))
	}

	// 65 distinct classes the type table does not name, in one entry
	var attrs [][]byte
	for i := range 65 {
		attrs = append(attrs, pbRoot(pbObj(fmt.Sprintf("FixtureCapClass%02d", i), pbI32("v", i))))
	}
	_, cres := goRecords(t, insertT7(msgKey(peerUser, 1), blobLit(pbEntry(0, nil, "x", attrs, nil, nil))))
	note := cres.Notes["classes_seen"]
	if len(note) > 1000 || strings.Contains(note, "…") {
		t.Errorf("classes_seen is %d bytes or cut without its count: %q", len(note), note)
	}
	parts := strings.Split(note, ",")
	last := parts[len(parts)-1]
	if !strings.HasPrefix(last, "other:") || len(parts)-1 > 64 {
		t.Errorf("classes_seen has %d named classes and ends %q, want at most 64 then other:<n>", len(parts)-1, last)
	}
	var sum int64
	for _, p := range parts {
		i := strings.LastIndexByte(p, ':')
		n, err := strconv.ParseInt(p[i+1:], 10, 64)
		if err != nil {
			t.Fatalf("classes_seen part %q", p)
		}
		sum += n
	}
	if sum != 65 {
		t.Errorf("classes_seen counts %d items, want 65: %q", sum, note)
	}

	// 1,001 entries that stop at their first field
	var sb strings.Builder
	sb.WriteString("INSERT INTO t7 VALUES ")
	for i := 1; i <= 1001; i++ {
		if i > 1 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, "(%s, X'00')", blobLit(msgKey(peerUser, i)))
	}
	recs, ures := goRecords(t, sb.String())
	if len(recs) != 1001 {
		t.Fatalf("%d records, want 1001", len(recs))
	}
	n := 0
	for _, w := range ures.Warnings {
		if strings.HasPrefix(w.Reason, "telegram-ios-entry-undecoded") {
			n++
			if w.Reason != "telegram-ios-entry-undecoded: t7: 1001 records (truncated:1001)" {
				t.Errorf("warning %q", w.Reason)
			}
		}
	}
	if n != 1 || len(ures.Warnings) > 2 {
		t.Errorf("%d entry warnings, %d warnings in all: want one counted warning", n, len(ures.Warnings))
	}
	if ures.Notes["entry_states"] != "truncated:1001" {
		t.Errorf("entry_states %q", ures.Notes["entry_states"])
	}
}
