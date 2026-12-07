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

// TestTelegramIOSHostileReachesEveryEmittedState (plan 4I6b final review I1, ruling FR1): the hostile rows the oracle
// compares reach the states no other fixture reaches. X58m names one t6 row (X58) and one key with no row:
// media_ref_state partial. X59's image MediaId is 11 bytes: image_id_state malformed with no id. X60's map acc is NaN:
// accuracy_m_state invalid with the stored bytes as hex and no double. X61's venue is a TelegramMediaFile:
// venue_state class-mismatch with no venue key. X62 and X63 hold two differing ReactionsMessageAttribute and
// PendingReactionsMessageAttribute copies: reactions_state and pending_reactions_state conflict with no list. X64's
// reaction writes cord twice with two values: chosen_order_state conflict with no chosen_order. X65m's ref resolves to
// a Reference whose index peer is non-canonical: embedding_peer_packed (no embedding_peer: an address only, plan 4I6c
// ruling Q13) with embedding_peer_state non-canonical.
// X66m's Reference names a namespace-2 peer with no t2 row: embedding_peer channel: with embedding_peer_class_state
// no-peer-row. X67's entity without _rawValue is type_state undecided; X68's entities key beside a copy of another
// type is entities_value_flags mixed-type-key; X69's venue of a class the table does not name is venue_state
// unknown-class; X70m's t6 Direct medium of such a class is item_state unknown-class; X71m's References name a .max
// peer and a peer of a namespace facts.tsv does not name (embedding_peer_state max, unknown-namespace); X73's three
// attributes that do not read are reactions_state, pending_reactions_state and entities_state undecided; X74's
// differing copies are image_id_state, accuracy_m_state and venue_state conflict; X79m's References name namespace-2
// peers whose t2 rows are a TelegramUser, a class the table does not name and a TelegramChannel whose read stops
// (embedding_peer_class_state class-mismatch, unknown-class, undecided); X82, a phone call, lists its ref with
// media_ref_state not-resolved and no ref state. X83m names a t6 row whose value is NULL: the ref's state null.
// X67's TextMentions also name a .max peer, a peer of an unnamed namespace and X76-X78's peers (mention_peer_state max,
// unknown-namespace; mention_peer_class_state class-mismatch, unknown-class, undecided). X84m names t6 Direct media
// that do not read: item_state sealed, malformed, cap and truncated. X88m names a Direct entry of negative length:
// the ref's state malformed. Plan 4I6c Task 10 (design 6.6, P7): X50's 65 options are options_total 65 with
// options_truncated and 64 rows; X110's kn of another class's hash is kind_state element-hash-mismatch with no kind;
// X111's _v 7 is kind_state unknown-value with kind_value 7; X112's 65 recent voters are recent_voters_total 65 with
// recent_voters_truncated and 64 rows; X114's kn an Int32 is kind_state absent with value_flags mixed-type-key; X115's
// pb 5 is public_state unknown-value with public_value 5; X116's rs of another class's hash is results_state
// element-hash-mismatch with no results key and no option voters_state (P7: results_state covers them); X118's 4-byte
// i is poll_id_state malformed with no id; X119's kn written twice, differing, is kind_state conflict.
func TestTelegramIOSHostileReachesEveryEmittedState(t *testing.T) {
	res := runVariant(t, "tgios-hostile")
	x58 := rawOf(byID(t, res, 58))
	if got := refStates(t, byID(t, res, 58)); len(got) != 2 || got[0] != "resolved-direct" || got[1] != "no-media-row" || x58["media_ref_state"] != "partial" {
		t.Errorf("X58m: refs %v, media_ref_state %v; want resolved-direct, no-media-row and partial", got, x58["media_ref_state"])
	}
	x59 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 59)), "media"), "X59")
	wantDetail(t, "X59", x59, map[string]any{"image_id_state": "malformed", "image_id": nil, "image_id_namespace": nil})
	x60 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 60)), "media"), "X60")
	wantDetail(t, "X60", x60, map[string]any{"accuracy_m_state": "invalid", "accuracy_m": nil, "latitude": 1.5})
	if h, _ := x60["accuracy_m_hex"].(string); len(h) != 16 {
		t.Errorf("X60: accuracy_m_hex %v, want the 8 stored bytes", x60["accuracy_m_hex"])
	}
	x61 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 61)), "media"), "X61")
	wantDetail(t, "X61", x61, map[string]any{"venue_state": "class-mismatch", "venue_title": nil, "venue_id": nil})
	x62 := rawOf(byID(t, res, 62))
	if x62["reactions_state"] != "conflict" || x62["reactions_results"] != nil {
		t.Errorf("X62: reactions_state %v, results %v; want conflict and no list", x62["reactions_state"], x62["reactions_results"])
	}
	x63 := rawOf(byID(t, res, 63))
	if x63["pending_reactions_state"] != "conflict" || x63["pending_reactions"] != nil || x63["pending_state"] != nil {
		t.Errorf("X63: pending_reactions_state %v, list %v, pending_state %v; want conflict and nothing else",
			x63["pending_reactions_state"], x63["pending_reactions"], x63["pending_state"])
	}
	x64 := itemsOf(t, rawOf(byID(t, res, 64)), "reactions_results")
	if len(x64) != 1 || x64[0]["chosen_order_state"] != "conflict" || x64[0]["chosen_order"] != nil {
		t.Errorf("X64: results %v, want one with chosen_order_state conflict and no chosen_order", x64)
	}
	x65 := refsOf(t, byID(t, res, 65))
	if len(x65) != 1 || x65[0]["embedding_peer_state"] != "non-canonical" || x65[0]["state"] != "embedding-message-absent" {
		t.Errorf("X65m: refs %v, want one embedding-message-absent with embedding_peer_state non-canonical", x65)
	} else if p, ok := x65[0]["embedding_peer_packed"].(int64); !ok || p != 7<<32 || x65[0]["embedding_peer"] != nil {
		// ruling Q13 (plan 4I6c Task 2): embedding_peer is an address only; X65's index peer (7 << 32) has none
		t.Errorf("X65m: embedding_peer %v, embedding_peer_packed %v (%T); want no embedding_peer and the packed id %d as int64",
			x65[0]["embedding_peer"], x65[0]["embedding_peer_packed"], x65[0]["embedding_peer_packed"], int64(7<<32))
	}
	x66 := refsOf(t, byID(t, res, 66))
	if len(x66) != 1 || x66[0]["embedding_peer"] != "channel:3000066" || x66[0]["embedding_peer_class_state"] != "no-peer-row" {
		t.Errorf("X66m: refs %v, want embedding_peer channel:3000066 with embedding_peer_class_state no-peer-row", x66)
	}
	// plan 4I6c Task 5 (ruling T2a): X89 is a Reference whose index peer is a canonical secret chat (namespace 3), a
	// namespace with no address form: embedding_peer_packed with the label facts.tsv namespace.peer.3 gives
	x89 := refsOf(t, byID(t, res, 89))
	if len(x89) != 1 || x89[0]["embedding_peer_namespace_label"] != "secret-chat" || x89[0]["embedding_peer"] != nil ||
		x89[0]["embedding_peer_state"] != nil || x89[0]["state"] != "embedding-message-absent" {
		t.Errorf("X89m: refs %v, want one embedding-message-absent with embedding_peer_namespace_label secret-chat", x89)
	} else if p, ok := x89[0]["embedding_peer_packed"].(int64); !ok || p != 3<<32|4000089 {
		t.Errorf("X89m: embedding_peer_packed %v (%T), want the secret chat's packed id", x89[0]["embedding_peer_packed"], x89[0]["embedding_peer_packed"])
	}
	x67 := itemsOf(t, rawOf(byID(t, res, 67)), "entities")
	if len(x67) != 8 || x67[0]["type_state"] != "undecided" || x67[0]["type"] != nil {
		t.Fatalf("X67: entities %v, want 8, the first type_state undecided with no type", x67)
	}
	for i, w := range map[int][2]string{
		1: {"mention_peer_state", "non-canonical"}, 2: {"mention_peer_class_state", "no-peer-row"}, 3: {"mention_peer_state", "max"},
		4: {"mention_peer_state", "unknown-namespace"}, 5: {"mention_peer_class_state", "class-mismatch"},
		6: {"mention_peer_class_state", "unknown-class"}, 7: {"mention_peer_class_state", "undecided"},
	} {
		if x67[i][w[0]] != w[1] {
			t.Errorf("X67 entity %d: %s %v, want %s", i, w[0], x67[i][w[0]], w[1])
		}
	}
	if x68 := rawOf(byID(t, res, 68)); x68["entities_value_flags"] != "mixed-type-key" || len(itemsOf(t, x68, "entities")) != 1 {
		t.Errorf("X68: entities_value_flags %v, want mixed-type-key beside the list", x68["entities_value_flags"])
	}
	x69 := mediaItem(t, itemsOf(t, rawOf(byID(t, res, 69)), "media"), "X69")
	wantDetail(t, "X69", x69, map[string]any{"venue_state": "unknown-class", "venue_title": nil})
	if x70 := refsOf(t, byID(t, res, 70)); len(x70) != 1 || x70[0]["state"] != "resolved-direct" || x70[0]["item_state"] != "unknown-class" {
		t.Errorf("X70m: refs %v, want one resolved-direct with item_state unknown-class", x70)
	}
	x71 := refsOf(t, byID(t, res, 71))
	if len(x71) != 2 || x71[0]["embedding_peer_state"] != "max" || x71[1]["embedding_peer_state"] != "unknown-namespace" {
		t.Errorf("X71m: refs %v, want embedding_peer_state max and unknown-namespace", x71)
	}
	x73 := rawOf(byID(t, res, 73))
	for _, k := range []string{"reactions_state", "pending_reactions_state", "entities_state"} {
		if x73[k] != "undecided" {
			t.Errorf("X73: %s %v, want undecided", k, x73[k])
		}
	}
	x74 := itemsOf(t, rawOf(byID(t, res, 74)), "media")
	if len(x74) != 2 || x74[0]["image_id_state"] != "conflict" || x74[1]["accuracy_m_state"] != "conflict" || x74[1]["venue_state"] != "conflict" {
		t.Errorf("X74: media %v, want image_id_state, accuracy_m_state and venue_state conflict", x74)
	}
	x79 := refsOf(t, byID(t, res, 79))
	want79 := []string{"class-mismatch", "unknown-class", "undecided"}
	if len(x79) != len(want79) {
		t.Fatalf("X79m: refs %v", x79)
	}
	for i, w := range want79 {
		if x79[i]["embedding_peer_class_state"] != w || x79[i]["embedding_peer"] == nil {
			t.Errorf("X79m ref %d: %v, want a channel: address with embedding_peer_class_state %s", i, x79[i], w)
		}
	}
	x82 := byID(t, res, 82)
	if refs := refsOf(t, x82); rawOf(x82)["media_ref_state"] != "not-resolved" || len(refs) != 1 || refs[0]["state"] != nil {
		t.Errorf("X82 (a call): media_ref_state %v, refs %v; want not-resolved with no ref state", rawOf(x82)["media_ref_state"], refs)
	}
	if got := refStates(t, byID(t, res, 83)); len(got) != 1 || got[0] != "null" {
		t.Errorf("X83m: refs %v, want one null (a NULL t6 value)", got)
	}
	x84 := refsOf(t, byID(t, res, 84))
	want84 := []string{"sealed", "malformed", "cap", "truncated"}
	if len(x84) != len(want84) {
		t.Fatalf("X84m: refs %v", x84)
	}
	for i, w := range want84 {
		if x84[i]["item_state"] != w || x84[i]["mime"] != nil {
			t.Errorf("X84m ref %d: %v, want item_state %s and nothing of its detail", i, x84[i], w)
		}
	}
	if got := refStates(t, byID(t, res, 88)); len(got) != 1 || got[0] != "malformed" {
		t.Errorf("X88m: refs %v, want one malformed (a Direct entry of negative length)", got)
	}
	poll := func(id int64) map[string]any { return mediaItem(t, itemsOf(t, rawOf(byID(t, res, id)), "media"), "X") }
	wantDetail(t, "X50", poll(50), map[string]any{"options_total": int64(65), "options_truncated": true})
	if n := len(itemsOf(t, rawOf(byID(t, res, 50)), "poll_options")); n != 64 {
		t.Errorf("X50: %d option rows, want 64", n)
	}
	wantDetail(t, "X110", poll(90), map[string]any{"kind_state": "element-hash-mismatch", "kind": nil, "kind_hash_state": nil, "multiple_answers": nil})
	wantDetail(t, "X111", poll(91), map[string]any{"kind_state": "unknown-value", "kind_value": int64(7), "kind": nil})
	wantDetail(t, "X112", poll(92), map[string]any{"recent_voters_total": int64(65), "recent_voters_truncated": true})
	if n := len(itemsOf(t, rawOf(byID(t, res, 92)), "poll_recent_voters")); n != 64 {
		t.Errorf("X112: %d recent voter rows, want 64", n)
	}
	wantDetail(t, "X114", poll(94), map[string]any{"kind_state": "absent", "value_flags": "mixed-type-key", "kind": nil})
	wantDetail(t, "X115", poll(95), map[string]any{"public_state": "unknown-value", "public_value": int64(5), "public": nil})
	wantDetail(t, "X116", poll(96), map[string]any{"results_state": "element-hash-mismatch", "total_voters": nil, "results_hash_state": nil})
	for i, o := range itemsOf(t, rawOf(byID(t, res, 96)), "poll_options") {
		if o["voters_state"] != nil || o["voters"] != nil {
			t.Errorf("X116 option %d: %v, want no voter key (results_state covers it, P7)", i, o)
		}
	}
	wantDetail(t, "X118", poll(98), map[string]any{"poll_id_state": "malformed", "poll_id": nil, "poll_id_namespace": nil})
	wantDetail(t, "X119", poll(99), map[string]any{"kind_state": "conflict", "kind": nil})
}
