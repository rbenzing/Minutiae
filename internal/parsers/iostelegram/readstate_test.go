package iostelegram_test

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/records"
)

// readOf is a message record's payload.read (nil when absent).
func readOf(r records.Record) any { return r.Payload["read"] }

// readStateValue is a t14 value of one kind-0 (id-based) state of namespace 0 (facts.tsv layout.t14.entry.kind0).
func readStateValue(in, out, known int32) []byte {
	v := binary.LittleEndian.AppendUint32(nil, 1)
	v = binary.LittleEndian.AppendUint32(v, 0)
	v = append(v, 0)
	for _, n := range []int32{in, out, known, 0, 0} {
		v = binary.LittleEndian.AppendUint32(v, uint32(n)) //nolint:gosec // G115: the wire int32
	}
	return v
}

// TestTelegramIOSReadStateFollowsTheApp (design 4.3, 6.8; rulings Q5, P2): over tgios-main, an incoming message is
// read by RS1's id mark (M2, M3 true; M4 false) and RS2's index mark (M5 true, M18 later false), and RS5's (M24 true);
// an outgoing message has no read but raw.read_by_peer by the outgoing mark (M1 true, M11 false); a decided read
// states read_basis peer-read-state and the namespace's raw.read_marks (an id mark's four values or an index mark's
// {timestamp, namespace, id, peer} with the packed peer); RS2's marked_unread is stated and leaves M5 read; a call
// carries no read key.
func TestTelegramIOSReadStateFollowsTheApp(t *testing.T) {
	recs := runVariant(t, "tgios-main").Records
	for body, want := range map[string]bool{
		"Hi back": true, "Third message": true, "Fourth message": false, "Group message": true,
		"Service message": false, "Note to self, in": true,
	} {
		r := byBody(t, recs, body)
		raw := rawOf(r)
		if readOf(r) != want || raw["read_basis"] != "peer-read-state" || raw["read_state"] != nil || raw["read_by_peer"] != nil {
			t.Errorf("%q: read %v, read_basis %v, read_state %v, read_by_peer %v; want %v, peer-read-state, none, none",
				body, readOf(r), raw["read_basis"], raw["read_state"], raw["read_by_peer"], want)
		}
	}
	for body, want := range map[string]bool{"Hello": true, "Failed send": false} {
		r := byBody(t, recs, body)
		raw := rawOf(r)
		if _, has := r.Payload["read"]; has || raw["read_by_peer"] != want || raw["read_basis"] != "peer-read-state" {
			t.Errorf("%q (outgoing): read %v, read_by_peer %v, read_basis %v; want no read, %v, peer-read-state", body, readOf(r), raw["read_by_peer"], raw["read_basis"], want)
		}
	}
	marks, _ := rawOf(byBody(t, recs, "Hi back"))["read_marks"].(map[string]any)
	if marks["kind"] != "id" || fmt.Sprint(marks["max_incoming_id"], marks["max_outgoing_id"], marks["max_known_id"], marks["unread_count"], marks["marked_unread"]) != "3 1 4 1 false" {
		t.Errorf("RS1's marks %v, want id 3 1 4, unread_count 1, not marked unread", marks)
	}
	m5 := byBody(t, recs, "Group message")
	marks, _ = rawOf(m5)["read_marks"].(map[string]any)
	in, _ := marks["max_incoming"].(map[string]any)
	if marks["kind"] != "index" || marks["marked_unread"] != true || readOf(m5) != true ||
		fmt.Sprint(in["timestamp"], in["namespace"], in["id"], in["peer"]) != "1700000105 0 1 4296967297" {
		t.Errorf("RS2's marks %v (read %v), want an index mark at M5 with the packed peer, marked unread, M5 read", marks, readOf(m5))
	}
	for _, r := range recs {
		if r.Type != "call" {
			continue
		}
		for k := range rawOf(r) {
			if strings.HasPrefix(k, "read") {
				t.Errorf("call %s: raw.%s", r.Locator, k)
			}
		}
		if _, has := r.Payload["read"]; has {
			t.Errorf("call %s: read", r.Locator)
		}
	}
}

// TestTelegramIOSReadStatePerNamespace (Review Focus 2, ruling F7, Q6): a message whose peer has a t14 row with no
// state for its namespace has no read and read_state no-namespace-state, never false: M22 (outgoing, namespace 3,
// without read_by_peer) and M57 (incoming, namespace 1).
func TestTelegramIOSReadStatePerNamespace(t *testing.T) {
	recs := runVariant(t, "tgios-main").Records
	for _, body := range []string{"Scheduled", "Local namespace message"} {
		r := byBody(t, recs, body)
		raw := rawOf(r)
		_, has := r.Payload["read"]
		if has || raw["read_state"] != "no-namespace-state" || raw["read_by_peer"] != nil || raw["read_basis"] != nil {
			t.Errorf("%q: read %v, read_state %v, read_by_peer %v, read_basis %v; want only no-namespace-state", body, readOf(r), raw["read_state"], raw["read_by_peer"], raw["read_basis"])
		}
	}
}

// TestTelegramIOSIndexReadStateTieBreak (Review Focus 3, facts.tsv order.message_index): M56 shares M5's timestamp,
// dialog and namespace with a larger id, so RS2's index mark (at M5) is below it by the id alone: M56 unread, M5 read.
func TestTelegramIOSIndexReadStateTieBreak(t *testing.T) {
	recs := runVariant(t, "tgios-main").Records
	if got := readOf(byBody(t, recs, "After the group read mark")); got != false {
		t.Errorf("M56 read %v, want false", got)
	}
	if got := readOf(byBody(t, recs, "Group message")); got != true {
		t.Errorf("M5 read %v, want true", got)
	}
}

// TestTelegramIOSReadStateStates (ruling Q6, F8, F12; design 6.8, 6.11): every read state no decided mark gives is
// stated with no read: a channel with no t14 row (M6, M7 no-read-state-row), RS3's kind 2 (M10 unknown-kind), RS4's
// namespace twice (M8 conflict), X46's count past its bytes (undecided), tgios-securedelete's store without t14
// (no-read-state-table); over a mapping context, a t14 Get answering
// sqlitedb.ErrNoSuchTable is no-read-state-table (undecided when the schema was read in part) and another error
// undecided with one read_state_lookup_undecided note; a t14 whose definition differs from the pin (a BLOB key) is
// never asked by rowid: every message undecided, one note; the typed pass states not-joined-recovered on every
// recovered message. Over every variant, a read is stated only beside read_basis peer-read-state.
func TestTelegramIOSReadStateStates(t *testing.T) {
	main := runVariant(t, "tgios-main").Records
	for body, want := range map[string]string{
		"Channel post": "no-read-state-row", "Channel post without an author": "no-read-state-row",
		"Secret message": "unknown-kind", "Community message": "conflict",
	} {
		r := byBody(t, main, body)
		if _, has := r.Payload["read"]; has || rawOf(r)["read_state"] != want || rawOf(r)["read_marks"] != nil {
			t.Errorf("%q: read %v, read_state %v, read_marks %v; want only %s", body, readOf(r), rawOf(r)["read_state"], rawOf(r)["read_marks"], want)
		}
	}
	hostile := runVariant(t, "tgios-hostile")
	if x46 := byID(t, hostile, 46); rawOf(x46)["read_state"] != "undecided" || readOf(x46) != nil {
		t.Errorf("X46m: read_state %v, read %v; want undecided, none", rawOf(x46)["read_state"], readOf(x46))
	}
	secure := 0
	for _, r := range runVariant(t, "tgios-securedelete").Records {
		if r.Type == "message" {
			secure++
			if rawOf(r)["read_state"] != "no-read-state-table" || readOf(r) != nil {
				t.Errorf("tgios-securedelete %s: read_state %v, read %v; want no-read-state-table (no t14), none", r.Locator, rawOf(r)["read_state"], readOf(r))
			}
		}
	}
	if secure == 0 {
		t.Error("tgios-securedelete gave no message")
	}

	row := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser, 1), pbEntry(4, nil, "x", nil, nil, nil)}}
	other := fakeRow{table: "t7", cells: [][]byte{msgKey(peerUser+1, 2), pbEntry(4, nil, "y", nil, nil, nil)}}
	for _, c := range []struct {
		name    string
		answer  error
		partial bool
		want    string
		notes   int
	}{
		{"no t14", fmt.Errorf("t14: %w", sqlitedb.ErrNoSuchTable), false, "no-read-state-table", 0},
		{"no t14 in a partial schema", fmt.Errorf("t14: %w", sqlitedb.ErrNoSuchTable), true, "undecided", 1},
		{"damaged t14", fmt.Errorf("t14: %w", sqlitedb.ErrCorrupt), false, "undecided", 1},
	} {
		gets := 0
		m := &fakeCtx{version: []byte{0x19, 0, 0, 0}, reads: func(int64) (parse.Row, bool, error) { gets++; return nil, false, c.answer }}
		recs, errs := iostelegram.MapLiveRows(m, []parse.Row{row, other, row}, c.partial)
		for i, r := range recs {
			if errs[i] != nil || len(r) != 1 {
				t.Fatalf("%s: row %d: %v, %d records", c.name, i, errs[i], len(r))
			}
			if raw := rawOf(r[0]); raw["read_state"] != c.want || readOf(r[0]) != nil {
				t.Errorf("%s: row %d read_state %v, read %v; want %s, none", c.name, i, raw["read_state"], readOf(r[0]), c.want)
			}
		}
		var noted []string
		for _, n := range m.notes {
			if n[0] == "read_state_lookup_undecided" {
				noted = append(noted, n[1])
			}
		}
		if len(noted) != c.notes || (c.notes == 1 && !strings.Contains(noted[0], "t14")) {
			t.Errorf("%s: read_state_lookup_undecided notes %q, want %d naming the answer", c.name, noted, c.notes)
		}
		if gets != 2 {
			t.Errorf("%s: %d t14 Gets for two peers, want 2", c.name, gets)
		}
	}

	// a t14 of the pinned definition is read by rowid; one whose key is a BLOB is never asked
	entry := blobLit(pbEntry(4, nil, "in", nil, nil, nil))
	for _, c := range []struct {
		name, ddl, key, want string
	}{
		{"pinned", "CREATE TABLE t14 (key INTEGER PRIMARY KEY, value BLOB)", fmt.Sprint(peerUser), ""},
		{"blob key", "CREATE TABLE t14 (key BLOB PRIMARY KEY, value BLOB)", fmt.Sprint(peerUser), "undecided"},
		{"blob key holding the bytes", "CREATE TABLE t14 (key BLOB PRIMARY KEY, value BLOB)", blobLit(le64(peerUser)), "undecided"},
	} {
		recs, res := goRecords(t, c.ddl, "INSERT INTO t14 VALUES ("+c.key+", "+blobLit(readStateValue(5, 0, 5))+")", insertT7(msgKey(peerUser, 1), entry))
		r := recs[1]
		if got := rawOf(r)["read_state"]; got != nilIfEmpty(c.want) {
			t.Errorf("%s: read_state %v, want %q", c.name, got, c.want)
		}
		if c.want == "" && readOf(r) != true {
			t.Errorf("%s: read %v, want true", c.name, readOf(r))
		}
		if note, has := res.Notes["read_state_lookup_undecided"]; has != (c.want != "") || (has && !strings.Contains(note, "t14")) {
			t.Errorf("%s: note read_state_lookup_undecided %q (present %v)", c.name, note, has)
		}
	}

	// the typed pass joins nothing
	typed := 0
	for _, r := range typedRun(t, "tgios-deleted").recs {
		if r.Type != "message" {
			continue
		}
		typed++
		if rawOf(r)["read_state"] != "not-joined-recovered" || readOf(r) != nil || rawOf(r)["read_by_peer"] != nil {
			t.Errorf("typed %s: read_state %v, read %v, read_by_peer %v", r.Locator, rawOf(r)["read_state"], readOf(r), rawOf(r)["read_by_peer"])
		}
	}
	if typed == 0 {
		t.Fatal("the typed pass gave no message")
	}

	// a read, or read_by_peer, is never stated without the decided state it follows
	for _, v := range []string{"tgios-main", "tgios-hostile", "tgios-deleted"} {
		for _, r := range runVariant(t, v).Records {
			raw := rawOf(r)
			_, read := r.Payload["read"]
			_, byPeer := raw["read_by_peer"]
			if (read || byPeer) && (raw["read_basis"] != "peer-read-state" || raw["read_state"] != nil || raw["read_marks"] == nil) {
				t.Errorf("%s %s: read %v, read_by_peer %v beside read_basis %v, read_state %v", v, r.Locator, readOf(r), raw["read_by_peer"], raw["read_basis"], raw["read_state"])
			}
			if read && r.Payload["direction"] != "in" || byPeer && r.Payload["direction"] != "out" {
				t.Errorf("%s %s: read %v, read_by_peer %v on direction %v", v, r.Locator, readOf(r), raw["read_by_peer"], r.Payload["direction"])
			}
		}
	}
}

// nilIfEmpty is nil for "" and s otherwise (an absent raw key reads back as nil).
func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
