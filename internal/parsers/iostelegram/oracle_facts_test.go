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

// TestTelegramIOSOracleFacts pins the oracle's output against the plan's scenario (plan 4I6 Task 5, design 15): every
// variant has an expect.json whose file hashes match the committed files; tgios-main expects 24 message (M1-M24),
// 6 call (C1-C6) and 7 contact (U1-U6, U9) records; the four refused variants expect no record (ruling F8: their errors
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
				if n["message"] != 24 || n["call"] != 6 || n["contact"] != 7 || len(f.Expect.Records) != 37 {
					t.Errorf("records by type %v, want 24 message, 6 call, 7 contact", n)
				}
			case "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch":
				if len(f.Expect.Records) != 0 {
					t.Errorf("%d records, want none: the parser refuses this store", len(f.Expect.Records))
				}
			default:
				if len(f.Expect.Records) == 0 {
					t.Error("no record expected")
				}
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
