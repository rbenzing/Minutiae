package iostelegram_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// byBody is the t7 record of res whose Body is body; it fails the test when there is none or more than one.
func byBody(t *testing.T, recs []records.Record, body string) records.Record {
	t.Helper()
	var out []records.Record
	for _, r := range recs {
		if r.Body == body {
			out = append(out, r)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d records with Body %q", len(out), body)
	}
	return out[0]
}

// refsOf is raw.media_refs of r as objects.
func refsOf(t *testing.T, r records.Record) []map[string]any {
	t.Helper()
	return itemsOf(t, rawOf(r), "media_refs")
}

// refStates are the state of each entry of raw.media_refs.
func refStates(t *testing.T, r records.Record) []string {
	t.Helper()
	var out []string
	for _, e := range refsOf(t, r) {
		s, _ := e["state"].(string)
		out = append(out, s)
	}
	return out
}

// attsText is the payload's attachments as text (map keys print in order), "" when there are none.
func attsText(r records.Record) string {
	a, ok := r.Payload["attachments"]
	if !ok {
		return ""
	}
	return fmt.Sprint(a)
}

// TestTelegramIOSMediaRefsResolve (design 6.4, G1; plan 4I6b Task 6, rulings Q14, F24, T5a): Parse of tgios-main
// resolves every media ref one hop through t6, in ref order, with a stated state: M19's Direct row MR1 is
// resolved-direct (source t6, ref_count 2, the file's class, values and its attachment); M30's Reference row MR2 is
// resolved-embedded through M31 (source t6-embedded, the embedding_* keys of M31's index, M31's file as M30's
// attachment, and M31 keeps its own); M32 no-media-row (none-resolved); M33 embedding-message-absent; M34
// embedded-media-absent; M35 a self-reference with no attachment; M36 states its repeated ref once (Review Focus 1);
// M37's Direct image is resolved-direct, class TelegramMediaImage, and no attachment (its detail is Task 8's). Every
// Reference ref carries the embedding_* keys. The typed pass over tgios-securedelete maps the recovered SD3, whose
// entry refers to its own t6 row, joining nothing: every ref not-joined-recovered, media_ref_state
// not-joined-recovered, no attachment from a ref. Over every variant Parse maps, every embedding_peer is an address
// string and every embedding_peer_packed an int64 (ruling Q13, plan 4I6c Task 2).
func TestTelegramIOSMediaRefsResolve(t *testing.T) {
	res := runVariant(t, "tgios-main")
	m19 := byBody(t, res.Records, "Referenced media")
	r19 := refsOf(t, m19)
	if got := refStates(t, m19); !slices.Equal(got, []string{"resolved-direct"}) {
		t.Fatalf("M19 ref states %v", got)
	}
	if n, _ := asInt(r19[0]["ref_count"]); r19[0]["source"] != "t6" || n != 2 || r19[0]["class"] != "TelegramMediaFile" || r19[0]["item_state"] != "decoded" {
		t.Errorf("M19 ref %v", r19[0])
	}
	if rawOf(m19)["media_ref_state"] != "resolved" || attsText(m19) != "[map[mime:application/zip name:archive.zip size:4096]]" {
		t.Errorf("M19: media_ref_state %v, attachments %s", rawOf(m19)["media_ref_state"], attsText(m19))
	}

	m30, m31 := byBody(t, res.Records, "Referenced media, embedded elsewhere"), byBody(t, res.Records, "Embeds the notes")
	r30 := refsOf(t, m30)
	if got := refStates(t, m30); !slices.Equal(got, []string{"resolved-embedded"}) {
		t.Fatalf("M30 ref states %v", got)
	}
	id31, _ := asInt(rawOf(m31)["id"])
	ts31, _ := asInt(rawOf(m31)["timestamp"])
	ns, _ := asInt(r30[0]["embedding_namespace"])
	id, _ := asInt(r30[0]["embedding_id"])
	ts, _ := asInt(r30[0]["embedding_timestamp"])
	if r30[0]["source"] != "t6-embedded" || r30[0]["embedding_peer"] != "user:1000002" || ns != 0 || id != id31 || ts != ts31 {
		t.Errorf("M30 ref %v, want M31's index (id %d, timestamp %d)", r30[0], id31, ts31)
	}
	notes := "[map[mime:text/plain name:notes.txt size:512]]"
	if attsText(m30) != notes || attsText(m31) != notes {
		t.Errorf("M30 attachments %s, M31 attachments %s, want %s each", attsText(m30), attsText(m31), notes)
	}

	for body, want := range map[string]string{
		"Ref with no media row":                "no-media-row",
		"Ref to an absent message":             "embedding-message-absent",
		"Ref to a message without that medium": "embedded-media-absent",
		"Ref to itself":                        "self-reference",
	} {
		r := byBody(t, res.Records, body)
		if got := refStates(t, r); !slices.Equal(got, []string{want}) || rawOf(r)["media_ref_state"] != "none-resolved" || attsText(r) != "" {
			t.Errorf("%q: ref states %v, media_ref_state %v, attachments %s; want [%s], none-resolved, none", body, got, rawOf(r)["media_ref_state"], attsText(r), want)
		}
		if want == "no-media-row" {
			continue
		}
		e := refsOf(t, r)[0]
		for _, k := range []string{"embedding_peer", "embedding_namespace", "embedding_id", "embedding_timestamp"} {
			if _, ok := e[k]; !ok {
				t.Errorf("%q: the Reference ref has no %s: %v", body, k, e)
			}
		}
	}

	// ruling Q13 (plan 4I6c Task 2): over every variant, every embedding_peer is an address string; a peer with no
	// address is embedding_peer_packed (int64) beside its embedding_peer_state or _namespace_label; the variants are the
	// ones Parse maps (the others are refused)
	n := 0
	for _, v := range []string{"tgios-main", "tgios-hostile", "tgios-deleted", "tgios-securedelete"} {
		for _, r := range runVariant(t, v).Records {
			for _, e := range refsOf(t, r) {
				if p, ok := e["embedding_peer"]; ok {
					n++
					if _, s := p.(string); !s {
						t.Errorf("%s %s: embedding_peer %v (%T), want an address string", v, r.Locator, p, p)
					}
				}
				if p, ok := e["embedding_peer_packed"]; ok {
					n++
					if _, i := p.(int64); !i {
						t.Errorf("%s %s: embedding_peer_packed %v (%T), want an int64", v, r.Locator, p, p)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no variant gives an embedding peer: the check proves nothing")
	}

	m37 := byBody(t, res.Records, "Referenced image")
	if got := refStates(t, m37); !slices.Equal(got, []string{"resolved-direct"}) || refsOf(t, m37)[0]["class"] != "TelegramMediaImage" || attsText(m37) != "" {
		t.Errorf("M37: ref states %v, ref %v, attachments %s; want resolved-direct TelegramMediaImage and no attachment", got, refsOf(t, m37), attsText(m37))
	}

	e := typedRun(t, "tgios-securedelete")
	sd3, _ := recoveredBy(e, "TGIOS-SD-3")
	if len(sd3) == 0 {
		t.Fatal("the typed pass gives back no SD3: the check proves nothing")
	}
	for _, r := range sd3 {
		st := refStates(t, r)
		if len(st) == 0 {
			t.Fatal("SD3 has no media ref: the check proves nothing")
		}
		for _, s := range st {
			if s != "not-joined-recovered" {
				t.Errorf("recovered SD3: ref state %q, want not-joined-recovered", s)
			}
		}
		if rawOf(r)["media_ref_state"] != "not-joined-recovered" || attsText(r) != "" {
			t.Errorf("recovered SD3: media_ref_state %v, attachments %s", rawOf(r)["media_ref_state"], attsText(r))
		}
	}
}

// TestTelegramIOSDuplicateMediaRefIsStatedOnce (Review Focus 1, design 6.4): M36 names (0, 561) twice and (0, 555)
// once: the second (0, 561) is duplicate-ref with nothing mapped, the summary counts the distinct refs only (resolved),
// and the attachments are the two files once each, in ref order.
func TestTelegramIOSDuplicateMediaRefIsStatedOnce(t *testing.T) {
	m36 := byBody(t, runVariant(t, "tgios-main").Records, "Three refs")
	if got := refStates(t, m36); !slices.Equal(got, []string{"resolved-direct", "duplicate-ref", "resolved-direct"}) {
		t.Errorf("M36 ref states %v", got)
	}
	if dup := refsOf(t, m36)[1]; len(dup) != 3 {
		t.Errorf("the duplicate ref maps %v, want only namespace, id and state", dup)
	}
	want := "[map[mime:audio/ogg size:1000] map[mime:application/zip name:archive.zip size:4096]]"
	if rawOf(m36)["media_ref_state"] != "resolved" || attsText(m36) != want {
		t.Errorf("M36: media_ref_state %v, attachments %s; want resolved, %s", rawOf(m36)["media_ref_state"], attsText(m36), want)
	}
	if n, _ := asInt(rawOf(m36)["attachments_total"]); n != 2 {
		t.Errorf("M36 attachments_total %v, want 2", rawOf(m36)["attachments_total"])
	}
}

// refEntry is a t7 entry (pbEntry's layout) with the media refs refs, each (namespace, id).
func refEntry(text string, media [][]byte, refs ...[2]int64) []byte {
	e := pbEntry(4, nil, text, nil, media, nil)
	e = e[:len(e)-4] // the empty media-refs count
	e = append(e, le32(len(refs))...)
	for _, r := range refs {
		e = append(append(e, le32(int(r[0]))...), le64(r[1])...)
	}
	return e
}

// t6Key is the 12-byte t6 key of (0, id): namespace int32 then id int64, big-endian.
func t6Key(id int64) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(nil, 0), uint64(id)) //nolint:gosec // G115: test ids
}

// t6Reference is a t6 Reference value naming the message index (peer, namespace 0, id, timestamp).
func t6Reference(peer int64, id, ts int) []byte {
	return cat([]byte{1}, le64(peer), le32(0), le32(id), le32(ts))
}

// TestTelegramIOSMediaRefStatesArePinned (design 6.4, 6.11; plan P9, B6): the hostile t6 rows give their states: X40
// unknown-kind, X41 truncated, X42 resolved with ref_count_state truncated (P9: the count is not needed to resolve),
// X43 resolved with the ref's value_flags trailing-bytes, X44 type-mismatch (a TEXT value). Over a mapping context: a
// t6 Match of two rows is ambiguous-row; sqlitedb.ErrNoSuchTable is media-table-absent; sqlitedb.ErrIndexLimit (the
// join index cap) on t6 and sqlitedb.ErrKeyUndecidable on the embedding t7 lookup are undecided with
// raw.media_refs_lookup_state undecided, and one media_refs_lookup_undecided note states the first for both rows.
func TestTelegramIOSMediaRefStatesArePinned(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	for id, want := range map[int64]string{40: "unknown-kind", 41: "truncated", 42: "resolved-direct", 43: "resolved-direct", 44: "type-mismatch"} {
		r := byID(t, res, id)
		refs := refsOf(t, r)
		if len(refs) != 1 || refs[0]["state"] != want {
			t.Errorf("X%d: refs %v, want one %s", id, refs, want)
			continue
		}
		switch id {
		case 42:
			if refs[0]["ref_count_state"] != "truncated" || refs[0]["ref_count"] != nil {
				t.Errorf("X42: ref %v, want ref_count_state truncated and no ref_count", refs[0])
			}
		case 43:
			if refs[0]["value_flags"] != "trailing-bytes" {
				t.Errorf("X43: ref %v, want value_flags trailing-bytes", refs[0])
			}
		}
	}

	key := msgKey(peerUser, 7)
	row := fakeRow{table: "t7", cells: [][]byte{key, refEntry("x", nil, [2]int64{0, 700})}}
	direct := cat([]byte{0}, le32(len(fileWith())), fileWith(), le32(1))
	for name, c := range map[string]struct {
		match func(table, col string, key parse.JoinKey) ([]parse.Row, error)
		want  string
	}{
		"two rows": {func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
			r := fakeRow{table: "t6", cells: [][]byte{t6Key(700), direct}}
			return []parse.Row{r, r}, nil
		}, "ambiguous-row"},
		"no t6": {func(string, string, parse.JoinKey) ([]parse.Row, error) {
			return nil, fmt.Errorf("t6: %w", sqlitedb.ErrNoSuchTable)
		}, "media-table-absent"},
	} {
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: c.match}
		recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
		if errs[0] != nil || len(recs[0]) != 1 {
			t.Fatalf("%s: %v, %d records", name, errs[0], len(recs[0]))
		}
		raw := rawOf(recs[0][0])
		if got := refStates(t, recs[0][0]); !slices.Equal(got, []string{c.want}) || raw["media_ref_state"] != "none-resolved" || raw["media_refs_lookup_state"] != nil {
			t.Errorf("%s: ref states %v, media_ref_state %v, lookup state %v; want [%s], none-resolved, none", name, got, raw["media_ref_state"], raw["media_refs_lookup_state"], c.want)
		}
	}

	// the t6 index cap on one row, an undecidable embedding lookup on the other: one note for both
	other := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 8), refEntry("y", nil, [2]int64{0, 800})}}
	m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(table, _ string, k parse.JoinKey) ([]parse.Row, error) {
		switch {
		case table == "t6" && k.S == string(t6Key(700)):
			return nil, fmt.Errorf("t6.key: %w", sqlitedb.ErrIndexLimit)
		case table == "t6":
			return []parse.Row{fakeRow{table: "t6", cells: [][]byte{t6Key(800), t6Reference(peerUser, 3, 1700000003)}}}, nil
		case table == "t7":
			return nil, fmt.Errorf("t7.key: %w", sqlitedb.ErrKeyUndecidable)
		}
		return nil, errors.New("unexpected lookup")
	}}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row, other}, false)
	for i, r := range recs {
		if errs[i] != nil || len(r) != 1 {
			t.Fatalf("row %d: %v, %d records", i, errs[i], len(r))
		}
		raw := rawOf(r[0])
		if got := refStates(t, r[0]); !slices.Equal(got, []string{"undecided"}) || raw["media_refs_lookup_state"] != "undecided" || raw["media_ref_state"] != "none-resolved" {
			t.Errorf("row %d: ref states %v, lookup state %v, media_ref_state %v; want [undecided], undecided, none-resolved", i, got, raw["media_refs_lookup_state"], raw["media_ref_state"])
		}
	}
	var noted []string
	for _, n := range m.notes {
		if n[0] == "media_refs_lookup_undecided" {
			noted = append(noted, n[1])
		}
	}
	if len(noted) != 1 || !strings.Contains(noted[0], sqlitedb.ErrIndexLimit.Error()) {
		t.Errorf("media_refs_lookup_undecided notes %q, want one naming the index cap", noted)
	}
}

// TestTelegramIOSMediaRefWorkCounters (design 6.4): Parse of tgios-main asks t6 once per distinct MediaKey its
// messages name (9: M36's repeated ref and M19's and M36's shared key are asked once each; plan 4I6c Task 5 adds M64's
// (0, 564)) and the live t7 once per
// distinct embedding index (2: M31's, named by MR2 and MR4, and the absent index of MR3; M35's self-reference is decided
// by comparing the ref with the row's own key, before any lookup), whatever the number of refs.
func TestTelegramIOSMediaRefWorkCounters(t *testing.T) {
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, variantFiles(t, "tgios-main", true), appRemote, appLogical).Input(h, p, false)
	media, embeds, err := iostelegram.ParseWithCaps(context.Background(), in, &noteEmitter{notes: map[string]string{}}, iostelegram.DefaultMediaCap)
	if err != nil {
		t.Fatal(err)
	}
	if media != 9 || embeds != 2 {
		t.Errorf("mediaGets %d, embedGets %d; want 9 and 2", media, embeds)
	}
}

// recEmitter keeps the records and the notes.
type recEmitter struct {
	recs  []records.Record
	notes map[string]string
}

func (e *recEmitter) Emit(_ context.Context, r records.Record) error {
	e.recs = append(e.recs, r)
	return nil
}
func (e *recEmitter) Warn(context.Context, string, string) error { return nil }
func (e *recEmitter) Note(k, v string)                           { e.notes[k] = v }
func (e *recEmitter) Progress(int64, int64)                      {}

// TestTelegramIOSMediaCacheCapRepeatsLookups (Review Focus 5, Q17, ruling F6): with a cache cap of 0 (no entry kept)
// Parse of tgios-main gives records identical to the default run's (serialised), while every ref that is not a
// duplicate asks t6 again (mediaGets 10 against 9: M19 and M36 both name (0, 555)) and every embedding lookup is
// repeated (embedGets 3 against 2: MR2 and MR4 both embed in M31). The budget is back at its start after both runs.
func TestTelegramIOSMediaCacheCapRepeatsLookups(t *testing.T) {
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, variantFiles(t, "tgios-main", true), appRemote, appLogical).Input(h, p, false)
	start := in.Budget.Used()
	run := func(limit int) ([]byte, int64, int64) {
		out := &recEmitter{notes: map[string]string{}}
		media, embeds, err := iostelegram.ParseWithCaps(context.Background(), in, out, limit)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(out.recs)
		if err != nil {
			t.Fatal(err)
		}
		return b, media, embeds
	}
	def, dm, de := run(iostelegram.DefaultMediaCap)
	capped, cm, ce := run(0)
	if string(def) != string(capped) {
		t.Error("the records with cap 0 differ from the default run's")
	}
	if dm != 9 || cm != 10 || de != 2 || ce != 3 {
		t.Errorf("mediaGets %d (cap 0: %d), embedGets %d (cap 0: %d); want 9 (10), 2 (3)", dm, cm, de, ce)
	}
	if got := in.Budget.Used(); got != start {
		t.Errorf("the budget holds %d after both runs, %d before", got, start)
	}
}

// TestTelegramIOSUnreferencedMediaAreCounted (B2, Q8; fix round 1 ruling T6d): Parse adds one step over t6 that emits
// no record and states the live t6 rows no live message names in the note t6_unreferenced: 1 on tgios-main (MR7, an
// exact count) and 1 on tgios-hostile (X45, whose 4-byte key no message can name), with t6_unreferenced_bound upper
// there because some of its entries stop before their refs; a budget that refuses the charge of the set of named keys makes the note
// undecided, never a number. The step emits no record (the records are the oracle's). Recovered t6 rows stay generic:
// t6 is not claimed, so the typed pass over tgios-securedelete, whose WAL frames hold deleted t6 rows, types t7 rows
// and (plan 4I6c Task 8) t4 traces only, never a t6 row (PASSES ON ARRIVAL: t6 is not in the claim list; mutation:
// claim t6).
func TestTelegramIOSUnreferencedMediaAreCounted(t *testing.T) {
	for _, v := range []string{"tgios-main", "tgios-hostile"} {
		f := parsertest.LoadFixture(t, "testdata", v)
		res := runVariant(t, v)
		if res.Notes["t6_unreferenced"] != "1" {
			t.Errorf("%s: t6_unreferenced %q, want 1", v, res.Notes["t6_unreferenced"])
		}
		// ruling T6d: tgios-hostile's entries that stop before their refs make its count an upper bound
		if want := map[string]string{"tgios-main": "", "tgios-hostile": "upper"}[v]; res.Notes["t6_unreferenced_bound"] != want {
			t.Errorf("%s: t6_unreferenced_bound %q, want %q", v, res.Notes["t6_unreferenced_bound"], want)
		}
		if len(res.Records) != len(f.Expect.Records) {
			t.Errorf("%s: %d records, the oracle states %d: the t6 step emits none", v, len(res.Records), len(f.Expect.Records))
		}
	}

	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	in := bundleOf(h, variantFiles(t, "tgios-main", true), appRemote, appLogical).Input(h, p, false)
	out := &recEmitter{notes: map[string]string{}}
	if err := iostelegram.ParseRefusingRefKeys(context.Background(), in, out); err != nil {
		t.Fatal(err)
	}
	if out.notes["t6_unreferenced"] != "undecided" {
		t.Errorf("t6_unreferenced %q under a budget that refuses the named keys, want undecided", out.notes["t6_unreferenced"])
	}

	if slices.Contains(iostelegram.ClaimableTables(), "t6") {
		t.Errorf("claimed %v: a recovered t6 row has no record type (Q8)", iostelegram.ClaimableTables())
	}
	e := typedRun(t, "tgios-securedelete")
	if len(e.recs) == 0 {
		t.Fatal("no typed record: the check proves nothing")
	}
	for i, f := range e.facts {
		if (f.Table != "t7" && f.Table != "t4") || e.recs[i].Type != "message" {
			t.Errorf("typed record %d at %s of type %s: only t7 rows and (plan 4I6c) t4 traces are typed", i, f.Locator, e.recs[i].Type)
		}
	}
}

// TestTelegramIOSMediaRefCheckRefusalIsFatal (fix round 1 I-1, ruling T6c, the 4I6 T13 rule of the contact key set):
// when the budget refuses the duplicate check of a live message's refs, the mapping returns the budget error, fatal
// to the run, and states no ref.
func TestTelegramIOSMediaRefCheckRefusalIsFatal(t *testing.T) {
	refs := make([][2]int64, 1000)
	for i := range refs {
		refs[i] = [2]int64{0, int64(1000 + i)}
	}
	m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, in: &parse.Input{
		Budget: parse.NewBudget(40000).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}},
	}}
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 9), refEntry("x", nil, refs...)}}
	recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, false)
	if !errors.Is(errs[0], parse.ErrBudget) || len(recs[0]) != 0 {
		t.Errorf("%v, %d records; want the budget error and no record", errs[0], len(recs[0]))
	}
	if len(m.keys) != 0 {
		t.Errorf("%d lookups after the refusal, want none", len(m.keys))
	}
}

// TestTelegramIOSCallRefsNameTheirMedia (fix round 1 I-2, ruling T6d): a phone call's refs resolve nothing, yet the
// t6 row a call names is referenced: of a Go-built store's two t6 rows, the one only a call names is not counted in
// t6_unreferenced, the other is (1, an exact count with no bound note).
func TestTelegramIOSCallRefsNameTheirMedia(t *testing.T) {
	call := pbRoot(pbObj("TelegramMediaAction", pbI32("_rawValue", iostelegram.ActionRawPhoneCall)))
	direct := blobLit(cat([]byte{0}, le32(len(fileWith())), fileWith(), le32(1)))
	recs, res := goRecords(t,
		"CREATE TABLE t6 (key BLOB PRIMARY KEY, value BLOB)",
		insertT7(msgKey(peerUser, 1), blobLit(refEntry("", [][]byte{call}, [2]int64{0, 900}))),
		"INSERT INTO t6 VALUES ("+blobLit(t6Key(900))+", "+direct+")",
		"INSERT INTO t6 VALUES ("+blobLit(t6Key(901))+", "+direct+")",
	)
	if r, ok := recs[1]; !ok || r.Type != "call" {
		t.Fatalf("the call row gives %v", recs)
	}
	if res.Notes["t6_unreferenced"] != "1" || res.Notes["t6_unreferenced_bound"] != "" {
		t.Errorf("t6_unreferenced %q, bound %q; want 1 and no bound", res.Notes["t6_unreferenced"], res.Notes["t6_unreferenced_bound"])
	}
}

// TestTelegramIOSMediaRefEdgeStates (fix round 1 M-2): over a mapping context, a Reference whose embedding t7 lookup
// gives two rows is ambiguous-row; a missing t6 is media-table-absent while the schema was read whole and undecided
// (with the lookup state) when it was read in part; an embedding message whose medium's i is not a 12-byte MediaId
// makes the ref undecided, never embedded-media-absent.
func TestTelegramIOSMediaRefEdgeStates(t *testing.T) {
	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 7), refEntry("x", nil, [2]int64{0, 800})}}
	reference := fakeRow{table: "t6", cells: [][]byte{t6Key(800), t6Reference(peerUser, 3, 1700000003)}}
	badID := pbRoot(pbObj("TelegramMediaFile", pbField("i", postbox.TBytes, cat(le32(5), []byte{1, 2, 3, 4, 5}))))
	embedding := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 3), refEntry("e", [][]byte{badID})}}
	noT6 := func(string, string, parse.JoinKey) ([]parse.Row, error) {
		return nil, fmt.Errorf("t6: %w", sqlitedb.ErrNoSuchTable)
	}
	for _, c := range []struct {
		name    string
		match   func(table, col string, key parse.JoinKey) ([]parse.Row, error)
		partial bool
		want    string
		lookup  bool
	}{
		{"two embedding rows", func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
			if table == "t6" {
				return []parse.Row{reference}, nil
			}
			return []parse.Row{embedding, embedding}, nil
		}, false, "ambiguous-row", false},
		{"no t6, schema whole", noT6, false, "media-table-absent", false},
		{"no t6, schema in part", noT6, true, "undecided", true},
		{"embedded i not a MediaId", func(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
			if table == "t6" {
				return []parse.Row{reference}, nil
			}
			return []parse.Row{embedding}, nil
		}, false, "undecided", false},
	} {
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: c.match}
		recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row}, c.partial)
		if errs[0] != nil || len(recs[0]) != 1 {
			t.Fatalf("%s: %v, %d records", c.name, errs[0], len(recs[0]))
		}
		raw := rawOf(recs[0][0])
		if got := refStates(t, recs[0][0]); !slices.Equal(got, []string{c.want}) || (raw["media_refs_lookup_state"] == "undecided") != c.lookup {
			t.Errorf("%s: ref states %v, lookup state %v; want [%s], lookup state %v", c.name, got, raw["media_refs_lookup_state"], c.want, c.lookup)
		}
	}
}

// TestTelegramIOSItemReadWithoutBudgetIsBudget (plan 4I6b final review I1, ruling FR1): a medium root read with no
// budget (postbox.ReadRoot's ErrNoBudget) is item_state budget, never a decoded medium. No run reaches it: a Parse run
// always holds a budget, a mapping context without one is refused before any ref is looked up (the read-state cache,
// TestTelegramIOSReadCacheWithoutBudget), and the root read charges nothing (its keys are charged when read,
// so a refusal there is fatal to the run, plan 4I6c ruling T11b). The word is the one a resolved medium's item_state takes through the same
// readItems. (Mutation: errState mapping postbox.ErrNoBudget to malformed fails it.)
func TestTelegramIOSItemReadWithoutBudgetIsBudget(t *testing.T) {
	if d := iostelegram.MediaDetailWithoutBudget(fileWith()); d["item_state"] != "budget" || len(d) != 1 {
		t.Errorf("a root read with no budget: %v, want item_state budget and nothing else", d)
	}
}
