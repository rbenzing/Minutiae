package iostelegram_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// byID is the hostile t7 record whose key's id is id.
func byID(t *testing.T, res parsertest.Result, id int64) records.Record {
	t.Helper()
	for _, r := range res.Records {
		if v, ok := asInt(rawOf(r)["id"]); ok && v == id {
			return r
		}
	}
	t.Fatalf("no t7 record of id %d", id)
	return records.Record{}
}

// asInt reads a raw number as the mapping states it (int64) or as a stored payload reads back (json.Number).
func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case interface{ Int64() (int64, error) }:
		x, err := n.Int64()
		return x, err == nil
	}
	return 0, false
}

// entryFieldKeys are the raw keys each entry field gives, in wire order (design 4.7, 11).
var entryFieldKeys = []struct {
	field string
	keys  []string
}{
	{"type", nil},
	{"stable_id", []string{"stable_id"}},
	{"stable_version", []string{"stable_version"}},
	{"data_flags", []string{"data_flags"}},
	{"globally_unique_id", []string{"globally_unique_id"}},
	{"global_tags", []string{"global_tags"}},
	{"grouping_key", []string{"grouping_key"}},
	{"group_stable_id", []string{"group_stable_id"}},
	{"local_tags", []string{"local_tags"}},
	{"thread_id", []string{"thread_id"}},
	{"flags", []string{"flags", "flag_labels"}},
	{"tags", []string{"tags"}},
	{"forward", []string{"forward"}},
	{"author", []string{"author"}},
	{"text", nil},
	{"attributes", []string{"attributes", "attributes_total", "attributes_truncated"}},
	{"media", []string{"media", "media_total", "media_truncated"}},
	{"media_refs", []string{"media_refs", "media_ref_state", "media_refs_total", "media_refs_truncated", "media_refs_lookup_state"}},
	{"custom_tags", []string{"custom_tag_count"}},
}

// TestTelegramIOSEntryStatesArePinned (design 10.1, plan "State vocabularies", Task 4's hostile rows): an undecodable
// entry still yields its record from the key, with its states: X101-X121 (cuts of X100) truncated with the field the
// read stopped in and where it begins, as the oracle states; X1 unknown-entry-type; X2-X4 an item malformed and the
// entry partial; X5 cap; X6 64 items listed of 65 with attributes_truncated; X7 the item cap and the entry partial; X8
// key_state malformed with no time, guid or thread; X14, X15 timestamp_status sentinel and no time. Every record keeps
// entry_len and entry_sha256.
func TestTelegramIOSEntryStatesArePinned(t *testing.T) {
	f := parsertest.LoadFixture(t, "testdata", "tgios-hostile")
	res := runVariant(t, "tgios-hostile")
	oracle := map[int64]map[string]any{}
	for _, w := range f.Expect.Records {
		if w.Table == "t7" {
			oracle[w.Rowid] = rawOfPayload(w.Payload)
		}
	}
	for id := int64(101); id <= 121; id++ {
		r := byID(t, res, id)
		raw, want := rawOf(r), oracle[rowidOf(r)]
		if raw["entry_state"] != "truncated" {
			t.Errorf("X%d: entry_state %v, want truncated", id, raw["entry_state"])
		}
		gotOff, _ := asInt(raw["entry_stop_offset"])
		wantOff, _ := asInt(want["entry_stop_offset"])
		if raw["entry_stop_field"] != want["entry_stop_field"] || gotOff != wantOff || raw["entry_stop_field"] == nil {
			t.Errorf("X%d: stop %v at %v, the oracle %v at %v", id, raw["entry_stop_field"], raw["entry_stop_offset"], want["entry_stop_field"], want["entry_stop_offset"])
		}
	}
	if raw := rawOf(byID(t, res, 1)); raw["entry_state"] != "unknown-entry-type" || raw["entry_stop_field"] != "type" {
		t.Errorf("X1: %v at %v", raw["entry_state"], raw["entry_stop_field"])
	}
	for _, id := range []int64{2, 3, 4, 7} {
		raw := rawOf(byID(t, res, id))
		items := itemsOf(t, raw, "attributes")
		want := "malformed"
		if id == 7 {
			want = "cap"
		}
		if len(items) != 1 || items[0]["state"] != want || raw["entry_state"] != "partial" {
			t.Errorf("X%d: attributes %v, entry_state %v, want one %s item and partial", id, items, raw["entry_state"], want)
		}
	}
	if raw := rawOf(byID(t, res, 5)); raw["entry_state"] != "cap" || raw["entry_stop_field"] != "attributes" {
		t.Errorf("X5: %v at %v", raw["entry_state"], raw["entry_stop_field"])
	}
	raw := rawOf(byID(t, res, 6))
	total, _ := asInt(raw["attributes_total"])
	if n := len(itemsOf(t, raw, "attributes")); n != 64 || total != 65 || raw["attributes_truncated"] != true {
		t.Errorf("X6: %d items listed, total %v, truncated %v", n, raw["attributes_total"], raw["attributes_truncated"])
	}
	var x8 records.Record
	for _, r := range res.Records {
		if rawOf(r)["key_state"] == "malformed" {
			x8 = r
		}
	}
	if x8.Payload == nil {
		t.Fatal("no record states key_state malformed (X8)")
	}
	if _, guid := x8.Payload["guid"]; guid || x8.Time != nil || x8.Payload["thread"] != nil {
		t.Errorf("X8: guid %v, time %v, thread %v", x8.Payload["guid"], x8.Time, x8.Payload["thread"])
	}
	for _, id := range []int64{14, 15} {
		r := byID(t, res, id)
		if rawOf(r)["timestamp_status"] != "sentinel" || r.Time != nil {
			t.Errorf("X%d: timestamp_status %v, time %v", id, rawOf(r)["timestamp_status"], r.Time)
		}
	}
	for _, r := range res.Records {
		raw := rawOf(r)
		if !strings.HasPrefix(r.Locator, "sqlite:table=t7;") { // a t2 contact holds no entry
			continue
		}
		if _, ok := raw["entry_len"]; !ok || raw["entry_sha256"] == nil {
			t.Errorf("%s: entry_len %v, entry_sha256 %v", r.Locator, raw["entry_len"], raw["entry_sha256"])
		}
	}
}

// TestTelegramIOSNoFieldAfterStop (design 10.1, plan "State vocabularies"): a record of a stopped entry holds no raw
// key of the field the read stopped in or of any field after it, and no Body when the stop is at or before the text.
func TestTelegramIOSNoFieldAfterStop(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	for id := int64(101); id <= 121; id++ {
		r := byID(t, res, id)
		raw := rawOf(r)
		stop, _ := raw["entry_stop_field"].(string)
		at := slices.IndexFunc(entryFieldKeys, func(f struct {
			field string
			keys  []string
		},
		) bool {
			return f.field == stop
		})
		if at < 0 {
			t.Errorf("X%d: entry_stop_field %q is no entry field", id, stop)
			continue
		}
		for _, f := range entryFieldKeys[at:] {
			for _, k := range f.keys {
				if _, ok := raw[k]; ok {
					t.Errorf("X%d: stopped in %s, raw holds %s", id, stop, k)
				}
			}
		}
		textAt := slices.IndexFunc(entryFieldKeys, func(f struct {
			field string
			keys  []string
		},
		) bool {
			return f.field == "text"
		})
		if at <= textAt && (r.Body != "" || r.Payload["text_source"] != nil) {
			t.Errorf("X%d: stopped in %s, Body %q", id, stop, r.Body)
		}
	}
}

// stateVocabulary is every value a raw.<key>_state may take (plan "State vocabularies", rulings T2c1, T5v1, T5p, T5s, T7a-T7d, T9),
// by key; a key not listed is a value's field state.
var stateVocabulary = map[string][]string{
	"entry_state":                {"decoded", "partial", "truncated", "malformed", "unknown-entry-type", "cap", "budget", "null", "type-mismatch", "undecided"}, // the last three: a value cell (T7a)
	"state":                      {"decoded", "unknown-class", "ambiguous", "sealed", "malformed", "truncated", "cap", "budget"},                                // an item's
	"key_state":                  {"malformed", "undecided", "class-mismatch", "non-canonical", "max"},                                                          // undecided: an unreadable key cell (T7b); the last three: a t2 contact's key (T9b)
	"peer_state":                 {"max", "non-canonical", "unknown-namespace"},
	"author_peer_state":          {"max", "non-canonical", "unknown-namespace"}, // forward peers without an address (T7d)
	"source_peer_state":          {"max", "non-canonical", "unknown-namespace"},
	"entry_tail_state":           {"undecided"},                                                                           // T7c
	"peer_class_state":           {"no-peer-row", "unknown-class", "class-mismatch", "undecided", "not-joined-recovered"}, // T8d; also nested (reply_to, source_message)
	"author_peer_class_state":    {"no-peer-row", "unknown-class", "class-mismatch", "undecided", "not-joined-recovered"}, // T8b: the message author and raw.forward.author
	"source_peer_class_state":    {"no-peer-row", "unknown-class", "class-mismatch", "undecided", "not-joined-recovered"}, // T8b: raw.forward.source
	"thread_title_state":         {"no-peer-row", "blob-undecided", "undecided", "not-joined-recovered"},
	"counterparty_state":         {"no-peer-row", "blob-undecided", "undecided", "not-joined-recovered"},
	"sender_state":               {"absent"},
	"file_name_state":            {"conflict", "type-mismatch", "undecided"},                                       // on the file's item entry (I3, T7d)
	"media_ref_state":            {"resolved", "partial", "none-resolved", "not-joined-recovered", "not-resolved"}, // plan 4I6b Task 6 (design 6.4); a call's: not-resolved
	"media_refs_lookup_state":    {"undecided"},
	"item_state":                 {"decoded", "unknown-class", "ambiguous", "sealed", "malformed", "truncated", "cap", "budget"}, // a resolved medium's
	"ref_count_state":            {"truncated"},                                                                                  // P9
	"embedding_peer_state":       {"max", "non-canonical", "unknown-namespace"},
	"embedding_peer_class_state": {"no-peer-row", "unknown-class", "class-mismatch", "undecided"},
	"contact_row_state":          {"undecided", "table-absent", "not-joined-recovered"},
	"reason_state":               {"not-recorded", "conflict", "type-mismatch", "undecided"},              // a reason the view cannot give (Q13, T2c1)
	"duration_state":             {"conflict", "type-mismatch", "undecided", "negative", "no-start-time"}, // the last two: the 4I4 duration states
	"value_state":                {"malformed", "truncated", "cap", "budget"},                             // a t2 root that did not read whole (T5s)
	"address_state":              {"not-user-dialog"},
	"live_key_state":             {"present", "absent", "undecided"},
	"entities_state":             {"conflict", "undecided"}, // plan 4I6b Task 7 (design 6.6, 6.7)
	"reactions_state":            {"conflict", "undecided"},
	"pending_reactions_state":    {"conflict", "undecided"},
	"pending_state":              {"local-not-sent"},
	"mention_peer_state":         {"max", "non-canonical", "unknown-namespace"},
	"mention_peer_class_state":   {"no-peer-row", "unknown-class", "class-mismatch", "undecided", "not-joined-recovered"},
	"image_id_state":             {"malformed", "conflict", "undecided"}, // plan 4I6b Task 8 (design 6.5): a media item's detail
	"largest_state":              {"undecided"},
	"resource_present_state":     {"undecided"},
	"coordinate_state":           {"invalid"},
	"accuracy_m_state":           {"invalid", "conflict", "undecided"},
	"venue_state":                {"class-mismatch", "unknown-class", "ambiguous", "sealed", "conflict", "undecided"},
	"webpage_id_state":           {"malformed", "conflict", "undecided"}, // plan 4I6b Task 9 (design 6.5)
	"content_state":              {"pending", "loaded", "not-in-index"},  // a webpage's form (facts.tsv webpage.content.<ct>), not a state of a value; a t4 trace's: not-in-index (plan 4I6c Task 8)
	"content_state_state":        {"conflict", "undecided"},              // ct absent is undecided: never guessed as pending
	"live_index_state":           {"absent"},                             // plan 4I6c Task 8 (design 6.3.2, ruling C2): a trace is emitted only when absent
	"live_message_state":         {"present", "absent", "undecided"},     // a trace's own t7 key against live t7, never present (4I6b Q7, ruling PL2; checkTrace); a residue version's in live t4
	// plan 4I6d Task 11 (design 6.4.3): a superseded version of the text index
	"live_item_state":      {"present", "absent"},
	"collection_state":     {"match", "mismatch", "absent"},
	"tags_state":           {"unexpected-term"},
	"peer_namespace_state": {"not-in-pinned-seed"},
	"time_state":           {"not-in-index"},
	"read_state": {
		"no-read-state-table", "no-read-state-row", "no-namespace-state", "unknown-kind", "conflict", "undecided",
		"not-joined-recovered",
	}, // plan 4I6b Task 10 (design 6.8, rulings Q6, F8, F12)
	// plan 4I6c Task 10 (design 6.6, rulings T6a, T6b, P7, P8): a poll's media entry and its raw.poll_options rows;
	// every absent key is <key>_state absent (pollAbsentKeys, below)
	"poll_id_state":        {"absent", "malformed", "conflict", "undecided"},
	"kind_state":           {"absent", "element-hash-mismatch", "conflict", "undecided", "no-site", "unknown-value"},
	"results_state":        {"absent", "element-hash-mismatch", "conflict", "undecided", "no-site"},
	"kind_hash_state":      {"match", "unverified-rendering"},
	"results_hash_state":   {"match", "unverified-rendering"},
	"public_state":         {"absent", "unknown-value", "conflict", "undecided"},
	"added_by_state":       {"absent", "conflict", "undecided", "max", "non-canonical", "unknown-namespace"}, // absent, or a peer with no address
	"added_by_class_state": {"no-peer-row", "unknown-class", "class-mismatch", "undecided", "not-joined-recovered"},
	"voters_state":         {"results-absent", "no-results-entry", "ambiguous", "undecided"},
	"voters_count_state":   {"absent", "conflict", "undecided"},
	// plan 4I6c Task 11 (design 6.7, P9): a contact's about text from t18
	"about_state": {
		"no-cached-data-table", "no-cached-data-row", "undecided", "class-mismatch", "unknown-class", "sealed", "absent",
		"conflict", "null", "type-mismatch",
	},
}

// pollAbsentKeys are the poll keys (of the media entry and of an option row) whose state may also be absent (design
// 6.6: an absent key is stated, never the app's default).
var pollAbsentKeys = []string{
	"question", "question_entities_total", "closed", "is_creator", "open_answers", "deadline", "deadline_timeout",
	"options_total", "multiple_answers", "total_voters", "recent_voters_total", "solution", "solution_entities_total",
	"has_unseen_votes", "can_view_stats", "text", "entities_total", "date", "selected", "correct",
}

func init() {
	for _, k := range pollAbsentKeys {
		stateVocabulary[k+"_state"] = []string{"absent", "conflict", "undecided"}
	}
}

// siteLists are the raw lists of site-typed elements (plan 4I6b Task 7, design 6.3, 6.6, 6.7); siteItemVocabulary is
// every value a key of their entries may take where it differs from stateVocabulary.
var (
	siteLists          = []string{"entities", "reactions_results", "reactions_recent", "reactions_top", "pending_reactions", "poll_options"}
	siteItemVocabulary = map[string][]string{
		"state":              {"element-hash-mismatch", "no-site"},
		"element_hash_state": {"match", "unverified-rendering"},
		"value_state":        {"conflict", "undecided"},
		"range_state":        {"invalid"},
	}
)

// fieldStates are the states of a value's field (raw.<field>_state, ruling Q13, T2c1, T5v1).
var fieldStates = []string{"conflict", "too-long", "type-mismatch", "undecided"}

// refStateVocabulary is every state of a raw.media_refs entry (design 6.4, plan 4I6b Task 6): its resolution, the cell
// word of a t6 value that is no BLOB, or the stop word of its entry.
var refStateVocabulary = []string{
	"resolved-direct", "resolved-embedded", "no-media-row", "ambiguous-row", "media-table-absent", "embedding-message-absent",
	"embedded-media-absent", "self-reference", "duplicate-ref", "not-joined-recovered", "undecided",
	"null", "type-mismatch", "unknown-kind", "truncated", "malformed",
}

// checkStates walks the keys of m that end in _state (and every nested object and list) against the vocabulary.
func checkStates(t *testing.T, where string, m map[string]any) {
	t.Helper()
	for k, v := range m {
		switch x := v.(type) {
		case map[string]any:
			checkStates(t, where+"."+k, x)
		case []any:
			for i, e := range x {
				sub, ok := e.(map[string]any)
				if !ok {
					continue
				}
				at := fmt.Sprintf("%s.%s[%d]", where, k, i)
				if slices.Contains(siteLists, k) {
					rest := maps.Clone(sub)
					for key, allowed := range siteItemVocabulary {
						if v, ok := sub[key]; ok {
							if s, _ := v.(string); !slices.Contains(allowed, s) {
								t.Errorf("%s.%s = %v, not in the vocabulary %v", at, key, v, allowed)
							}
							delete(rest, key)
						}
					}
					sub = rest
				}
				if k == "media_refs" {
					// a call's refs are listed and never resolved (media_ref_state not-resolved): no ref state (X82)
					s, has := sub["state"].(string)
					if (has || m["media_ref_state"] != "not-resolved") && !slices.Contains(refStateVocabulary, s) {
						t.Errorf("%s.state = %v, not in the vocabulary %v", at, sub["state"], refStateVocabulary)
					}
					checkRefPeerKeys(t, at, sub)
					rest := maps.Clone(sub)
					delete(rest, "state")
					sub = rest
				}
				checkStates(t, at, sub)
			}
		}
		if k != "state" && !strings.HasSuffix(k, "_state") {
			continue
		}
		s, _ := v.(string)
		allowed, listed := stateVocabulary[k]
		if !listed {
			allowed = fieldStates
		}
		if !slices.Contains(allowed, s) {
			t.Errorf("%s.%s = %v, not in the vocabulary %v", where, k, v, allowed)
		}
	}
}

// checkRefPeerKeys pins the embedding peer keys of a media ref (ruling Q13, plan 4I6c Task 2): embedding_peer is an
// address string only; a peer with no address is embedding_peer_packed, never beside embedding_peer, and only it
// carries embedding_peer_state or embedding_peer_namespace_label.
func checkRefPeerKeys(t *testing.T, at string, ref map[string]any) {
	t.Helper()
	p, hasAddr := ref["embedding_peer"]
	if _, s := p.(string); hasAddr && !s {
		t.Errorf("%s.embedding_peer = %v (%T), want an address string", at, p, p)
	}
	_, packed := ref["embedding_peer_packed"]
	if packed && hasAddr {
		t.Errorf("%s: embedding_peer_packed beside embedding_peer %v", at, p)
	}
	for _, k := range []string{"embedding_peer_state", "embedding_peer_namespace_label"} {
		if _, ok := ref[k]; ok && !packed {
			t.Errorf("%s: %s without embedding_peer_packed", at, k)
		}
	}
}

// TestTelegramIOSStateVocabularyIsPinned (plan "State vocabularies", extended in Tasks 8-10 and plan 4I6b Tasks 6-9;
// plan 4I6c Task 10: the poll keys, and raw.poll_options rows in the site-array row form, element_hash_state or state
// and hash, ruling T6e):
// every raw.*_state value (and every item state, and every media ref state) of every record of every tgios variant
// Parse maps, and of every typed record of tgios-deleted, tgios-securedelete and (plan 4I6c Task 8) tgios-indextrace,
// lies in the vocabulary; a media ref's embedding peer keys are an address or embedding_peer_packed with its state
// (checkRefPeerKeys, plan 4I6c ruling Q13); a message-index trace states exactly the trace vocabulary of plan 4I6c
// (checkTrace) and no live record states a trace label.
func TestTelegramIOSStateVocabularyIsPinned(t *testing.T) {
	n := 0
	for _, v := range []string{"tgios-main", "tgios-hostile", "tgios-deleted", "tgios-securedelete"} {
		for _, r := range runVariant(t, v).Records {
			checkStates(t, v+" "+r.Locator, rawOf(r))
			for _, k := range traceKeys {
				if _, ok := rawOf(r)[k]; ok {
					t.Errorf("%s %s: a live record states raw.%s", v, r.Locator, k)
				}
			}
			n++
		}
	}
	// and every typed record of the typed pass (plan Task 10: live_key_state, the not-joined-recovered states; plan 4I6b
	// Task 6: tgios-securedelete's recovered refs)
	typed, traces := 0, 0
	for _, v := range []string{"tgios-deleted", "tgios-securedelete", "tgios-indextrace", "tgios-fts-wal"} {
		e := typedRun(t, v)
		for i, r := range e.recs {
			at := "typed " + v + " " + e.facts[i].Locator
			checkStates(t, at, rawOf(r))
			typed++
			if e.facts[i].Table == "t4" {
				checkTrace(t, at, r)
				traces++
			}
		}
	}
	// and every record of the residue run (plan 4I6d Task 11)
	residue := 0
	for _, v := range residueVariants {
		e := residueRun(t, variantFiles(t, v, true))
		for i, r := range e.recs {
			checkStates(t, "residue "+v+" "+e.facts[i].Locator, rawOf(r))
			residue++
		}
	}
	if n == 0 || typed == 0 || traces == 0 || residue == 0 {
		t.Fatalf("%d live, %d typed, %d trace and %d residue records checked", n, typed, traces, residue)
	}
}

// traceKeys are the raw keys only a message-index trace states (plan 4I6c "State vocabularies").
var traceKeys = []string{"trace", "live_index_state", "live_message_state", "supersession", "supersession_basis", "tail_len"}

// checkTrace pins the trace vocabulary of plan 4I6c (design 6.3.3, rulings C1, C2): raw.trace message-index,
// content_state not-in-index, live_index_state absent, live_message_state absent or undecided, supersession not-excluded
// with supersession_basis id-change-unjoinable, flags an int and tail_len an int above 0 when stated; direction in or
// out; kind and status unknown; no body.
func checkTrace(t *testing.T, at string, r records.Record) {
	t.Helper()
	raw := rawOf(r)
	for k, want := range map[string]string{
		"trace": "message-index", "content_state": "not-in-index", "live_index_state": "absent",
		"supersession": "not-excluded", "supersession_basis": "id-change-unjoinable",
	} {
		if raw[k] != want {
			t.Errorf("%s: raw.%s = %v, want %q", at, k, raw[k], want)
		}
	}
	if s := raw["live_message_state"]; s != "absent" && s != "undecided" {
		t.Errorf("%s: raw.live_message_state = %v", at, s)
	}
	if _, ok := asInt(raw["flags"]); !ok {
		t.Errorf("%s: raw.flags = %v (%T), want an int", at, raw["flags"], raw["flags"])
	}
	if v, has := raw["tail_len"]; has {
		if n, ok := asInt(v); !ok || n <= 0 {
			t.Errorf("%s: raw.tail_len = %v, want an int above 0", at, v)
		}
	}
	if d := r.Payload["direction"]; d != "in" && d != "out" {
		t.Errorf("%s: direction %v", at, d)
	}
	if r.Payload["kind"] != "unknown" || r.Payload["status"] != "unknown" || r.Body != "" {
		t.Errorf("%s: kind %v, status %v, body %q", at, r.Payload["kind"], r.Payload["status"], r.Body)
	}
}
