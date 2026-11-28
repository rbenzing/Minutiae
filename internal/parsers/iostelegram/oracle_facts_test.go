package iostelegram_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// variants are the committed fixtures of plan 4I6 Task 4, each with the expectation Task 5's oracle writes.
var variants = []string{"tgios-main", "tgios-deleted", "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch", "tgios-walonly", "tgios-hostile"}

// headerVerdict is one entry of testdata/headers/headers.expect.json: the oracle's design-5 verdict of a header
// shape, the rules that failed (stated for undecided only) and byte 20 (only when the rules ran).
type headerVerdict struct {
	Verdict  string   `json:"verdict"`
	Failed   []string `json:"failed"`
	Reserved *int     `json:"reserved"`
}

// hostileFacts pins two hostile rows of the oracle (Task 5 fix round 1): X16, a canonical namespace-7 peer, is labelled
// from facts namespace.peer.7 (ruling T5p), never unknown-namespace; X17, a TelegramUser t2 row whose read stops inside
// its body, states its names undecided and is never warned as having no name.
func hostileFacts(t *testing.T, exp parsertest.Expect) {
	t.Helper()
	const x17 = 1000017
	var x16, x17rec map[string]any
	for _, r := range exp.Records {
		raw, _ := r.Payload["raw"].(map[string]any)
		if r.Table == "t7" && raw["id"] == json.Number("16") {
			x16 = raw
		}
		if r.Table == "t2" && r.Rowid == x17 {
			x17rec = raw
		}
	}
	if x16 == nil || x16["peer_namespace_label"] != "empty" || x16["peer_state"] != nil || x16["peer"] == nil {
		t.Errorf("X16 raw %v, want peer_namespace_label empty, raw.peer kept, no peer_state", x16)
	}
	if x17rec == nil || x17rec["value_state"] != "truncated" || x17rec["given_name_state"] != "undecided" {
		t.Errorf("X17 raw %v, want value_state truncated and given_name_state undecided", x17rec)
	}
	// final review F3 (ruling T9g): the oracle, like the view, answers conflict for differing copies read whole before
	// a stop (X27), never undecided
	var x27rec map[string]any
	for _, r := range exp.Records {
		if r.Table == "t2" && r.Rowid == 1000027 {
			x27rec, _ = r.Payload["raw"].(map[string]any)
		}
	}
	if x27rec == nil || x27rec["given_name_state"] != "conflict" || x27rec["value_flags"] != "duplicate-key" || x27rec["family_name_state"] != "undecided" {
		t.Errorf("X27 raw %v, want given_name_state conflict, value_flags duplicate-key, family_name_state undecided", x27rec)
	}
	for _, w := range exp.Warnings {
		if w.Table == "t2" && w.Rowid == x17 {
			t.Errorf("X17 is warned (%q): its names are undecided, not absent", w.Contains)
		}
	}
}

// TestTelegramIOSOracleFacts pins the oracle's output against the plan's scenario (plan 4I6 Task 5, design 15): every
// variant has an expect.json whose file hashes match the committed files; tgios-main expects 50 message (M1-M24 and,
// since plan 4I6b Task 4, M30-M37 and M40-M57), 6 call (C1-C6) and 7 contact (U1-U6, U9) records; the four refused variants expect no record (ruling F8: their errors
// are asserted by Task 6's tests); headers.expect.json gives each header shape its verdict (ruling F13: the Go side,
// TestTelegramIOSGateVerdicts, is Task 6's).
func TestTelegramIOSOracleFacts(t *testing.T) {
	for _, v := range variants {
		t.Run(v, func(t *testing.T) {
			f := parsertest.LoadFixture(t, "testdata", v)
			n := map[string]int{}
			for _, r := range f.Expect.Records {
				n[r.Type]++
			}
			switch v {
			case "tgios-main":
				if n["message"] != 50 || n["call"] != 6 || n["contact"] != 7 || len(f.Expect.Records) != 63 {
					t.Errorf("records by type %v, want 50 message, 6 call, 7 contact", n)
				}
			case "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch":
				if len(f.Expect.Records) != 0 {
					t.Errorf("%d records, want none: the parser refuses this store", len(f.Expect.Records))
				}
			case "tgios-walonly":
				// ruling T6w: a zero-byte main file with a WAL is gated but not parsed (Task 6 fix round 1)
				if len(f.Expect.Records) != 0 || len(f.Expect.Notes) != 0 || len(f.Expect.Warnings) != 0 {
					t.Errorf("%d records, %d notes, %d warnings, want none (ruling T6w)", len(f.Expect.Records), len(f.Expect.Notes), len(f.Expect.Warnings))
				}
			default:
				if len(f.Expect.Records) == 0 {
					t.Error("no record expected")
				}
			}
			if v == "tgios-hostile" {
				hostileFacts(t, f.Expect)
			}
			if _, ok := f.Expect.Notes["header_verdict"]; !ok && len(f.Expect.Records) > 0 {
				t.Error("no header_verdict note")
			}
		})
	}
	if _, err := os.Stat(filepath.Join("testdata", "tgios-deleted.recover.expect.json")); err != nil {
		t.Errorf("tgios-deleted has no typed recovery oracle: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "headers", "headers.expect.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]headerVerdict
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"plaintext": "plaintext", "cipher": "encrypted", "random": "encrypted-hint", "text": "not-sqlite", "short": "not-sqlite"}
	shapes, err := filepath.Glob(filepath.Join("testdata", "headers", "*.bin.gz"))
	if err != nil || len(shapes) != len(got) {
		t.Fatalf("%d header shapes on disk, %d verdicts (%v)", len(shapes), len(got), err)
	}
	for _, p := range shapes {
		name := filepath.Base(p)
		name = name[:len(name)-len(".bin.gz")]
		g, ok := got[name]
		w := want[name]
		if w == "" {
			w = "undecided"
		}
		switch {
		case !ok:
			t.Errorf("%s: no verdict", name)
		case g.Verdict != w:
			t.Errorf("%s: verdict %q, want %q", name, g.Verdict, w)
		case (w == "undecided") != (len(g.Failed) > 0):
			t.Errorf("%s: failed rules %v with verdict %s", name, g.Failed, g.Verdict)
		case slices.ContainsFunc(g.Failed, func(r string) bool {
			return !slices.Contains([]string{"H1", "H2", "H3", "P1", "P2", "P3", "P4", "P5", "E1", "E2", "E3"}, r)
		}):
			t.Errorf("%s: a failed rule outside design 5: %v", name, g.Failed)
		}
	}
	if c := got["cipher"]; c.Reserved == nil || *c.Reserved != 80 {
		t.Errorf("cipher: reserved %v, want 80", c.Reserved)
	}
}
