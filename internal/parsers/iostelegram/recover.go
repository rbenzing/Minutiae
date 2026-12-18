package iostelegram

import (
	"fmt"

	"github.com/rbenzing/minutiae/internal/parse"
)

// Typed recovery (design 13, plan P7, P8, P10, rulings B4, B5, PL1; plan 4I6c design 6.3; plan 4I6d design 6.5):
// ios.telegram claims t7, t4 and ft41_content, so the host's typed pass, ios.telegram.recover, maps the recovered t7
// rows with the same code and no env (a recovered row decodes its own key and entry as a live one and joins nothing:
// not-joined-recovered, no account, no label) and each recovered t4 row as a message-index trace or a named unmapped row
// (index.go); a recovered ft41_content row is always a named unmapped row (content.go). A recovered t2 row stays a
// generic db_row. The pass is guarded twice: Probe's gate decides whether the host runs it, and the mappings' store check
// gates the live view and reads the Postbox version before the first row is decoded.

// The values of raw.live_key_state (typed pass only, design 13).
const (
	liveKeyPresent   = "present"
	liveKeyAbsent    = "absent"
	liveKeyUndecided = "undecided"
)

// ClaimableTables are the tables the typed pass maps (ruling B5; plans 4I6c, 4I6d): every t7 row gives one record, every
// t4 row one trace or one unmapped row with a named reason, and every ft41_content row one unmapped row with a named
// reason.
func ClaimableTables() []string { return []string{tableMessages, tableIndex, tableTextContent} }

// claimsOf are the claims of tables on the db role (restated from androidtelegram, F29).
func claimsOf(tables []string) []parse.TableClaim {
	out := make([]parse.TableClaim, len(tables))
	for i, t := range tables {
		out[i] = parse.TableClaim{Role: "db", Table: t}
	}
	return out
}

// noteLiveKeyUndecided is the note that states why live-key lookups failed (ruling T10e).
const noteLiveKeyUndecided = "live_key_undecided." + tableMessages + ".key"

// liveKeyState is raw.live_key_state of a recovered t7 row (design 13, plan P10; 4I4 T2/T8/T9: identity from the row's
// own key, never a join): present when live t7 holds a row whose key equals the row's own key bytes, absent when the
// lookup decides that none does, else undecided. A lookup error is undecided, never returned: an undecidable key
// (sqlitedb.ErrKeyUndecidable), a t7.key index that could not be built (its cap, damage) or any other failure; a
// failure of the context itself is still caught by the host after the row (recrun checks the context's error before
// it emits). The first failure of a run is stated in the note live_key_undecided.t7.key with its cause
// (ruling T10e, the androidtelegram precedent), once per storeCheck (one per Mappings() call); the note names the
// error only, never the key's bytes. A refused budget (of the index build or the lookup) is the exception: it is
// returned, fatal to the run, with no state and no note (plan 4I6c ruling T11b).
func liveKeyState(m parse.MapContext, sc *storeCheck, key []byte) (string, error) {
	rows, err := m.Match(tableMessages, "key", parse.JoinKey{Kind: parse.JoinBlob, S: string(key), Class: parse.ClassBlob})
	switch {
	case budgetRefused(err):
		return "", budgetErr(fmt.Sprintf("the live %s.key lookup", tableMessages), err)
	case err != nil:
		sc.noteOnce(m, noteLiveKeyUndecided, "the live "+tableMessages+".key lookup failed: "+err.Error())
		return liveKeyUndecided, nil
	case len(rows) > 0:
		return liveKeyPresent, nil
	}
	return liveKeyAbsent, nil
}
