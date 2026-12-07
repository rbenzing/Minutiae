package iostelegram_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// byBodyPrefix is the one t7 record of res whose Body starts with prefix.
func byBodyPrefix(t *testing.T, res parsertest.Result, prefix string) records.Record {
	t.Helper()
	var out []records.Record
	for _, r := range res.Records {
		if strings.HasPrefix(r.Body, prefix) {
			out = append(out, r)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d records whose Body starts with %q", len(out), prefix)
	}
	return out[0]
}

// pbBool is a Bool field.
func pbBool(key string, b bool) []byte {
	v := byte(0)
	if b {
		v = 1
	}
	return pbField(key, postbox.TBool, []byte{v})
}

// TestTelegramIOSSiteTypedElements (design 4.7, 6.3, rulings Q4, T2c): an element of a site-typed array is read as the
// class of its container's pinned site: M50's entities and M53's results are match; the nested-unverified elements
// (M53's recent and top peers, its pending reaction) are mapped with element_hash_state unverified-rendering; M52's
// second element stores another class's hash and is element-hash-mismatch with only its index, state and hash, none
// of its keys mapped; an element whose container has no site row is no-site and never mapped or named, whatever hash
// it stores (its own class's included); TelegramMediaWebpage.attr takes its hash from its declared registry row.
func TestTelegramIOSSiteTypedElements(t *testing.T) {
	res := runVariant(t, "tgios-main")
	m50 := rawOf(byBodyPrefix(t, res, "Every entity type"))
	ents := itemsOf(t, m50, "entities")
	if len(ents) != 22 {
		t.Fatalf("M50: %d entities, want 22", len(ents))
	}
	for i, e := range ents {
		if e["element_hash_state"] != "match" || e["state"] != nil {
			t.Errorf("M50 entity %d: element_hash_state %v, state %v, want match", i, e["element_hash_state"], e["state"])
		}
	}
	m53 := rawOf(byBody(t, res.Records, "Reactions"))
	for _, c := range []struct {
		list string
		want string
		n    int
	}{{"reactions_results", "match", 3}, {"reactions_recent", "unverified-rendering", 2}, {"reactions_top", "unverified-rendering", 1}, {"pending_reactions", "unverified-rendering", 1}} {
		got := itemsOf(t, m53, c.list)
		if len(got) != c.n {
			t.Errorf("M53 %s: %d elements, want %d", c.list, len(got), c.n)
		}
		for i, e := range got {
			if e["element_hash_state"] != c.want {
				t.Errorf("M53 %s[%d]: element_hash_state %v, want %s", c.list, i, e["element_hash_state"], c.want)
			}
		}
	}
	if top := itemsOf(t, m53, "reactions_top"); len(top) == 1 && top[0]["peer"] != "user:1000003" {
		t.Errorf("M53: a nested-unverified element is mapped: top peer %v", top[0]["peer"])
	}
	m52 := itemsOf(t, rawOf(byBody(t, res.Records, "Wrong element hash")), "entities")
	if len(m52) != 2 || m52[0]["element_hash_state"] != "match" || m52[0]["type"] != "italic" {
		t.Fatalf("M52: entities %v", m52)
	}
	want := map[string]any{"index": int64(1), "state": "element-hash-mismatch", "hash": fmt.Sprintf("0x%08x", postbox.TypeHash("NotAnEntity"))}
	if !maps.Equal(m52[1], want) {
		t.Errorf("M52 second element %v, want only %v", m52[1], want)
	}

	// the site table: a class by its site only, never by the stored hash
	entity := postbox.TypeHash("MessageTextEntity")
	for _, c := range []struct {
		container, key string
		stored         uint32
		class, state   string
	}{
		{"TextEntitiesMessageAttribute", "entities", entity, "MessageTextEntity", "match"},
		{"TextEntitiesMessageAttribute", "entities", postbox.TypeHash("MessageReaction"), "", "element-hash-mismatch"},
		{"ReactionsMessageAttribute", "rp", 0xdeadbeef, "ReactionsMessageAttribute.RecentPeer", "unverified-rendering"},
		{"TelegramMediaWebpage", "attr", postbox.TypeHash("TelegramMediaWebpageAttribute"), "TelegramMediaWebpageAttribute", "match"},
		{"TextEntitiesMessageAttribute", "e", entity, "", "no-site"},                               // a key no site reads
		{"MessageTextEntity", "entities", entity, "", "no-site"},                                   // a container no site names
		{"TelegramMediaFile", "at", postbox.TypeHash("TelegramMediaFileAttribute"), "", "no-site"}, // a registry-typed array
	} {
		class, state := iostelegram.SiteElement(c.container, c.key, "array", c.stored)
		if class != c.class || state != c.state {
			t.Errorf("%s.%s storing %#08x: %q %q, want %q %q", c.container, c.key, c.stored, class, state, c.class, c.state)
		}
	}

	// with no site row, an element of the class's own hash is no-site: not mapped, not named
	attr := pbRoot(pbObj("TextEntitiesMessageAttribute", pbArray("entities",
		pbObj("MessageTextEntity", pbI32("start", 0), pbI32("end", 3), pbI32("_rawValue", 6)))))
	raw := iostelegram.SiteRawOf([][]byte{attr}, true)
	got := itemsOf(t, raw, "entities")
	if len(got) != 1 || got[0]["state"] != "no-site" || got[0]["type"] != nil || got[0]["start"] != nil || got[0]["element_hash_state"] != nil {
		t.Errorf("no site row: entities %v, want one no-site element with nothing mapped", got)
	}
	if keys := slices.Sorted(maps.Keys(got[0])); !slices.Equal(keys, []string{"hash", "index", "state"}) {
		t.Errorf("no site row: element keys %v", keys)
	}
	if raw := iostelegram.SiteRawOf([][]byte{attr}, false); itemsOf(t, raw, "entities")[0]["type"] != "bold" {
		t.Errorf("with the site row: entities %v, want bold", raw["entities"])
	}
}

// entitiesAttr is a stored TextEntitiesMessageAttribute of n bold entities, the last one's end set to lastEnd.
func entitiesAttr(n, lastEnd int) []byte {
	ents := make([][]byte, n)
	for i := range ents {
		end := 1
		if i == n-1 {
			end = lastEnd
		}
		ents[i] = pbObj("MessageTextEntity", pbI32("start", 0), pbI32("end", end), pbI32("_rawValue", 6))
	}
	return pbRoot(pbObj("TextEntitiesMessageAttribute", pbArray("entities", ents...)))
}

// TestTelegramIOSSiteListCopies (plan 4I6b Task 7 fix round 1, M3, M4; the 4I6 I4 rule): two copies of an attribute
// are compared whole, past the cap of the list: two lists of 258 entities that differ only in the last are
// entities_state conflict, two equal ones list 256 of 258; an attribute that does not decode is entities_state
// undecided; the copies the typed lookup of an array key saw are raw.<list>_value_flags, beside the list (a copy of
// another type, mixed-type-key) or beside its state (a Nil copy and an array, conflict with nil-and-value).
func TestTelegramIOSSiteListCopies(t *testing.T) {
	differ := iostelegram.SiteRawOf([][]byte{entitiesAttr(258, 1), entitiesAttr(258, 2)}, false)
	if differ["entities_state"] != "conflict" || differ["entities"] != nil {
		t.Errorf("copies differing past the cap: entities_state %v, entities_total %v, want conflict and no list", differ["entities_state"], differ["entities_total"])
	}
	same := iostelegram.SiteRawOf([][]byte{entitiesAttr(258, 2), entitiesAttr(258, 2)}, false)
	if total, _ := asInt(same["entities_total"]); same["entities_state"] != nil || total != 258 || len(itemsOf(t, same, "entities")) != 256 || same["entities_truncated"] != true {
		t.Errorf("equal copies: state %v, total %v, %d listed", same["entities_state"], same["entities_total"], len(itemsOf(t, same, "entities")))
	}
	whole := entitiesAttr(2, 1)
	cut := whole[:len(whole)-3] // the stored value ends before its root's declared body
	if raw := iostelegram.SiteRawOf([][]byte{whole, cut}, false); raw["entities_state"] != "undecided" || raw["entities"] != nil {
		t.Errorf("an attribute that does not decode: %v, want entities_state undecided", raw)
	}

	ent := pbObj("MessageTextEntity", pbI32("start", 0), pbI32("end", 1), pbI32("_rawValue", 6))
	mixed := pbRoot(pbObj("TextEntitiesMessageAttribute", pbI32("entities", 1), pbArray("entities", ent)))
	if raw := iostelegram.SiteRawOf([][]byte{mixed}, false); raw["entities_value_flags"] != "mixed-type-key" || len(itemsOf(t, raw, "entities")) != 1 {
		t.Errorf("a copy of another type: %v, want the list with entities_value_flags mixed-type-key", raw)
	}
	nilAndArray := pbRoot(pbObj("TextEntitiesMessageAttribute", pbField("entities", postbox.TNil, nil), pbArray("entities", ent)))
	if raw := iostelegram.SiteRawOf([][]byte{nilAndArray}, false); raw["entities_state"] != "conflict" || raw["entities_value_flags"] != "nil-and-value" {
		t.Errorf("a Nil copy and an array: %v, want entities_state conflict with entities_value_flags nil-and-value", raw)
	}
	reac := pbRoot(pbObj("ReactionsMessageAttribute", pbField("rp", postbox.TNil, nil), pbArray("rp")))
	if raw := iostelegram.SiteRawOf([][]byte{reac}, false); raw["reactions_state"] != "conflict" || raw["reactions_recent_value_flags"] != "nil-and-value" {
		t.Errorf("reactions rp Nil and array: %v, want reactions_state conflict with reactions_recent_value_flags nil-and-value", raw)
	}
}

// TestTelegramIOSFieldSites (plan 4I6c Task 9, design 6.5): a field read at a field site is typed by its site, never by
// its stored hash alone: the hash of the site's class is <name>_hash_state match with the object; another hash is
// <name>_state element-hash-mismatch with nothing; an absent key, or a copy of another type (flagged mixed-type-key)
// is <name>_state absent; copies that differ are conflict; a (container, key) with no field row is no-site (a Go-only
// state: the oracle reaches it only in its self-test), and so is an object read in the form its site is not (ruling
// T9a: a field at an array site, an array element at a field site).
func TestTelegramIOSFieldSites(t *testing.T) {
	kn := func(hashClass string, fields ...[]byte) []byte {
		obj := pbObj(hashClass, pbI32("k", 1))
		return pbRoot(pbObj("TelegramMediaPoll", append(fields, pbField("kn", postbox.TObject, obj))...))
	}
	read := func(root []byte, container, key string, noSites bool) (map[string]any, bool, uint32) {
		return iostelegram.FieldSiteOf(root, container, key, "kind", noSites)
	}
	out, ok, h := read(kn("TelegramMediaPollKind"), "TelegramMediaPoll", "kn", false)
	if !ok || out["kind_hash_state"] != "match" || out["kind_state"] != nil || h != postbox.TypeHash("TelegramMediaPollKind") {
		t.Errorf("the site class: %v ok %v hash %#x, want kind_hash_state match and the object", out, ok, h)
	}
	if out, ok, _ := read(kn("NotAPollKind"), "TelegramMediaPoll", "kn", false); ok || out["kind_state"] != "element-hash-mismatch" || out["kind_hash_state"] != nil {
		t.Errorf("another hash: %v ok %v, want kind_state element-hash-mismatch and no object", out, ok)
	}
	absent := pbRoot(pbObj("TelegramMediaPoll", pbI32("x", 1)))
	if out, ok, _ := read(absent, "TelegramMediaPoll", "kn", false); ok || out["kind_state"] != "absent" {
		t.Errorf("an absent key: %v ok %v, want kind_state absent", out, ok)
	}
	mixed := pbRoot(pbObj("TelegramMediaPoll", pbI32("kn", 1)))
	if out, ok, _ := read(mixed, "TelegramMediaPoll", "kn", false); ok || out["kind_state"] != "absent" || out["value_flags"] != "mixed-type-key" {
		t.Errorf("an Int32 at kn: %v ok %v, want kind_state absent with value_flags mixed-type-key", out, ok)
	}
	two := pbRoot(pbObj("TelegramMediaPoll",
		pbField("kn", postbox.TObject, pbObj("TelegramMediaPollKind", pbI32("k", 1))),
		pbField("kn", postbox.TObject, pbObj("TelegramMediaPollKind", pbI32("k", 2)))))
	if out, ok, _ := read(two, "TelegramMediaPoll", "kn", false); ok || out["kind_state"] != "conflict" {
		t.Errorf("two differing copies: %v ok %v, want kind_state conflict", out, ok)
	}
	if out, ok, _ := read(kn("TelegramMediaPollKind"), "TelegramMediaPoll", "zz", false); ok || out["kind_state"] != "absent" {
		t.Errorf("a key with no value: %v ok %v, want absent", out, ok)
	}
	zz := pbRoot(pbObj("TelegramMediaPoll", pbField("zz", postbox.TObject, pbObj("TelegramMediaPollKind", pbI32("k", 1)))))
	if out, ok, _ := read(zz, "TelegramMediaPoll", "zz", false); ok || out["kind_state"] != "no-site" {
		t.Errorf("a field with no field row: %v ok %v, want kind_state no-site", out, ok)
	}
	if out, ok, _ := read(kn("TelegramMediaPollKind"), "TelegramMediaPoll", "kn", true); ok || out["kind_state"] != "no-site" {
		t.Errorf("an empty site table: %v ok %v, want kind_state no-site", out, ok)
	}
	// ruling T9a: one form check for both paths (siteTable.element, as the oracle's element_state): an object read at
	// an array site as a field, or an element read at a field site as an array, is no-site
	os := pbRoot(pbObj("TelegramMediaPoll", pbField("os", postbox.TObject, pbObj("TelegramMediaPollOption", pbI32("k", 1)))))
	if out, ok, _ := read(os, "TelegramMediaPoll", "os", false); ok || out["kind_state"] != "no-site" {
		t.Errorf("a field read at the array site os: %v ok %v, want kind_state no-site", out, ok)
	}
	for _, c := range []struct{ key, class string }{{"kn", "TelegramMediaPollKind"}, {"rs", "TelegramMediaPollResults"}} {
		if class, state := iostelegram.SiteElement("TelegramMediaPoll", c.key, "array", postbox.TypeHash(c.class)); class != "" || state != "no-site" {
			t.Errorf("an array element at the field site %s: %q %q, want no-site", c.key, class, state)
		}
		if class, state := iostelegram.SiteElement("TelegramMediaPoll", c.key, "field", postbox.TypeHash(c.class)); class != c.class || state != "match" {
			t.Errorf("the field at its site %s: %q %q, want %s match", c.key, class, state, c.class)
		}
	}
}
