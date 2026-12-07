package parse

import (
	"context"

	"github.com/rbenzing/minutiae/internal/records"
)

// OriginLiveStructure is the origin of a residue finding (plan 4I6d, ruling Q1): superseded or deleted
// content that a live row's structure still holds (an FTS5 segment leaf, for one), not a row of the
// database's history. Its facts name the live cell that holds it (RecoveredFacts.Validate).
const OriginLiveStructure = "live-structure"

// Residue is one finding of a residue mapping: content at a byte offset inside a BLOB value of a live
// row (Table, Column, Rowid, Offset), with the relation the mapping decided. Record set means the
// finding is a record; Record nil means it is not mapped, for Reason. The host resolves the location in
// its own view of the database and stamps the facts: a finding whose location does not resolve is
// skipped, never stamped. Notes are added to the facts' notes. A residue mapping never sets Deleted,
// Recovery or Confidence on the Record: only the host stamps them.
type Residue struct {
	Table, Column string
	Rowid, Offset int64
	Relation      string
	Record        *records.Record
	Reason        string
	Notes         []string
}

// ResidueSink receives the findings of a residue mapping. Version hands one finding over; Warn reports
// a store-level failure at a locator. An error from either is fatal to the mapping's Run.
type ResidueSink interface {
	Version(ctx context.Context, r Residue) error
	Warn(ctx context.Context, locator, reason string) error
}

// ResidueMapping is one residue reader of a parser: Name names it in the host's notes
// ([a-z0-9_]{1,32}), Method is the recovery method of its findings (one of the host runner's method
// table), and Run reads the live view through m and hands its findings to out. Run is pure: a function
// of m only.
type ResidueMapping struct {
	Name, Method string
	Run          func(ctx context.Context, m MapContext, out ResidueSink) error
}

// ResidueMapper is a Parser that declares residue mappings, run by the host in the typed recovery job.
type ResidueMapper interface {
	Parser
	Residues() []ResidueMapping
}
