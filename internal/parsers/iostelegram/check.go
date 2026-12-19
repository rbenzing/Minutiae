package iostelegram

import (
	"context"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
)

// storeCheck is the check every ios.telegram mapping runs before it decodes a row (plan P7, P8, ruling B4): unless
// Parse already gated and checked the live view of the mapping's input (gated), the gate over that input and the
// table signature and version of a second view of it (plan 4I6b Task 1, design 6.1, ruling Q3: with a -wal or
// -journal companion Probe defers the signature to Parse, and the typed pass runs no Parse); then the Postbox version
// of t0 key 1 through the mapping context (and nothing else of t0: key 2 is never read, ruling C5). One storeCheck
// serves one Parse call or one Mappings() call, shared by their mappings, so every row of every mapping returns its
// answer before any decode. versionReads counts the reads of t0 key 1 through the mapping context (ruling F16:
// asserted without an env).
//
// The answer is computed once per input and kept with the input it was computed for (in), as are the once-per-run
// notes of failed lookups (noted) and the typed pass's answers for t4 and ft41_content (indexReason, plan 4I6c;
// contentReason, plan 4I6d): a row whose MapContext names another input computes the answer again and may note again,
// never reuses a verdict about another store (final review F1, the androidtelegram band check's precedent).
// A storeCheck serves one job and is driven from one goroutine (rowrun.Run and recrun.Run map rows in turn), so it
// holds no lock.
//
// Two costs follow from the MapContext, which carries no context.Context of its own (PL3: rowrun, recrun and sqlitedb
// stay unchanged): the typed pass's second view is opened under context.Background(), so a cancel of the job takes
// effect only once the check has returned (its reads are bounded: page 1, the schema, the signature tables'
// definitions, t0 key 1 and, for a schema read in part or one with ft41_content, one census); and that open charges the
// input's budget a second time while the runner's own view is open, and the census, which opens the files itself, a third
// time while both are, so under a tight budget the check fails with the budget error, a fatal error of the run, never an
// unmapped or skipped row.
type storeCheck struct {
	gated        *parse.Input // the input Parse gated before it opened it; nil for the typed pass
	in           *parse.Input // the input the kept answer is about
	done         bool
	err          error
	versionReads int
	noted        map[string]bool // the keys of the undecided-lookup notes the typed pass stated about in (ruling T10e: once per run)
	// the typed pass's answers for in: the reason every row of the table is unmapped with, "" when none
	indexReason   string // t4 (plan 4I6c)
	contentReason string // ft41_content (plan 4I6d)
}

// noteOnce states the note key, with text, unless this check stated it already about the same input.
func (s *storeCheck) noteOnce(m parse.MapContext, key, text string) {
	if s == nil || s.noted[key] {
		return
	}
	if s.noted == nil {
		s.noted = map[string]bool{}
	}
	s.noted[key] = true
	m.Note(key, text)
}

// newStoreCheck is the check of one Parse call over gated (Parse gated that input's live view before it opened it)
// or, with gated nil, of one Mappings() call (the typed pass gates and checks each input on its first row).
func newStoreCheck(gated *parse.Input) *storeCheck { return &storeCheck{gated: gated} }

// check is the kept answer for the input of m: nil when the store may be decoded, a *rowrun.RowError when it may not
// (a verdict that is not plaintext, a signature that is not the pin's, a version other than postboxVersionRead, an
// undecided version), else the error of the gate, the open or the read as it came (a fact about this run, never a
// verdict). An input other than the one the kept answer is about is checked anew.
func (s *storeCheck) check(m parse.MapContext) error {
	if in := m.Input(); !s.done || in != s.in {
		s.in, s.noted, s.indexReason, s.contentReason = in, nil, "", ""
		s.err, s.done = s.run(m, in), true
	}
	return s.err
}

func (s *storeCheck) run(m parse.MapContext, in *parse.Input) error {
	typed := s.gated == nil || in != s.gated
	want := int32(postboxVersionRead)
	if typed {
		if in == nil || in.Primary.R == nil {
			return rowrun.Unmappable("the mapping context has no input")
		}
		app := classifyPlace(in.Primary.Logical).app()
		// a MapContext carries no context of its own; the gate's reads are bounded (112 bytes and one WAL scan)
		g, err := gateLive(context.Background(), in)
		if err != nil {
			return err
		}
		if g.Verdict != vPlaintext {
			return rowrun.Unmappable("%s", gateReason(app, false, g).Reason)
		}
		sv, err := secondView(in)
		if err != nil {
			return err
		}
		if sv.Reason != "" {
			return rowrun.Unmappable("%s", sv.reason(app))
		}
		want, s.indexReason, s.contentReason = sv.Version, sv.IndexReason, sv.ContentReason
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
	case typed && v != want:
		// the second view read another version of the same store: two reads that disagree decide none
		return rowrun.Unmappable("%s", reasonVersionUndecided)
	case v != postboxVersionRead:
		return rowrun.Unmappable("%s", reasonVersion(v))
	}
	return nil
}

// secondView checks the table signature and the version of a second view of in, as Parse does (plan 4I6b Task 1),
// then, for a store that passes, the definitions of t4 (IndexReason, plan 4I6c design 6.3.2) and of the text index and
// its content table (ContentReason, plan 4I6d design 6.5), and releases it before returning: the verdict, else the error
// of the open or the read (a *secondViewError worded with the parser's name, ruling T1c-M3; a fact about this run, fatal
// to it).
func secondView(in *parse.Input) (storeVerdict, error) {
	files, err := filesOf(in)
	if err != nil {
		return storeVerdict{}, err
	}
	// a MapContext carries no context of its own; the reads are bounded by the input's budget
	ctx := context.Background()
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return storeVerdict{}, &secondViewError{err: err}
	}
	defer db.Release() // released before the first row is mapped: check returns before the mapping decodes
	schema := schemaOnce(ctx, files, in.Budget)
	sv, err := checkStore(ctx, db, schemaPartial(schema))
	if err == nil && sv.Reason == "" {
		sv.IndexReason, err = indexReason(ctx, db)
	}
	if err == nil && sv.Reason == "" {
		sv.ContentReason, err = contentReason(ctx, db, schema)
	}
	if err != nil {
		return storeVerdict{}, &secondViewError{err: err}
	}
	return sv, nil
}
