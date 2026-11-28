package iostelegram

import (
	"context"
	"io"

	"github.com/rbenzing/minutiae/internal/parse"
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
)

// NamespaceLabel and PeerNamespaceLabel are the facts' namespace names (TestTelegramIOSFactsMatchTheCode).
func NamespaceLabel(ns int32) string     { return namespaceLabel(ns) }
func PeerNamespaceLabel(ns int32) string { return peerNamespaceLabel(ns) }

// MapMessageRows maps rows with one t7 mapping and one store check, as Parse (gated, live true: an env) or the typed
// pass would after its gate (live false: no env). It returns each row's error, the env's entry decodes (0 without an
// env) and the store check's reads of t0 key 1 (ruling F16).
func MapMessageRows(m parse.MapContext, rows []parse.Row, live bool) (errs []error, entryDecodes int64, versionReads int) {
	var e *env
	if live {
		e = newEnv("1", budgetOf(m))
	}
	sc := newStoreCheck(true)
	mp := messageMapping(e, newTypeTable(), sc)
	for _, r := range rows {
		_, err := mp.Map(m, r)
		errs = append(errs, err)
	}
	if e != nil {
		entryDecodes = e.stats.entryDecodes
		e.peers.release()
	}
	return errs, entryDecodes, sc.versionReads
}

// ParseCounters is Parse returning the run's entry decodes and t2 peer Gets (TestTelegramIOSWorkCounters).
func ParseCounters(ctx context.Context, in *parse.Input, out parse.Emitter) (entryDecodes, peerGets int64, err error) {
	e, err := parseStore(ctx, in, out)
	if e != nil {
		entryDecodes, peerGets = e.stats.entryDecodes, e.stats.peerGets
	}
	return entryDecodes, peerGets, err
}
