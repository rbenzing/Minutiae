package iostelegram_test

import (
	"strings"
	"testing"
)

// TestTelegramIOSHostileInputsAreStated (design 14, plan Task 4 Step 3 rows X1-X26 and X101+): Parse of tgios-hostile
// completes (no error, no panic, no contract violation, no refused record); every t7 row is one record, X8 (a 19-byte
// key) included with raw.key_state malformed and no time, guid or thread; a stopped entry's raw.entry_stop_offset lies
// within the entry (never past the cut: X101+ are M13's entry cut at every field boundary, entry_len is the cut); and
// the undecoded entries, items and t2 rows are each stated in one counted warning of the plan's text, never one by one.
func TestTelegramIOSHostileInputsAreStated(t *testing.T) {
	res := parseOf(t, variantFiles(t, "tgios-hostile", true), appRemote, appLogical)
	if res.Err != nil || len(res.Violations) != 0 || res.Refused != 0 {
		t.Fatalf("Parse: error %v, violations %v, %d refused", res.Err, res.Violations, res.Refused)
	}
	var want int
	if err := openVariant(t, "tgios-hostile").QueryRow("select count(*) from t7").Scan(&want); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]int{}
	for _, r := range res.Records {
		if !strings.HasPrefix(r.Locator, "sqlite:table=t7;") {
			continue
		}
		seen[rowidOf(r)]++
		raw := rawOf(r)
		n, okLen := asInt(raw["entry_len"])
		if off, ok := asInt(raw["entry_stop_offset"]); ok && (!okLen || off < 0 || off > n) {
			t.Errorf("%s: entry_stop_offset %d past the %d-byte entry", r.Locator, off, n)
		}
	}
	if len(seen) != want || want < 40 {
		t.Errorf("%d t7 rows gave records, the store holds %d", len(seen), want)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("t7 rowid %d gave %d records", id, n)
		}
	}
	x8 := byRowid(t, res, 8)
	raw := rawOf(x8)
	if raw["key_state"] != "malformed" || x8.Time != nil || x8.Payload["guid"] != nil || x8.Payload["thread"] != nil {
		t.Errorf("X8: key_state %v, time %v, guid %v, thread %v", raw["key_state"], x8.Time, x8.Payload["guid"], x8.Payload["thread"])
	}
	for _, kind := range []string{
		"telegram-ios-entry-undecoded: t7: ",
		"telegram-ios-object-undecoded: ",
		"telegram-ios-peer-undecoded: t2: ",
	} {
		n := 0
		for _, w := range res.Warnings {
			if strings.HasPrefix(w.Reason, kind) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d warnings %q, want one counted warning", n, kind)
		}
	}
}
