package iostelegram_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// variants are the committed fixtures of plan 4I6 Task 4 (and plan 4I6b Task 4's app-faithful tgios-securedelete,
// ruling F14, and plan 4I6d Task 8's text-index variants), each with the expectation Task 5's oracle writes.
var variants = []string{
	"tgios-main", "tgios-deleted", "tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch", "tgios-walonly", "tgios-hostile",
	"tgios-securedelete", "tgios-indextrace", "tgios-fts", "tgios-fts-sd", "tgios-fts-undecided", "tgios-fts-wal", "tgios-fts-hostile",
}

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
// variant has an expect.json whose file hashes match the committed files; tgios-main expects 54 message (M1-M24 and,
// since plan 4I6b Task 4, M30-M37 and M40-M57; plan 4I6c Task 5: M60-M62 and M64), 6 call (C1-C6) and 7 contact (U1-U6, U9) records; the four refused variants expect no record (ruling F8: their errors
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
				if n["message"] != 54 || n["call"] != 6 || n["contact"] != 7 || len(f.Expect.Records) != 67 {
					t.Errorf("records by type %v, want 54 message, 6 call, 7 contact", n)
				}
			case "tgios-securedelete":
				// SD5 and SD6 are live (SD1-SD4 deleted), beside U1 and U5 (plan 4I6b Task 4)
				if n["message"] != 2 || n["contact"] != 2 || len(f.Expect.Records) != 4 {
					t.Errorf("records by type %v, want 2 message, 2 contact", n)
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
	for _, v := range []string{"tgios-deleted", "tgios-securedelete", "tgios-indextrace", "tgios-fts", "tgios-fts-wal"} {
		if _, err := os.Stat(filepath.Join("testdata", v+".recover.expect.json")); err != nil {
			t.Errorf("%s has no typed recovery oracle: %v", v, err)
		}
	}
	t.Run("stage-b-self-test", stageBOracleFacts)
	t.Run("stage-c-self-test", stageCOracleFacts)
	t.Run("stage-d-self-test", stageDOracleFacts)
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

// runOracleFeatures runs the generator's --features self-test (the oracle over the committed fixtures with the named
// features on, checked against the plans' scenario rows) and returns the directory its expectations are in. Skips the
// test only without a Python 3 interpreter.
func runOracleFeatures(t *testing.T, features []string, extra ...string) string {
	t.Helper()
	py, ok := iostelegram.PythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	dir := t.TempDir()
	script := filepath.Join("..", "..", "..", "tools", "fixtures", "telegram_ios.py")
	args := append(append([]string(nil), py[1:]...), "-I", "-B", script, "--features", strings.Join(features, ","), "--out", dir)
	if out, err := exec.Command(py[0], append(args, extra...)...).CombinedOutput(); err != nil { //nolint:gosec // py comes from LookPath; the script is this repository's own
		t.Fatalf("the oracle self-test: %v: %s", err, out)
	}
	return dir
}

// loadOracle decodes dir/name into v, numbers kept as written.
func loadOracle(t *testing.T, dir, name string, v any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// ranFeatures checks that the self-test in dir wrote the expectation of every variant the parser reads with exactly the
// named features.
func ranFeatures(t *testing.T, dir string, features []string) {
	t.Helper()
	for _, v := range variants {
		if slices.Contains([]string{"tgios-v24", "tgios-noversion", "tgios-nosig", "tgios-sigmismatch", "tgios-walonly"}, v) {
			continue
		}
		var exp struct {
			Features []string `json:"oracle_features"`
		}
		loadOracle(t, dir, v+".expect.json", &exp)
		if !slices.Equal(exp.Features, features) {
			t.Errorf("%s: the self-test ran features %v, want %v", v, exp.Features, features)
		}
	}
}

// stageBFeatures are the plan 4I6b oracle features (P5), in the order Tasks 6-10 switch them on.
var stageBFeatures = []string{"media-refs", "site-elements", "media-detail-1", "media-detail-2", "read-state"}

// stageBOracleFacts (plan 4I6b Task 5, design 7.3, P5): the oracle's self-test over all five Stage B features writes,
// for tgios-main, the referenced-media states of the scenario (M30 resolved-embedded, M32 no-media-row, M35
// self-reference, M36 duplicate-ref), M50's 21 entity types labelled from facts.tsv and unknown:99, and read by the
// app's predicate as facts.tsv pins it (M2 read, M4 unread, M22 no-namespace-state, M56 unread by the index order); the
// t6 entry kinds it reads are the facts.tsv layouts. The self-test is skipped only without a Python 3 interpreter.
func stageBOracleFacts(t *testing.T) {
	const pin = "24638bc"
	for key, want := range map[string]string{
		"read.predicate.id": "max_read_id>=id", "read.predicate.index": "max_read_index>=index", "read.no_state": "unread",
		"order.message_index": "timestamp,namespace,id,peer",
	} {
		if got := factRows(t, key)[pin]; got != want {
			t.Errorf("facts.tsv %s is %q, the oracle's predicate reads %q", key, got, want)
		}
	}
	for key, prefix := range map[string]string{"layout.t6.direct": "type:int8=0,", "layout.t6.reference": "type:int8=1,"} {
		if got := factRows(t, key)[pin]; !strings.HasPrefix(got, prefix) {
			t.Errorf("facts.tsv %s is %q, want the entry kind %s", key, got, prefix)
		}
	}
	dir := runOracleFeatures(t, stageBFeatures, "--variant", "tgios-main")
	raw, err := os.ReadFile(filepath.Join(dir, "tgios-main.expect.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exp struct {
		Features []string `json:"oracle_features"`
		Records  []struct {
			Type    string         `json:"type"`
			Body    *string        `json:"body"`
			Payload map[string]any `json:"payload"`
		} `json:"records"`
	}
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(exp.Features, stageBFeatures) {
		t.Errorf("the self-test ran features %v, want %v", exp.Features, stageBFeatures)
	}
	byBody := map[string]map[string]any{}
	for _, r := range exp.Records {
		if r.Type == "message" && r.Body != nil {
			byBody[*r.Body] = r.Payload
		}
	}
	msg := func(row, body string) (map[string]any, map[string]any) {
		p := byBody[body]
		if p == nil {
			t.Fatalf("%s (%q): no message in the self-test's records", row, body)
		}
		r, _ := p["raw"].(map[string]any)
		return p, r
	}
	refStates := func(r map[string]any) []string {
		var out []string
		refs, _ := r["media_refs"].([]any)
		for _, e := range refs {
			m, _ := e.(map[string]any)
			out = append(out, fmt.Sprint(m["state"]))
		}
		return out
	}
	for _, c := range []struct {
		row, body string
		want      []string
	}{
		{"M30", "Referenced media, embedded elsewhere", []string{"resolved-embedded"}},
		{"M32", "Ref with no media row", []string{"no-media-row"}},
		{"M35", "Ref to itself", []string{"self-reference"}},
		{"M36", "Three refs", []string{"resolved-direct", "duplicate-ref", "resolved-direct"}},
	} {
		if _, r := msg(c.row, c.body); !slices.Equal(refStates(r), c.want) {
			t.Errorf("%s: ref states %v, want %v", c.row, refStates(r), c.want)
		}
	}
	// M50: every entity type of the scenario, labelled from facts.tsv entity.type.<n>; 99 has no row
	_, m50 := msg("M50", strings.Repeat("Every entity type in one text. ", 3)[:70]) // text_of(70, ...) of the generator
	ents, _ := m50["entities"].([]any)
	var labels []string
	for _, n := range append(func() []int {
		var a []int
		for i := 1; i <= 20; i++ {
			a = append(a, i)
		}
		return a
	}(), 2147483647) {
		l := factRows(t, fmt.Sprintf("entity.type.%d", n))[pin]
		if l == "" {
			t.Fatalf("facts.tsv has no entity.type.%d at the pin", n)
		}
		labels = append(labels, l)
	}
	if len(ents) != 22 {
		t.Fatalf("M50: %d entities, want 22", len(ents))
	}
	for i, e := range ents {
		m, _ := e.(map[string]any)
		want := "unknown:99"
		if i < len(labels) {
			want = labels[i]
		}
		if m["type"] != want || m["element_hash_state"] != "match" {
			t.Errorf("M50 entity %d: type %v (%v), want %s, match", i, m["type"], m["element_hash_state"], want)
		}
	}
	for _, c := range []struct {
		row, body string
		read      any
	}{{"M2", "Hi back", true}, {"M4", "Fourth message", false}, {"M56", "After the group read mark", false}} {
		if p, _ := msg(c.row, c.body); p["read"] != c.read {
			t.Errorf("%s: read %v, want %v", c.row, p["read"], c.read)
		}
	}
	if p, r := msg("M22", "Scheduled"); p["read"] != nil || r["read_state"] != "no-namespace-state" {
		t.Errorf("M22: read %v, read_state %v, want no read and no-namespace-state (Review Focus 2)", p["read"], r["read_state"])
	}
}

// stageCFeatures are the plan 4I6c oracle features (P5), in the order Tasks 2 and 8-11 switch them on.
var stageCFeatures = []string{"embedding-packed", "index-traces", "field-sites", "poll", "about"}

// stageCLiterals pins the literal facts the Stage C oracle reads from facts.tsv and sites.tsv (design 7.4): the trace's
// supersession basis, the poll kind and the two publicity values (ruling T6a), and the two closure-decoded field
// sites of a poll.
func stageCLiterals(t *testing.T) {
	const pin = "24638bc"
	for key, want := range map[string]string{
		"t4.supersession": "id-change-unjoinable", "poll.kind.0": "poll", "poll.kind.1": "quiz",
		"poll.public": "1", "poll.anonymous": "0",
	} {
		if got := factRows(t, key)[pin]; got != want {
			t.Errorf("facts.tsv %s at %s is %q, want %q", key, pin, got, want)
		}
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(factsPath), "sites.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	field := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n")[1:] {
		f := strings.Split(line, "\t")
		if len(f) > 4 && f[len(f)-1] == "field" && strings.HasSuffix(f[3], "@"+pin) {
			field[f[0]+"."+f[1]] = f[2]
		}
	}
	if want := map[string]string{"TelegramMediaPoll.kn": "TelegramMediaPollKind", "TelegramMediaPoll.rs": "TelegramMediaPollResults"}; !maps.Equal(field, want) {
		t.Errorf("sites.tsv field rows at the pin %v, want %v", field, want)
	}
}

// stageCOracleFacts (plan 4I6c Task 6, design 7.4, P5, rulings PF-F3, C1, C2): the oracle's self-test with every Stage
// B and Stage C feature on runs over every variant with records and the typed recovery oracle of every variant that has
// one, and checks every scenario row of the plan (check_scenario and its Stage C checks: polls, t18 about, the hostile
// rows, the IT rows). Here: the literal facts it reads; IT1's traces, one per delivered t4 cell (Review Focus 1), each a
// message-index trace that never claims a live message (supersession not-excluded, live_index_state and
// live_message_state absent); every other t4 row of tgios-indextrace unmapped with a named reason; M48 and M49's poll
// kind and publicity from facts.tsv; CU1's about text. Skipped only without a Python 3 interpreter.
func stageCOracleFacts(t *testing.T) {
	stageCLiterals(t)
	features := slices.Concat(stageBFeatures, stageCFeatures)
	dir := runOracleFeatures(t, features)
	type record struct {
		Type    string         `json:"type"`
		Table   string         `json:"table"`
		Time    *string        `json:"time"`
		Body    *string        `json:"body"`
		Payload map[string]any `json:"payload"`
	}
	ranFeatures(t, dir, features)
	var rec struct {
		Claimed []string `json:"claimed"`
		Records []struct {
			Table  string `json:"table"`
			Page   int    `json:"page"`
			Offset int    `json:"offset"`
			File   string `json:"file"`
			Record record `json:"record"`
		} `json:"records"`
		Unmapped []struct {
			Table    string `json:"table"`
			Contains string `json:"contains"`
		} `json:"unmapped"`
	}
	loadOracle(t, dir, "tgios-indextrace.recover.expect.json", &rec)
	if !slices.Contains(rec.Claimed, "t4") {
		t.Errorf("tgios-indextrace claims %v with index-traces on, want t4 among them", rec.Claimed)
	}
	basis := factRows(t, "t4.supersession")["24638bc"]
	cells := map[string]bool{}
	for _, r := range rec.Records {
		if r.Table != "t4" {
			continue
		}
		raw, _ := r.Record.Payload["raw"].(map[string]any)
		if r.Record.Type != "message" || raw["trace"] != "message-index" || raw["supersession"] != "not-excluded" ||
			raw["supersession_basis"] != basis || raw["live_index_state"] != "absent" || raw["live_message_state"] != "absent" ||
			raw["content_state"] != "not-in-index" || r.Record.Body != nil || r.Record.Payload["kind"] != "unknown" {
			t.Errorf("t4 record at %s page %d offset %d: %v, want a message-index trace (C1, C2)", r.File, r.Page, r.Offset, r.Record.Payload)
		}
		if raw["namespace"] == json.Number("0") && raw["id"] == json.Number("1") {
			cells[fmt.Sprintf("%s:%d:%d", r.File, r.Page, r.Offset)] = true
		}
	}
	if len(cells) < 2 {
		t.Errorf("IT1: %d distinct trace cells, want one trace per delivered cell, at least 2 (Review Focus 1)", len(cells))
	}
	prefixes := []string{
		"message-index row: the key is not a 16-byte BLOB; it names no message",
		"message-index row: the value is not a 5-byte index entry",
		"message-index entry type 1 is not a message entry of the pinned writer",
		"message-index trace of a live message: its key is in the live t4 (an earlier version freed by a timestamp update or a re-insert)",
		"message-index row: live index state undecided",
		"message-index trace of a live message: its t7 key is live",
	}
	seen := map[string]bool{}
	for _, u := range rec.Unmapped {
		if u.Table != "t4" {
			continue
		}
		i := slices.IndexFunc(prefixes, func(p string) bool { return strings.HasPrefix(u.Contains, p) })
		if i < 0 {
			t.Errorf("t4 unmapped reason %q is not one of the named reasons", u.Contains)
			continue
		}
		seen[prefixes[i]] = true
	}
	for _, p := range prefixes {
		if !seen[p] {
			t.Errorf("no t4 row of tgios-indextrace is unmapped with %q", p)
		}
	}
	var main struct {
		Records []record `json:"records"`
	}
	loadOracle(t, dir, "tgios-main.expect.json", &main)
	polls := map[string]map[string]any{}
	about := map[string]any{}
	for _, r := range main.Records {
		raw, _ := r.Payload["raw"].(map[string]any)
		if r.Type == "contact" && r.Body != nil && strings.HasPrefix(*r.Body, "Alice Example") {
			about = raw
		}
		if r.Type != "message" || r.Body == nil {
			continue
		}
		media, _ := raw["media"].([]any)
		for _, m := range media {
			if it, _ := m.(map[string]any); it["class"] == "TelegramMediaPoll" {
				polls[*r.Body] = it
			}
		}
	}
	for body, want := range map[string]string{"Poll": factRows(t, "poll.kind.0")["24638bc"], "Quiz": factRows(t, "poll.kind.1")["24638bc"]} {
		if it := polls[body]; it["kind"] != want || it["public"] != true || it["kind_hash_state"] != "match" || it["results_hash_state"] != "match" {
			t.Errorf("%s: poll item %v, want kind %s, public, both field sites match", body, it, want)
		}
	}
	if about["about"] != "Fixture about text" {
		t.Errorf("CU1: contact raw %v, want about \"Fixture about text\"", about)
	}
}

// stageDFeatures are the plan 4I6d oracle features (P5), in the order Tasks 10 and 11 switch them on.
var stageDFeatures = []string{"fts-content", "fts-residue"}

// stageDResidue is, per variant with a residue expectation (plan 4I6d Task 9, design 6.4), what the oracle must state:
// its records as "guid Body relation supersession" (F9's 3,000-word Body by its first word), its unmapped versions by
// reason, in the order of their places, and its ft41_residue_state.
var stageDResidue = map[string]struct {
	records  []string
	unmapped []string
	state    string
}{
	"tgios-main": {state: "read"},
	"tgios-fts": {records: []string{
		"0:1 harbor lantern out absent-from-live not-excluded", "0:10 first draft superseded-version earlier-version",
		"0:10 second draft superseded-version earlier-version", "0:2 meet at noon superseded-version earlier-version",
		"0:5 amber cup absent-from-live not-excluded", "0:9 w0... absent-from-live not-excluded",
		"1:4 before absent-from-live not-excluded",
	}, unmapped: []string{"text-index residue equal to the live item's indexed text (a tag or re-index change)"}, state: "read"},
	"tgios-fts-sd":        {records: []string{"0:1 umbrella first absent-from-live not-excluded"}, state: "read"},
	"tgios-fts-undecided": {state: "undecided"},
	"tgios-fts-wal": {records: []string{
		"0:1 vanished note absent-from-live not-excluded", "0:2 early plan superseded-version earlier-version",
		"0:4 last in main absent-from-live not-excluded", "0:6 kestrel nest absent-from-live not-excluded",
	}, unmapped: []string{"text-index residue equal to the live item's indexed text (a tag or re-index change)"}, state: "read"},
	"tgios-fts-hostile": {records: []string{
		"0:10 no chat absent-from-live not-excluded", "0:12 orphan words absent-from-live undecided",
		"0:6 see p4000002a0b10 there absent-from-live not-excluded", "0:7 odd tags absent-from-live not-excluded",
		"0:8 plain chat absent-from-live not-excluded", "0:9 other chat absent-from-live not-excluded",
	}, unmapped: []string{
		"text-index residue: no item identifier in column 1",                         // H5
		"text-index residue: the item identifier in column 1 is not unique",          // H3
		"text-index residue: the item identifier in column 1 is not the pinned form", // H1, H2 and H4
		"text-index residue: the item identifier in column 1 is not the pinned form",
		"text-index residue: the item identifier in column 1 is not the pinned form",
	}, state: "read"},
}

// stageDOracleFacts (plan 4I6d Task 9, design 6.4, 6.5, 7.4, P1, P6-P11, rulings T1a and Q3): the oracle's self-test with
// every Stage B, C and D feature on runs over every variant and checks every scenario row of the plan (check_stage_d).
// Here: the literal facts it reads; every residue version as stageDResidue states it, by the method fts5-segment-residue
// at base 50, a message that claims no time, direction or participant; and every recovered ft41_content row of
// tgios-fts-wal unmapped with a named reason, none of them a record (T1a: the typed pass cannot decide the live state of
// its message). Skipped only without a Python 3 interpreter.
func stageDOracleFacts(t *testing.T) {
	for key, want := range map[string]string{
		"ddl.fts.stored": "CREATE VIRTUAL TABLE ft<id> USING fts5(collectionId, itemId, contents, tags)",
		"fts5.version":   "4", "fts5.version.securedelete": "5",
	} {
		if got := factRows(t, key)["24638bc"]; got != want {
			t.Errorf("facts.tsv %s at the pin is %q, want %q", key, got, want)
		}
	}
	features := slices.Concat(stageBFeatures, stageCFeatures, stageDFeatures)
	dir := runOracleFeatures(t, features)
	ranFeatures(t, dir, features)
	for variant, want := range stageDResidue {
		var exp parsertest.ResidueExpect
		loadOracle(t, dir, variant+".residue.expect.json", &exp)
		var recs, unmapped []string
		for _, r := range exp.Records {
			if r.Record == nil {
				t.Fatalf("%s: a residue record without its expected record: %+v", variant, r)
			}
			p := r.Record.Payload
			raw, _ := p["raw"].(map[string]any)
			body := ""
			if r.Record.Body != nil {
				body = *r.Record.Body
			}
			if w := strings.Fields(body); len(w) == 3000 {
				body = w[0] + "..."
			}
			recs = append(recs, fmt.Sprintf("%v %s %s %v", p["guid"], body, r.Relation, raw["supersession"]))
			if r.Method != "fts5-segment-residue" || r.Confidence != 50 || r.Record.Type != "message" || r.Record.Time != nil ||
				p["direction"] != "unknown" || p["participants_unknown"] != true || raw["trace"] != "text-index" ||
				raw["body_form"] != "fts5-index-tokens" || raw["time_state"] != "not-in-index" {
				t.Errorf("%s: residue record %+v, want an index-token message of base 50 that claims no time, direction or participant", variant, r)
			}
		}
		slices.SortFunc(exp.Unmapped, func(a, b parsertest.ResidueExpectUnmapped) int {
			return cmp.Or(cmp.Compare(a.Rowid, b.Rowid), cmp.Compare(a.BlobOffset, b.BlobOffset))
		})
		for _, u := range exp.Unmapped {
			unmapped = append(unmapped, u.Contains)
		}
		slices.Sort(recs)
		if !slices.Equal(recs, want.records) {
			t.Errorf("%s: residue records %q, want %q", variant, recs, want.records)
		}
		if !slices.Equal(unmapped, want.unmapped) {
			t.Errorf("%s: unmapped residue %q, want %q", variant, unmapped, want.unmapped)
		}
		if got := exp.Notes["ft41_residue_state"]; got != want.state || (len(exp.Warnings) > 0) != (want.state == "undecided") {
			t.Errorf("%s: ft41_residue_state %q with %d warnings, want %s", variant, got, len(exp.Warnings), want.state)
		}
	}
	var rec struct {
		Claimed []string `json:"claimed"`
		Records []struct {
			Table string `json:"table"`
		} `json:"records"`
		Unmapped []struct {
			Table    string `json:"table"`
			Contains string `json:"contains"`
		} `json:"unmapped"`
	}
	loadOracle(t, dir, "tgios-fts-wal.recover.expect.json", &rec)
	if !slices.Contains(rec.Claimed, "ft41_content") {
		t.Errorf("tgios-fts-wal claims %v with fts-content on, want ft41_content among them", rec.Claimed)
	}
	for _, r := range rec.Records {
		if r.Table == "ft41_content" {
			t.Error("tgios-fts-wal: a recovered ft41_content row is a record, want every one unmapped (T1a)")
		}
	}
	reasons := map[string]bool{}
	for _, u := range rec.Unmapped {
		if u.Table == "ft41_content" {
			reasons[u.Contains] = true
		}
	}
	if want := map[string]bool{
		"text-index content row: live-undecided (t4.key)":            true, // W1, W2, W4, W6
		"text-index content equal to the live item's (a tag change)": true, // W3
		"text-index content row: relation undecided":                 true, // W5
	}; !maps.Equal(reasons, want) {
		t.Errorf("tgios-fts-wal: ft41_content rows unmapped with %v, want %v", reasons, want)
	}
}

// TestTelegramIOSGeneratorSelfTest (plan 4I6c Task 5, ruling T2a): the generator's --self-test passes. It pins the
// guards of secure_flags, the app's secure_delete model the app-faithful variants delete by: the committed facts.tsv
// gives the pinned flags, a malformed secure.<table> row, two remove sites of one table that disagree, another
// secure.pragma and a missing table stop the generator, and the text-index remove row is no remove site. Plan 4I6d Task 8
// (ruling Q8) adds the guard of the text-index engine, fts_guard: a facts file that pins this Python's own FTS5 is
// accepted, another check-in and a missing pin are refused. Plan 4I6d Task 9: it runs the Postbox oracle's own self-test
// first. Skipped only without a Python 3 interpreter.
func TestTelegramIOSGeneratorSelfTest(t *testing.T) {
	py, ok := iostelegram.PythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	script := filepath.Join("..", "..", "..", "tools", "fixtures", "telegram_ios.py")
	args := append(append([]string(nil), py[1:]...), "-I", "-B", script, "--self-test")
	if out, err := exec.Command(py[0], args...).CombinedOutput(); err != nil { //nolint:gosec // py comes from LookPath; the script is this repository's own
		t.Fatalf("the generator self-test: %v: %s", err, out)
	}
}

// TestRecoverOracleModelsWithoutRowid (plan 4I6c Task 3, design 7.3, rulings Q6 and T3a): the shared recover oracle
// reads the leaves of a WITHOUT ROWID table, the first such table a parser claims (t4). Its self-test builds a WAL store
// with a rowid table and WITHOUT ROWID tables (an overflowing index-leaf value, a two-column key), and checks that
// deleted rows and replaced values come back with no rowid, absent-from-live and superseded-version, that written holds
// exactly the old versions, that the rowid table's history is unchanged, that an unflagged want is never taken from an
// index leaf, and that a key under another collation (read from the engine), a key not in the engine's order, a rowid
// alias column and a key that does not lead the columns are refused. Plan 4I6c Task 4: with_relation passes each
// history row's relation to expect_fn, and a rowless row answered Unmapped(reason) or None (nobody) is listed unmapped
// with its cell. Skipped only without a Python 3 interpreter.
func TestRecoverOracleModelsWithoutRowid(t *testing.T) {
	py, ok := iostelegram.PythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	script := filepath.Join("..", "..", "..", "tools", "fixtures", "telephony_common.py")
	args := append(append([]string(nil), py[1:]...), "-I", "-B", script, "--self-test")
	if out, err := exec.Command(py[0], args...).CombinedOutput(); err != nil { //nolint:gosec // py comes from LookPath; the script is this repository's own
		t.Fatalf("the recover oracle self-test: %v: %s", err, out)
	}
}
