package iostelegram_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

// TestTelegramIOSReactions (design 4.8, 6.7, rulings Q16, T2d, F4, PL1): M53's results are emoji, custom and paid
// values with their counts and the chosen order; its recent reactions name each peer as an address, with large,
// unseen, mine and the time as stored with time_unit from facts.tsv (never a record time); its top sender likewise;
// can_view_list and is_tags as stored; its pending reaction is listed under pending_reactions with pending_state
// local-not-sent, its value not mapped (T2d) and never merged into the results. No reaction peer becomes a
// participant. M54's result with no value key is value_state undecided; M55's result keeps its count past a copy of
// another type (mixed-type-key) and its value is conflict (a Nil copy beside a value, nil-and-value). X49's 65 results
// are listed to 64 with reactions_results_total and reactions_results_truncated. Two attributes that differ are
// reactions_state conflict with no list; two equal ones give the one list.
func TestTelegramIOSReactions(t *testing.T) {
	res := runVariant(t, "tgios-main")
	r53 := byBody(t, res.Records, "Reactions")
	m53 := rawOf(r53)
	results := itemsOf(t, m53, "reactions_results")
	type result struct {
		value      any
		count      int64
		chosen     int64
		haveChosen bool
	}
	var got []result
	for _, e := range results {
		c, _ := asInt(e["count"])
		o, ok := asInt(e["chosen_order"])
		got = append(got, result{e["value"], c, o, ok})
	}
	want := []result{{"emoji:\U0001f44d", 3, 0, true}, {"custom:5000000001", 1, 0, false}, {"paid", 2, 0, false}}
	if !slices.Equal(got, want) {
		t.Errorf("M53 results %v, want %v", got, want)
	}
	unit := factRows(t, "unit.reaction_time")["24638bc"]
	recent := itemsOf(t, m53, "reactions_recent")
	if total, _ := asInt(m53["reactions_recent_total"]); len(recent) != 2 || total != 2 {
		t.Fatalf("M53 recent %v, total %v", recent, m53["reactions_recent_total"])
	}
	for i, w := range []struct {
		value, peer         string
		large, unseen, mine bool
		time                int64
	}{{"emoji:\U0001f44d", "user:1000002", false, false, false, 1700000050}, {"custom:5000000001", "user:1000001", true, true, true, 1700000051}} {
		e := recent[i]
		tm, _ := asInt(e["time"])
		if e["value"] != w.value || e["peer"] != w.peer || e["large"] != w.large || e["unseen"] != w.unseen || e["mine"] != w.mine || tm != w.time || e["time_unit"] != unit {
			t.Errorf("M53 recent %d: %v, want %+v with time_unit %q", i, e, w, unit)
		}
	}
	top := itemsOf(t, m53, "reactions_top")
	if len(top) != 1 {
		t.Fatalf("M53 top %v", top)
	}
	if c, _ := asInt(top[0]["count"]); top[0]["peer"] != "user:1000003" || c != 2 || top[0]["top"] != true || top[0]["mine"] != false || top[0]["anonymous"] != false {
		t.Errorf("M53 top %v", top[0])
	}
	if m53["reactions_can_view_list"] != true || m53["reactions_is_tags"] != false {
		t.Errorf("M53: can_view_list %v, is_tags %v", m53["reactions_can_view_list"], m53["reactions_is_tags"])
	}
	pending := itemsOf(t, m53, "pending_reactions")
	if total, _ := asInt(m53["pending_reactions_total"]); len(pending) != 1 || total != 1 || m53["pending_state"] != "local-not-sent" {
		t.Errorf("M53: pending %v, total %v, pending_state %v", pending, m53["pending_reactions_total"], m53["pending_state"])
	}
	if len(pending) == 1 {
		if keys := slices.Sorted(maps.Keys(pending[0])); !slices.Equal(keys, []string{"element_hash_state", "index"}) {
			t.Errorf("M53 pending reaction keys %v: its value is not mapped (ruling T2d)", keys)
		}
	}
	if len(r53.Times) != 0 {
		t.Errorf("M53: Times %v, want none (a reaction time is never a record time)", r53.Times)
	}
	parts, _ := r53.Payload["participants"].([]any)
	for _, p := range parts {
		if a, _ := p.(map[string]any)["address"].(string); a != "user:1000002" {
			t.Errorf("M53: participant %v: a reaction peer became a participant", p)
		}
	}

	m54 := itemsOf(t, rawOf(byBody(t, res.Records, "A reaction with no value")), "reactions_results")
	if len(m54) != 1 || m54[0]["value_state"] != "undecided" || m54[0]["value"] != nil {
		t.Errorf("M54 results %v, want one with value_state undecided", m54)
	}
	m55 := itemsOf(t, rawOf(byBody(t, res.Records, "Mixed-type and nil copies")), "reactions_results")
	if len(m55) != 1 {
		t.Fatalf("M55 results %v", m55)
	}
	if c, _ := asInt(m55[0]["count"]); c != 5 || m55[0]["value_state"] != "conflict" || m55[0]["value"] != nil || m55[0]["value_flags"] != "mixed-type-key,nil-and-value" {
		t.Errorf("M55 result %v, want count 5, value_state conflict, value_flags mixed-type-key,nil-and-value", m55[0])
	}

	x49 := rawOf(byID(t, runVariant(t, "tgios-hostile"), 49))
	if total, _ := asInt(x49["reactions_results_total"]); total != 65 || len(itemsOf(t, x49, "reactions_results")) != 64 || x49["reactions_results_truncated"] != true {
		t.Errorf("X49: total %v, %d listed, truncated %v", x49["reactions_results_total"], len(itemsOf(t, x49, "reactions_results")), x49["reactions_results_truncated"])
	}

	attr := func(c int) []byte {
		return pbRoot(pbObj("ReactionsMessageAttribute", pbBool("vl", true), pbBool("tg", false),
			pbArray("r", pbObj("MessageReaction", pbI64("cfid", 7), pbI32("c", c)))))
	}
	same := iostelegram.SiteRawOf([][]byte{attr(1), attr(1)}, false)
	if same["reactions_state"] != nil || len(itemsOf(t, same, "reactions_results")) != 1 {
		t.Errorf("two equal attributes: %v", same)
	}
	differ := iostelegram.SiteRawOf([][]byte{attr(1), attr(2)}, false)
	if differ["reactions_state"] != "conflict" || differ["reactions_results"] != nil || differ["reactions_can_view_list"] != nil {
		t.Errorf("two differing attributes: %v, want reactions_state conflict and nothing else", differ)
	}
}
