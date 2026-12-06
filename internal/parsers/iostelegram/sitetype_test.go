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
		class, state := iostelegram.SiteElement(c.container, c.key, c.stored)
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
