package iostelegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Read state from t14 (design 4.3, 6.8, G4; plan 4I6b Task 10, rulings Q5, Q6, A5, F8, F12, F21). A live message
// with a canonical key looks up its peer's read states in t14 by the packed peer id (one Get per distinct peer, cached
// with the run) and applies the app's predicate to the state of its namespace (facts.tsv read.predicate.id,
// read.predicate.index): an incoming message is read when the incoming mark reaches it (Message.Read), an outgoing
// one states raw.read_by_peer by the outgoing mark and never sets Read. A lookup that gives no decided state states
// raw.read_state and leaves Read absent: the app reads a missing state as unread (facts.tsv read.no_state), which is
// never asserted (Q6). marked_unread is stated in the marks and never changes Read. A call takes no read state; the
// typed pass (a nil env) joins nothing.

// readBasisPeer is raw.read_basis of a decided read (Q5).
const readBasisPeer = "peer-read-state"

// The states of raw.read_state (design 6.8, plan "State vocabularies"); undecided is fieldUndecided and the typed
// pass's joinNotJoined.
const (
	readNoTable     = "no-read-state-table"
	readNoRow       = "no-read-state-row"
	readNoNamespace = "no-namespace-state"
	readUnknownKind = "unknown-kind"
	readConflict    = "conflict"
)

// noteReadLookupUndecided states, once per run, the first t14 lookup that failed or a t14 whose definition differs
// from the pin (ruling F8).
const noteReadLookupUndecided = "read_state_lookup_undecided"

// readEntry is what one t14 lookup gives: the peer's read states when they read whole, else the state every message
// of the peer takes (ruling F12: a stop states the whole peer, whatever states came back before it).
type readEntry struct {
	States postbox.ReadStates
	State  string
}

// readCache holds the readEntry of every peer the run asked t14 for (one Get per distinct peer). The states charge
// themselves (ReadPeerReadStates, ReadStateCharge each); an entry charges FieldOverhead besides them, and release
// frees both (ruling F21). A refused charge is fatal to the run (ruling T6c).
type readCache struct {
	m       map[int64]readEntry
	b       postbox.Budget
	charged int64
}

func newReadCache(b postbox.Budget) *readCache { return &readCache{m: map[int64]readEntry{}, b: b} }

// release frees what the entries charged.
func (c *readCache) release() {
	if c == nil {
		return
	}
	if c.b != nil && c.charged > 0 {
		c.b.Free(c.charged)
	}
	c.charged, c.m = 0, nil
}

// get is the readEntry of packed: from the cache, else from one t14 Get (counted in e's readStateGets). A cache with
// no budget refuses before any Get.
func (c *readCache) get(m parse.MapContext, e *env, packed int64) (readEntry, error) {
	if c.b == nil {
		return readEntry{}, fmt.Errorf("%s: the read-state cache: %w", Name, postbox.ErrNoBudget)
	}
	if ent, ok := c.m[packed]; ok {
		return ent, nil
	}
	e.stats.readStateGets++
	ent, err := c.lookup(m, e, packed)
	if err != nil {
		return readEntry{}, err
	}
	if err := c.b.Alloc(postbox.FieldOverhead); err != nil {
		c.b.Free(ent.States.Charged())
		return readEntry{}, fmt.Errorf("%s: the read-state cache: %w", Name, err)
	}
	c.charged += postbox.FieldOverhead + ent.States.Charged()
	c.m[packed] = ent
	return ent, nil
}

// lookup reads the t14 row of packed (design 6.8): a missing table (decided only when the schema was read whole), no
// row, a value cell that holds no BLOB (undecided), a value the reader stops in (its word: unknown-kind for a kind no
// pinned writer writes, else undecided; the states read before the stop are freed, ruling F12) each give the peer's
// state; a failed Get is undecided and noted once per run. A refused budget, of the Get or the read, is returned
// (rulings T6c, T11b).
func (c *readCache) lookup(m parse.MapContext, e *env, packed int64) (readEntry, error) {
	row, found, err := m.Get(tableReadState, packed)
	switch {
	case budgetRefused(err):
		return readEntry{}, fmt.Errorf("%s: the %s lookup: %w", Name, tableReadState, err)
	case errors.Is(err, sqlitedb.ErrNoSuchTable) && !e.schemaPartial:
		return readEntry{State: readNoTable}, nil
	case err != nil:
		if !e.readNoted {
			e.readNoted = true
			m.Note(noteReadLookupUndecided, "a read-state lookup failed: "+err.Error())
		}
		return readEntry{State: fieldUndecided}, nil
	case !found:
		return readEntry{State: readNoRow}, nil
	}
	v, st := blobCell(row, m.Column(tableReadState, "value"))
	if st != "" {
		return readEntry{State: fieldUndecided}, nil
	}
	rs, err := postbox.ReadPeerReadStates(v, postbox.Opts{Budget: c.b})
	if err == nil {
		return readEntry{States: rs}, nil
	}
	c.b.Free(rs.Charged())
	switch {
	case budgetRefused(err):
		return readEntry{}, fmt.Errorf("%s: the read states: %w", Name, err)
	case errors.Is(err, postbox.ErrKind):
		return readEntry{State: readUnknownKind}, nil
	}
	return readEntry{State: fieldUndecided}, nil
}

// readTablePinned is t14's definition at the pin (facts.tsv table.keytype.t14, table.compact.t14).
func readTablePinned() pinnedTable {
	return pinnedTable{name: tableReadState, intKey: keyTypeT14 == "int64", compact: compactT14}
}

// noTable is intTableState's answer for a table the schema, read whole, does not hold; each caller states it in its own
// word (readNoTable, aboutNoTable).
const noTable = "no-table"

// intTableState checks the table p once against its pinned definition before any Get by rowid (ruling F8): "" when it
// has it; noTable when the schema, read whole, holds no such table; else undecided with why (a definition that
// differs, a table that cannot be read or was not found in a schema read in part, or a pin whose key is not the
// rowid). Budget, context and I/O errors are returned.
func intTableState(ctx context.Context, db *sqlitedb.DB, rep census.Report, p pinnedTable) (state, why string, err error) {
	if !p.intKey {
		return fieldUndecided, "the pinned " + p.name + " key is not the rowid", nil
	}
	t, err := db.Table(ctx, p.name, nil, nil)
	var us *sqlitedb.UnsupportedSchemaError
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable) && rep.SchemaSkipped == 0:
		return noTable, "", nil
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return fieldUndecided, reasonSchemaPart, nil
	case errors.As(err, &us):
		return fieldUndecided, reasonDiffers(p.name, "not a table of (key, value)"), nil
	case err != nil && dataDamage(err):
		return fieldUndecided, reasonUnreadable(p.name), nil
	case err != nil:
		return "", "", err
	}
	if d := p.differs(t); d != "" {
		return fieldUndecided, reasonDiffers(p.name, d), nil
	}
	return "", "", nil
}

// readTableState is intTableState of t14: no-read-state-table when the schema, read whole, holds none.
func readTableState(ctx context.Context, db *sqlitedb.DB, rep census.Report) (state, why string, err error) {
	state, why, err = intTableState(ctx, db, rep, readTablePinned())
	if state == noTable {
		state = readNoTable
	}
	return state, why, err
}

// readOf is the app's predicate for the message at idx (id ID) under the state st (facts.tsv read.predicate.id,
// read.predicate.index, order.message_index): an id-based state reads it when the mark of its direction is at least
// ID, an index-based one when that mark is not below idx in (timestamp, namespace, id, peer) order.
func readOf(st postbox.NamespaceReadState, idx postbox.MessageIndex, ID int32, outgoing bool) bool {
	if st.Kind == 0 {
		mark := st.MaxIncomingReadID
		if outgoing {
			mark = st.MaxOutgoingReadID
		}
		return mark >= ID
	}
	mark := st.MaxIncomingRead
	if outgoing {
		mark = st.MaxOutgoingRead
	}
	return postbox.CompareIndex(mark, idx) >= 0
}

// readMarks is raw.read_marks of a state (design 6.8, ruling PL1: an object below raw, an index mark
// {timestamp, namespace, id, peer} with the packed peer id, ruling T5a).
func readMarks(st postbox.NamespaceReadState) map[string]any {
	out := map[string]any{"unread_count": int64(st.Count), "marked_unread": st.MarkedUnread()}
	if st.Kind == 0 {
		out["kind"] = "id"
		out["max_incoming_id"] = int64(st.MaxIncomingReadID)
		out["max_outgoing_id"] = int64(st.MaxOutgoingReadID)
		out["max_known_id"] = int64(st.MaxKnownID)
		return out
	}
	mark := func(i postbox.MessageIndex) map[string]any {
		return map[string]any{"timestamp": int64(i.Timestamp), "namespace": int64(i.Namespace), "id": int64(i.ID), "peer": i.PeerID}
	}
	out["kind"] = "index"
	out["max_incoming"] = mark(st.MaxIncomingRead)
	out["max_outgoing"] = mark(st.MaxOutgoingRead)
	return out
}

// namespaceState is the state of namespace ns among states: readNoNamespace when none holds it, readConflict when two
// do (FlagDuplicateNamespace states only that namespace, ruling F12), else "" and the state.
func namespaceState(states []postbox.NamespaceReadState, ns int32) (postbox.NamespaceReadState, string) {
	var got postbox.NamespaceReadState
	n := 0
	for _, s := range states {
		if s.Namespace == ns {
			got = s
			n++
		}
	}
	switch n {
	case 0:
		return got, readNoNamespace
	case 1:
		return got, ""
	}
	return got, readConflict
}

// readRaw states the read state of the message keyed k with direction dir (design 6.8, Q5, Q6) and returns its Read:
// the typed pass (nil e) states not-joined-recovered; a key that is not read or whose peer is .max or not canonical
// names no peer to look up and states nothing (raw.key_state or raw.peer_state says why); a lookup that gives no
// decided state for the key's namespace, or a direction that is not known, states raw.read_state; else read_basis and
// read_marks, then for an incoming message Read, for an outgoing one raw.read_by_peer. A refused budget is returned.
func readRaw(m parse.MapContext, raw map[string]any, k postbox.MessageKey, keyOK bool, dir string, e *env) (*bool, error) {
	if e == nil {
		raw["read_state"] = joinNotJoined
		return nil, nil
	}
	if !keyOK {
		return nil, nil
	}
	if p := postbox.SplitPeerID(k.PeerID); p.Max || !p.Canonical {
		return nil, nil
	}
	if e.readsState != "" {
		raw["read_state"] = e.readsState
		return nil, nil
	}
	ent, err := e.reads.get(m, e, k.PeerID)
	if err != nil {
		return nil, err
	}
	if ent.State != "" {
		raw["read_state"] = ent.State
		return nil, nil
	}
	st, state := namespaceState(ent.States.States, k.Namespace)
	if state == "" && dir != message.DirIn && dir != message.DirOut {
		state = fieldUndecided
	}
	if state != "" {
		raw["read_state"] = state
		return nil, nil
	}
	raw["read_basis"], raw["read_marks"] = readBasisPeer, readMarks(st)
	idx := postbox.MessageIndex{PeerID: k.PeerID, Namespace: k.Namespace, ID: k.ID, Timestamp: k.Timestamp}
	if dir == message.DirOut {
		raw["read_by_peer"] = readOf(st, idx, k.ID, true)
		return nil, nil
	}
	read := readOf(st, idx, k.ID, false)
	return &read, nil
}
