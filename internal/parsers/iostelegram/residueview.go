package iostelegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

// The residue view (plan 4I6d, plan call P6): what the residue run reads besides the segment leaves, in a view of its own
// that is released when the run returns. The leaves are read through the mapping context, whose rows the host resolves the
// findings in.

// The columns of the shadow tables the view reads.
const (
	ftsBlock       = "block" // ft41_data
	ftsConfigKey   = "k"     // ft41_config
	ftsConfigValue = "v"

	maxConfigRows = 64
	maxConfigText = 256 // bytes of a key or a text value in the note ft41_config_options
)

// The state of the residue run and the starts of its warnings (plan 4I6d "State vocabularies").
const (
	noteResidueState = "ft41_residue_state"
	// the run's own key: the typed rows of the same job note their t4 lookup too, and the host keeps a key's first note
	noteResidueKeyUndecided = "live_key_undecided.residue." + tableIndex + ".key"

	residueRead      = "read"
	residueNoIndex   = "no-text-index"
	residueUndecided = "undecided"
	residueLimit     = "limit-reached"

	reasonTextVersion   = "text index format version "
	reasonTextStructure = "text index structure: "
	reasonTextSegments  = "text index segments could not be resolved: "
	reasonTextLimit     = "text index limit reached: "

	configVersion      = "version"
	configSecureDelete = "secure-delete"
	secureDeleteUsed   = "used" // the format version says a secure delete was written
	secureDeleteSet    = "set"  // only the option is there
)

// dataTable and configTable are ft41_data and ft41_config as the engine creates them (facts.tsv ddl.fts5.data,
// ddl.fts5.config).
func dataTable() pinnedTable {
	return pinnedTable{name: tableTextData, intKey: true, textIndex: true, cols: []pinnedColumn{{name: "id", decl: "INTEGER"}, {name: ftsBlock, decl: "BLOB"}}}
}

func configTable() pinnedTable {
	return pinnedTable{name: tableTextConfig, compact: true, textIndex: true, cols: []pinnedColumn{{name: ftsConfigKey}, {name: ftsConfigValue}}}
}

// residueStop is why a residue run reads nothing further: the state it notes and, unless that is no failure, its warning.
type residueStop struct{ state, locator, reason string }

func undecidedAt(table, reason string) *residueStop {
	return &residueStop{state: residueUndecided, locator: "sqlite:table=" + table, reason: reason}
}

// report states the stop: the note, and the warning when there is one.
func (s *residueStop) report(ctx context.Context, m parse.MapContext, out parse.ResidueSink) error {
	m.Note(noteResidueState, s.state)
	if s.reason == "" {
		return nil
	}
	return out.Warn(ctx, s.locator, s.reason)
}

// ftsConfig is ft41_config: whether a secure delete was used or only set ("" neither), and its other options as k=v.
type ftsConfig struct {
	SecureDelete string
	Options      []string
}

// keyLookup is the one read of t4: a row by its key.
type keyLookup interface {
	GetByKey(ctx context.Context, key ...parse.JoinKey) (sqlitedb.Row, bool, error)
}

// residueView is the open view and what was read of it.
type residueView struct {
	db    *sqlitedb.DB
	st    fts5.Structure
	cfg   ftsConfig
	t4    keyLookup // nil: t4 cannot be asked, for t4Why
	t4Why string
	// the rows of ft41_data no live segment names, and the doclist-index rows, which are never decoded; countsWhy is why
	// neither count is known ("" when they are)
	unreferenced, dlidx int
	countsWhy           string
}

// Release frees the view and everything it holds.
func (v *residueView) Release() {
	if v != nil && v.db != nil {
		v.db.Release()
		v.db = nil
	}
}

// openResidueView opens the view and checks the text index in the order of design 6.4.1: the definition of ft41, its
// config, content and data tables, the format version, the structure record. stop is why there is nothing to read; the view
// is then released. An error is a fact about this run.
func openResidueView(ctx context.Context, in *parse.Input) (v *residueView, stop *residueStop, err error) {
	files, err := filesOf(in)
	if err != nil {
		return nil, nil, err
	}
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return nil, nil, &secondViewError{err: err}
	}
	v = &residueView{db: db}
	defer func() {
		if err != nil || stop != nil {
			v.Release()
			v = nil
		}
	}()
	rep, err := schemaOnce(ctx, files, in.Budget)()
	if err != nil {
		return v, nil, &secondViewError{err: err}
	}
	switch why, present := textSQLReason(rep); {
	case why != "":
		return v, undecidedAt(tableText, why), nil
	case !present:
		return v, &residueStop{state: residueNoIndex}, nil
	}
	for _, p := range []pinnedTable{configTable(), contentTable(), dataTable()} {
		st, why, err := tableState(ctx, db, p)
		if err != nil {
			return v, nil, &secondViewError{err: err}
		}
		if st == sigAbsent {
			why = p.reasonUnreadable() + ": the table is absent"
		}
		if why != "" {
			return v, undecidedAt(p.name, why), nil
		}
	}
	for _, read := range []func(context.Context) (*residueStop, error){v.readConfig, v.readData, v.openIndex} {
		if stop, err := read(ctx); err != nil || stop != nil {
			return v, stop, err
		}
	}
	return v, nil, nil
}

// damaged runs read and says why its answer is not whole: the error of damaged data, or a scan the reader cut short (it
// warns and goes on). Any other error is returned.
func (v *residueView) damaged(read func() error) (why string, err error) {
	before := v.db.Stats().NewWarningsAtLeast
	err = read()
	switch {
	case err != nil && dataDamage(err):
		return err.Error(), nil
	case err != nil:
		return "", &secondViewError{err: err}
	case v.db.Stats().NewWarningsAtLeast > before:
		return "the table was read only in part", nil
	}
	return "", nil
}

// readConfig reads ft41_config: at most maxConfigRows rows, each key a TEXT, and the version (facts.tsv fts5.version,
// fts5.version.securedelete). A key stored twice breaks the table's key order, which the reader reports as damage.
func (v *residueView) readConfig(ctx context.Context) (*residueStop, error) {
	unreadable := func(why string) *residueStop {
		return undecidedAt(tableTextConfig, configTable().reasonUnreadable()+": "+why)
	}
	var version int64
	rows, found, isInt, option, bad := 0, false, false, false, ""
	why, err := v.damaged(func() error {
		t, err := v.db.Table(ctx, tableTextConfig, []string{ftsConfigKey, ftsConfigValue}, nil)
		if err != nil {
			return err
		}
		kc, vc := t.Col(ftsConfigKey), t.Col(ftsConfigValue)
		return t.Scan(ctx, func(r sqlitedb.Row) error {
			rows++
			k, isText := r.Text(kc)
			switch {
			case rows > maxConfigRows:
				bad = "more than " + strconv.Itoa(maxConfigRows) + " rows"
			case r.Unknown(kc):
				bad = "a key that cannot be read"
			case !isText:
				bad = "a key that is not text"
			case r.Unknown(vc):
				bad = "a value that cannot be read"
			}
			if bad != "" {
				return sqlitedb.ErrStop
			}
			if string(k) == configVersion {
				found = true
				version, isInt = r.Int(vc)
				return nil
			}
			option = option || string(k) == configSecureDelete
			v.cfg.Options = append(v.cfg.Options, configKey(k)+"="+configValue(r, vc))
			return nil
		})
	})
	switch {
	case err != nil:
		return nil, err
	case bad != "":
		return unreadable(bad), nil
	case why != "":
		return unreadable(why), nil
	case !found:
		return undecidedAt(tableTextConfig, reasonTextVersion+"is absent"), nil
	case !isInt:
		return undecidedAt(tableTextConfig, reasonTextVersion+"is not an integer"), nil
	}
	switch version {
	case ftsVersion:
		if option {
			v.cfg.SecureDelete = secureDeleteSet
		}
	case ftsVersionSecureDelete:
		v.cfg.SecureDelete = secureDeleteUsed
	default:
		return undecidedAt(tableTextConfig, fmt.Sprintf("%s%d is not %d or %d", reasonTextVersion, version, ftsVersion, ftsVersionSecureDelete)), nil
	}
	return nil, nil
}

// configText is a text of ft41_config for a note: quoted, with every byte that is no printable text escaped, and the whole
// length stated when it is cut.
func configText(b []byte) string {
	if len(b) <= maxConfigText {
		return strconv.Quote(string(b))
	}
	return strconv.Quote(string(b[:maxConfigText])) + " (cut at " + strconv.Itoa(maxConfigText) + " of " + strconv.Itoa(len(b)) + " bytes)"
}

// configKey is a key for the same note: as stored where it reads back as one, else as configText.
func configKey(b []byte) string {
	if q := configText(b); q != `"`+string(b)+`"` || bytes.ContainsAny(b, "=,") {
		return q
	}
	return string(b)
}

// configValue is the value of an option: a text quoted, so it is never read as one of the other forms.
func configValue(r sqlitedb.Row, col int) string {
	if b, ok := r.Text(col); ok {
		return configText(b)
	}
	if n, ok := r.Int(col); ok {
		return strconv.FormatInt(n, 10)
	}
	if f, ok := r.Float(col); ok {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	if b, ok := r.Blob(col); ok {
		return "a BLOB of " + strconv.Itoa(len(b)) + " bytes"
	}
	return "NULL"
}

// readData reads the structure record and counts the rows of ft41_data no live segment names.
func (v *residueView) readData(ctx context.Context) (*residueStop, error) {
	var t *sqlitedb.Table
	found, isBlob := false, false
	var perr error
	why, err := v.damaged(func() error {
		var err error
		if t, err = v.db.Table(ctx, tableTextData, []string{ftsBlock}, nil); err != nil {
			return err
		}
		var row sqlitedb.Row
		if row, found, err = t.Get(ctx, fts5.RowidStructure); err != nil || !found {
			return err
		}
		defer row.Release()
		var b []byte
		if b, isBlob = row.Blob(t.Col(ftsBlock)); isBlob {
			v.st, perr = fts5.ParseStructure(b)
		}
		return nil
	})
	switch {
	case err != nil:
		return nil, err
	case errors.Is(perr, fts5.ErrInternal):
		return nil, perr // a recovered panic says nothing about the index
	case why == "" && !found:
		why = "no structure record"
	case why == "" && !isBlob:
		why = "the structure record is not a readable BLOB"
	case why == "" && perr != nil:
		why = perr.Error()
	}
	if why != "" {
		stop := undecidedAt(tableTextData, reasonTextStructure+why)
		stop.locator += ";rowid=" + strconv.Itoa(fts5.RowidStructure)
		return stop, nil
	}
	listed := map[uint32]fts5.Segment{}
	for _, l := range v.st.Levels {
		for _, s := range l.Segments {
			listed[s.ID] = s
		}
	}
	v.countsWhy, err = v.damaged(func() error {
		return t.Scan(ctx, func(r sqlitedb.Row) error {
			id, _ := r.Rowid()
			kind, segid, _, pgno := fts5.ClassifyRowid(id)
			s, ok := listed[segid]
			switch {
			case kind == fts5.KindAverages || kind == fts5.KindStructure:
			case kind == fts5.KindLeaf && ok && !s.Empty() && s.First <= pgno && pgno <= s.Last:
			case kind == fts5.KindDlidx && ok:
				v.dlidx++
			default:
				v.unreferenced++
			}
			return nil
		})
	})
	return nil, err
}

// openIndex opens t4 for the live lookups, or keeps why it cannot be asked (plan call P1).
func (v *residueView) openIndex(ctx context.Context) (*residueStop, error) {
	st, why, err := tableState(ctx, v.db, indexTable())
	if err != nil {
		return nil, &secondViewError{err: err}
	}
	if st != sigPresent {
		if v.t4Why = why; st == sigAbsent {
			v.t4Why = "Postbox table " + tableIndex + " absent"
		}
		return nil, nil
	}
	t, err := v.db.Table(ctx, tableIndex, []string{"key"}, nil)
	if err != nil {
		return nil, &secondViewError{err: err}
	}
	v.t4 = t
	return nil, nil
}

// messageState is raw.live_message_state of the message of key: present or absent as live t4 decides its key, else
// undecided, noted once per run with the cause. A refused budget and a cancelled context are returned.
func (v *residueView) messageState(ctx context.Context, m parse.MapContext, sc *storeCheck, key postbox.IndexKey) (string, error) {
	if v.t4 == nil {
		sc.noteOnce(m, noteResidueKeyUndecided, v.t4Why)
		return liveKeyUndecided, nil
	}
	row, found, err := v.t4.GetByKey(ctx, parse.JoinKey{Kind: parse.JoinBlob, S: string(key.Bytes())})
	switch {
	case budgetRefused(err):
		return "", budgetErr("the live "+tableIndex+".key lookup", err)
	case err != nil && ctx.Err() != nil:
		return "", err
	case err != nil:
		sc.noteOnce(m, noteResidueKeyUndecided, "the live "+tableIndex+".key lookup failed: "+err.Error())
		return liveKeyUndecided, nil
	case !found:
		return liveKeyAbsent, nil
	}
	row.Release()
	return liveKeyPresent, nil
}

// notes are the counts of a run that read the index.
func (v *residueView) notes(m parse.MapContext, res fts5.Result) {
	segments := 0
	for _, l := range v.st.Levels {
		segments += len(l.Segments)
	}
	m.Note(noteResidueState, residueRead)
	m.Note("ft41_segments", strconv.Itoa(segments))
	m.Note("ft41_levels", strconv.Itoa(len(v.st.Levels)))
	m.Note("ft41_marker_only_versions", strconv.Itoa(res.MarkerOnly))
	dlidx, unreferenced := strconv.Itoa(v.dlidx), strconv.Itoa(v.unreferenced)
	if v.countsWhy != "" {
		dlidx = "undecided: " + v.countsWhy
		unreferenced = dlidx
	}
	m.Note("ft41_dlidx_rows", dlidx)
	m.Note("ft41_data_rows_unreferenced", unreferenced)
	if len(v.cfg.Options) > 0 {
		m.Note("ft41_config_options", strings.Join(v.cfg.Options, ","))
	}
}

// dataPages gives the resolver the leaves of ft41_data through the mapping context.
type dataPages struct {
	m   parse.MapContext
	col int
}

var errLeafValue = errors.New("the block is not a readable BLOB")

// leafError is a leaf that could not be read, with its row.
type leafError struct {
	rowid int64
	err   error
}

func (e *leafError) Error() string { return e.err.Error() }
func (e *leafError) Unwrap() error { return e.err }

// Leaf is the block of row rowid. A block that is not a BLOB, or cannot be read whole, is an error, never an empty leaf.
func (p dataPages) Leaf(_ context.Context, rowid int64) ([]byte, bool, error) {
	row, found, err := p.m.Get(tableTextData, rowid)
	if err != nil {
		return nil, false, &leafError{rowid, err}
	}
	if !found {
		return nil, false, nil
	}
	b, ok := row.Blob(p.col)
	if !ok {
		return nil, false, &leafError{rowid, errLeafValue}
	}
	return b, true, nil
}
