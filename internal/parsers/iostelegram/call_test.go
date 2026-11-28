package iostelegram_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// numOf reads a payload number as the mapping states it (int64, float64) or as a stored payload reads back
// (json.Number).
func numOf(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case interface{ Float64() (float64, error) }:
		x, err := n.Float64()
		return x, err == nil
	}
	return 0, false
}

// TestTelegramIOSCallFromPhoneCallAction (design 10.3, rulings Q12 (the 4I4 precedent), Q15, P12): each t7 row whose
// first decoded TelegramMediaAction has the phone-call raw value of facts.tsv (C1-C6 of tgios-main) is one call and
// no message: an incoming missed reason is missed, an incoming busy reason rejected, every other reason, direction or
// none unknown with raw.label_reason or raw.reason_state not-recorded; answered is never stated, never inferred from a
// duration; vc set is video; duration_s and TimeEnd only while unitCallDuration is seconds (else raw.duration_unit
// unestablished); the address only for a user dialog (else raw.address_state not-user-dialog). Every t7 row still
// gives exactly one record (a call or a message).
func TestTelegramIOSCallFromPhoneCallAction(t *testing.T) {
	if iostelegram.ActionRawPhoneCall != 14 {
		t.Fatalf("facts.tsv action.raw.phone_call is %d, the scenario writes 14", iostelegram.ActionRawPhoneCall)
	}
	res := runVariant(t, "tgios-main")
	base := time.Unix(1700000000, 0).UTC()
	for _, c := range []struct {
		name               string
		rowid              int64
		dir, outcome, kind string
		address            string
		label, reasonState string
		addressState       string
		duration           int64 // 0: none stored
		ts                 int64 // the key timestamp, D+ts
		callID             int64
	}{
		{"C1", 22, "in", "missed", "voice", "user:1000002", "", "", "", 0, 125, 9001},
		{"C2", 23, "in", "rejected", "voice", "user:1000002", "", "", "", 0, 126, 9002},
		{"C3", 24, "out", "unknown", "voice", "user:1000002", "hangup", "", "", 65, 127, 9003},
		{"C4", 25, "in", "unknown", "voice", "user:1000002", "", "not-recorded", "", 0, 128, 9004},
		{"C5", 26, "out", "unknown", "video", "user:1000002", "disconnect", "", "", 0, 129, 9005},
		{"C6", 30, "in", "missed", "voice", "", "", "", "not-user-dialog", 0, 130, 9006},
	} {
		r := byRowid(t, res, c.rowid)
		if r.Type != "call" {
			t.Errorf("%s: rowid %d is a %s, want a call", c.name, c.rowid, r.Type)
			continue
		}
		p, raw := r.Payload, rawOf(r)
		addr, _ := p["address"].(string)
		if p["direction"] != c.dir || p["outcome"] != c.outcome || p["kind"] != c.kind || addr != c.address || p["service"] != "telegram" {
			t.Errorf("%s: direction %v, outcome %v, kind %v, address %v, service %v", c.name, p["direction"], p["outcome"], p["kind"], p["address"], p["service"])
		}
		label, _ := raw["label_reason"].(string)
		rst, _ := raw["reason_state"].(string)
		ast, _ := raw["address_state"].(string)
		if label != c.label || rst != c.reasonState || ast != c.addressState {
			t.Errorf("%s: label_reason %q, reason_state %q, address_state %q", c.name, label, rst, ast)
		}
		if r.Time == nil || !r.Time.T.Equal(base.Add(time.Duration(c.ts)*time.Second)) {
			t.Errorf("%s: Time %v, want the key timestamp D+%d", c.name, r.Time, c.ts)
		}
		if id, ok := asInt(raw["call_id"]); !ok || id != c.callID {
			t.Errorf("%s: call_id %v", c.name, raw["call_id"])
		}
		d, hasD := numOf(p["duration_s"])
		switch {
		case c.duration == 0:
			if hasD || r.TimeEnd != nil || raw["time_end_basis"] != nil {
				t.Errorf("%s: no duration stored, duration_s %v, TimeEnd %v", c.name, p["duration_s"], r.TimeEnd)
			}
		case iostelegram.UnitCallDuration == "seconds":
			end := base.Add(time.Duration(c.ts+c.duration) * time.Second)
			if !hasD || d != float64(c.duration) || r.TimeEnd == nil || !r.TimeEnd.T.Equal(end) || raw["time_end_basis"] != "start+duration" {
				t.Errorf("%s: duration_s %v, TimeEnd %v, time_end_basis %v; want %d s ending %v", c.name, p["duration_s"], r.TimeEnd, raw["time_end_basis"], c.duration, end)
			}
		default: // the unit is not established (Q15): the duration stays raw
			if hasD || r.TimeEnd != nil || raw["duration_unit"] != "unestablished" {
				t.Errorf("%s: duration_s %v, TimeEnd %v, duration_unit %v with an unestablished unit", c.name, p["duration_s"], r.TimeEnd, raw["duration_unit"])
			}
		}
	}
	t7, calls := 0, 0
	for _, r := range res.Records {
		if !strings.HasPrefix(r.Locator, "sqlite:table=t7;") {
			continue
		}
		t7++
		if r.Type != "call" {
			continue
		}
		calls++
		if r.Payload["outcome"] == "answered" {
			t.Errorf("%s: outcome answered (never inferred, Q12)", r.Locator)
		}
	}
	want, _ := strconv.Atoi(parsertest.LoadFixture(t, "testdata", "tgios-main").Expect.Notes["rows.t7"])
	if t7 != want || want == 0 || calls != 6 {
		t.Errorf("%d t7 records (%d calls), t7 holds %d rows and the scenario 6 calls", t7, calls, want)
	}
}

// TestTelegramIOSCallStatesAreStated (rulings T9d, Q13, T2c1; the 4I4 duration states of androidtelegram/call.go): a
// call key the view cannot give states its field state and no value, never a default: X22 (two differing dr copies)
// reason_state conflict and outcome unknown; X23 (vc of another wire type) video_state type-mismatch and kind unknown;
// X25 (d -5) duration_state negative and no duration_s; X26 (d 30, key timestamp 0) duration_state no-start-time, no
// duration_s and no TimeEnd. X24, an action item whose read stops, is no call (its raw value is undecidable) and the
// message's kind is unknown, never media or system.
func TestTelegramIOSCallStatesAreStated(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	x22, x23, x24, x25, x26 := byID(t, res, 22), byID(t, res, 23), byID(t, res, 24), byID(t, res, 25), byID(t, res, 26)
	if x22.Type != "call" || rawOf(x22)["reason_state"] != "conflict" || rawOf(x22)["reason"] != nil || x22.Payload["outcome"] != "unknown" {
		t.Errorf("X22: %s, reason_state %v, reason %v, outcome %v", x22.Type, rawOf(x22)["reason_state"], rawOf(x22)["reason"], x22.Payload["outcome"])
	}
	if x23.Type != "call" || rawOf(x23)["video_state"] != "type-mismatch" || rawOf(x23)["video"] != nil || x23.Payload["kind"] != "unknown" {
		t.Errorf("X23: %s, video_state %v, video %v, kind %v", x23.Type, rawOf(x23)["video_state"], rawOf(x23)["video"], x23.Payload["kind"])
	}
	if x24.Type != "message" || x24.Payload["kind"] != "unknown" {
		t.Errorf("X24: %s of kind %v, want a message of kind unknown", x24.Type, x24.Payload["kind"])
	}
	for _, c := range []struct {
		name  string
		raw   map[string]any
		pl    map[string]any
		state string
	}{{"X25", rawOf(x25), x25.Payload, "negative"}, {"X26", rawOf(x26), x26.Payload, "no-start-time"}} {
		if c.raw["duration_state"] != c.state || c.pl["duration_s"] != nil || c.raw["time_end_basis"] != nil {
			t.Errorf("%s: duration_state %v, duration_s %v, time_end_basis %v; want %s", c.name, c.raw["duration_state"], c.pl["duration_s"], c.raw["time_end_basis"], c.state)
		}
	}
	if x26.TimeEnd != nil || x26.Time != nil {
		t.Errorf("X26: Time %v, TimeEnd %v, want none (sentinel key timestamp)", x26.Time, x26.TimeEnd)
	}
}
