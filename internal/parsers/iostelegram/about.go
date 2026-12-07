package iostelegram

import (
	"errors"
	"fmt"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

// About text from t18 (plan 4I6c Task 11, design 4.6, 6.7, ruling Q12, P9). A contact with a canonical user key takes
// its about text from the t18 row at its own packed key: one CachedUserData root, of which only its optional string
// a is materialised (the root is bounds-checked whole by ReadRoot, as every value is). Every other case is stated,
// never left empty: the value is the cache's last write, not a dated fact (limitations/parsers).

// classCachedUser is the class of the root of a user's t18 row (facts.tsv: CachedUserData).
const classCachedUser = "CachedUserData"

// The states of raw.about_state beyond the field states (plan "State vocabularies", About); undecided is
// fieldUndecided, conflict fieldConflict, type-mismatch fieldTypeMismatch, null cellNull, absent fieldAbsent,
// class-mismatch classMismatch, unknown-class classUnknown and sealed itemSealed.
const (
	aboutNoTable = "no-cached-data-table"
	aboutNoRow   = "no-cached-data-row"
)

// noteAboutLookupUndecided states, once per run, a t18 lookup that failed or a t18 whose definition differs from the
// pin (ruling F8).
const noteAboutLookupUndecided = "about_lookup_undecided"

// aboutTablePinned is t18's definition at the pin (facts.tsv table.keytype.t18, table.compact.t18).
func aboutTablePinned() pinnedTable {
	return pinnedTable{name: tableCachedPeer, intKey: keyTypeT18 == "int64", compact: compactT18}
}

// aboutRaw states the about text of the user contact keyed packed (design 6.7): one t18 Get (none when the table state
// is decided already, or for the typed pass, a nil env, which maps no contact). A missing table, no row, a value cell
// that holds no BLOB, a root that does not read whole (undecided), a root of another class (class-mismatch with the
// class, unknown-class or sealed with the hash), a typed lookup of a that is absent (no copy, or Nil), in conflict
// (copies that differ, a Nil beside a value; about_value_flags names the copies seen) or undecided, each state it;
// a string is about, cleaned and cut at 4 KiB (about named in text_flags; an empty string is kept as stored). A failed
// Get is undecided and noted once per run. A refused budget, of the Get, in ReadRoot or in the read of a, is fatal: it
// is returned and no record is emitted (plan 4I6c rulings T11a, T11b).
func aboutRaw(m parse.MapContext, raw map[string]any, packed int64, e *env, tab typeTable) error {
	if e == nil {
		return nil
	}
	if e.aboutState != "" {
		raw["about_state"] = e.aboutState
		return nil
	}
	e.stats.aboutGets++
	row, found, err := m.Get(tableCachedPeer, packed)
	switch {
	case budgetRefused(err):
		return budgetErr(fmt.Sprintf("the %s lookup of user key %d", tableCachedPeer, packed), err)
	case errors.Is(err, sqlitedb.ErrNoSuchTable) && !e.schemaPartial:
		raw["about_state"] = aboutNoTable
		return nil
	case err != nil:
		raw["about_state"] = fieldUndecided
		if !e.aboutNoted {
			e.aboutNoted = true
			m.Note(noteAboutLookupUndecided, "the live "+tableCachedPeer+" lookup failed: "+err.Error())
		}
		return nil
	case !found:
		raw["about_state"] = aboutNoRow
		return nil
	}
	v, st := blobCell(row, m.Column(tableCachedPeer, "value"))
	if st != "" {
		raw["about_state"] = st
		return nil
	}
	val, root, err := postbox.ReadRoot(v, postboxOpts(budgetOf(m)))
	defer val.Release()
	if budgetRefused(err) {
		return budgetErr(fmt.Sprintf("the %s root of user key %d", tableCachedPeer, packed), err)
	}
	if err != nil {
		raw["about_state"] = fieldUndecided
		return nil
	}
	name, cst := tab.classOf(root.Hash)
	switch {
	case cst == itemSealed:
		raw["about_state"], raw["about_hash"] = itemSealed, fmt.Sprintf("0x%08x", root.Hash)
		return nil
	case cst != "":
		raw["about_state"], raw["about_hash"] = classUnknown, fmt.Sprintf("0x%08x", root.Hash)
		return nil
	case name != classCachedUser:
		raw["about_state"], raw["about_class"] = classMismatch, name
		return nil
	}
	f, st, fl, ok, err := findTyped(root, "a", postbox.TString)
	if err != nil {
		return fmt.Errorf("the %s about read of user key %d: %w", tableCachedPeer, packed, err)
	}
	if n := flagNames(fl); n != "" {
		raw["about_value_flags"] = n
	}
	switch {
	case ok:
		raw["about"] = cleanInto(raw, "about", f.Bytes, maxText)
	case st != "":
		raw["about_state"] = st
	default:
		raw["about_state"] = fieldAbsent
	}
	return nil
}
