package iostelegram_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// pendingOracle is what the oracle states that plan Tasks 8 and 9 implement (ruling F6: a set of keys, never of
// record kinds), each with its owner. A key is either a record ("<variant> t7 rowid <n>": the record is compared by
// neither side) or a payload path ("payload.<key>[.<key>]": removed from both sides of every compared record;
// "summary" is not compared). Task 8 drops its keys; Task 9 deletes the set.
var pendingOracle = map[string]string{
	// C1-C6 (plan scenario): phone-call actions give one call and no message (Task 9)
	"tgios-main t7 rowid 22": "Task 9: C1 call",
	"tgios-main t7 rowid 23": "Task 9: C2 call",
	"tgios-main t7 rowid 24": "Task 9: C3 call",
	"tgios-main t7 rowid 25": "Task 9: C4 call",
	"tgios-main t7 rowid 26": "Task 9: C5 call",
	"tgios-main t7 rowid 30": "Task 9: C6 call",
	// participants, the thread title and the join states of design 10.2 (Task 8); the Summary names the counterparty
	"payload.participants":           "Task 8",
	"payload.participants_unknown":   "Task 8",
	"payload.thread.title":           "Task 8",
	"payload.raw.peer_class":         "Task 8",
	"payload.raw.peer_class_state":   "Task 8",
	"payload.raw.thread_title_state": "Task 8",
	"payload.raw.counterparty_state": "Task 8",
	"payload.raw.sender_state":       "Task 8",
	"payload.raw.sender_basis":       "Task 8",
	"payload.raw.author_conflict":    "Task 8",
	"payload.raw.secret_chat":        "Task 8",
	"summary":                        "Task 8",
	// the t2 peers' counted warning (Task 9 maps t2)
	"warning sqlite:table=t2": "Task 9",
}

// withoutPaths is p with the pending payload paths removed (copies of the maps it changes; p is left as it is).
func withoutPaths(p map[string]any) map[string]any {
	out := make(map[string]any, len(p))
	for k, v := range p {
		out[k] = v
	}
	for key := range pendingOracle {
		path, ok := strings.CutPrefix(key, "payload.")
		if !ok {
			continue
		}
		parts := strings.Split(path, ".")
		m := out
		for i, part := range parts {
			if i == len(parts)-1 {
				delete(m, part)
				break
			}
			sub, ok := m[part].(map[string]any)
			if !ok {
				break
			}
			cp := make(map[string]any, len(sub))
			for k, v := range sub {
				cp[k] = v
			}
			m[part] = cp
			m = cp
		}
	}
	return out
}

// withoutPending is the run and the oracle without the pending records, payload paths and warnings.
func withoutPending(t *testing.T, variant string, res parsertest.Result, exp parsertest.Expect) (parsertest.Result, parsertest.Expect) {
	t.Helper()
	pendingRow := func(table string, rowid int64) bool {
		_, ok := pendingOracle[fmt.Sprintf("%s %s rowid %d", variant, table, rowid)]
		return ok
	}
	var recs []records.Record
	for _, r := range res.Records {
		var table string
		var rowid int64
		if _, err := fmt.Sscanf(strings.ReplaceAll(r.Locator, ";", " "), "sqlite:table=%s rowid=%d", &table, &rowid); err == nil && pendingRow(table, rowid) {
			continue
		}
		r.Payload = withoutPaths(r.Payload)
		recs = append(recs, r)
	}
	res.Records = recs
	var want []parsertest.ExpRecord
	for _, w := range exp.Records {
		if pendingRow(w.Table, w.Rowid) {
			if w.Type == "message" {
				t.Errorf("%s: pending row %s %d is a message in the oracle", variant, w.Table, w.Rowid)
			}
			continue
		}
		w.Payload = withoutPaths(w.Payload)
		w.Summary = nil
		want = append(want, w)
	}
	exp.Records = want
	var warns []parsertest.ExpWarning
	for _, w := range exp.Warnings {
		if _, ok := pendingOracle["warning "+w.Locator]; ok && w.Locator != "" {
			continue
		}
		warns = append(warns, w)
	}
	exp.Warnings = warns
	return res, exp
}

// TestIOSTelegramMatchesOracle (design 15, plan Task 7): tgios-main and tgios-hostile, bundled at account-9876543210 of
// one app group container with their -wal, give the independent oracle's t7 records (in rowid order, compared whole
// but for pendingOracle), its t7 warnings and its entry and item count notes.
func TestIOSTelegramMatchesOracle(t *testing.T) {
	for _, variant := range []string{"tgios-main", "tgios-hostile"} {
		t.Run(variant, func(t *testing.T) {
			f := parsertest.LoadFixture(t, "testdata", variant)
			h := parsertest.NewHarness(t)
			p := iostelegram.Parser{}
			b := bundleOf(h, variantFiles(t, variant, true), appRemote, appLogical)
			res := h.RunLenient(p, b.Input(h, p, false))
			got, want := withoutPending(t, variant, res, f.Expect)
			parsertest.AssertMatchesOracle(t, got, b, want, "t7")
			for _, k := range []string{"entry_states", "object_states", "account", "postbox_version"} {
				if res.Notes[k] != f.Expect.Notes[k] {
					t.Errorf("note %s = %q, the oracle expects %q", k, res.Notes[k], f.Expect.Notes[k])
				}
			}
		})
	}
}
