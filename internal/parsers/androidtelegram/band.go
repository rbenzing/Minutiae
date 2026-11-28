package androidtelegram

import (
	"context"
	"fmt"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
)

// bandCheck is the check every mapping runs before it decodes a row (plan 4I6, ruling B4): the live view of the
// mapping's input must hold the signature and a user version in the band 64-181, as Parse requires before any mapping
// runs. With a -wal or -journal companion Probe defers every schema finding to Parse, so the typed pass, which runs
// no Parse, would otherwise decode the recovered rows of an out-of-band store under the band's conventions. One
// bandCheck serves one Mappings() call, shared by its three mappings, so every row of every mapping returns its answer
// before any decode; Parse, which checked the live view itself, passes a check already done for its input.
//
// The answer is computed once per input and kept with the input it was computed for (in): a row whose MapContext
// names another input computes it again, never reuses a verdict about another store. A Mappings() slice serves one
// job and is driven from one goroutine (recrun.Run and rowrun.Run map rows in turn), so the check holds no lock.
//
// Two costs follow from the MapContext, which carries no context.Context of its own (PL3: rowrun, recrun and sqlitedb
// stay unchanged): the check opens a second view of the database under context.Background(), so a cancel of the job
// takes effect only once the check has returned (its reads are bounded: page 1, the schema and, for a schema read in
// part, one census); and that open charges the input's budget a second time while the runner's own view is open, so
// under a tight budget the check fails with the budget error, a fatal error of the run, never an unmapped or skipped
// row.
type bandCheck struct {
	in   *parse.Input // the input the kept answer is about
	done bool
	err  error
}

// checkedBand is the check of one Parse call over in: done, with no refusal (checkLiveView already ran on in).
func checkedBand(in *parse.Input) *bandCheck { return &bandCheck{in: in, done: true} }

// check is the kept answer for the input of m: nil when the store may be decoded, a *rowrun.RowError naming the
// refusal (the reason of Probe for the same finding), else the error of the open or the read as it came (a fact
// about this run, never a verdict). An input other than the one the kept answer is about is checked anew.
func (c *bandCheck) check(m parse.MapContext) error {
	if in := m.Input(); !c.done || in != c.in {
		c.in, c.err, c.done = in, c.run(in), true
	}
	return c.err
}

func (c *bandCheck) run(in *parse.Input) error {
	if in == nil || in.Primary.R == nil {
		return rowrun.Unmappable("the mapping context has no input")
	}
	files, err := filesOf(in)
	if err != nil {
		return err
	}
	// a MapContext carries no context of its own; the reads are bounded by the input's budget
	ctx := context.Background()
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return fmt.Errorf("android.telegram: %w", err)
	}
	defer db.Release() // released before the first row is mapped: check returns before the mapping decodes
	pl, _ := classifyPlace(in.Primary.Logical)
	reason, _, err := liveBand(ctx, db, pl == placeApp, censusPartial(ctx, files, in.Budget))
	switch {
	case err != nil:
		return fmt.Errorf("android.telegram: %w", err)
	case reason != "":
		return rowrun.Unmappable("%s", reason)
	}
	return nil
}

// censusPartial is the lazy answer to "was the schema read only in part": one census of files, taken when first
// asked and kept.
func censusPartial(ctx context.Context, files sqlitedb.Files, budget sqlitedb.Budget) func() (bool, error) {
	var part *bool
	return func() (bool, error) {
		if part == nil {
			rep, err := census.Take(ctx, files, budget, nil)
			if err != nil {
				return false, err
			}
			p := rep.SchemaSkipped > 0
			part = &p
		}
		return *part, nil
	}
}

// liveBand checks the live view's signature and user version (B4, 4I4-P8) in checkLiveView's order: at the app path
// the band first (the loud rule), elsewhere the signature first and the band only once it is present (4I3 final review
// I1). A refusal is stated twice: reason, the reason of Probe for the same finding, and parseErr, the error Parse
// returns for it (nil when Parse instead states the store not applicable: a signature away from the app path that is
// absent or undecided). err is a fact about this run (budget, context, I/O), never a refusal. All empty: decodable.
func liveBand(ctx context.Context, db *sqlitedb.DB, app bool, partial func() (bool, error)) (reason string, parseErr, err error) {
	v := db.Info().Header.UserVersion
	if app && !inBand(v) {
		return reasonVersion(v), fmt.Errorf("%w (user version %d)", ErrUnsupportedVersion, v), nil
	}
	sig, err := readSignature(ctx, db, partial)
	if err != nil {
		return "", nil, err
	}
	switch {
	case sig.state == sigUndecided && app && sig.damage != nil:
		return sig.why(), fmt.Errorf("android.telegram: %w", sig.damage), nil
	case sig.state == sigUndecided && app:
		return sig.why(), ErrSchemaIncomplete, nil
	case sig.state == sigAbsent && app:
		return reasonNoMessageTable, ErrNoMessageTable, nil
	case sig.state == sigUndecided:
		// elsewhere an undecided signature is not applicable with its own reason, never the decided absence (review I1)
		return sig.why(), nil, nil
	case sig.state == sigAbsent:
		return reasonNotTelegram, nil, nil // a database of another kind
	}
	if !inBand(v) {
		return reasonVersion(v), fmt.Errorf("%w (user version %d)", ErrUnsupportedVersion, v), nil
	}
	return "", nil, nil
}
