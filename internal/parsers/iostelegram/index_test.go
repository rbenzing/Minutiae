package iostelegram_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The trace reasons of plan 4I6c "State vocabularies" (design 6.3.2), pinned literally.
const (
	reasonIndexKey        = "message-index row: the key is not a 16-byte BLOB; it names no message"
	reasonIndexValue      = "message-index row: the value is not a 5-byte index entry"
	reasonIndexKeyUnread  = "message-index row: the key could not be read"
	reasonIndexValUnread  = "message-index row: the value could not be read"
	reasonIndexType1      = "message-index entry type 1 is not a message entry of the pinned writer"
	reasonIndexSuperseded = "message-index trace of a live message: its key is in the live t4 (an earlier version freed by a timestamp update or a re-insert)"
	reasonIndexUndecided  = "message-index row: live index state undecided"
	reasonIndexT7Live     = "message-index trace of a live message: its t7 key is live"
	reasonIndexDiffers    = "Postbox table t4 differs from the pinned definition: "
	reasonIndexUnreadable = "Postbox table t4 could not be read"
)

// indexReasonPrefixes are the fixed prefixes every unmapped t4 reason starts with (the entry type's prefix ends before
// its number).
var indexReasonPrefixes = []string{
	reasonIndexKey, reasonIndexValue, reasonIndexKeyUnread, reasonIndexValUnread, "message-index entry type ", reasonIndexSuperseded, reasonIndexUndecided,
	reasonIndexT7Live, reasonIndexDiffers, reasonIndexUnreadable,
}

// The peers of tgios-indextrace (plan 4I6c, "tgios-indextrace"): user 1000007, the secret chat 4000002 and the group
// 2000017, packed (design 4.4: namespace<<32 | id for small ids).
const (
	itUser   = 1000007
	itSecret = 3<<32 | 4000002
	itGroup  = 1<<32 | 2000017
)

// itIndexKeys are the t4 key cells of the IT rows that end unmapped, as the generator writes them: IT11's key cut to
// 15 bytes, IT16's a TEXT of 16 characters.
func itIndexKeys() map[string]string {
	out := map[string]string{}
	for _, n := range []int32{2, 3, 5, 6, 10, 12, 13} {
		out["IT"+strconv.Itoa(int(n))] = string(indexKey(itUser, 0, n))
	}
	out["IT11"] = string(indexKey(itUser, 0, 11)[:15])
	out["IT16"] = "TGIOS-IT16-KEY16"
	return out
}

// itName is the IT row of a trace's key parts: IT4 is its old key (namespace 1, id 4), every other IT<n> namespace 0
// id n; "" when the key names none.
func itName(raw map[string]any) string {
	ns, _ := asInt(raw["namespace"])
	id, _ := asInt(raw["id"])
	peer, _ := asInt(raw["peer_packed"])
	want := map[int64]int64{14: itSecret, 17: itGroup}
	switch {
	case ns == 1 && id == 4 && peer == itUser:
		return "IT4"
	case ns != 0 || id == 4 || id < 1 || id > 17:
		return ""
	case want[id] != 0 && peer != want[id], want[id] == 0 && peer != itUser:
		return ""
	}
	return "IT" + strconv.FormatInt(id, 10)
}

// indexMapped is what the t4 mapping returned for one delivered row, before the host: the key cell (a BLOB or a TEXT),
// the row's relation, the records and the error.
type indexMapped struct {
	key      string
	relation sqlitefile.Relation
	recs     []records.Record
	err      error
}

// indexRun is the typed pass over files with the parser's mappings, its t4 mapping wrapped so that what it returns for
// each delivered row is kept (mapIndexTrace's own output, before the host).
func indexRun(t *testing.T, files map[string][]byte) (*typedEmitter, []indexMapped) {
	t.Helper()
	var got []indexMapped
	ms := iostelegram.Parser{}.Mappings()
	for i := range ms {
		if ms[i].Table != "t4" {
			continue
		}
		inner := ms[i].Map
		ms[i].Map = func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
			recs, err := inner(m, row)
			c := m.Column("t4", "key")
			k, ok := row.Blob(c)
			if !ok {
				k, _ = row.Text(c)
			}
			rel, _ := iostelegram.RelationOf(row)
			got = append(got, indexMapped{key: string(k), relation: rel, recs: recs, err: err})
			return recs, err
		}
	}
	e, err := typedRunMappings(t, files, ms)
	if err != nil {
		t.Fatal(err)
	}
	return e, got
}

// reasonOf is the reason of a row error, "" for anything else.
func reasonOf(err error) string {
	var re *rowrun.RowError
	if errors.As(err, &re) {
		return re.Reason
	}
	return ""
}

// TestTelegramIOSIndexLiveState (plan 4I6c P3, design 6.3.2 step 4, ruling Q3): the live index state of a recovered t4
// row is the host's relation read from the concrete sqlitedb.Row: absent-from-live is absent, superseded-version is
// superseded, uncommitted and unknown are undecided, and a row whose relation cannot be read is undecided; a fake row
// (no sqlitedb.Row) has no relation to read.
func TestTelegramIOSIndexLiveState(t *testing.T) {
	for _, c := range []struct {
		rel  sqlitefile.Relation
		ok   bool
		want string
	}{
		{sqlitefile.RelAbsentFromLive, true, "absent"},
		{sqlitefile.RelSupersededVersion, true, "superseded"},
		{sqlitefile.RelUncommitted, true, "undecided"},
		{sqlitefile.RelUnknown, true, "undecided"},
		{sqlitefile.RelAbsentFromLive, false, "undecided"},
	} {
		if got := iostelegram.IndexLiveState(c.rel, c.ok); got != c.want {
			t.Errorf("IndexLiveState(%q, %v) = %q, want %q", c.rel, c.ok, got, c.want)
		}
	}
	if rel, ok := iostelegram.RelationOf(fakeRow{table: "t4", cells: [][]byte{indexKey(itUser, 0, 1), indexValue(0, 1700000001)}}); ok {
		t.Errorf("RelationOf(a fake row) = %q, true; want false", rel)
	}
}

// TestTelegramIOSIndexTraces (plan 4I6c P4 as amended by rulings T6d and T6f; design 6.3.2, 6.3.3; Review Focus 2 and
// 3; ruling Q21): the typed pass over tgios-indextrace traces exactly IT1, IT4, IT8, IT9, IT14, IT15 and IT17, each a
// message of kind and status unknown with no body, labelled raw.trace message-index, content_state not-in-index,
// live_index_state absent, live_message_state absent and supersession not-excluded (basis id-change-unjoinable). IT1
// is outgoing, to the user dialog; IT4 is traced under its old key (namespace 1) and not excluded although the message
// lives on as namespace 0 id 5001; IT8 is incoming, from the user dialog with no join; IT9 states flags 254, tail_len 3
// and direction in; IT14 (a secret chat) is summarised as "telegram secret", its counterparty not joined
// (counterparty_state not-joined-recovered) and its participants unknown; IT15's index timestamp 0 gives no
// Record.Time, raw.timestamp 0 and timestamp_status sentinel; IT17 (an incoming group message) has no participant and
// no sender_state: the index stores no author. No record carries IT7's key. IT1's recovered t7 record is a record of
// its own, beside its traces (Q21).
func TestTelegramIOSIndexTraces(t *testing.T) {
	e := typedRun(t, "tgios-indextrace")
	traces := map[string][]records.Record{}
	var it1t7 []parse.RecoveredFacts
	for i, r := range e.recs {
		raw := rawOf(r)
		name := itName(raw)
		switch {
		case e.facts[i].Table == "t4":
			if name == "" {
				t.Errorf("%s: a trace of no IT row (raw %v)", e.facts[i].Locator, raw)
			}
			traces[name] = append(traces[name], r)
			checkTrace(t, e.facts[i].Locator, r)
			if raw["live_message_state"] != "absent" {
				t.Errorf("%s %s: live_message_state %v, want absent", name, e.facts[i].Locator, raw["live_message_state"])
			}
		case name == "IT1":
			it1t7 = append(it1t7, e.facts[i])
			if r.Body != "TGIOS-IT-1" {
				t.Errorf("IT1's t7 record %s: body %q", e.facts[i].Locator, r.Body)
			}
		}
		if name == "IT7" {
			t.Errorf("%s (%s): a record carries IT7's key", e.facts[i].Locator, e.facts[i].Table)
		}
	}
	var names []string
	for n := range traces {
		names = append(names, n)
	}
	slices.Sort(names)
	if want := []string{"IT1", "IT14", "IT15", "IT17", "IT4", "IT8", "IT9"}; !slices.Equal(names, want) {
		t.Fatalf("traces of %v, want %v", names, want)
	}
	dir := func(r records.Record) any { return r.Payload["direction"] }
	for name, rs := range traces {
		for _, r := range rs {
			raw := rawOf(r)
			parts, unknown := partsOf(t, r)
			var bad []string
			switch name {
			case "IT1":
				if dir(r) != "out" || !slices.Equal(parts, []string{"to user:1000007"}) || unknown {
					bad = append(bad, "out, to user:1000007")
				}
			case "IT4":
				if ns, _ := asInt(raw["namespace"]); ns != 1 || r.Payload["guid"] != "1:4" {
					bad = append(bad, "the old key 1:4")
				}
			case "IT8":
				if dir(r) != "in" || !slices.Equal(parts, []string{"from user:1000007"}) || unknown {
					bad = append(bad, "in, from user:1000007")
				}
			case "IT9":
				fl, _ := asInt(raw["flags"])
				tail, _ := asInt(raw["tail_len"])
				if fl != 254 || tail != 3 || dir(r) != "in" {
					bad = append(bad, "flags 254, tail_len 3, in")
				}
			case "IT14":
				if !strings.HasPrefix(r.Summary, "telegram secret ") || len(parts) != 0 || !unknown ||
					raw["counterparty_state"] != notJoined || raw["secret_chat"] != true || r.Payload["channel"] != "telegram" {
					bad = append(bad, "telegram secret, counterparty not joined, participants unknown")
				}
			case "IT15":
				if ts, ok := asInt(raw["timestamp"]); r.Time != nil || !ok || ts != 0 || raw["timestamp_status"] != "sentinel" {
					bad = append(bad, "no time, timestamp 0, timestamp_status sentinel")
				}
			case "IT17":
				if _, has := raw["sender_state"]; dir(r) != "in" || len(parts) != 0 || !unknown || has {
					bad = append(bad, "in, participants unknown, no sender_state")
				}
			}
			if name != "IT15" && r.Time == nil {
				bad = append(bad, "a time")
			}
			if _, has := r.Payload["text_source"]; has {
				bad = append(bad, "no text_source")
			}
			if len(bad) > 0 {
				t.Errorf("%s: want %v; got direction %v, participants %v (unknown %v), summary %q, time %v, raw %v", name, bad, dir(r), parts, unknown, r.Summary, r.Time, raw)
			}
		}
	}
	// IT4's message is live under its new key (namespace 0 id 5001), so the trace is of an id change, not excluded
	live5001 := false
	for _, r := range runVariant(t, "tgios-indextrace").Records {
		raw := rawOf(r)
		if ns, _ := asInt(raw["namespace"]); ns == 0 {
			if id, _ := asInt(raw["id"]); id == 5001 {
				live5001 = true
			}
		}
	}
	if !live5001 {
		t.Error("no live record of namespace 0 id 5001: IT4's not-excluded case proves nothing")
	}
	// Q21: IT1's recovered t7 message is a record of its own, at cells none of its traces lie in
	if len(it1t7) == 0 {
		t.Fatal("no recovered t7 record of IT1")
	}
	for i, r := range e.recs {
		if e.facts[i].Table != "t4" || itName(rawOf(r)) != "IT1" {
			continue
		}
		for _, f := range it1t7 {
			if cellOf(f) == cellOf(e.facts[i]) {
				t.Errorf("IT1's trace and its t7 record share the cell %s", cellOf(f))
			}
		}
	}
}

// cellOf names the cell a recovered row was read from.
func cellOf(f parse.RecoveredFacts) string {
	return fmt.Sprintf("%s@%d+%d page %d cell %d", f.Role, f.Range.Offset, f.Range.Length, f.Page, f.Cell)
}

// TestTelegramIOSIndexTraceReasonsAreNamed (plan 4I6c "State vocabularies", design 6.3.2, 6.3.4): every unmapped t4
// row of tgios-indextrace's typed pass is reported with a reason that starts with one of the fixed prefixes, and
// unmapped_recovered.t4 equals their count; by row, IT2 and IT3 (the earlier versions of a live index entry) carry the
// superseded reason, IT5 (its t7 row live) the t7-live reason, IT6 (uncommitted) the undecided reason, IT10 the entry
// type 1 reason, IT11 and IT16 the key reason and IT12 and IT13 the value reason.
func TestTelegramIOSIndexTraceReasonsAreNamed(t *testing.T) {
	e, got := indexRun(t, variantFiles(t, "tgios-indextrace", true))
	n := 0
	for i, r := range e.reasons {
		if e.utables[i] != "t4" {
			continue
		}
		n++
		if !slices.ContainsFunc(indexReasonPrefixes, func(p string) bool { return strings.HasPrefix(r, p) }) {
			t.Errorf("unmapped t4 reason %q starts with none of the vocabulary's prefixes", r)
		}
	}
	if n == 0 {
		t.Fatal("no t4 row was unmapped")
	}
	if c := e.notes["unmapped_recovered.t4"]; c != strconv.Itoa(n) {
		t.Errorf("unmapped_recovered.t4 = %q, want %d (the unmapped t4 rows)", c, n)
	}
	want := map[string]string{
		"IT2": reasonIndexSuperseded, "IT3": reasonIndexSuperseded, "IT5": reasonIndexT7Live, "IT6": reasonIndexUndecided,
		"IT10": reasonIndexType1, "IT11": reasonIndexKey, "IT16": reasonIndexKey, "IT12": reasonIndexValue, "IT13": reasonIndexValue,
	}
	keys := itIndexKeys()
	for name, reason := range want {
		seen := 0
		for _, g := range got {
			if g.key != keys[name] {
				continue
			}
			seen++
			if r := reasonOf(g.err); r != reason || len(g.recs) != 0 {
				t.Errorf("%s (relation %s): %d records, reason %q (error %v), want %q", name, g.relation, len(g.recs), r, g.err, reason)
			}
		}
		if seen == 0 {
			t.Errorf("%s: no row of its key was delivered", name)
		}
	}
}

// TestTelegramIOSIndexTraceNeverClaimsDeletion (ruling C1): the t4 mapping itself never sets Deleted and no label of a
// trace (raw key or value, summary) words a deletion; the host's recovery emitter stamps Deleted and Recovery (the
// method) on every record handed to EmitRecovered (artparse, ruling C1: recovered, not live), so every trace is handed
// over that way, never through Emit, with valid facts naming its method.
func TestTelegramIOSIndexTraceNeverClaimsDeletion(t *testing.T) {
	e, got := indexRun(t, variantFiles(t, "tgios-indextrace", true))
	n := 0
	for _, g := range got {
		for _, r := range g.recs {
			n++
			if r.Deleted || r.Recovery != "" || r.Confidence != nil {
				t.Errorf("the mapping set Deleted %v, Recovery %q, Confidence %v", r.Deleted, r.Recovery, r.Confidence)
			}
			texts := []string{r.Summary}
			var walk func(v any)
			walk = func(v any) {
				switch x := v.(type) {
				case string:
					texts = append(texts, x)
				case map[string]any:
					for k, e := range x {
						texts = append(texts, k)
						walk(e)
					}
				case []any:
					for _, e := range x {
						walk(e)
					}
				}
			}
			walk(r.Payload)
			for _, s := range texts {
				if strings.Contains(strings.ToLower(s), "delet") {
					t.Errorf("a trace label words a deletion: %q", s)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("the mapping returned no trace")
	}
	traces := 0
	for i := range e.recs {
		if f := e.facts[i]; f.Table == "t4" {
			traces++
			if err := f.Validate(); err != nil || f.Method == "" {
				t.Errorf("%s: facts method %q, invalid %v: the host cannot stamp the trace", f.Locator, f.Method, err)
			}
		}
	}
	if traces != n {
		t.Errorf("%d traces reached EmitRecovered, the mapping returned %d", traces, n)
	}
}

// TestTelegramIOSIndexTraceUndecidedRelation (rulings C2, C7, Q4): a t4 row whose relation is not decided
// absent-from-live is never a trace: a fake row with valid cells (its relation cannot be read) and IT6, inserted in a
// WAL frame after the last commit (a concrete row of relation uncommitted), are unmapped with the undecided reason.
func TestTelegramIOSIndexTraceUndecidedRelation(t *testing.T) {
	c := &fakeCtx{version: []byte{0x19, 0, 0, 0}}
	row := fakeRow{table: "t4", cells: [][]byte{indexKey(itUser, 0, 1), indexValue(0, 1700000001)}}
	recs, errs := iostelegram.MapIndexRows(c, []parse.Row{row})
	if len(recs[0]) != 0 || reasonOf(errs[0]) != reasonIndexUndecided {
		t.Errorf("a fake row: %d records, error %v; want the row error %q", len(recs[0]), errs[0], reasonIndexUndecided)
	}
	_, got := indexRun(t, variantFiles(t, "tgios-indextrace", true))
	it6 := 0
	for _, g := range got {
		if g.key != itIndexKeys()["IT6"] {
			continue
		}
		it6++
		if g.relation != sqlitefile.RelUncommitted || reasonOf(g.err) != reasonIndexUndecided {
			t.Errorf("IT6: relation %q, error %v; want %q and %q", g.relation, g.err, sqlitefile.RelUncommitted, reasonIndexUndecided)
		}
	}
	if it6 == 0 {
		t.Error("IT6 was not delivered")
	}
}

// TestTelegramIOSIndexTraceOnePerImage (Review Focus 1): IT1's t4 cell lies in more than one page image (two committed
// WAL frames before its delete, and the frames after); every delivered row of its key is one trace with its own cell,
// never merged or deduplicated by key.
func TestTelegramIOSIndexTraceOnePerImage(t *testing.T) {
	e, got := indexRun(t, variantFiles(t, "tgios-indextrace", true))
	k := string(indexKey(itUser, 0, 1))
	delivered := 0
	for _, g := range got {
		if g.key == k {
			delivered++
			if len(g.recs) != 1 {
				t.Errorf("an IT1 row (relation %s) gave %d records, error %v", g.relation, len(g.recs), g.err)
			}
		}
	}
	cells := map[string]bool{}
	for i, r := range e.recs {
		if e.facts[i].Table == "t4" && itName(rawOf(r)) == "IT1" {
			cells[cellOf(e.facts[i])] = true
		}
	}
	if delivered < 2 || len(cells) != delivered {
		t.Errorf("IT1: %d rows of its key delivered, %d traces at distinct cells; want at least 2 and one per row", delivered, len(cells))
	}
}

// overCapRows are three t4 rows of a Go-built store rebuilt through sqlitedb.FromRecovered with the relation
// absent-from-live (concrete sqlitedb.Rows, as the host hands them over), at a cell of the main file.
func overCapRows(t *testing.T) []parse.Row {
	t.Helper()
	files := indexStore(t, func(exec func(string, ...any)) {
		exec("INSERT INTO t4 VALUES (?, ?)", indexKey(itUser, 0, 9), indexValue(2, 1700000009))
	})
	f := sqlitedb.Files{DB: bytes.NewReader(files["db"]), DBSize: int64(len(files["db"]))}
	if w, ok := files["wal"]; ok {
		f.WAL, f.WALSize = bytes.NewReader(w), int64(len(w))
	}
	db, err := sqlitedb.Open(context.Background(), f, parse.NewBudget(1<<30).View())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Release)
	tbl, err := db.Table(context.Background(), "t4", []string{"key", "value"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	blob := func(v []byte) sqlitefile.Value {
		return sqlitefile.Value{Kind: sqlitefile.KindBlob, Bytes: v, Len: int64(len(v))}
	}
	var rows []parse.Row
	for i := range int32(3) {
		rr := sqlitefile.RecoveredRow{
			Method: "sqlite-db-under-wal", Origin: sqlitefile.OriginDBUnderWAL, Table: "t4", TableBasis: sqlitefile.BasisSchema,
			Values:   []sqlitefile.Value{blob(indexKey(itUser, 0, 20+i)), blob(indexValue(0, 1700000020+i))},
			Loc:      sqlitefile.Loc{File: sqlitefile.FileDB, Page: 3, Offset: 8192 + int64(i)*16, Length: 16},
			Relation: sqlitefile.RelAbsentFromLive,
		}
		row, err := sqlitedb.FromRecovered(tbl, rr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(row.Release)
		rows = append(rows, row)
	}
	return rows
}

// TestTelegramIOSIndexTraceT7LookupOverCap (Review Focus 5; 4I6b Q7, rulings PL2, T10e): when the live t7 key index
// is over its cap (Match answers sqlitedb.ErrIndexLimit), three concrete t4 rows decided absent-from-live are still
// three traces, each live_message_state undecided (never absent), and the failed lookup is noted exactly once
// (live_key_undecided.t7.key, naming the error); each lookup asks t7.key for the trace's own 20-byte t7 key.
func TestTelegramIOSIndexTraceT7LookupOverCap(t *testing.T) {
	rows := overCapRows(t)
	c := &liveCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}, match: func(string, string, parse.JoinKey) ([]parse.Row, error) {
		return nil, sqlitedb.ErrIndexLimit
	}}}
	recs, errs := iostelegram.MapIndexRows(c, rows)
	for i := range rows {
		if errs[i] != nil || len(recs[i]) != 1 {
			t.Fatalf("row %d: %d records, error %v: the trace must be emitted", i, len(recs[i]), errs[i])
		}
		raw := rawOf(recs[i][0])
		if raw["live_message_state"] != "undecided" || raw["live_index_state"] != "absent" {
			t.Errorf("row %d: live_message_state %v, live_index_state %v", i, raw["live_message_state"], raw["live_index_state"])
		}
	}
	if len(c.notes) != 1 || c.notes[0][0] != "live_key_undecided.t7.key" || !strings.Contains(c.notes[0][1], sqlitedb.ErrIndexLimit.Error()) {
		t.Errorf("notes %q, want one live_key_undecided.t7.key note naming %q", c.notes, sqlitedb.ErrIndexLimit)
	}
	if len(c.keys) != 3 {
		t.Fatalf("%d t7 lookups, want one per trace", len(c.keys))
	}
	for i, k := range c.keys {
		want := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint64(nil, itUser), 0), uint32(1700000020+i)), uint32(20+i)) //nolint:gosec // G115: small
		if k.Kind != parse.JoinBlob || k.S != string(want) {
			t.Errorf("lookup %d: %+v, want the trace's own t7 key as a BLOB", i, k)
		}
	}
}

// signatureDDL is a whole Postbox signature (t0, t2, t7, t16 as the pin creates them).
var signatureDDL = []string{
	"CREATE TABLE t0 (key INTEGER PRIMARY KEY, value BLOB)",
	"CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB)",
	"CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)",
	"CREATE TABLE t16 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID",
}

// deletedIndexRows writes t0 key 1 (version 25), checkpoints, then commits three t7 rows of tgios-main and three t4
// rows and deletes them all in the WAL (secure delete off), so the rows of both tables lie only in WAL frames.
func deletedIndexRows(t *testing.T, exec func(string, ...any)) {
	t.Helper()
	src := openVariant(t, "tgios-main")
	rows, err := src.Query("select key, value from t7 order by key limit 3")
	if err != nil {
		t.Fatal(err)
	}
	var msgs [][2][]byte
	for rows.Next() {
		var k, v []byte
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		msgs = append(msgs, [2][]byte{k, v})
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO t0 VALUES (1, X'19000000')")
	exec("PRAGMA wal_checkpoint(TRUNCATE)")
	exec("BEGIN")
	for _, m := range msgs {
		exec("INSERT INTO t7 VALUES (?, ?)", m[0], m[1])
	}
	for i := range int32(3) {
		exec("INSERT INTO t4 VALUES (?, ?)", indexKey(itUser, 0, 30+i), indexValue(2, 1700000030+i))
	}
	exec("COMMIT")
	exec("DELETE FROM t4")
	exec("DELETE FROM t7")
}

// TestTelegramIOSIndexTableDiffers (design 6.3.2, ruling Q5, PF-F4): a Go-built store whose live t4 is a rowid table
// (the pin creates it WITHOUT ROWID) maps no t4 row: every delivered t4 row is unmapped with "Postbox table t4 differs
// from the pinned definition: …", while its deleted t7 rows are mapped as before.
func TestTelegramIOSIndexTableDiffers(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB)"), func(exec func(string, ...any)) {
		deletedIndexRows(t, exec)
	})
	e, err := typedRunFiles(t, files)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, r := range e.reasons {
		if e.utables[i] != "t4" {
			t.Errorf("a %s row was unmapped: %q", e.utables[i], r)
			continue
		}
		n++
		if r != reasonIndexDiffers+"a rowid table, the pin creates it WITHOUT ROWID" {
			t.Errorf("unmapped t4 reason %q, want %q", r, reasonIndexDiffers+"a rowid table, the pin creates it WITHOUT ROWID")
		}
	}
	if n == 0 {
		t.Error("no t4 row was delivered")
	}
	t7 := 0
	for i := range e.recs {
		if e.facts[i].Table != "t7" {
			t.Errorf("%s: a typed record of table %s", e.facts[i].Locator, e.facts[i].Table)
		}
		t7++
	}
	if t7 == 0 {
		t.Error("no t7 row was mapped")
	}
}

// TestTelegramIOSIndexTableUnreadable (design 6.3.2, ruling Q5, PF-F4; Go-only, stated in the limitation item): a
// Go-built store whose live t4 names a root page that cannot be a b-tree root (the rootpage byte of its schema record
// rewritten to page 1 in the file) is a t4 that could not be read: the t4 mapping maps no row of it ("Postbox table t4 could not be read"), while the
// store's signature and version pass and the t7 mapping of the same Mappings() still maps.
func TestTelegramIOSIndexTableUnreadable(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
	})
	if _, ok := files["wal"]; ok {
		t.Fatal("the checkpoint left a WAL: the main file is not the live view")
	}
	files["db"] = rootToPageOne(t, files["db"], "t4")
	ms := iostelegram.Parser{}.Mappings()
	c := &liveCtx{fakeCtx: &fakeCtx{version: []byte{0x19, 0, 0, 0}}, files: files}
	for _, m := range ms {
		if m.Table != "t4" {
			continue
		}
		recs, err := m.Map(c, locRow{fakeRow{table: "t4", cells: [][]byte{indexKey(itUser, 0, 1), indexValue(0, 1700000001)}}})
		if len(recs) != 0 || reasonOf(err) != reasonIndexUnreadable {
			t.Errorf("%d records, error %v; want the row error %q", len(recs), err, reasonIndexUnreadable)
		}
	}
	// the t7 mapping of the same slice: the store passes the check, so a t7 row is decoded
	c.match = func(string, string, parse.JoinKey) ([]parse.Row, error) { return nil, nil }
	key := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint64(nil, itUser), 0), 1700000001), 1)
	recs, err := ms[0].Map(c, locRow{fakeRow{table: "t7", cells: [][]byte{key, {0}}}})
	if ms[0].Table != "t7" || err != nil || len(recs) != 1 {
		t.Errorf("t7 mapping %s: %d records, error %v", ms[0].Table, len(recs), err)
	}
}

// TestTelegramIOSIndexCellUnread (4I6d final review; Go-only, stated in the limitation item): a recovered t4 row whose key
// or value lies in a broken overflow chain is unmapped as a cell that could not be read, never as one of another form.
func TestTelegramIOSIndexCellUnread(t *testing.T) {
	long := bytes.Repeat([]byte{'x'}, 9000)
	for _, c := range []struct {
		name, want string
		key, value []byte
	}{
		{"key", reasonIndexKeyUnread, long, indexValue(0, 1700000001)},
		{"value", reasonIndexValUnread, indexKey(itUser, 0, 1), long},
	} {
		files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"), func(exec func(string, ...any)) {
			exec("INSERT INTO t0 VALUES (1, X'19000000')")
			exec("INSERT INTO t4 VALUES (?, ?)", c.key, c.value)
			exec("PRAGMA wal_checkpoint(TRUNCATE)")
			exec("DELETE FROM t4")
		})
		files["db"] = breakOverflow(t, files["db"], 'x')
		e, err := typedRunFiles(t, files)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for i, r := range e.reasons {
			if e.utables[i] != "t4" {
				continue
			}
			if n++; r != c.want {
				t.Errorf("%s: reason %q, want %q", c.name, r, c.want)
			}
		}
		if n == 0 || len(e.recs) != 0 {
			t.Errorf("%s: %d unmapped t4 rows, %d records; want some and none", c.name, n, len(e.recs))
		}
	}
}

// TestTelegramIOSIndexTableAbsentStaysGeneric (ruling C6): a Go-built store whose main file holds three t4 rows and
// whose WAL deletes them and renames t4 away has no t4 in its live schema, so the host claims none of the rows its main-file
// page still holds (labelled t4 by that image's own schema): no typed t4 record, no unmapped t4 row and no
// unmapped_recovered.t4; they are counted under history.skipped.no-live-fit and stay generic db_row.
func TestTelegramIOSIndexTableAbsentStaysGeneric(t *testing.T) {
	files := indexStoreWith(t, append(slices.Clone(signatureDDL), "CREATE TABLE t4 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID"), func(exec func(string, ...any)) {
		exec("INSERT INTO t0 VALUES (1, X'19000000')")
		for i := range int32(3) {
			exec("INSERT INTO t4 VALUES (?, ?)", indexKey(itUser, 0, 30+i), indexValue(2, 1700000030+i))
		}
		exec("PRAGMA wal_checkpoint(TRUNCATE)")
		exec("DELETE FROM t4")
		exec("ALTER TABLE t4 RENAME TO t99")
	})
	e, err := typedRunFiles(t, files)
	if err != nil {
		t.Fatal(err)
	}
	for i := range e.recs {
		if e.facts[i].Table == "t4" {
			t.Errorf("%s: a typed t4 record", e.facts[i].Locator)
		}
	}
	for i, r := range e.reasons {
		if e.utables[i] == "t4" {
			t.Errorf("an unmapped t4 row: %q", r)
		}
	}
	if v, ok := e.notes["unmapped_recovered.t4"]; ok {
		t.Errorf("unmapped_recovered.t4 = %q, want no note", v)
	}
	if n, err := strconv.Atoi(e.notes["history.skipped.no-live-fit"]); err != nil || n < 3 {
		t.Errorf("history.skipped.no-live-fit = %q, want at least 3 (the dropped t4's rows)", e.notes["history.skipped.no-live-fit"])
	}
}

// TestTelegramIOSIndexTraceFreeSpaceNotRecovered (design 6.3.6, plan "tgios-indextrace" IT7): IT7's delete was
// checkpointed, so its t4 cell lies only in a live page's free space, which no reader recovers: its key bytes are in
// the main file, no t4 row of its key is delivered, and no output of the typed pass holds them in any encoded form.
func TestTelegramIOSIndexTraceFreeSpaceNotRecovered(t *testing.T) {
	files := variantFiles(t, "tgios-indextrace", true)
	k := indexKey(itUser, 0, 7)
	if !bytes.Contains(files["db"], k) {
		t.Fatal("the main file holds no IT7 t4 key: the check proves nothing")
	}
	e, got := indexRun(t, files)
	for _, g := range got {
		if g.key == string(k) {
			t.Errorf("an IT7 t4 row was delivered (relation %s)", g.relation)
		}
	}
	for _, s := range typedTexts(t, e) {
		for _, form := range encodedForms(k) {
			if strings.Contains(s, form) {
				t.Errorf("the typed output holds IT7's t4 key (form %q)", form)
			}
		}
	}
}

// rootToPageOne rewrites, in main file b (whose schema page 1 holds), the rootpage of table name's schema record to
// page 1, the schema's own table page: the one-byte integer between the record's tbl_name and its sql.
func rootToPageOne(t *testing.T, b []byte, name string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.db")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	var root int64
	err = db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name = ?", name).Scan(&root)
	_ = db.Close()
	if err != nil || root < 2 || root > 127 {
		t.Fatalf("%s: root page %d, error %v; want a one-byte integer above 1", name, root, err)
	}
	rec := []byte("table" + name + name + string(rune(root)) + "CREATE TABLE " + name)
	page := b[:4096]
	if bytes.Count(page, rec) != 1 {
		t.Fatalf("%s: the schema record body is not once on page 1", name)
	}
	out := slices.Clone(b)
	out[bytes.Index(page, rec)+len("table"+name+name)] = 1
	return out
}
