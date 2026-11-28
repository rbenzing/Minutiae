package iostelegram

import (
	"context"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
)

// storeCheck is the check every ios.telegram mapping runs before it decodes a row (plan P7, P8, ruling B4): unless
// Parse already gated the live view of the mapping's input (gated), the gate over that input, then the Postbox
// version of t0 key 1 (and nothing else of t0: key 2 is never read, ruling C5). One storeCheck serves one Parse call
// or one Mappings() call, shared by their mappings, so every row of every mapping returns its answer before any
// decode. versionReads counts the reads of t0 key 1 (ruling F16: asserted without an env).
//
// The answer is computed once per input and kept with the input it was computed for (in), as is the once-per-run
// live-key note (liveNoted): a row whose MapContext names another input computes the answer again and may note
// again, never reuses a verdict about another store (final review F1, the androidtelegram band check's precedent).
// A storeCheck serves one job and is driven from one goroutine (rowrun.Run and recrun.Run map rows in turn), so it
// holds no lock.
type storeCheck struct {
	gated        *parse.Input // the input Parse gated before it opened it; nil for the typed pass
	in           *parse.Input // the input the kept answer is about
	done         bool
	err          error
	versionReads int
	liveNoted    bool // the typed pass noted a failed live-key lookup on in (ruling T10e: once per run)
}

// newStoreCheck is the check of one Parse call over gated (Parse gated that input's live view before it opened it)
// or, with gated nil, of one Mappings() call (the typed pass gates each input on its first row).
func newStoreCheck(gated *parse.Input) *storeCheck { return &storeCheck{gated: gated} }

// check is the kept answer for the input of m: nil when the store may be decoded, a *rowrun.RowError when it may not
// (a verdict that is not plaintext, a version other than postboxVersionRead, an undecided version), else the error of
// the gate or of the read as it came (a fact about this run, never a verdict). An input other than the one the kept
// answer is about is checked anew.
func (s *storeCheck) check(m parse.MapContext) error {
	if in := m.Input(); !s.done || in != s.in {
		s.in, s.liveNoted = in, false
		s.err, s.done = s.run(m, in), true
	}
	return s.err
}

func (s *storeCheck) run(m parse.MapContext, in *parse.Input) error {
	if s.gated == nil || in != s.gated {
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
