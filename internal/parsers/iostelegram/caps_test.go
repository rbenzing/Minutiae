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
// Plan 4I6c Task 10 (design 6.6): a poll's rows are capped at 64 each and counted, X50's 65 options as options_total 65
// with options_truncated and X112's 65 recent voters as recent_voters_total 65 with recent_voters_truncated.
func TestTelegramIOSCapsAreCountedNeverSilent(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	for _, c := range []struct {
		id         int64
		list, keys string
	}{{50, "poll_options", "options"}, {92, "poll_recent_voters", "recent_voters"}} {
		r := rawOf(byID(t, res, c.id))
		item := itemsOf(t, r, "media")[0]
		if n, _ := asInt(item[c.keys+"_total"]); n != 65 || item[c.keys+"_truncated"] != true || len(itemsOf(t, r, c.list)) != 64 {
			t.Errorf("X%d: %s_total %v, %s_truncated %v, %d rows; want 65, true and 64", c.id, c.keys, item[c.keys+"_total"], c.keys,
				item[c.keys+"_truncated"], len(itemsOf(t, r, c.list)))
		}
	}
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

	// 65 attachments then an action past the cap (final review F4): raw.media lists 64 with media_total 66 and
	// media_truncated, the attachments are cut at 64 with raw.attachments_total 65 and raw.attachments_truncated, and
	// the action item past every cap is still read (a phone call is still a call)
	var files [][]byte
	for i := range 65 {
		files = append(files, pbRoot(pbObj("TelegramMediaFile", pbStr("mt", fmt.Sprintf("text/x-cap%02d", i)))))
	}
	mrecs, _ := goRecords(t,
		insertT7(msgKey(peerUser, 1), blobLit(pbEntry(4, nil, "", nil, files, nil))),
		insertT7(msgKey(peerUser, 2), blobLit(pbEntry(4, nil, "", nil, files[:64], nil))),
	)
	mraw := rawOf(mrecs[1])
	if n, _ := asInt(mraw["media_total"]); n != 65 || mraw["media_truncated"] != true || len(itemsOf(t, mraw, "media")) != 64 {
		t.Errorf("65 files: media_total %v, media_truncated %v, %d listed", mraw["media_total"], mraw["media_truncated"], len(itemsOf(t, mraw, "media")))
	}
	atts, _ := mrecs[1].Payload["attachments"].([]any)
	if n, _ := asInt(mraw["attachments_total"]); n != 65 || mraw["attachments_truncated"] != true || len(atts) != 64 {
		t.Errorf("65 files: attachments_total %v, attachments_truncated %v, %d attachments", mraw["attachments_total"], mraw["attachments_truncated"], len(atts))
	}
	full := rawOf(mrecs[2])
	if atts, _ := mrecs[2].Payload["attachments"].([]any); len(atts) != 64 || full["attachments_truncated"] != nil {
		t.Errorf("64 files: %d attachments, attachments_truncated %v", len(atts), full["attachments_truncated"])
	}
	if n, _ := asInt(full["attachments_total"]); n != 64 {
		t.Errorf("64 files: attachments_total %v", full["attachments_total"])
	}
	call := pbRoot(pbObj("TelegramMediaAction", pbI32("_rawValue", 14))) // the phone-call raw value of facts.tsv
	crecs, _ := goRecords(t, insertT7(msgKey(peerUser, 3), blobLit(pbEntry(4, nil, "", nil, append(append([][]byte(nil), files...), call), nil))))
	if crecs[3].Type != "call" {
		t.Errorf("a phone-call action past the media cap: record type %s, want call", crecs[3].Type)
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
