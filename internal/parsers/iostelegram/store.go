package iostelegram

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parse"
)

// The Postbox store checks of design 6 and 9.2 (rulings B1, I1 of 4I3): the signature first, then the version.

// sigState is what the schema says of the Postbox signature.
type sigState uint8

const (
	sigPresent   sigState = iota // t0, t2 and t7 (and t16 when present) are as the pin creates them
	sigAbsent                    // no message table: a store of another kind
	sigMismatch                  // a table differs from the pinned definition (columns, types, rowid alias, compaction)
	sigUndecided                 // a table could not be read, or the message table was not found in a schema read in part
)

// pinnedTable is the definition a Postbox table has at the pin (design 4.3, facts.tsv ddl.* and table.compact.*):
// (key INTEGER PRIMARY KEY, value BLOB) for an int64-keyed table, (key BLOB PRIMARY KEY, value BLOB) for a binary one,
// WITHOUT ROWID exactly when the pin compacts it. A table of other columns (plan 4I6d: the text index's content table)
// states them in cols, its key first; textIndex words its reasons as the text index's.
type pinnedTable struct {
	name      string
	intKey    bool
	compact   bool
	cols      []pinnedColumn // nil: the Postbox (key, value)
	textIndex bool
}

// pinnedColumn is a column of a pinned definition; decl "" is a column with no declared type.
type pinnedColumn struct{ name, decl string }

// columns are the columns of p, the key first.
func (p pinnedTable) columns() []pinnedColumn {
	switch {
	case p.cols != nil:
		return p.cols
	case p.intKey:
		return []pinnedColumn{{name: "key", decl: "INTEGER"}, {name: "value", decl: "BLOB"}}
	}
	return []pinnedColumn{{name: "key", decl: "BLOB"}, {name: "value", decl: "BLOB"}}
}

// columnNames is "(a, b)" of the columns of p.
func (p pinnedTable) columnNames() string {
	cols := p.columns()
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.name
	}
	return "(" + strings.Join(names, ", ") + ")"
}

// reasonDiffers and reasonUnreadable are the reasons of p: the Postbox table's, or the text index's.
func (p pinnedTable) reasonDiffers(why string) string {
	if p.textIndex {
		return reasonTextDiffers + ": " + p.name + ": " + why
	}
	return reasonDiffers(p.name, why)
}

func (p pinnedTable) reasonUnreadable() string {
	if p.textIndex {
		return reasonTextUnreadable + ": " + p.name
	}
	return reasonUnreadable(p.name)
}

// signatureTables are the tables of the signature, the message table first (its absence is "not this store").
func signatureTables() []pinnedTable {
	return []pinnedTable{
		{name: tableMessages, compact: compactT7},
		{name: tableMeta, intKey: true, compact: compactT0},
		{name: tablePeers, intKey: true, compact: compactT2},
	}
}

// contactsTable is t16, checked only when present (design 6: absent is a fact the contacts state reports).
func contactsTable() pinnedTable { return pinnedTable{name: tableContacts, compact: compactT16} }

// indexTable is t4, checked by the typed pass's second view only (plan 4I6c, design 6.3.2): its rows are mapped from
// recovered images alone, so a definition other than the pin's refuses them, never the store.
func indexTable() pinnedTable { return pinnedTable{name: tableIndex, compact: compactT4} }

// differs says how table t departs from p ("" when it does not). Only what the reader exposes is compared: the
// columns in order, their declared types, the rowid alias of an int64 key and the compaction; a primary key on a BLOB
// column is not visible to it.
func (p pinnedTable) differs(t *sqlitedb.Table) string {
	cols, want := t.Cols(), p.columns()
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name
	}
	if !slices.EqualFunc(names, want, func(n string, w pinnedColumn) bool { return strings.EqualFold(n, w.name) }) {
		return "columns (" + strings.Join(names, ", ") + "), the pin creates " + p.columnNames()
	}
	var why []string
	for i, w := range want {
		if strings.EqualFold(cols[i].DeclType, w.decl) {
			continue
		}
		pin := w.decl
		if pin == "" {
			pin = "no type"
		}
		why = append(why, w.name+" is declared "+strconv.Quote(cols[i].DeclType)+", the pin declares "+pin)
	}
	if p.intKey && !cols[0].RowidAlias {
		why = append(why, want[0].name+" is not the rowid alias")
	}
	if got := t.WithoutRowid(); got != p.compact {
		if got {
			why = append(why, "WITHOUT ROWID, the pin creates a rowid table")
		} else {
			why = append(why, "a rowid table, the pin creates it WITHOUT ROWID")
		}
	}
	return strings.Join(why, "; ")
}

// dataDamage says err is a fact about the stored data (a table that cannot be read), not about this run.
func dataDamage(err error) bool {
	var us *sqlitedb.UnsupportedSchemaError
	return errors.As(err, &us) || errors.Is(err, sqlitedb.ErrCorrupt) || errors.Is(err, sqlitedb.ErrEngineRefuses) ||
		errors.Is(err, sqlitedb.ErrLiveUnavailable) || errors.Is(err, sqlitedb.ErrKeyUndecidable) ||
		errors.Is(err, sqlitedb.ErrWithoutRowid)
}

// readSignature reads the signature (design 6, ruling B1): t7 must exist (absent is sigAbsent, a store of another
// kind, but only when the schema was read whole: partial is asked then, and a schema read in part leaves it
// undecided), then t7, t0 and t2 must have the pinned definition, and t16 too when it exists; a table missing among
// t0 and t2, a virtual or unparsable one, or a definition that differs is sigMismatch naming the table and why; a table
// that cannot be read is sigUndecided. Budget, context and I/O errors are returned.
func readSignature(ctx context.Context, db *sqlitedb.DB, partial func() (bool, error)) (state sigState, reason string, err error) {
	check := func(p pinnedTable, optional bool) (sigState, string, error) {
		st, why, err := tableState(ctx, db, p)
		if err != nil || st != sigAbsent {
			return st, why, err
		}
		part, perr := partial()
		switch {
		case perr != nil:
			return sigUndecided, "", perr
		case part:
			return sigUndecided, reasonSchemaPart, nil
		case optional:
			return sigPresent, "", nil
		case p.name == tableMessages:
			return sigAbsent, "", nil
		}
		return sigMismatch, reasonDiffers(p.name, "the table is absent"), nil
	}
	for _, p := range signatureTables() {
		if st, why, err := check(p, false); err != nil || st != sigPresent {
			return st, why, err
		}
	}
	return check(contactsTable(), true)
}

// tableState is what the schema says of table p alone: sigAbsent when it has no such table, sigMismatch with the
// reason when it is virtual, lacks a column or differs from p, sigUndecided with the unreadable reason when its
// definition cannot be read, else sigPresent. Budget, context and I/O errors are returned.
func tableState(ctx context.Context, db *sqlitedb.DB, p pinnedTable) (sigState, string, error) {
	t, err := db.Table(ctx, p.name, nil, nil)
	var us *sqlitedb.UnsupportedSchemaError
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return sigAbsent, "", nil
	case errors.As(err, &us) && (us.Virtual || len(us.Missing) > 0):
		return sigMismatch, p.reasonDiffers("not a table of " + p.columnNames()), nil
	case err != nil && dataDamage(err):
		return sigUndecided, p.reasonUnreadable(), nil
	case err != nil:
		return sigUndecided, "", err
	}
	if why := p.differs(t); why != "" {
		return sigMismatch, p.reasonDiffers(why), nil
	}
	return sigPresent, "", nil
}

// indexReason is the reason every recovered t4 row is unmapped with (design 6.3.2): "" when t4 has the pinned
// definition or is absent (the host then delivers no t4 row, ruling C6), else the differs or could-not-be-read reason.
// Budget, context and I/O errors are returned.
func indexReason(ctx context.Context, db *sqlitedb.DB) (string, error) {
	_, why, err := tableState(ctx, db, indexTable())
	return why, err
}

// postboxVersion reads the stored version of t0 key 1: a native Int32, exactly 4 bytes, little-endian on the devices
// that run the app (design 4.3; the byte order is from memory, the recon's UNVERIFIED, carried).
func postboxVersion(b []byte) (int32, bool) {
	if len(b) != 4 {
		return 0, false
	}
	return int32(binary.LittleEndian.Uint32(b)), true
}

// readVersion reads t0 key 1 (and nothing else of t0: key 2 is the sealed account state, never read). ok is false
// when the row is absent, its value is not a 4-byte BLOB or it cannot be read: undecided, never a version. Budget,
// context and I/O errors are returned.
func readVersion(ctx context.Context, db *sqlitedb.DB) (v int32, ok bool, err error) {
	t, err := db.Table(ctx, tableMeta, []string{"value"}, nil)
	switch {
	case err != nil && (errors.Is(err, sqlitedb.ErrNoSuchTable) || dataDamage(err)):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	row, found, err := t.Get(ctx, 1)
	switch {
	case err != nil && dataDamage(err):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	case !found:
		return 0, false, nil
	}
	defer row.Release()
	b, isBlob := row.Blob(t.Col("value"))
	if !isBlob {
		return 0, false, nil
	}
	v, ok = postboxVersion(b)
	return v, ok, nil
}

// storeVerdict is what checkStore decided: Reason "" when the store passes; else the Probe reason and the Parse error
// of the app path (Err wraps one of the sentinels). Version is the version read when one was. IndexReason and
// ContentReason, set by the typed pass's secondView only and only for a store that passes, are the reasons every
// recovered t4 row and every recovered ft41_content row is unmapped with ("" when the table is as pinned or absent; plan
// 4I6c, design 6.3.2; plan 4I6d, design 6.5).
type storeVerdict struct {
	Version       int32
	HasVer        bool
	Reason        string
	Err           error
	OtherKind     bool // the store is of another kind (no message table): elsewhere the reason is reasonNotTelegram
	IndexReason   string
	ContentReason string
}

// checkStore runs the signature, then the version (I1: signature first) on an opened store. An error is a fact about
// this run (budget, context, I/O), never a verdict.
func checkStore(ctx context.Context, db *sqlitedb.DB, partial func() (bool, error)) (storeVerdict, error) {
	st, why, err := readSignature(ctx, db, partial)
	if err != nil {
		return storeVerdict{}, err
	}
	switch st {
	case sigAbsent:
		return storeVerdict{Reason: reasonNoMessageTable, Err: ErrNoMessageTable, OtherKind: true}, nil
	case sigMismatch:
		return storeVerdict{Reason: why, Err: fmt.Errorf("%w: %s", ErrSignatureMismatch, why)}, nil
	case sigUndecided:
		return storeVerdict{Reason: why, Err: fmt.Errorf("%w: %s", ErrSignatureUndecided, why)}, nil
	}
	v, ok, err := readVersion(ctx, db)
	switch {
	case err != nil:
		return storeVerdict{}, err
	case !ok:
		return storeVerdict{Reason: reasonVersionUndecided, Err: ErrVersionUndecided}, nil
	case v != postboxVersionRead:
		return storeVerdict{Version: v, HasVer: true, Reason: reasonVersion(v), Err: fmt.Errorf("%w (version %d)", ErrUnsupportedVersion, v)}, nil
	}
	return storeVerdict{Version: v, HasVer: true}, nil
}

// reason is the Probe reason at a place: the store's own reason, except a store of another kind away from the app
// path, which is reasonNotTelegram.
func (s storeVerdict) reason(app bool) string {
	if s.OtherKind && !app {
		return reasonNotTelegram
	}
	return s.Reason
}

// censusPartial is the lazy answer to "was the schema read only in part": one census of files, taken when first
// asked and kept (restated from androidtelegram/band.go for the typed pass's second view, plan 4I6b Task 1).
func censusPartial(ctx context.Context, files sqlitedb.Files, budget sqlitedb.Budget) func() (bool, error) {
	return schemaPartial(schemaOnce(ctx, files, budget))
}

// schemaPartial is whether the schema that schema reads was read only in part.
func schemaPartial(schema func() (census.Report, error)) func() (bool, error) {
	return func() (bool, error) {
		rep, err := schema()
		return rep.SchemaSkipped > 0, err
	}
}

// schemaOnce is the schema of files: one census that counts no table, taken when first asked and kept.
func schemaOnce(ctx context.Context, files sqlitedb.Files, budget sqlitedb.Budget) func() (census.Report, error) {
	var kept *census.Report
	return func() (census.Report, error) {
		if kept == nil {
			rep, err := census.Take(ctx, files, budget, nil)
			if err != nil {
				return census.Report{}, err
			}
			kept = &rep
		}
		return *kept, nil
	}
}

// filesOf is the bundle of the input: the store and its companions (no -shm: it is never read).
func filesOf(in *parse.Input) (sqlitedb.Files, error) {
	f := sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}
	if a, ok := in.Artifacts["wal"]; ok {
		if a.R == nil {
			return sqlitedb.Files{}, errors.New(Name + ": the wal artifact has no reader")
		}
		f.WAL, f.WALSize = a.R, a.Size
	}
	if a, ok := in.Artifacts["journal"]; ok {
		if a.R == nil {
			return sqlitedb.Files{}, errors.New(Name + ": the journal artifact has no reader")
		}
		f.Journal, f.JournalSize = a.R, a.Size
	}
	return f, nil
}
