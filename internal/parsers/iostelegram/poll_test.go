package iostelegram_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/records"
)

// pbBytes is a Bytes field.
func pbBytes(key string, b []byte) []byte { return pbField(key, postbox.TBytes, cat(le32(len(b)), b)) }

// pbI64s is an Int64Array field.
func pbI64s(key string, ns ...int64) []byte {
	out := le32(len(ns))
	for _, n := range ns {
		out = cat(out, le64(n))
	}
	return pbField(key, postbox.TInt64Array, out)
}

// pbObjField is an Object field.
func pbObjField(key string, obj []byte) []byte { return pbField(key, postbox.TObject, obj) }

// pollMediaID is the 12-byte MediaId (0, id) of a poll's i.
func pollMediaID(id int64) []byte { return cat(le32(0), le64(id)) }

// pollRoot is a stored TelegramMediaPoll root: i (0, id), then fields.
func pollRoot(id int64, fields ...[]byte) []byte {
	return pbRoot(pbObj("TelegramMediaPoll", append([][]byte{pbBytes("i", pollMediaID(id))}, fields...)...))
}

// pollOption is a TelegramMediaPollOption with text and opaque id oid, then extra fields.
func pollOption(text string, oid []byte, extra ...[]byte) []byte {
	return pbObj("TelegramMediaPollOption", append([][]byte{pbStr("t", text), pbBytes("i", oid)}, extra...)...)
}

// pollVoters is a TelegramMediaPollOptionVoters of opaque id oid, then fields.
func pollVoters(oid []byte, fields ...[]byte) []byte {
	return pbObj("TelegramMediaPollOptionVoters", append([][]byte{pbBytes("i", oid)}, fields...)...)
}

// pollResults is the rs field: a TelegramMediaPollResults of fields.
func pollResults(fields ...[]byte) []byte {
	return pbObjField("rs", pbObj("TelegramMediaPollResults", fields...))
}

// pollKind is the kn field: a TelegramMediaPollKind of _v v and m m.
func pollKind(v, m int) []byte {
	return pbObjField("kn", pbObj("TelegramMediaPollKind", pbI32("_v", v), pbI32("m", m)))
}

// pollRows is raw.<key> of r, every row of media_list list and media_index 0 (any other placement fails the test).
func pollRows(t *testing.T, r records.Record, key, list string) []map[string]any {
	t.Helper()
	rows := itemsOf(t, rawOf(r), key)
	for i, row := range rows {
		if n, _ := asInt(row["media_index"]); row["media_list"] != list || n != 0 {
			t.Errorf("%s[%d]: media_list %v, media_index %v; want %s 0", key, i, row["media_list"], row["media_index"], list)
		}
	}
	return rows
}

// neverReadPollKeys are the TelegramMediaPoll keys the detail never reads (design 6.6, 2): none of them, and no opaque
// id (an option's or a results entry's i), is a raw key.
var neverReadPollKeys = []string{"i", "ca", "ph", "sub", "cnt", "rd", "sa", "hr", "oid", "opaque_id"}

// TestTelegramIOSPollDetail (plan 4I6c Task 10, design 6.6, rulings Q9, T6a, P6, P7): Parse of tgios-main states the
// poll detail on each poll's own media entry and its rows in raw.poll_options and raw.poll_recent_voters, every row
// led by media_list and media_index. M48: every read key (poll_id 900, kind poll, multiple_answers, public from pb 1,
// the deadline raw with deadline_unit from facts.tsv unit.poll_deadline, never a record time; Yes with its voters 3,
// selected, not correct, added_by user:1000003, media_present, its date raw with date_unit; No with voters 1 and
// added_by_state absent; two recent voters). M49: a quiz with its solution, Yes correct. M60, the older shape: each
// key it lacks is <key>_state absent (kind_state absent, never "poll"), and every option results-absent (P7). M64:
// the detail of a poll resolved through t6, its rows of media_list media_refs. No key holds an opaque id (an option's
// or an entry's i) or a key the detail never reads.
func TestTelegramIOSPollDetail(t *testing.T) {
	res := runVariant(t, "tgios-main")

	m48r := byBody(t, res.Records, "Poll")
	m48 := mediaItem(t, itemsOf(t, rawOf(m48r), "media"), "M48")
	wantDetail(t, "M48", m48, map[string]any{
		"poll_id": int64(900), "poll_id_namespace": int64(0), "kind": "poll", "kind_hash_state": "match", "multiple_answers": true,
		"public": true, "question": "Fixture question?", "question_entities_total": int64(1), "closed": false, "is_creator": true,
		"open_answers": false, "deadline": int64(1700086400), "deadline_unit": iostelegram.UnitPollDeadline, "deadline_timeout": int64(3600),
		"deadline_timeout_unit": iostelegram.UnitPollDeadlineTimeout, "options_total": int64(2), "options_truncated": nil,
		"total_voters": int64(4), "recent_voters_total": int64(2), "recent_voters_truncated": nil, "results_hash_state": "match",
		"solution": nil, "solution_state": "absent", "solution_media_present": false, "has_unseen_votes": true, "can_view_stats": true,
		"attached_media_present": true, "results_state": nil, "kind_state": nil,
	})
	if m48r.Time == nil || m48r.Time.T.Unix() == 1700086400 || len(m48r.Times) != 0 {
		t.Errorf("M48: time %v, times %v; want the key timestamp only (a poll deadline is never a record time)", m48r.Time, m48r.Times)
	}
	opts := pollRows(t, m48r, "poll_options", "media")
	if len(opts) != 2 {
		t.Fatalf("M48: %d option rows, want 2", len(opts))
	}
	wantDetail(t, "M48 Yes", opts[0], map[string]any{
		"index": int64(0), "element_hash_state": "match", "text": "Yes", "entities_total": int64(1), "media_present": true,
		"added_by": "user:1000003", "date": int64(1700000010), "date_unit": iostelegram.UnitPollOptionDate, "voters": int64(3),
		"selected": true, "correct": false, "recent_voters_total": int64(1), "voters_state": nil,
	})
	wantDetail(t, "M48 No", opts[1], map[string]any{
		"index": int64(1), "text": "No", "voters": int64(1), "added_by_state": "absent", "added_by": nil, "selected_state": "absent",
		"media_present": false, "voters_state": nil,
	})
	voters := pollRows(t, m48r, "poll_recent_voters", "media")
	if len(voters) != 2 || voters[0]["peer"] != "user:1000002" || voters[1]["peer"] != "user:1000003" {
		t.Errorf("M48: recent voters %v, want user:1000002 and user:1000003", voters)
	}

	m49r := byBody(t, res.Records, "Quiz")
	wantDetail(t, "M49", mediaItem(t, itemsOf(t, rawOf(m49r), "media"), "M49"), map[string]any{
		"poll_id": int64(901), "kind": "quiz", "multiple_answers": false, "solution": "Fixture solution",
		"solution_entities_total": int64(1), "solution_media_present": true,
	})
	if q := pollRows(t, m49r, "poll_options", "media"); len(q) != 2 || q[0]["correct"] != true || q[0]["selected"] != true {
		t.Errorf("M49: options %v, want Yes correct and selected", q)
	}

	m60r := byBody(t, res.Records, "Older poll")
	wantDetail(t, "M60", mediaItem(t, itemsOf(t, rawOf(m60r), "media"), "M60"), map[string]any{
		"poll_id": int64(902), "public_state": "absent", "public": nil, "kind_state": "absent", "kind": nil,
		"multiple_answers": nil, "question_entities_total_state": "absent", "deadline_state": "absent", "deadline": nil,
		"results_state": "absent", "total_voters": nil, "closed": false,
	})
	for i, o := range pollRows(t, m60r, "poll_options", "media") {
		if o["voters_state"] != "results-absent" || o["voters"] != nil {
			t.Errorf("M60 option %d: %v, want voters_state results-absent", i, o)
		}
	}

	m64r := byBody(t, res.Records, "Referenced poll")
	refs := refsOf(t, m64r)
	if len(refs) != 1 || refs[0]["state"] != "resolved-direct" {
		t.Fatalf("M64: refs %v, want one resolved-direct", refs)
	}
	wantDetail(t, "M64", refs[0], map[string]any{"poll_id": int64(564), "kind": "poll", "options_total": int64(2), "total_voters": int64(1)})
	if o := pollRows(t, m64r, "poll_options", "media_refs"); len(o) != 2 || o[0]["text"] != "Up" {
		t.Errorf("M64: options %v, want Up and Down of media_refs 0", o)
	}

	for _, r := range []records.Record{m48r, m49r, m60r, m64r} {
		raw := rawOf(r)
		lists := []map[string]any{}
		for _, k := range []string{"media", "media_refs", "poll_options", "poll_recent_voters"} {
			lists = append(lists, itemsOf(t, raw, k)...)
		}
		for _, m := range lists {
			for _, k := range neverReadPollKeys {
				if _, ok := m[k]; ok {
					t.Errorf("%s: a poll entry holds %s: %v", r.Summary, k, m)
				}
			}
		}
	}
}

// pollVoterStates are the voters_state of each option row of the poll of r.
func pollVoterStates(t *testing.T, r records.Record) []any {
	t.Helper()
	var out []any
	for _, o := range itemsOf(t, rawOf(r), "poll_options") {
		out = append(out, o["voters_state"])
	}
	return out
}

// TestTelegramIOSPollVotersByOpaqueID (design 6.6, P8, Review Focus 4; rulings T6c, PF-F5): an option's results entry
// is the one rs.v element whose opaque i equals the option's byte for byte. M61: A has voters 2, B (an empty i,
// compared as bytes) no-results-entry. M62: two entries with A's i make A ambiguous. X113: two options with one i and
// one entry are both ambiguous, neither with voters. X117: an entry whose i cannot be read makes every option
// undecided. X125 (ruling T6c): an option whose i cannot be read makes P8 undecidable for its sibling too, though the
// one entry carries the sibling's i. The join is linear (PF-F5): 100,000 options sharing one i and 100,000 entries
// all are ambiguous, with one map operation per option and per entry; 100,000 distinct ids are each decided, matched
// to their own entry.
func TestTelegramIOSPollVotersByOpaqueID(t *testing.T) {
	main := runVariant(t, "tgios-main")
	m61 := itemsOf(t, rawOf(byBody(t, main.Records, "Poll with an empty option id")), "poll_options")
	if len(m61) != 2 || m61[0]["voters_state"] != nil || m61[1]["voters_state"] != "no-results-entry" {
		t.Fatalf("M61: options %v", m61)
	}
	if n, _ := asInt(m61[0]["voters"]); n != 2 {
		t.Errorf("M61 A: voters %v, want 2", m61[0]["voters"])
	}
	if got := pollVoterStates(t, byBody(t, main.Records, "Poll with two entries for one option")); !slices.Equal(got, []any{"ambiguous", "no-results-entry"}) {
		t.Errorf("M62: voters states %v, want A ambiguous and B no-results-entry", got)
	}
	hostile := runVariant(t, "tgios-hostile")
	for _, c := range []struct {
		row  string
		id   int64
		want []any
	}{{"X113", 93, []any{"ambiguous", "ambiguous"}}, {"X117", 97, []any{"undecided", "undecided"}}, {"X125", 86, []any{"undecided", "undecided"}}} {
		r := byID(t, hostile, c.id)
		if got := pollVoterStates(t, r); !slices.Equal(got, c.want) {
			t.Errorf("%s: voters states %v, want %v", c.row, got, c.want)
		}
		for i, o := range itemsOf(t, rawOf(r), "poll_options") {
			if o["voters"] != nil || o["selected"] != nil {
				t.Errorf("%s option %d: %v holds a voter key", c.row, i, o)
			}
		}
	}

	// the join over Go-built ids (ruling T6c: an unknown option id makes every other option undecided, an ambiguous
	// one stays ambiguous)
	b := func(s string) []byte { return []byte(s) }
	states, match, _, err := iostelegram.JoinVoters([][]byte{b("a"), b("a"), b("c"), nil}, []bool{true, true, true, false},
		[][]byte{b("c")}, []bool{true}, false)
	if err != nil || !slices.Equal(states, []string{"ambiguous", "ambiguous", "undecided", "undecided"}) || !slices.Equal(match, []int{-1, -1, -1, -1}) {
		t.Errorf("an unknown option id: %v %v %v", states, match, err)
	}
	states, match, _, err = iostelegram.JoinVoters([][]byte{b("a"), b(""), b("x")}, []bool{true, true, true},
		[][]byte{b("z"), b("a"), b("")}, []bool{true, true, true}, false)
	if err != nil || !slices.Equal(states, []string{"", "", "no-results-entry"}) || !slices.Equal(match, []int{1, 2, -1}) {
		t.Errorf("decided ids: %v %v %v", states, match, err)
	}

	// PF-F5: linear in options + entries on hostile input of up to 100,000 elements a side. The work counter counts
	// every loop step and every map operation of the join: at most 3 per element, and doubling both sides at most
	// doubles it (a quadratic join, n steps per option, fails both bounds).
	work := func(n int, shared bool) int {
		t.Helper()
		ids, ok := make([][]byte, n), make([]bool, n)
		for i := range n {
			ok[i] = true
			if ids[i] = b("one id"); !shared {
				ids[i] = binary.LittleEndian.AppendUint32(nil, uint32(i)) //nolint:gosec // G115: below 2^32
			}
		}
		states, match, ops, err := iostelegram.JoinVoters(ids, ok, ids, ok, false)
		if err != nil {
			t.Fatalf("%d ids (shared %v): %v", n, shared, err)
		}
		for i := range states {
			if shared && states[i] != "ambiguous" || !shared && (states[i] != "" || match[i] != i) {
				t.Fatalf("%d ids (shared %v): option %d %q at %d", n, shared, i, states[i], match[i])
			}
		}
		return ops
	}
	const n = 100_000
	for _, shared := range []bool{true, false} {
		half, full := work(n/2, shared), work(n, shared)
		if full > 3*2*n || full > 2*half {
			t.Errorf("shared %v: work %d at %d a side, %d at %d; want at most %d and at most twice the half", shared, full, n, half, n/2, 3*2*n)
		}
	}
}

// TestTelegramIOSPollVoterJoinRefusedBudgetIsFatal (ruling T6c, PF-F5): a refused charge of the voter join's map is
// returned, never a state: joinVoters under a budget that refuses every charge gives the budget error; a mapping of
// an M48-shaped poll whose opaque ids are 50,000 bytes long, under a 40,000-byte budget (its decode fits, the join's
// first id does not; the mediaref_test.go refused-check form) returns that error and no record of the message.
func TestTelegramIOSPollVoterJoinRefusedBudgetIsFatal(t *testing.T) {
	_, _, _, err := iostelegram.JoinVoters([][]byte{[]byte("a")}, []bool{true}, [][]byte{[]byte("a")}, []bool{true}, true)
	if !errors.Is(err, parse.ErrBudget) {
		t.Errorf("a refusing budget: %v, want the budget error", err)
	}
	long := func(c byte) []byte { return []byte(strings.Repeat(string(c), 50_000)) }
	poll := pollRoot(900, pbI32("pb", 1), pollKind(0, 1), pbStr("t", "Fixture question?"),
		pbArray("os", pollOption("Yes", long('y')), pollOption("No", long('n'))),
		pollResults(pbArray("v", pollVoters(long('y'), pbI32("c", 3)), pollVoters(long('n'), pbI32("c", 1))), pbI32("t", 4)))
	m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, in: &parse.Input{
		Budget: parse.NewBudget(40000).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}},
	}}
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 9), pbEntry(4, nil, "Poll", nil, [][]byte{poll}, nil)}}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
	if !errors.Is(errs[0], parse.ErrBudget) || len(recs[0]) != 0 {
		t.Errorf("%v, %d records; want the budget error and no record", errs[0], len(recs[0]))
	}
	if errs[0] != nil && !strings.Contains(errs[0].Error(), "poll voter join") {
		t.Errorf("error %v does not name the poll voter join", errs[0])
	}
}

// TestTelegramIOSPollGoOnlyStates (ruling T6-C10, PF-F4/FR1): the poll states no fixture row reaches, each reached by
// a Go-built poll (named Go-only in the poll limitation item): an option added by a non-canonical or .max peer is
// added_by_packed with added_by_state; a recent voter with no address is peer_packed with peer_state; an option
// element of another class is a row of index, state element-hash-mismatch and hash only, and makes its sibling
// undecided (ruling T6c); a question, a solution and an option text over 4 KiB are cut and named in text_flags; an
// entry's c written twice is voters_count_state conflict, an entry with no c voters_count_state absent (never 0); an
// option added by a canonical peer of a namespace with no address form is added_by_namespace_label from facts.tsv, or
// added_by_state unknown-namespace for a namespace the facts do not name; pb written twice is public_state conflict;
// an empty site table makes kn, rs and every option no-site. Every key of a full poll is stated or covered (unknown is
// never absent); under a budget that refuses every charge past the n-th, for every n, the detail is the fatal budget
// error, at a key, an element or the join, and nothing else, or the open budget's detail (plan 4I6c ruling T11b: a
// refusal is never a key's, an option's or a list's undecided).
func TestTelegramIOSPollGoOnlyStates(t *testing.T) {
	const nonCanonical, maxPeer = int64(7) << 32, int64(0x7fffffff) << 32
	long := strings.Repeat("Fixture text. ", 400) // 5,600 bytes
	a, c := []byte("TGIOS-OPT-A"), []byte("TGIOS-OPT-C")
	poll := pollRoot(950, pbI32("pb", 1), pollKind(1, 0), pbStr("t", long),
		pbArray("os", pollOption(long, a, pbI64("ab", nonCanonical)), pollOption("B", []byte("TGIOS-OPT-B"), pbI64("ab", maxPeer))),
		pollResults(pbArray("v", pollVoters(a, pbI32("c", 3), pbI32("c", 4))), pbI32("t", 3), pbI64s("rv", nonCanonical, maxPeer, 1000002),
			pbStr("sol", long)))
	d, opts, voters, err := iostelegram.PollDetailOf(poll, false, -1)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := d["question"].(string)
	sol, _ := d["solution"].(string)
	if d["text_flags"] != "question,solution" || q == "" || len(q) > 4096 || sol == "" || len(sol) > 4096 {
		t.Errorf("cut texts: text_flags %v, question %d bytes, solution %d bytes", d["text_flags"], len(q), len(sol))
	}
	if len(opts) != 2 {
		t.Fatalf("options %v", opts)
	}
	wantDetail(t, "option A", opts[0], map[string]any{
		"added_by_packed": nonCanonical, "added_by_state": "non-canonical", "added_by": nil, "text_flags": "text",
		"voters_count_state": "conflict", "voters": nil, "value_flags": "duplicate-key", "voters_state": nil,
	})
	wantDetail(t, "option B", opts[1], map[string]any{"added_by_packed": maxPeer, "added_by_state": "max", "voters_state": "no-results-entry"})
	if len(voters) != 3 || voters[0]["peer_state"] != "non-canonical" || voters[1]["peer_state"] != "max" || voters[2]["peer"] != "user:1000002" {
		t.Errorf("recent voters %v", voters)
	}
	if p, _ := asInt(voters[0]["peer_packed"]); p != nonCanonical {
		t.Errorf("recent voter 0: peer_packed %v", voters[0]["peer_packed"])
	}

	other := pbObj("NotAPollOption", pbStr("t", "X"), pbBytes("i", c))
	twice := pollRoot(951, pbI32("pb", 1), pbI32("pb", 0), pollKind(0, 0), pbStr("t", "Q?"),
		pbArray("os", pollOption("A", a), other), pollResults(pbArray("v", pollVoters(a, pbI32("c", 1))), pbI32("t", 1)))
	d, opts, _, err = iostelegram.PollDetailOf(twice, false, -1)
	if err != nil || d["public_state"] != "conflict" || d["public"] != nil {
		t.Errorf("pb twice: public_state %v, public %v, error %v; want conflict", d["public_state"], d["public"], err)
	}
	if len(opts) != 2 || opts[0]["voters_state"] != "undecided" {
		t.Fatalf("an option of another class beside A: options %v, want A undecided (ruling T6c)", opts)
	}
	want := map[string]any{"index": int64(1), "state": "element-hash-mismatch", "hash": fmt.Sprintf("0x%08x", postbox.TypeHash("NotAPollOption"))}
	if len(opts[1]) != len(want) {
		t.Errorf("an option of another class: %v, want only %v", opts[1], want)
	}
	wantDetail(t, "an option of another class", opts[1], want)

	// an entry with no c is voters_count_state absent, never a count of 0; an option added by a canonical peer of a
	// namespace with no address form is added_by_packed with added_by_namespace_label (facts.tsv) or, for a namespace
	// the facts do not name, added_by_state unknown-namespace
	secret, unnamed := packed(3, 5), packed(5, 5)
	noCount := pollRoot(953, pbI32("pb", 0), pollKind(0, 0), pbStr("t", "Q?"),
		pbArray("os", pollOption("A", a, pbI64("ab", secret)), pollOption("B", c, pbI64("ab", unnamed))),
		pollResults(pbArray("v", pollVoters(a, pbI32("s", 1)), pollVoters(c, pbI32("c", 1))), pbI32("t", 1)))
	d, opts, _, err = iostelegram.PollDetailOf(noCount, false, -1)
	if err != nil || d["public"] != false || len(opts) != 2 {
		t.Fatalf("no count: %v, options %v, error %v", d, opts, err)
	}
	wantDetail(t, "an entry with no c", opts[0], map[string]any{
		"voters_count_state": "absent", "voters": nil, "voters_state": nil, "selected": true,
		"added_by_packed": secret, "added_by_namespace_label": "secret-chat", "added_by_state": nil, "added_by": nil,
	})
	wantDetail(t, "an unnamed namespace", opts[1], map[string]any{
		"voters": int64(1), "added_by_packed": unnamed, "added_by_state": "unknown-namespace", "added_by_namespace_label": nil,
	})

	d, opts, _, _ = iostelegram.PollDetailOf(twice, true, -1)
	if d["kind_state"] != "no-site" || d["results_state"] != "no-site" || len(opts) != 2 || opts[0]["state"] != "no-site" || opts[0]["voters_state"] != nil {
		t.Errorf("no site table: kind_state %v, results_state %v, options %v; want no-site everywhere", d["kind_state"], d["results_state"], opts)
	}

	// refused by the view past the n-th charge: every key stated or covered
	covered := map[string]string{
		"multiple_answers": "kind", "total_voters": "results", "recent_voters_total": "results",
		"solution": "results", "solution_entities_total": "results", "solution_media_present": "results",
		"has_unseen_votes": "results", "can_view_stats": "results",
	}
	keys := []string{
		"poll_id", "public", "kind", "multiple_answers", "question", "question_entities_total", "closed",
		"is_creator", "open_answers", "deadline", "deadline_timeout", "attached_media_present", "options_total",
		"results", "total_voters", "recent_voters_total", "solution", "solution_entities_total", "solution_media_present",
		"has_unseen_votes", "can_view_stats",
	}
	full := pollRoot(952, pbI32("pb", 1), pollKind(0, 1), pbStr("t", "Q?"), pbArray("te"), pbI32("ic", 0), pbI32("cr", 1),
		pbI32("oa", 0), pbI32("dd", 1700086400), pbI32("dt", 3600), pbObjField("am", pbObj("TelegramMediaImage")),
		pbArray("os", pollOption("A", a), pollOption("B", c)),
		pollResults(pbArray("v", pollVoters(a, pbI32("c", 2), pbI32("s", 1), pbI32("cr", 0), pbI64s("orv", 1000002))),
			pbI32("t", 2), pbI64s("rv", 1000002), pbStr("sol", "S"), pbArray("solent"), pbObjField("solmd", pbObj("TelegramMediaImage")),
			pbBool("uns", true), pbBool("cvs", true)))
	whole, wholeOpts, wholeVoters, err := iostelegram.PollDetailOf(full, false, -1)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		_, v := whole[k]
		_, hash := whole[k+"_hash_state"]
		_, st := whole[k+"_state"]
		_, cov := whole[covered[k]+"_state"]
		if !v && !hash && !st && (covered[k] == "" || !cov) {
			t.Errorf("open budget: %s neither stated nor covered: %v", k, whole)
		}
	}
	// a refusal at any read is fatal (plan 4I6c ruling T11b, withdrawing 4I6b ruling T8b): never a key's, an
	// option's or a list's undecided; each read below must be the refused one at some grant
	named := map[string]bool{}
	sites := []string{"poll voter join", `key "pb"`, `key "kn"`, `element 0 of key "os"`, `element 0 of key "rv"`, `key "c"`}
	for n := 0; n < 200; n++ {
		d, opts, voters, err := iostelegram.PollDetailOf(full, false, n)
		if err != nil {
			if (!errors.Is(err, postbox.ErrNoBudget) && !errors.Is(err, parse.ErrBudget)) || d != nil || opts != nil || voters != nil {
				t.Errorf("grant %d: error %v beside %v, %v, %v; want the budget error alone", n, err, d, opts, voters)
			}
			for _, s := range sites {
				named[s] = named[s] || strings.Contains(err.Error(), s)
			}
			continue
		}
		if fmt.Sprint(d, opts, voters) != fmt.Sprint(whole, wholeOpts, wholeVoters) {
			t.Errorf("grant %d: no error, yet the detail differs from the open budget's: %v", n, d)
		}
	}
	for _, s := range sites {
		if !named[s] {
			t.Errorf("no grant refused the read naming %s: the fatal path is not reached there", s)
		}
	}
}

// TestTelegramIOSPollPeersJoined (ruling T6-C10, design 10.2): over a live mapping whose t2 has no row for them, an
// option added by a namespace-2 peer is added_by channel: with added_by_class_state no-peer-row, and a namespace-2
// recent voter is peer channel: with peer_class_state no-peer-row beside peer_namespace_label of none; a namespace-3
// recent voter has no address and is peer_packed with peer_namespace_label from facts.tsv.
func TestTelegramIOSPollPeersJoined(t *testing.T) {
	channel, secret := packed(2, 3000070), packed(3, 5)
	a := []byte("TGIOS-OPT-A")
	poll := pollRoot(960, pbI32("pb", 1), pollKind(0, 0), pbStr("t", "Q?"),
		pbArray("os", pollOption("A", a, pbI64("ab", channel))),
		pollResults(pbArray("v", pollVoters(a, pbI32("c", 1))), pbI32("t", 1), pbI64s("rv", channel, secret)))
	m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) {
		return nil, nil // no row
	}, peers: func(int64) (parse.Row, bool, error) { return nil, false, nil }} // no t2 row
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 9), pbEntry(4, nil, "Poll", nil, [][]byte{poll}, nil)}}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
	if errs[0] != nil || len(recs[0]) != 1 {
		t.Fatalf("%v, %d records", errs[0], len(recs[0]))
	}
	opts := pollRows(t, recs[0][0], "poll_options", "media")
	if len(opts) != 1 {
		t.Fatalf("options %v", opts)
	}
	wantDetail(t, "option A", opts[0], map[string]any{
		"added_by": "channel:3000070", "added_by_class_state": "no-peer-row", "added_by_packed": nil, "voters": int64(1),
	})
	voters := pollRows(t, recs[0][0], "poll_recent_voters", "media")
	if len(voters) != 2 {
		t.Fatalf("recent voters %v", voters)
	}
	wantDetail(t, "recent voter 0", voters[0], map[string]any{
		"peer": "channel:3000070", "peer_class_state": "no-peer-row", "peer_packed": nil, "peer_namespace_label": nil,
	})
	wantDetail(t, "recent voter 1", voters[1], map[string]any{
		"peer": nil, "peer_packed": secret, "peer_namespace_label": "secret-chat", "peer_state": nil,
	})
}

// TestTelegramIOSPollPeerClassStates (plan 4I6c final review M2, ruling T8d): the poll keys carry every class word the
// t2 join states for a namespace-2 peer, for an option's added_by (added_by_class_state) and for a recent voter
// (peer_class_state), each beside its channel: address: no-peer-row (no t2 row), undecided (a Get that failed with no
// budget refusal), unknown-class (a root of a hash no row names) and class-mismatch (a TelegramUser root for a
// namespace-2 peer); a TelegramChannel row states none. The typed pass joins nothing: a recovered t7 row's poll states
// not-joined-recovered under both keys. No fixture holds a poll with a namespace-2 option author or recent voter.
func TestTelegramIOSPollPeerClassStates(t *testing.T) {
	noRow, failed, unknown, mismatch, joined := packed(2, 3000081), packed(2, 3000082), packed(2, 3000083), packed(2, 3000084), packed(2, 3000085)
	words := []struct {
		peer int64
		addr string
		word any // nil: no class state
	}{
		{noRow, "channel:3000081", "no-peer-row"},
		{failed, "channel:3000082", "undecided"},
		{unknown, "channel:3000083", "unknown-class"},
		{mismatch, "channel:3000084", "class-mismatch"},
		{joined, "channel:3000085", nil},
	}
	var options [][]byte
	var voters []int64
	for i, w := range words {
		options = append(options, pollOption(fmt.Sprint("O", i), []byte{byte('a' + i)}, pbI64("ab", w.peer)))
		voters = append(voters, w.peer)
	}
	poll := pollRoot(961, pbI32("pb", 1), pollKind(0, 0), pbStr("t", "Q?"), pbArray("os", options...),
		pollResults(pbI32("t", 5), pbI64s("rv", voters...)))
	t2 := func(cls string) (parse.Row, bool, error) {
		return fakeRow{table: "t2", cells: [][]byte{{1}, pbRoot(pbObj(cls, pbStr("t", "T")))}}, true, nil
	}
	m := &aboutCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) {
		return nil, nil // no row
	}, peers: func(n int64) (parse.Row, bool, error) {
		switch n {
		case failed:
			return nil, false, errors.New("t2 Get failed")
		case unknown:
			return t2("NotAPeerClass")
		case mismatch:
			return t2("TelegramUser")
		case joined:
			return t2("TelegramChannel")
		}
		return nil, false, nil
	}}} // aboutCtx: t2's value column is 1
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 9), pbEntry(4, nil, "Poll", nil, [][]byte{poll}, nil)}}
	check := func(pass string, recs [][]records.Record, errs []error, word func(any) any) {
		t.Helper()
		if errs[0] != nil || len(recs[0]) != 1 {
			t.Fatalf("%s: %v, %d records", pass, errs[0], len(recs[0]))
		}
		opts := pollRows(t, recs[0][0], "poll_options", "media")
		vs := pollRows(t, recs[0][0], "poll_recent_voters", "media")
		if len(opts) != len(words) || len(vs) != len(words) {
			t.Fatalf("%s: options %v, recent voters %v", pass, opts, vs)
		}
		for i, w := range words {
			wantDetail(t, fmt.Sprint(pass, " option ", i), opts[i], map[string]any{
				"added_by": w.addr, "added_by_class_state": word(w.word), "added_by_packed": nil,
			})
			wantDetail(t, fmt.Sprint(pass, " recent voter ", i), vs[i], map[string]any{
				"peer": w.addr, "peer_class_state": word(w.word), "peer_packed": nil,
			})
		}
	}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
	check("live", recs, errs, func(w any) any { return w })
	recs, errs = iostelegram.MapRecoveredRows(m, []parse.Row{row})
	check("typed", recs, errs, func(any) any { return "not-joined-recovered" })
}

// TestTelegramIOSPollFatalThroughT6 (ruling T6c, fix round 1 M1, M2): a refused charge of the voter join of a poll
// reached through t6 is fatal on both routes, a Direct t6 entry and a Reference to an embedding message: the mapping
// returns the budget error with no record, and the failed lookup is not cached, so a second message naming the same
// ref looks it up again (the Direct entry's t6 lookup; the Reference's embedding t7 lookup, its t6 summary, which
// holds no poll, is cached) and fails the same way.
func TestTelegramIOSPollFatalThroughT6(t *testing.T) {
	long := func(c byte) []byte { return []byte(strings.Repeat(string(c), 50_000)) }
	poll := pollRoot(700, pbI32("pb", 1), pollKind(0, 0), pbStr("t", "Q?"),
		pbArray("os", pollOption("Yes", long('y')), pollOption("No", long('n'))),
		pollResults(pbArray("v", pollVoters(long('y'), pbI32("c", 3)), pollVoters(long('n'), pbI32("c", 1))), pbI32("t", 4)))
	direct := cat([]byte{0}, le32(len(poll)), poll, le32(1))
	embedding := pbEntry(4, nil, "Embedding", nil, [][]byte{poll}, nil)
	for name, t6Value := range map[string][]byte{"direct": direct, "reference": t6Reference(peerUser, 3, 1700000003)} {
		lookups := map[string]int{}
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, in: &parse.Input{
			Budget: parse.NewBudget(40000).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}},
		}, match: func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
			lookups[table]++
			switch table {
			case "t6":
				return []parse.Row{fakeRow{table: "t6", cells: [][]byte{t6Key(700), t6Value}}}, nil
			case "t7":
				return []parse.Row{fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 3), embedding}}}, nil
			}
			return nil, nil
		}}
		rows := []parse.Row{
			fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), refEntry("x", nil, [2]int64{0, 700})}},
			fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 8), refEntry("y", nil, [2]int64{0, 700})}},
		}
		recs, errs := iostelegram.MapLiveRows(m, rows, false)
		for i := range rows {
			if !errors.Is(errs[i], parse.ErrBudget) || !strings.Contains(fmt.Sprint(errs[i]), "poll voter join") || len(recs[i]) != 0 {
				t.Errorf("%s row %d: %v, %d records; want the poll voter join's budget error and no record", name, i, errs[i], len(recs[i]))
			}
		}
		want := map[string]int{"t6": 2}
		if name == "reference" {
			want = map[string]int{"t6": 1, "t7": 2}
		}
		if lookups["t6"] != want["t6"] || lookups["t7"] != want["t7"] {
			t.Errorf("%s: lookups %v, want %v (a failed lookup is never cached)", name, lookups, want)
		}
	}
}
