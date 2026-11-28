package iostelegram_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/records"
)

// partsOf is a record's participants as "role address" strings, and its participants_unknown.
func partsOf(t *testing.T, r records.Record) ([]string, bool) {
	t.Helper()
	var out []string
	switch ps := r.Payload["participants"].(type) {
	case []map[string]any:
		for _, p := range ps {
			out = append(out, p["role"].(string)+" "+p["address"].(string))
		}
	case []any:
		for _, e := range ps {
			p, _ := e.(map[string]any)
			out = append(out, p["role"].(string)+" "+p["address"].(string))
		}
	case nil:
		t.Fatalf("%s: no participants list", r.Locator)
	default:
		t.Fatalf("%s: participants is %T", r.Locator, ps)
	}
	unknown, _ := r.Payload["participants_unknown"].(bool)
	return out, unknown
}

// threadOf is a record's thread object.
func threadOf(r records.Record) map[string]any {
	th, _ := r.Payload["thread"].(map[string]any)
	return th
}

// packed is a peer id packed as design 4.4 states it for small ids: namespace<<32 | id.
func packed(ns, id int64) int64 { return ns<<32 | id }

// TestTelegramIOSAddressesNameTheirClass (design 10.2, the 4I4 T4 forms; rulings Q7, T5v2): M1-M9 of tgios-main address
// each dialog by its class with the unpacked id in decimal, never offset: user:, chat:, channel: for a TelegramChannel
// row, community: for a TelegramCommunity row, channel: with peer_class_state no-peer-row for a namespace-2 peer with
// no t2 row (Q7); raw.peer_class is the dialog's Postbox class; the thread title is the t2 row's. Hostile X9 and X10 (a
// non-canonical and a .max peer) have no address and state raw.peer_state.
func TestTelegramIOSAddressesNameTheirClass(t *testing.T) {
	res := runVariant(t, "tgios-main")
	cases := []struct {
		row   int64
		parts []string
		class string
		title string
		group bool
	}{
		{1, []string{"to user:1000002"}, "user", "", false},
		{2, []string{"from user:1000002"}, "user", "", false},
		{3, []string{"from user:1000002"}, "user", "", false},
		{4, []string{"from user:1000009"}, "user", "", false},
		{5, []string{"from user:1000002"}, "group", "Fixture group", true},
		{6, []string{"from channel:3000001"}, "channel", "Fixture channel", true},
		{8, []string{"from user:1000002"}, "community", "Fixture community", true},
		{9, []string{"to channel:3000099"}, "", "", true},
	}
	for _, c := range cases {
		r := byRowid(t, res, c.row)
		raw := rawOf(r)
		parts, unknown := partsOf(t, r)
		if !reflect.DeepEqual(parts, c.parts) || unknown {
			t.Errorf("M%d: participants %v (unknown %v), want %v", c.row, parts, unknown, c.parts)
		}
		if c.class == "" {
			if _, ok := raw["peer_class"]; ok || raw["peer_class_state"] != "no-peer-row" || raw["thread_title_state"] != "no-peer-row" {
				t.Errorf("M%d: peer_class %v, peer_class_state %v, thread_title_state %v", c.row, raw["peer_class"], raw["peer_class_state"], raw["thread_title_state"])
			}
		} else if raw["peer_class"] != c.class {
			t.Errorf("M%d: peer_class %v, want %s", c.row, raw["peer_class"], c.class)
		}
		th := threadOf(r)
		if title, _ := th["title"].(string); title != c.title {
			t.Errorf("M%d: thread title %q, want %q", c.row, title, c.title)
		}
		if g, _ := th["group"].(bool); g != c.group {
			t.Errorf("M%d: group %v, want %v", c.row, th["group"], c.group)
		}
	}
	// the thread id is the stored packed peer id in decimal; the address carries the unpacked id, never an offset form
	if th := threadOf(byRowid(t, res, 6)); th["id"] != strconv.FormatInt(packed(2, 3000001), 10) {
		t.Errorf("M6 thread id %v", th["id"])
	}
	// a forward's namespace-2 peers name their class from their row too (M13: channel 3000001 has a TelegramChannel row)
	fw, _ := rawOf(byRowid(t, res, 13))["forward"].(map[string]any)
	if fw["source"] != "channel:3000001" || fw["author"] != "user:1000004" {
		t.Errorf("M13 forward %v", fw)
	}
	hostile := runVariant(t, "tgios-hostile")
	for _, c := range []struct {
		row   int64
		state string
	}{{9, "non-canonical"}, {10, "max"}} {
		r := byRowid(t, hostile, c.row)
		parts, unknown := partsOf(t, r)
		raw := rawOf(r)
		if len(parts) != 0 || !unknown || raw["peer_state"] != c.state {
			t.Errorf("X%d: participants %v (unknown %v), peer_state %v, want none and %s", c.row, parts, unknown, raw["peer_state"], c.state)
		}
		if _, ok := raw["peer_class"]; ok {
			t.Errorf("X%d: peer_class %v for a peer without an address", c.row, raw["peer_class"])
		}
	}
}

// TestTelegramIOSAuthorIsChatIsLabelled (ruling Q8, design 10.2): M6, a channel post whose stored author is the channel
// itself, is from channel:3000001 with raw.sender_basis author-is-chat; M7, a channel post with no author, has no
// participant, participants_unknown and raw.sender_state absent; M4, a user dialog whose author is another user, is
// from that author with raw.author_conflict.
func TestTelegramIOSAuthorIsChatIsLabelled(t *testing.T) {
	res := runVariant(t, "tgios-main")
	m6 := byRowid(t, res, 6)
	if parts, _ := partsOf(t, m6); !reflect.DeepEqual(parts, []string{"from channel:3000001"}) || rawOf(m6)["sender_basis"] != "author-is-chat" {
		t.Errorf("M6: %v, sender_basis %v", parts, rawOf(m6)["sender_basis"])
	}
	if _, ok := rawOf(m6)["sender_state"]; ok {
		t.Errorf("M6: sender_state %v beside a stored author", rawOf(m6)["sender_state"])
	}
	m7 := byRowid(t, res, 7)
	if parts, unknown := partsOf(t, m7); len(parts) != 0 || !unknown || rawOf(m7)["sender_state"] != "absent" {
		t.Errorf("M7: %v (unknown %v), sender_state %v", parts, unknown, rawOf(m7)["sender_state"])
	}
	m4 := byRowid(t, res, 4)
	if parts, _ := partsOf(t, m4); !reflect.DeepEqual(parts, []string{"from user:1000009"}) || rawOf(m4)["author_conflict"] != true {
		t.Errorf("M4: %v, author_conflict %v", parts, rawOf(m4)["author_conflict"])
	}
	for _, row := range []int64{1, 2, 3} {
		if raw := rawOf(byRowid(t, res, row)); raw["sender_state"] != nil || raw["author_conflict"] != nil || raw["sender_basis"] != nil {
			t.Errorf("M%d: sender_state %v, author_conflict %v, sender_basis %v", row, raw["sender_state"], raw["author_conflict"], raw["sender_basis"])
		}
	}
}

// TestTelegramIOSSavedMessagesIsAUserDialog (Review Focus 1): M23 and M24, the account's own user as the dialog peer in
// both directions, are a user dialog: to user:1000001 and from user:1000001, no author_conflict, group false.
func TestTelegramIOSSavedMessagesIsAUserDialog(t *testing.T) {
	res := runVariant(t, "tgios-main")
	for _, c := range []struct {
		row  int64
		want string
	}{{28, "to user:1000001"}, {29, "from user:1000001"}} {
		r := byRowid(t, res, c.row)
		parts, unknown := partsOf(t, r)
		if !reflect.DeepEqual(parts, []string{c.want}) || unknown {
			t.Errorf("rowid %d: %v (unknown %v), want %s", c.row, parts, unknown, c.want)
		}
		if g, ok := threadOf(r)["group"].(bool); !ok || g {
			t.Errorf("rowid %d: group %v", c.row, threadOf(r)["group"])
		}
		if raw := rawOf(r); raw["author_conflict"] != nil || raw["peer_class"] != "user" {
			t.Errorf("rowid %d: author_conflict %v, peer_class %v", c.row, raw["author_conflict"], raw["peer_class"])
		}
	}
}

// TestTelegramIOSSecretDialogAddressesTheCounterparty (design 10.2, ruling T5s): M10, an incoming secret-chat message
// with no author, is from its TelegramSecretChat row's counterparty user:1000003, raw.secret_chat, no thread title and
// a Summary that begins "telegram secret". A secret peer whose t2 value is undecodable states counterparty_state
// blob-undecided and no address; a stopped group or channel value states every join undecided (T5s: no title, the
// channel address with peer_class_state blob-undecided).
func TestTelegramIOSSecretDialogAddressesTheCounterparty(t *testing.T) {
	r := byRowid(t, runVariant(t, "tgios-main"), 10)
	parts, _ := partsOf(t, r)
	raw := rawOf(r)
	if !reflect.DeepEqual(parts, []string{"from user:1000003"}) || raw["secret_chat"] != true || raw["peer_class"] != "secret" {
		t.Errorf("M10: %v, secret_chat %v, peer_class %v", parts, raw["secret_chat"], raw["peer_class"])
	}
	if _, ok := threadOf(r)["title"]; ok {
		t.Errorf("M10: thread title %v", threadOf(r)["title"])
	}
	if !strings.HasPrefix(r.Summary, "telegram secret in user:1000003") {
		t.Errorf("M10: Summary %q", r.Summary)
	}

	secret, group, channel := packed(3, 4000002), packed(1, 2000002), packed(2, 3000003)
	stopped := pbRoot(pbObj("TelegramGroup", pbStr("t", "Cut title")))
	stopped = stopped[:len(stopped)-4] // the title's bytes are cut: the check stops inside the object
	recs, _ := goRecords(t,
		"INSERT INTO t2 VALUES ("+strconv.FormatInt(secret, 10)+", X'00010203')",
		"INSERT INTO t2 VALUES ("+strconv.FormatInt(group, 10)+", "+blobLit(stopped)+")",
		"INSERT INTO t2 VALUES ("+strconv.FormatInt(channel, 10)+", "+blobLit(stopped)+")",
		insertT7(msgKey(secret, 1), blobLit(pbEntry(4, nil, "s", nil, nil, nil))),
		insertT7(msgKey(group, 2), blobLit(pbEntry(0, nil, "g", nil, nil, nil))),
		insertT7(msgKey(channel, 3), blobLit(pbEntry(0, nil, "c", nil, nil, nil))),
	)
	s := recs[1]
	if parts, unknown := partsOf(t, s); len(parts) != 0 || !unknown || rawOf(s)["counterparty_state"] != "blob-undecided" || rawOf(s)["secret_chat"] != true {
		t.Errorf("undecodable secret peer: %v (unknown %v), raw %v", parts, unknown, rawOf(s))
	}
	if !strings.HasPrefix(s.Summary, "telegram secret in : ") {
		t.Errorf("undecodable secret peer: Summary %q", s.Summary)
	}
	g := recs[2]
	if parts, _ := partsOf(t, g); !reflect.DeepEqual(parts, []string{"to chat:2000002"}) || rawOf(g)["thread_title_state"] != "blob-undecided" || threadOf(g)["title"] != nil {
		t.Errorf("stopped group value: %v, raw %v, thread %v", parts, rawOf(g), threadOf(g))
	}
	c := recs[3]
	if parts, _ := partsOf(t, c); !reflect.DeepEqual(parts, []string{"to channel:3000003"}) || rawOf(c)["peer_class_state"] != "blob-undecided" ||
		rawOf(c)["thread_title_state"] != "blob-undecided" || rawOf(c)["peer_class"] != nil {
		t.Errorf("stopped channel value: %v, raw %v", parts, rawOf(c))
	}
}
