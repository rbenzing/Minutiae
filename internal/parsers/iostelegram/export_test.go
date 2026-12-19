package iostelegram

import (
	"context"
	"errors"
	"io"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// Exports for the external tests (plan 4I6 Task 6).

// GateVerdict is gateMain: the verdict of the main file alone, its failed rules, byte 20 (-1 when the rules did not
// run) and whether the file holds a page 1.
func GateVerdict(r io.ReaderAt, size int64) (v string, failed []string, reserved int, page1 bool, err error) {
	g, page1, err := gateMain(r, size)
	return string(g.Verdict), g.Failed, g.Reserved, page1, err
}

// The facts.go constants (TestTelegramIOSFactsMatchTheCode).
const (
	PostboxVersionRead      = postboxVersionRead
	CompactT0               = compactT0
	CompactT2               = compactT2
	CompactT7               = compactT7
	CompactT16              = compactT16
	UnitKeyTimestamp        = unitKeyTimestamp
	UnitEditDate            = unitEditDate
	UnitCallDuration        = unitCallDuration
	UnitAutoremoveTimeout   = unitAutoremoveTimeout
	UnitAutoremoveCountdown = unitAutoremoveCountdown
	UnitForwardDate         = unitForwardDate
	FileAttrKindFileName    = fileAttrKindFileName
	ActionRawPhoneCall      = actionRawPhoneCall
	UnitEntityDate          = unitEntityDate
	UnitReactionTime        = unitReactionTime
	EntityOffsetUnit        = entityOffsetUnit
	UnitMapLivePeriod       = unitMapLivePeriod
	UnitWebpageDuration     = unitWebpageDuration
	UnitWebpagePendingDate  = unitWebpagePendingDate
	WebpageContent0         = webpageContent0
	WebpageContent1         = webpageContent1
	CompactT14              = compactT14
	CompactT18              = compactT18
	KeyTypeT14              = keyTypeT14
	KeyTypeT18              = keyTypeT18
	CompactT4               = compactT4
	T4Supersession          = t4Supersession
	FTSModule               = ftsModule
	FTSVersion              = ftsVersion
	FTSVersionSecureDelete  = ftsVersionSecureDelete
	FTSNamespaces           = ftsNamespaces
	PollKind0               = pollKind0
	PollKind1               = pollKind1
	PollPublic              = pollPublic
	PollAnonymous           = pollAnonymous
	UnitPollDeadline        = unitPollDeadline
	UnitPollDeadlineTimeout = unitPollDeadlineTimeout
	UnitPollOptionDate      = unitPollOptionDate
)

// ImageFlagLabel and ImageFlagLabels are the facts' labels of a TelegramMediaImage flag bit and of a flags value
// (TestTelegramIOSImageFlagLabelsMatchTheFacts).
func ImageFlagLabel(bit int) string   { return imageFlagLabel(bit) }
func ImageFlagLabels(fl int32) string { return imageFlagLabels(fl) }

// EntityTypeLabel is the facts' label of a MessageTextEntity type (TestTelegramIOSEntityLabelsMatchTheFacts).
func EntityTypeLabel(n int32) string { return entityTypeLabel(n) }

// SiteElement is the generated site table's class and state of an object read at container.key in form (array or
// field) storing hash stored.
func SiteElement(container, key, form string, stored uint32) (class, state string) {
	return newSiteTable().element(container, key, form, stored)
}

// openBudget refuses nothing.
type openBudget struct{}

func (openBudget) Alloc(int64) error { return nil }
func (openBudget) Free(int64)        {}

// SiteRawOf is the raw the site-typed attributes of one entry give (entitiesRaw, reactionsRaw) for the stored root
// values attrs, read through the generated site table, or through an empty one when noSites (no element has a pinned
// site), joining nothing (the typed pass's joins).
func SiteRawOf(attrs [][]byte, noSites bool) map[string]any {
	return siteRawWith(attrs, noSites, openBudget{})
}

// SiteRawRefusedAfter is SiteRawOf under a budget that grants n charges and refuses every later one: the raw, or the
// fatal error of a refused read (plan 4I6c ruling T11b) and no raw.
func SiteRawRefusedAfter(attrs [][]byte, n int) (map[string]any, error) {
	return siteRawErr(attrs, false, &countBudget{n: n})
}

func siteRawWith(attrs [][]byte, noSites bool, b postbox.Budget) map[string]any {
	raw, err := siteRawErr(attrs, noSites, b)
	if err != nil {
		return map[string]any{"site_error": err.Error()}
	}
	return raw
}

func siteRawErr(attrs [][]byte, noSites bool, b postbox.Budget) (map[string]any, error) {
	items, vals := readItems(attrs, newTypeTable(), postboxOpts(b))
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	s := newSiteTable()
	if noSites {
		s = siteTable{}
	}
	raw := map[string]any{}
	if err := entitiesRaw(raw, items, s, joins{}); err != nil {
		return nil, err
	}
	if err := reactionsRaw(raw, items, s, joins{}); err != nil {
		return nil, err
	}
	return raw, nil
}

// MediaDetailOf is the detail of one stored medium root (mediumDetail) through the generated tables, joining nothing
// (the typed pass's joins); its text flags named in the record's raw are dropped.
func MediaDetailOf(root []byte) map[string]any { return mediaDetailWith(root, openBudget{}) }

// countBudget grants its first n charges and refuses every later one, as the job budget does (parse.ErrBudget).
type countBudget struct{ n int }

func (b *countBudget) Alloc(int64) error {
	if b.n <= 0 {
		return parse.ErrBudget
	}
	b.n--
	return nil
}
func (*countBudget) Free(int64) {}

// MediaDetailRefusedAfter is MediaDetailOf under a budget that grants n charges and refuses every later one (a view
// that cannot give an element or a key past that point): the detail, or the fatal error of a refused read (plan 4I6c
// ruling T11b) and no detail.
func MediaDetailRefusedAfter(root []byte, n int) (map[string]any, error) {
	return mediaDetailErr(root, &countBudget{n: n})
}

// MediaDetailWithoutBudget is MediaDetailOf with no budget at all (postbox.ReadRoot refuses the read).
func MediaDetailWithoutBudget(root []byte) map[string]any { return mediaDetailWith(root, nil) }

func mediaDetailWith(root []byte, b postbox.Budget) map[string]any {
	d, err := mediaDetailErr(root, b)
	if err != nil {
		return map[string]any{"detail_error": err.Error()}
	}
	return d
}

func mediaDetailErr(root []byte, b postbox.Budget) (map[string]any, error) {
	items, vals := readItems([][]byte{root}, newTypeTable(), postboxOpts(b))
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	if items[0].State != stateDecoded {
		return map[string]any{"item_state": items[0].State}, nil
	}
	d, _, err := mediumDetail(items[0], detailCtx{tab: newTypeTable(), s: newSiteTable(), raw: map[string]any{}, label: "media", b: b})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// PollDetailOf is the detail and the poll rows of one stored medium root (mediumDetail) through the generated tables
// (an empty site table when noSites), joining nothing (the typed pass's joins), under a budget that grants its first
// grant charges and refuses every later one (grant < 0: refuses none); err is the fatal error of the detail (a refused
// charge of the poll voter join, ruling T6c).
func PollDetailOf(root []byte, noSites bool, grant int) (detail map[string]any, options, voters []map[string]any, err error) {
	var b postbox.Budget = openBudget{}
	if grant >= 0 {
		b = &countBudget{n: grant}
	}
	items, vals := readItems([][]byte{root}, newTypeTable(), postboxOpts(b))
	defer func() {
		for _, v := range vals {
			v.Release()
		}
	}()
	if items[0].State != stateDecoded {
		return map[string]any{"item_state": items[0].State}, nil, nil, nil
	}
	s := newSiteTable()
	if noSites {
		s = siteTable{}
	}
	d, rows, err := mediumDetail(items[0], detailCtx{tab: newTypeTable(), s: s, raw: map[string]any{}, label: "media", b: b})
	return d, rows.Options, rows.Voters, err
}

// JoinVoters is joinVoters over the option ids opts (optOK: read) and the results entries of ids entryIDs (entryOK:
// decidable), under an open budget or, when refuse, one that refuses every charge: each option's state, the index of
// its one entry (-1 when none is decided), the map operations the join made and its error.
func JoinVoters(opts [][]byte, optOK []bool, entryIDs [][]byte, entryOK []bool, refuse bool) (states []string, match []int, ops int, err error) {
	entries := make([]voterEntry, len(entryIDs))
	for i := range entryIDs {
		entries[i] = voterEntry{id: entryIDs[i], ok: entryOK[i]}
	}
	var b postbox.Budget = openBudget{}
	if refuse {
		b = refusing{}
	}
	j, err := joinVoters(opts, optOK, entries, b)
	return j.states, j.match, j.ops, err
}

// CallReasonLabel and UserFlagLabel are the facts' labels of a discard reason and of a TelegramUser flag bit
// (TestTelegramIOSFactsMatchTheCode).
func CallReasonLabel(n int64) string { return callReasonLabel(n) }
func UserFlagLabel(bit int) string   { return userFlagLabel(bit) }

// ScanContactKeys is scanContacts over the input's live view (ruling B2): the keys it holds, what it charged and
// what the budget held while it lived; the set is then freed.
func ScanContactKeys(ctx context.Context, in *parse.Input) (keys int, charged, held int64, err error) {
	files, err := filesOf(in)
	if err != nil {
		return 0, 0, 0, err
	}
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return 0, 0, 0, err
	}
	defer db.Release()
	ks, _, err := scanContacts(ctx, db, in.Budget)
	if err != nil || ks == nil {
		return 0, 0, 0, err
	}
	keys, charged, held = len(ks.m), ks.charged, in.Budget.Used()
	ks.release()
	return keys, charged, held, nil
}

// NamespaceLabel and PeerNamespaceLabel are the facts' namespace names (TestTelegramIOSFactsMatchTheCode).
func NamespaceLabel(ns int32) string     { return namespaceLabel(ns) }
func PeerNamespaceLabel(ns int32) string { return peerNamespaceLabel(ns) }

// MapMessageRows maps rows with one t7 mapping and one store check, as Parse (gated, live true: an env) or the typed
// pass would after its gate (live false: no env). It returns each row's error, the env's entry decodes (0 without an
// env) and the store check's reads of t0 key 1 (ruling F16).
func MapMessageRows(m parse.MapContext, rows []parse.Row, live bool) (errs []error, entryDecodes int64, versionReads int) {
	var e *env
	if live {
		e = newEnv("1", budgetOf(m), defaultMediaCap)
	}
	sc := newStoreCheck(m.Input())
	mp := messageMapping(e, newTypeTable(), newSiteTable(), sc)
	for _, r := range rows {
		_, err := mp.Map(m, r)
		errs = append(errs, err)
	}
	if e != nil {
		entryDecodes = e.stats.entryDecodes
		e.release()
	}
	return errs, entryDecodes, sc.versionReads
}

// MapLiveRows maps rows with one t7 mapping, one store check and one env, as Parse would after its gate (plan 4I6b
// Task 6), the env's schema read in part when schemaPartial: each row's records and error; the env's caches are
// released after the last row.
func MapLiveRows(m parse.MapContext, rows []parse.Row, schemaPartial bool) (recs [][]records.Record, errs []error) {
	e := newEnv("1", budgetOf(m), defaultMediaCap)
	e.schemaPartial = schemaPartial
	defer e.release()
	mp := messageMapping(e, newTypeTable(), newSiteTable(), newStoreCheck(m.Input()))
	for _, r := range rows {
		got, err := mp.Map(m, r)
		recs, errs = append(recs, got), append(errs, err)
	}
	return recs, errs
}

// DefaultMediaCap is the entry cap of the media and embedding caches of Parse (ruling Q17).
const DefaultMediaCap = defaultMediaCap

// ParseWithCaps is Parse with the given entry cap of the media and embedding caches (0 keeps no entry, ruling F6),
// returning the run's t6 lookups and embedding t7 lookups (ruling F19).
func ParseWithCaps(ctx context.Context, in *parse.Input, out parse.Emitter, mediaCap int) (mediaGets, embedGets int64, err error) {
	e, err := parseStoreWith(ctx, in, out, parseOpts{mediaCap: mediaCap})
	if e != nil {
		mediaGets, embedGets = e.stats.mediaGets, e.stats.embedGets
	}
	return mediaGets, embedGets, err
}

// refusing is a budget that refuses every charge.
type refusing struct{}

func (refusing) Alloc(int64) error { return parse.ErrBudget }
func (refusing) Free(int64)        {}

// ParseRefusingRefKeys is Parse whose set of named media keys is charged to a budget that refuses every charge (B2:
// the t6_unreferenced note is then undecided).
func ParseRefusingRefKeys(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	_, err := parseStoreWith(ctx, in, out, parseOpts{mediaCap: defaultMediaCap, refBudget: refusing{}})
	return err
}

// IsSecondViewError says err is the typed pass's second-view failure (ruling T1c-M3), not the runner's own.
func IsSecondViewError(err error) bool {
	var sv *secondViewError
	return errors.As(err, &sv)
}

// ParseCounters is Parse returning the run's entry decodes, t2 peer Gets, t14 read-state Gets and t18 about Gets
// (TestTelegramIOSWorkCounters; plan 4I6b ruling F19; TestTelegramIOSAboutWorkCounters, plan 4I6c Task 11).
func ParseCounters(ctx context.Context, in *parse.Input, out parse.Emitter) (entryDecodes, peerGets, readStateGets, aboutGets int64, err error) {
	e, err := parseStore(ctx, in, out)
	if e != nil {
		entryDecodes, peerGets, readStateGets, aboutGets = e.stats.entryDecodes, e.stats.peerGets, e.stats.readStateGets, e.stats.aboutGets
	}
	return entryDecodes, peerGets, readStateGets, aboutGets, err
}

// MapPeerRows maps t2 rows through the peer mapping of a live env (budget of m, schemaPartial as given), one result
// per row: the about lookups of the contacts among them (plan 4I6c Task 11, Go-only states).
func MapPeerRows(m parse.MapContext, rows []parse.Row, schemaPartial bool) (recs [][]records.Record, errs []error) {
	e := newEnv("1", budgetOf(m), defaultMediaCap)
	e.schemaPartial = schemaPartial
	defer e.release()
	mp := peerMapping(e, newTypeTable(), newStoreCheck(m.Input()))
	for _, r := range rows {
		got, err := mp.Map(m, r)
		recs, errs = append(recs, got), append(errs, err)
	}
	return recs, errs
}

// MapRecoveredRows maps rows as the typed pass does once its store check passed (no env: a recovered row joins
// nothing): each row's records and error.
func MapRecoveredRows(m parse.MapContext, rows []parse.Row) (recs [][]records.Record, errs []error) {
	mp := messageMapping(nil, newTypeTable(), newSiteTable(), newStoreCheck(m.Input()))
	for _, r := range rows {
		got, err := mp.Map(m, r)
		recs, errs = append(recs, got), append(errs, err)
	}
	return recs, errs
}

// TypedMappings is Mappings() with its store check exposed: the typed pass's mappings (gated nil) and the check's
// reads of t0 key 1 so far (plan 4I6b Task 1, ruling F16: asserted without an env).
func TypedMappings() (ms []parse.TableMapping, versionReads func() int) {
	sc := newStoreCheck(nil)
	return []parse.TableMapping{messageMapping(nil, newTypeTable(), newSiteTable(), sc), indexMapping(sc), contentMapping(sc)}, func() int { return sc.versionReads }
}

// MapTypedRows maps rows as the typed pass does (no env, a store check with gated nil, which gates the input of m and
// opens its second view): each row's error and the check's reads of t0 key 1.
func MapTypedRows(m parse.MapContext, rows []parse.Row) (errs []error, versionReads int) {
	sc := newStoreCheck(nil)
	mp := messageMapping(nil, newTypeTable(), newSiteTable(), sc)
	for _, r := range rows {
		_, err := mp.Map(m, r)
		errs = append(errs, err)
	}
	return errs, sc.versionReads
}

// The header sources of a gate result (TestTelegramIOSUndecidedReasonNamesTheCause).
const (
	SourceMain    = sourceMain
	SourceWAL     = sourceWAL
	SourceMainWAL = sourceMainWAL
)

// UndecidedReasons are the three wordings of an undecided gate result (G6): Probe's reason, Parse's error at the app
// path and the gate's Probe answer at the app path.
func UndecidedReasons(source string, failed []string, disagree bool) (reason, parseErr, probeReason string) {
	g := gateResult{Verdict: vUndecided, Failed: failed, Reserved: -1, Source: source, Disagree: disagree}
	return reasonUndecided(g), gateError(g).Error(), gateReason(true, false, g).Reason
}

// PythonCommand is pythonCommand: a Python 3 interpreter for the tests that run a fixture script (plan 4I6b Task 5).
var PythonCommand = pythonCommand

// IndexLiveState and RelationOf are indexLiveState and relationOf (TestTelegramIOSIndexLiveState, plan 4I6c P3).
func IndexLiveState(rel sqlitefile.Relation, ok bool) string { return indexLiveState(rel, ok) }
func RelationOf(row parse.Row) (sqlitefile.Relation, bool)   { return relationOf(row) }

// MapIndexRows maps rows with one t4 mapping and one store check over the input of m taken as gated (only t0 key 1 is
// read, through m; no second view, so no t4 store check), as MapRecoveredRows does for t7: each row's records and
// error.
func MapIndexRows(m parse.MapContext, rows []parse.Row) (recs [][]records.Record, errs []error) {
	mp := indexMapping(newStoreCheck(m.Input()))
	for _, r := range rows {
		got, err := mp.Map(m, r)
		recs, errs = append(recs, got), append(errs, err)
	}
	return recs, errs
}

// MapContentRows maps rows with one ft41_content mapping and one store check over the input of m taken as gated, as
// MapIndexRows does for t4 (plan 4I6d Task 10): each row's records and error.
func MapContentRows(m parse.MapContext, rows []parse.Row) (recs [][]records.Record, errs []error) {
	mp := contentMapping(newStoreCheck(m.Input()))
	for _, r := range rows {
		got, err := mp.Map(m, r)
		recs, errs = append(recs, got), append(errs, err)
	}
	return recs, errs
}

// TextSQLReason and ParseItemID are textSQLReason and parseItemID (plan 4I6d Task 10).
func TextSQLReason(rep census.Report) (why string, present bool) { return textSQLReason(rep) }
func ParseItemID(b []byte) (postbox.IndexKey, bool)              { return parseItemID(b) }

// ResiduesWith is Residues with the resolver's limits o (plan 4I6d Task 11).
func ResiduesWith(o fts5.Opts) []parse.ResidueMapping {
	ms := Parser{}.Residues()
	ms[0].Run = func(ctx context.Context, m parse.MapContext, out parse.ResidueSink) error {
		return resolveResidue(ctx, m, out, o)
	}
	return ms
}

// failedLookup is a t4 whose every lookup fails.
type failedLookup struct{ err error }

func (f failedLookup) GetByKey(context.Context, ...parse.JoinKey) (sqlitedb.Row, bool, error) {
	return sqlitedb.Row{}, false, f.err
}

// MessageStateFrom is messageState asked twice under one store check, with a t4 whose lookups fail with err: the second
// answer.
func MessageStateFrom(ctx context.Context, m parse.MapContext, err error) (string, error) {
	v, sc := &residueView{t4: failedLookup{err}}, newStoreCheck(nil)
	_, _ = v.messageState(ctx, m, sc, postbox.IndexKey{PeerID: 5, ID: 1})
	return v.messageState(ctx, m, sc, postbox.IndexKey{PeerID: 5, ID: 2})
}

// SegmentsFailed is segmentsFailed.
func SegmentsFailed(ctx context.Context, m parse.MapContext, out parse.ResidueSink, err error) error {
	return segmentsFailed(ctx, m, out, err)
}

// VersionItem is the key versionItem reads and why it reads none.
func VersionItem(v fts5.Version) (postbox.IndexKey, string) {
	_, key, why := versionItem(v)
	return key, why
}

// TokenText is tokenText of one word at each of offs: term, or the letters a, b, c, ... in turn when it is empty.
func TokenText(offs []int, term string) (string, int) {
	ws := make([]word, len(offs))
	for i, o := range offs {
		ws[i] = word{off: o, term: []byte(term)}
		if term == "" {
			ws[i].term = []byte{byte('a' + i)}
		}
	}
	text, gaps := tokenText(ws)
	return string(text), gaps
}

// SupersessionOf is supersessionOf.
func SupersessionOf(itemLive bool, msg string) (relation, supersession, basis string) {
	rel, supersession, basis := supersessionOf(itemLive, msg)
	return string(rel), supersession, basis
}

// FieldSiteOf reads the field key of the root object stored in root at the site (container, key) through siteField
// (the generated site table, or an empty one when noSites), naming it name: the entry's keys (<name>_state,
// <name>_hash_state, value_flags), whether the object was given and the hash of the object given.
func FieldSiteOf(root []byte, container, key, name string, noSites bool) (out map[string]any, ok bool, hash uint32) {
	val, o, err := postbox.ReadRoot(root, postboxOpts(openBudget{}))
	if err != nil {
		return map[string]any{"root_error": err.Error()}, false, 0
	}
	defer val.Release()
	s := newSiteTable()
	if noSites {
		s = siteTable{}
	}
	k := &keyReader{out: map[string]any{}}
	got, ok := siteField(o, container, key, s, k, name)
	k.done()
	return k.out, ok, got.Hash
}

// AboutRawNilEnv is aboutRaw of the typed pass (a nil env): it looks nothing up and states nothing (plan 4I6c Task 11).
func AboutRawNilEnv(m parse.MapContext, raw map[string]any, packed int64) error {
	return aboutRaw(m, raw, packed, nil, newTypeTable())
}

// RefusingInput is an Input whose budget refuses every charge, being of no bytes (plan 4I6c Task 11 fix round 1,
// ruling T11a).
func RefusingInput() *parse.Input {
	return &parse.Input{Budget: parse.NewBudget(0).View(), Artifacts: map[string]parse.Artifact{"db": {ID: "a1", Size: 1 << 20}}}
}
