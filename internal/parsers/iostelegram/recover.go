package iostelegram

import (
	"github.com/rbenzing/minutiae/internal/parse"
)

// Typed recovery (design 13, plan P7, P8, P10, rulings B4, B5, PL1): ios.telegram claims t7 only, so the host's typed
// pass, ios.telegram.recover, maps the recovered t7 rows with the same code and no env: a recovered row decodes its
// own key and entry as a live one and joins nothing (not-joined-recovered, no account, no label). A recovered t2 row
// stays a generic db_row. The pass is guarded twice: Probe's gate decides whether the host runs it, and the mappings'
// store check gates the live view and reads the Postbox version before the first row is decoded.

// The values of raw.live_key_state (typed pass only, design 13).
const (
	liveKeyPresent   = "present"
	liveKeyAbsent    = "absent"
	liveKeyUndecided = "undecided"
)

// ClaimableTables are the tables whose mapping is total (ruling B5): every t7 row gives one record.
func ClaimableTables() []string { return []string{tableMessages} }

// claimsOf are the claims of tables on the db role (restated from androidtelegram, F29).
func claimsOf(tables []string) []parse.TableClaim {
	out := make([]parse.TableClaim, len(tables))
	for i, t := range tables {
		out[i] = parse.TableClaim{Role: "db", Table: t}
	}
	return out
}

// liveKeyState is raw.live_key_state of a recovered t7 row (design 13, plan P10; 4I4 T2/T8/T9: identity from the
// row's own key, never a join): present when live t7 holds a row whose key equals the row's own key bytes, absent when
// the lookup decides that none does, else undecided. Every lookup error is undecided, never returned: an undecidable key (sqlitedb.ErrKeyUndecidable), the
// index cap, the budget or a failed context; a failure of the context itself is still caught by the host after the
// row (recrun checks the context's error before it emits).
func liveKeyState(m parse.MapContext, key []byte) string {
	rows, err := m.Match(tableMessages, "key", parse.JoinKey{Kind: parse.JoinBlob, S: string(key), Class: parse.ClassBlob})
	switch {
	case err != nil:
		return liveKeyUndecided
	case len(rows) > 0:
		return liveKeyPresent
	}
	return liveKeyAbsent
}
