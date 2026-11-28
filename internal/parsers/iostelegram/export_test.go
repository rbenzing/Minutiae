package iostelegram

import (
	"context"
	"errors"
	"io"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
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
)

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
	mp := messageMapping(e, newTypeTable(), sc)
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
	mp := messageMapping(e, newTypeTable(), newStoreCheck(m.Input()))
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

// ParseCounters is Parse returning the run's entry decodes and t2 peer Gets (TestTelegramIOSWorkCounters).
func ParseCounters(ctx context.Context, in *parse.Input, out parse.Emitter) (entryDecodes, peerGets int64, err error) {
	e, err := parseStore(ctx, in, out)
	if e != nil {
		entryDecodes, peerGets = e.stats.entryDecodes, e.stats.peerGets
	}
	return entryDecodes, peerGets, err
}

// MapRecoveredRows maps rows as the typed pass does once its store check passed (no env: a recovered row joins
// nothing): each row's records and error.
func MapRecoveredRows(m parse.MapContext, rows []parse.Row) (recs [][]records.Record, errs []error) {
	mp := messageMapping(nil, newTypeTable(), newStoreCheck(m.Input()))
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
	return []parse.TableMapping{messageMapping(nil, newTypeTable(), sc)}, func() int { return sc.versionReads }
}

// MapTypedRows maps rows as the typed pass does (no env, a store check with gated nil, which gates the input of m and
// opens its second view): each row's error and the check's reads of t0 key 1.
func MapTypedRows(m parse.MapContext, rows []parse.Row) (errs []error, versionReads int) {
	sc := newStoreCheck(nil)
	mp := messageMapping(nil, newTypeTable(), sc)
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
