package iostelegram

import (
	"context"
	"encoding/binary"
	"errors"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
)

// The states of the t16 lookup (plan "State vocabularies": Contacts; ruling B2): undecided when the scan may have
// missed a key (a lost page or cell, a key cell the reader does not vouch for, a damage event, a table whose
// definition is not read), table-absent when the store has no t16. A lookup that is either never answers false.
const (
	contactsUndecided = "undecided"
	contactsAbsent    = "table-absent"
)

// keyEntryCost is what one key of the set charges to the job budget (a map entry and its key).
const keyEntryCost = 64

// keySet is the set of the t16 keys of one Parse (design 4.4: each a packed PeerId, 8 bytes big-endian), scanned once
// before the mappings run (ruling B2). Every key charges keyEntryCost to the job budget; release frees it after the
// run.
type keySet struct {
	m         map[int64]struct{}
	charged   int64
	b         postbox.Budget
	malformed int64 // keys that are not 8-byte BLOBs: they name no peer and are counted (a warning), never kept
}

// has says packed is a key of the set.
func (k *keySet) has(packed int64) bool {
	_, ok := k.m[packed]
	return ok
}

// release frees what the set charged. It is idempotent and takes a nil set.
func (k *keySet) release() {
	if k == nil {
		return
	}
	if k.b != nil && k.charged > 0 {
		k.b.Free(k.charged)
	}
	k.charged, k.m = 0, nil
}

// dataLoss says a read error is a fact about the stored data (damage, a definition or key the reader cannot use), so
// the lookup is undecided; every other error (I/O, budget, cancel, internal) is the run's error.
func dataLoss(err error) bool {
	return errors.Is(err, sqlitedb.ErrCorrupt) || errors.Is(err, sqlitedb.ErrUnsupportedSchema) ||
		errors.Is(err, sqlitedb.ErrEngineRefuses) || errors.Is(err, sqlitedb.ErrKeyUndecidable)
}

// scanContacts reads every t16 key of db once (ruling B2, design 10.4) into a key set charged to b. The state is ""
// for a scan that delivered every row, contactsAbsent for a store without t16 and contactsUndecided for one that may
// have missed a key (no set is returned then); an I/O or budget error is returned. A key that is not an 8-byte BLOB
// names no peer: it is not kept and is counted in keySet.malformed.
func scanContacts(ctx context.Context, db *sqlitedb.DB, b postbox.Budget) (*keySet, string, error) {
	t, err := db.Table(ctx, tableContacts, []string{"key"}, nil)
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return nil, contactsAbsent, nil
	case err != nil && dataLoss(err):
		return nil, contactsUndecided, nil
	case err != nil:
		return nil, "", err
	case b == nil:
		return nil, "", budgetErr("the contact key set", postbox.ErrNoBudget)
	}
	col := t.Col("key")
	ks := &keySet{m: map[int64]struct{}{}, b: b}
	before := db.Stats().NewWarningsAtLeast
	lost := false
	err = t.Scan(ctx, func(r sqlitedb.Row) error {
		if !r.State(col).Known() {
			lost = true
			return nil
		}
		k, ok := r.Blob(col)
		if !ok || len(k) != 8 {
			ks.malformed++
			return nil
		}
		packed := int64(binary.BigEndian.Uint64(k)) //nolint:gosec // G115: the stored bits
		if ks.has(packed) {
			return nil
		}
		if err := b.Alloc(keyEntryCost); err != nil {
			return budgetErr("the contact key set", err)
		}
		ks.charged += keyEntryCost
		ks.m[packed] = struct{}{}
		return nil
	})
	switch {
	case err != nil && dataLoss(err):
		ks.release()
		return nil, contactsUndecided, nil
	case err != nil:
		ks.release()
		return nil, "", err
	case lost || db.Stats().NewWarningsAtLeast > before: // the reader met damage during the scan
		ks.release()
		return nil, contactsUndecided, nil
	}
	return ks, "", nil
}
