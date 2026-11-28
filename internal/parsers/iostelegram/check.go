package iostelegram

import (
	"context"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
)

// storeCheck is the check every ios.telegram mapping runs before it decodes a row (plan P7, P8, ruling B4): unless
// Parse already gated the live view (gated), the gate over the mapping's input, then the Postbox version of t0 key 1
// (and nothing else of t0: key 2 is never read, ruling C5). It runs once and its answer is kept: one storeCheck per
// Parse call and one per Mappings() call, shared by their mappings, so every row of every mapping returns it before
// any decode. versionReads counts the reads of t0 key 1 (ruling F16: asserted without an env).
type storeCheck struct {
	gated, done  bool
	err          error
	versionReads int
	liveNoted    bool // the typed pass noted a failed live-key lookup (ruling T10e: once per run)
}

// newStoreCheck is the check of one Parse call (gated true: Parse gated the live view before it opened it) or of one
// Mappings() call (gated false: the typed pass gates on the first row).
func newStoreCheck(gated bool) *storeCheck { return &storeCheck{gated: gated} }

// check is the kept answer: nil when the store may be decoded, a *rowrun.RowError when it may not (a verdict that is
// not plaintext, a version other than postboxVersionRead, an undecided version), else the error of the gate or of
// the read as it came (a fact about this run, never a verdict).
func (s *storeCheck) check(m parse.MapContext) error {
	if !s.done {
		s.err, s.done = s.run(m), true
	}
	return s.err
}

func (s *storeCheck) run(m parse.MapContext) error {
	if !s.gated {
		in := m.Input()
		if in == nil || in.Primary.R == nil {
			return rowrun.Unmappable("the mapping context has no input")
		}
		// a MapContext carries no context of its own; the gate's reads are bounded (112 bytes and one WAL scan)
		g, err := gateLive(context.Background(), in)
		if err != nil {
			return err
		}
		if g.Verdict != vPlaintext {
			return rowrun.Unmappable("%s", gateReason(classifyPlace(in.Primary.Logical).app(), false, g).Reason)
		}
	}
	s.versionReads++
	row, found, err := m.Get(tableMeta, 1)
	if err != nil {
		return err
	}
	if !found {
		return rowrun.Unmappable("%s", reasonVersionUndecided)
	}
	col := m.Column(tableMeta, "value")
	if col < 0 {
		return rowrun.Unmappable("%s", reasonVersionUndecided)
	}
	b, isBlob := row.Blob(col)
	v, ok := postboxVersion(b)
	switch {
	case !isBlob || !ok:
		return rowrun.Unmappable("%s", reasonVersionUndecided)
	case v != postboxVersionRead:
		return rowrun.Unmappable("%s", reasonVersion(v))
	}
	return nil
}
