package iostelegram_test

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

// wantDetail checks the keys of a detail entry: a nil value wants the key absent.
func wantDetail(t *testing.T, what string, d map[string]any, want map[string]any) {
	t.Helper()
	for k, w := range want {
		got, ok := d[k]
		if w == nil {
			if ok {
				t.Errorf("%s holds %s = %v, want it absent", what, k, got)
			}
			continue
		}
		if n, isInt := w.(int64); isInt {
			if g, ok := asInt(got); !ok || g != n {
				t.Errorf("%s: %s = %v, want %d", what, k, got, n)
			}
			continue
		}
		if got != w {
			t.Errorf("%s: %s = %v, want %v", what, k, got, w)
		}
	}
}

// TestTelegramIOSWebpageDetailStates (design 6.5, 6.11; plan 4I6b Task 9, rulings T8a, T8c): what a webpage's view
// cannot give is stated, never read as a default. The hostile rows the oracle compares: X52's MediaId of 4 bytes is
// webpage_id_state malformed, and its absent ct is content_state_state undecided with nothing more read (the app would
// take 0, a pending page: that is never guessed); X53's ct 2 is loaded (any ct other than 0), its two differing im
// copies are has_image_state conflict with no has_image, its string du is no duration (mixed-type-key), fi present is
// has_file true and stry absent has_story false; X54's ct written as 0 and as 1 is content_state_state conflict, and
// neither its pendingUrl nor its u is read. Go-built roots: two differing ct copies are content_state_state
// conflict and no key of either form is read; a pending page reads no loaded key, and a Nil copy beside pendingDate is
// pending_date_state conflict with nil-and-value; a lone Nil stry is has_story false (NilFirst); a Nil copy beside fi
// is has_file_state conflict.
func TestTelegramIOSWebpageDetailStates(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	x52 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 52)), "media"), "X52")
	wantDetail(t, "X52", x52, map[string]any{
		"webpage_id_state": "malformed", "webpage_id": nil, "content_state_state": "undecided", "content_state": nil,
		"pending_url": nil, "url": nil, "has_image": nil,
	})
	x53 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 53)), "media"), "X53")
	wantDetail(t, "X53", x53, map[string]any{
		"webpage_id": int64(853), "content_state": "loaded", "url": "fixture.invalid/x53", "has_image_state": "conflict",
		"has_image": nil, "has_file": true, "has_story": false, "duration": nil, "duration_state": nil,
		"value_flags": "mixed-type-key,duplicate-key",
	})
	x54 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 54)), "media"), "X54")
	wantDetail(t, "X54", x54, map[string]any{
		"webpage_id": int64(854), "content_state_state": "conflict", "content_state": nil, "pending_url": nil, "url": nil,
		"value_flags": "duplicate-key",
	})

	page := func(fields ...[]byte) map[string]any {
		return iostelegram.MediaDetailOf(pbRoot(pbObj("TelegramMediaWebpage", fields...)))
	}
	wantDetail(t, "two ct copies", page(pbI32("ct", 0), pbI32("ct", 1), pbStr("pendingUrl", "a"), pbStr("u", "b")), map[string]any{
		"content_state_state": "conflict", "content_state": nil, "pending_url": nil, "url": nil, "value_flags": "duplicate-key",
	})
	wantDetail(t, "pending", page(pbI32("ct", 0), pbStr("u", "b"), pbI32("pendingDate", 5), pbField("pendingDate", postbox.TNil, nil)), map[string]any{
		"content_state": "pending", "url": nil, "pending_date_state": "conflict", "pending_date": nil, "pending_date_unit": nil,
		"value_flags": "nil-and-value",
	})
	wantDetail(t, "loaded", page(pbI32("ct", 1), pbStr("pendingUrl", "a"), pbField("stry", postbox.TNil, nil),
		pbField("fi", postbox.TNil, nil), pbField("fi", postbox.TObject, pbObj("TelegramMediaFile"))), map[string]any{
		"content_state": "loaded", "pending_url": nil, "has_story": false, "has_image": false, "has_file_state": "conflict",
		"has_file": nil, "value_flags": "nil-and-value",
	})
}
