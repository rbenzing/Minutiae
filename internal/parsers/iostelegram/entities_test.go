package iostelegram_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

// entityKeys are every key an entity entry may hold (design 6.6): none is a piece of the message text.
var entityKeys = []string{
	"index", "element_hash_state", "state", "hash", "type", "type_state", "start", "start_state", "end", "end_state",
	"range_state", "url", "url_state", "url_len", "url_sha256", "mention", "mention_state", "mention_packed",
	"mention_peer_state", "mention_peer_namespace_label", "mention_peer_class_state", "language", "language_state",
	"custom_emoji_id", "custom_emoji_id_state", "date", "date_unit", "date_state", "collapsed", "collapsed_state",
	"value_flags", "text_flags",
}

// TestTelegramIOSEntities (design 4.8, 6.6, rulings Q11, Q16, F4): M50 holds one entity of every type facts.tsv names
// and one it names not: each is labelled from facts.tsv (entity.type.<n>, else unknown:<n>), start and end are the
// stored integers with raw.entities_offset_unit the facts' entity.offset_unit, the TextUrl url is uncut, the
// TextMention peer is an address, Pre keeps its language, CustomEmoji its id in decimal, FormattedDate its date as
// stored with date_unit from facts.tsv (never a record time), BlockQuote its collapsed flag; no entity entry holds a
// key outside the entity vocabulary, so no piece of the text is ever derived. M51's two differing lists are
// entities_state conflict with no list; X48's 257 entities are listed to 256 with entities_total 257 and
// entities_truncated; X51's negative and reversed ranges are range_state invalid with their values kept.
func TestTelegramIOSEntities(t *testing.T) {
	res := runVariant(t, "tgios-main")
	r50 := byBodyPrefix(t, res, "Every entity type")
	m50 := rawOf(r50)
	ents := itemsOf(t, m50, "entities")
	var kinds []int
	for k := 1; k <= 20; k++ {
		kinds = append(kinds, k)
	}
	kinds = append(kinds, 2147483647, 99)
	if len(ents) != len(kinds) {
		t.Fatalf("M50: %d entities, want %d", len(ents), len(kinds))
	}
	by := map[string]map[string]any{}
	for i, k := range kinds {
		want := factRows(t, "entity.type."+strconv.Itoa(k))["24638bc"]
		if want == "" {
			want = "unknown:" + strconv.Itoa(k)
		}
		e := ents[i]
		if e["type"] != want {
			t.Errorf("M50 entity %d: type %v, want %q", i, e["type"], want)
		}
		start, _ := asInt(e["start"])
		end, _ := asInt(e["end"])
		if start != int64(3*i) || end != int64(3*i+2) || e["range_state"] != nil {
			t.Errorf("M50 entity %d: start %v end %v range_state %v, want %d %d as stored", i, e["start"], e["end"], e["range_state"], 3*i, 3*i+2)
		}
		for key := range e {
			if !slices.Contains(entityKeys, key) {
				t.Errorf("M50 entity %d holds %q, outside the entity vocabulary", i, key)
			}
		}
		by[want] = e
	}
	if ents[len(ents)-1]["type"] != "unknown:99" {
		t.Errorf("M50: the last type %v, want unknown:99", ents[len(ents)-1]["type"])
	}
	if total, _ := asInt(m50["entities_total"]); total != 22 || m50["entities_truncated"] != nil {
		t.Errorf("M50: entities_total %v, truncated %v", m50["entities_total"], m50["entities_truncated"])
	}
	if u := factRows(t, "entity.offset_unit")["24638bc"]; u == "" || m50["entities_offset_unit"] != u {
		t.Errorf("M50: entities_offset_unit %v, facts.tsv %q", m50["entities_offset_unit"], u)
	}
	date, _ := asInt(by["formatted-date"]["date"])
	for what, ok := range map[string]bool{
		"url":             by["text-url"]["url"] == "fixture.invalid/link",
		"mention":         by["text-mention"]["mention"] == "user:1000002",
		"language":        by["pre"]["language"] == "go",
		"custom_emoji_id": by["custom-emoji"]["custom_emoji_id"] == "5000000002",
		"date":            date == 1700000007 && by["formatted-date"]["date_unit"] == factRows(t, "unit.entity_date")["24638bc"],
		"collapsed":       by["block-quote"]["collapsed"] == true,
	} {
		if !ok {
			t.Errorf("M50: %s not as stored: %v", what, ents)
		}
	}
	if len(r50.Times) != 0 {
		t.Errorf("M50: Times %v, want none (an entity date is never a record time)", r50.Times)
	}

	m51 := rawOf(byBody(t, res.Records, "Two entity lists"))
	if m51["entities_state"] != "conflict" || m51["entities"] != nil || m51["entities_total"] != nil {
		t.Errorf("M51: entities_state %v, entities %v, total %v, want conflict and no list", m51["entities_state"], m51["entities"], m51["entities_total"])
	}

	host := runVariant(t, "tgios-hostile")
	x48 := rawOf(byID(t, host, 48))
	if total, _ := asInt(x48["entities_total"]); total != 257 || len(itemsOf(t, x48, "entities")) != 256 || x48["entities_truncated"] != true {
		t.Errorf("X48: entities_total %v, %d listed, truncated %v", x48["entities_total"], len(itemsOf(t, x48, "entities")), x48["entities_truncated"])
	}
	x51 := itemsOf(t, rawOf(byID(t, host, 51)), "entities")
	if len(x51) != 2 {
		t.Fatalf("X51: entities %v", x51)
	}
	for i, want := range [][2]int64{{-1, 2}, {5, 3}} {
		s, _ := asInt(x51[i]["start"])
		e, _ := asInt(x51[i]["end"])
		if x51[i]["range_state"] != "invalid" || s != want[0] || e != want[1] {
			t.Errorf("X51 entity %d: range_state %v, start %v, end %v, want invalid with %v kept", i, x51[i]["range_state"], x51[i]["start"], x51[i]["end"], want)
		}
	}
}

// TestTelegramIOSEntityLabelsMatchTheFacts (design 4.8, ruling F2): every MessageTextEntity type facts.tsv names at the
// pin is labelled with its value, and one it names not has no label.
func TestTelegramIOSEntityLabelsMatchTheFacts(t *testing.T) {
	named := 0
	for _, n := range []int32{-1, 0, 1, 2, 9, 10, 11, 14, 18, 19, 20, 21, 99, 2147483646, 2147483647} {
		want := factRows(t, "entity.type."+strconv.Itoa(int(n)))["24638bc"]
		if got := iostelegram.EntityTypeLabel(n); got != want {
			t.Errorf("entity.type.%d: label %q, facts.tsv %q", n, got, want)
		} else if want != "" {
			named++
		}
	}
	for n := int32(1); n <= 20; n++ {
		if iostelegram.EntityTypeLabel(n) == "" {
			t.Errorf("entity.type.%d has no label", n)
		}
	}
	if named != 10 {
		t.Errorf("%d labels named, want 10", named)
	}
}

// TestTelegramIOSMentionInTheTypedPassIsNotJoined (plan 4I6b final review I1, ruling FR1): the typed pass joins nothing,
// so a TextMention of a namespace-2 peer there is a channel: address with mention_peer_class_state
// not-joined-recovered, never a class guessed. No recovered fixture message holds a TextMention; SiteRawOf maps through
// the typed pass's joins. (Mutation: joins.info answering no-peer-row without an env fails it.)
func TestTelegramIOSMentionInTheTypedPassIsNotJoined(t *testing.T) {
	peer := int64(2)<<32 | 3000001
	attr := pbRoot(pbObj("TextEntitiesMessageAttribute", pbArray("entities",
		pbObj("MessageTextEntity", pbI32("start", 0), pbI32("end", 1), pbI32("_rawValue", 11), pbI64("peerId", peer)))))
	ents := itemsOf(t, iostelegram.SiteRawOf([][]byte{attr}, false), "entities")
	if len(ents) != 1 || ents[0]["mention"] != "channel:3000001" || ents[0]["mention_peer_class_state"] != "not-joined-recovered" {
		t.Errorf("entities %v, want channel:3000001 with mention_peer_class_state not-joined-recovered", ents)
	}
}
