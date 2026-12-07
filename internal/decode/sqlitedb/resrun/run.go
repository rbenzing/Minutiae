package resrun

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

var (
	// ErrUnknownMethod says a residue mapping names a method outside the method table (BaseConfidence).
	ErrUnknownMethod = errors.New("resrun: the residue method is not in the method table")
	// ErrMapping says a residue mapping is malformed: a name that is not [a-z0-9_]{1,32}, a name
	// another mapping of the run has, or a nil Run.
	ErrMapping = errors.New("resrun: malformed residue mapping")

	errNilInput = errors.New("resrun: no input or no emitter")
)

// MappingCounts counts what Run did with one residue mapping. Every finding (Versions) ends as exactly
// one of: a record handed to EmitRecovered (Emitted), an Unmapped call (Unmapped), or a skip (Skipped:
// its location did not resolve in the host's view or its facts failed Validate; never stamped).
type MappingCounts struct {
	Name                                 string
	Versions, Emitted, Unmapped, Skipped int64
}

// Report counts what Run did: one entry per mapping, in run order, and the skips of all of them.
type Report struct {
	Mappings []MappingCounts
	Skipped  int64
}

const (
	maxSkipWarnings = 100  // warnings about skipped findings; the rest are counted
	maxRunWarnings  = 1000 // the runner's own cap on forwarded library warnings
)

// Run opens the bundle's database (roles db, wal, journal) through sqlitedb, with one mapping context
// over it, and runs each residue mapping in order. Every finding a mapping hands to its sink is resolved
// in the runner's own view (plan 4I6d P5): the table, the row of that rowid, the column, a BLOB value and
// an offset inside it. A finding that resolves gets the facts of its live cell (factsOf) and is handed to
// out.EmitRecovered (a record) or out.Unmapped (a reason); one that does not, or whose facts fail
// Validate, is Skipped and warned about (the first 100), never stamped. A caller that must record every
// finding treats Report.Skipped > 0 as a run it cannot honour. Warn passes through to out.Warn.
//
// Every mapping and method is checked before anything is read (ErrMapping, ErrUnknownMethod). A mapping's
// returned error, a failure of the host emitter (even one the mapping dropped) and a failure of the
// mapping context (checked after each mapping: a mapping reads Column() == -1 as "the variant lacks the
// column", which is true only while the context is healthy) are fatal and name the mapping. The notes
// residue_versions.<name>, and unmapped_residue.<name> and invalid_residue.<name> when not zero, are
// written after a successful run. The view's library warnings are forwarded on failure too.
//
// Run never stamps a recovery fact on a record and never calls out.Emit. A mapping that panics is not
// caught here: the host recovers it.
func Run(ctx context.Context, in *parse.Input, out parse.RecoveryEmitter, residues []parse.ResidueMapping) (rep Report, err error) {
	if in == nil || out == nil {
		return rep, errNilInput
	}
	if err := checkMappings(residues); err != nil {
		return rep, err
	}
	files, err := filesOf(in)
	if err != nil {
		return rep, err
	}
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return rep, err
	}
	defer db.Release()
	// The library's warnings are the evidence of what could not be read; they are forwarded on failure
	// too (this defer runs before db.Release).
	defer func() {
		if werr := forwardWarnings(ctx, out, db.Warnings(), maxRunWarnings); err == nil {
			err = werr
		}
	}()
	r := &runner{ctx: ctx, out: out, mc: sqlitedb.NewContext(ctx, db, in, out)}
	defer r.mc.Close()
	for i, m := range residues {
		r.rep.Mappings = append(r.rep.Mappings, MappingCounts{Name: m.Name})
		confidence, _ := BaseConfidence(m.Method) // checked by checkMappings
		s := &sink{r: r, counts: i, method: m.Method, confidence: confidence}
		rerr := m.Run(ctx, r.mc, s)
		switch {
		case rerr != nil:
			return r.rep, fmt.Errorf("resrun: residue mapping %s: %w", m.Name, rerr)
		case s.err != nil:
			return r.rep, fmt.Errorf("resrun: residue mapping %s: %w", m.Name, s.err)
		case r.mc.Err() != nil:
			return r.rep, fmt.Errorf("resrun: residue mapping %s: the mapping context failed: %w", m.Name, r.mc.Err())
		}
	}
	r.mc.Close()
	r.notes()
	return r.rep, nil
}

// checkMappings refuses a malformed mapping or an unknown method before anything is read.
func checkMappings(ms []parse.ResidueMapping) error {
	seen := make(map[string]bool, len(ms))
	for _, m := range ms {
		switch {
		case !validName(m.Name):
			return fmt.Errorf("%w: name %q is not [a-z0-9_]{1,32}", ErrMapping, m.Name)
		case seen[m.Name]:
			return fmt.Errorf("%w: two mappings are named %q", ErrMapping, m.Name)
		case m.Run == nil:
			return fmt.Errorf("%w: mapping %s has no Run", ErrMapping, m.Name)
		}
		if _, ok := BaseConfidence(m.Method); !ok {
			return fmt.Errorf("%w: mapping %s names method %q", ErrUnknownMethod, m.Name, m.Method)
		}
		seen[m.Name] = true
	}
	return nil
}

func validName(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// filesOf is the bundle of the input: the primary artifact (role db), and the wal and journal artifacts
// when the input has them. Restated from recrun's filesOf, because recrun is in every SQLite parser's hash
// and is frozen: a companion artifact without a reader is an error, never a bundle without that file.
func filesOf(in *parse.Input) (sqlitedb.Files, error) {
	if in.Primary.R == nil {
		return sqlitedb.Files{}, errors.New("resrun: the primary artifact has no reader")
	}
	f := sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}
	if a, ok := in.Artifacts["wal"]; ok {
		if a.R == nil {
			return sqlitedb.Files{}, errors.New("resrun: the wal artifact has no reader")
		}
		f.WAL, f.WALSize = a.R, a.Size
	}
	if a, ok := in.Artifacts["journal"]; ok {
		if a.R == nil {
			return sqlitedb.Files{}, errors.New("resrun: the journal artifact has no reader")
		}
		f.Journal, f.JournalSize = a.R, a.Size
	}
	return f, nil
}

type runner struct {
	ctx context.Context
	out parse.RecoveryEmitter
	mc  *sqlitedb.Context
	rep Report
}

// sink is the parse.ResidueSink of one mapping. Its first failure (of the host emitter or of the view) is
// kept and returned by every later call, so a mapping that drops an error cannot hide it: Run returns it.
type sink struct {
	r          *runner
	counts     int // index into Report.Mappings
	method     string
	confidence int
	err        error
}

// Version resolves one finding and hands it to the host, or skips it.
func (s *sink) Version(ctx context.Context, f parse.Residue) error {
	if s.err != nil {
		return s.err
	}
	c := &s.r.rep.Mappings[s.counts]
	c.Versions++
	facts, why, err := s.r.resolve(f, s.method, s.confidence)
	switch {
	case err != nil:
		s.err = err
	case why != "":
		s.err = s.r.skip(ctx, c, f, why)
	case f.Record != nil:
		if s.err = s.r.out.EmitRecovered(ctx, *f.Record, facts); s.err == nil {
			c.Emitted++
		}
	default:
		if s.err = s.r.out.Unmapped(ctx, facts, f.Reason); s.err == nil {
			c.Unmapped++
		}
	}
	return s.err
}

// Warn passes a store-level failure through to the host.
func (s *sink) Warn(ctx context.Context, locator, reason string) error {
	if s.err != nil {
		return s.err
	}
	s.err = s.r.out.Warn(ctx, locator, reason)
	return s.err
}

// resolve locates finding f in the runner's view and computes its facts. why says why f does not resolve
// (it is then skipped); err is a failure of the view (fatal).
func (r *runner) resolve(f parse.Residue, method string, confidence int) (facts parse.RecoveredFacts, why string, err error) {
	switch {
	case f.Record == nil && f.Reason == "":
		return facts, "the finding is neither a record nor an unmapped reason", nil
	case f.Record != nil && f.Reason != "":
		return facts, "the finding is both a record and an unmapped reason", nil
	case f.Offset < 0:
		return facts, fmt.Sprintf("blob offset %d is negative", f.Offset), nil
	}
	pr, found, err := r.mc.Get(f.Table, f.Rowid)
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return facts, fmt.Sprintf("no table %q in the live schema", f.Table), nil
	case errors.Is(err, sqlitedb.ErrWithoutRowid), errors.Is(err, sqlitedb.ErrUnsupportedSchema):
		return facts, fmt.Sprintf("table %q cannot be read by rowid: %v", f.Table, err), nil
	case err != nil:
		return facts, "", fmt.Errorf("resrun: table %q rowid %d: %w", f.Table, f.Rowid, err)
	case !found:
		return facts, fmt.Sprintf("no row of rowid %d in table %q", f.Rowid, f.Table), nil
	}
	row, ok := pr.(sqlitedb.Row)
	if !ok {
		return facts, "", fmt.Errorf("resrun: the mapping context returned a %T", pr)
	}
	col := r.mc.Column(f.Table, f.Column)
	if col < 0 {
		if err := r.mc.Err(); err != nil {
			return facts, "", fmt.Errorf("resrun: table %q column %q: %w", f.Table, f.Column, err)
		}
		return facts, fmt.Sprintf("no column %q in table %q", f.Column, f.Table), nil
	}
	b, ok := row.Blob(col)
	switch {
	case !ok:
		// Blob answers false for NULL, another storage class and an unknown value (clipped, unread, ...): the
		// state names which, so an unknown value is never reported as a type fact.
		return facts, fmt.Sprintf("column %q of rowid %d in table %q is in state %s, not a readable BLOB", f.Column, f.Rowid, f.Table, row.State(col)), nil
	case f.Offset >= int64(len(b)):
		return facts, fmt.Sprintf("blob offset %d is outside the %d-byte value", f.Offset, len(b)), nil
	}
	facts = factsOf(row, f, method, confidence)
	if err := facts.Validate(); err != nil {
		return facts, err.Error(), nil
	}
	return facts, "", nil
}

// skip counts a finding that does not resolve; the first 100 of the run are warned about, the rest counted.
func (r *runner) skip(ctx context.Context, c *MappingCounts, f parse.Residue, why string) error {
	c.Skipped++
	r.rep.Skipped++
	if r.rep.Skipped > maxSkipWarnings {
		return nil
	}
	return r.out.Warn(ctx, Locator(f.Table, f.Rowid, f.Offset, "", 0), "residue skipped: "+why)
}

// notes reports the counts through the emitter, in mapping order.
func (r *runner) notes() {
	for _, c := range r.rep.Mappings {
		r.out.Note("residue_versions."+c.Name, strconv.FormatInt(c.Versions, 10))
		if c.Unmapped > 0 {
			r.out.Note("unmapped_residue."+c.Name, strconv.FormatInt(c.Unmapped, 10))
		}
		if c.Skipped > 0 {
			r.out.Note("invalid_residue."+c.Name, strconv.FormatInt(c.Skipped, 10))
		}
	}
	if over := r.rep.Skipped - maxSkipWarnings; over > 0 {
		r.out.Note("invalid_residue_warnings_dropped", strconv.FormatInt(over, 10))
	}
}

// forwardWarnings hands the library warnings of the view to the emitter, at most maxWarn of them, and notes
// how many were dropped. It is recrun's form (locator sqlite:file=<file>;page=<n>;offset=<n>, reason
// "<code>: <msg>"), restated because recrun is frozen; the single view's list is forwarded as it is, so no
// seen-set (and no sqlitefile import) is needed. Its own note key keeps it apart from recrun's in one job.
func forwardWarnings(ctx context.Context, out parse.RecoveryEmitter, ws []sqlitedb.Warning, maxWarn int) error {
	sent := 0
	for _, w := range ws {
		if sent >= maxWarn {
			break
		}
		sent++
		loc := fmt.Sprintf("sqlite:file=%s;page=%d;offset=%d", w.File, w.Page, w.Offset)
		if err := out.Warn(ctx, loc, w.Code+": "+w.Msg); err != nil {
			return err
		}
	}
	if dropped := len(ws) - sent; dropped > 0 {
		out.Note("residue_warnings_dropped", strconv.Itoa(dropped))
	}
	return nil
}
