package fts5

import (
	"errors"
	"fmt"
)

// Limits (plan 4I6d design section 6.1). They are constants: Opts may narrow the step and entry
// limits, never widen them.
const (
	// MaxBlob is the largest %_data record read (1 MiB); a larger one is ErrTooLarge before any
	// read. The engine caps a page at 64 KiB (FTS5_MAX_PAGE_SIZE, sqlite3.c:251946), and a merged
	// leaf may pass the page size by a few bytes (fts5WriteAppendPoslistData copies whole
	// varints, sqlite3.c:261511-261539), so the bound is the record's own length, never pgsz.
	MaxBlob = 1 << 20
	// MaxLevels and MaxSegments are the engine's decode bound FTS5_MAX_SEGMENT
	// (sqlite3.c:248293, applied at :258072-258075).
	MaxLevels   = 2000
	MaxSegments = 2000
	// MaxTerm is FTS5_MAX_TOKEN_SIZE (sqlite3.c:248281) plus the '0' prefix byte.
	MaxTerm = 32769
	// MaxSteps bounds the work of one read: every page loaded and every term, rowid and position
	// read is one step.
	MaxSteps = 20_000_000
	// MaxResidueEntries bounds the superseded entries, delete markers included, one resolution
	// takes, and the live entries CurrentEntries keeps (plan 4I6d Task 6, ruling T6a).
	MaxResidueEntries = 1_000_000
)

// Sentinels. Every *Error wraps exactly one of them.
var (
	// ErrTruncated: a record ends before a varint, a header, a term or a poslist it declares; a
	// term with no doclist; a poslist cut at the segment's last leaf.
	ErrTruncated = errors.New("fts5: truncated")
	// ErrVarint: a varint whose value does not fit the 32-bit field it encodes (above 2^31-1),
	// or a zero varint where a detail=full poslist holds a position (every position is stored
	// plus 2 and a column marker is 1, sqlite3.c:257075-257091).
	ErrVarint = errors.New("fts5: varint out of range")
	// ErrCount: a number out of its range or a total that does not add up: more than MaxLevels
	// levels or MaxSegments segments, level totals not summing to the segment count, a segment
	// id outside 1..65535, a level merging more segments than it holds, a merge in progress
	// where none can be, a prefix length past the previous term, a term above MaxTerm bytes, a
	// position above 2^31-1.
	ErrCount = errors.New("fts5: count out of bounds")
	// ErrTooLarge: a record above MaxBlob, refused before any read.
	ErrTooLarge = errors.New("fts5: record too large")
	// ErrOrder: something that must increase does not: terms in a segment, rowids in a doclist
	// (a delta of 0, a delta past the largest rowid, a page's literal rowid not after the
	// previous one), a segment whose last page precedes its first or whose first page is 0
	// while its last is not, a segment id listed twice, a rowid before any term of the segment.
	ErrOrder = errors.New("fts5: out of order")
	// ErrColumn: a poslist column at or above Opts.Columns, a column that does not increase, or a
	// column marker with no position after it.
	ErrColumn = errors.New("fts5: bad poslist column")
	// ErrPrefix: a term whose first byte is not '0' (FTS5_MAIN_PREFIX, sqlite3.c:256973): an
	// index the pinned table does not declare.
	ErrPrefix = errors.New("fts5: term is not of the main index")
	// ErrFooter: page header or footer offsets outside the page data or not increasing, or
	// page bytes that belong to no entry.
	ErrFooter = errors.New("fts5: bad page header or footer")
	// ErrPage: a leaf the structure names that the page source does not hold.
	ErrPage = errors.New("fts5: leaf page missing")
	// ErrStructureV2: a V2 structure record (sqlite3.c:256997), written only by
	// contentless_delete tables: not the pinned table form.
	ErrStructureV2 = errors.New("fts5: V2 structure record")
	// ErrSteps: more than the step limit (MaxSteps or Opts.StepLimit).
	ErrSteps = errors.New("fts5: step limit reached")
	// ErrLimit: more superseded entries (Resolve, delete markers included) or kept live entries
	// (CurrentEntries) than the entry limit (MaxResidueEntries or
	// Opts.EntryLimit). A cap, not hostile input: kept apart from ErrCount (plan 4I6d F5).
	ErrLimit = errors.New("fts5: entry limit reached")
	// ErrNoBudget: no budget was given, or the caller's budget refused a charge.
	ErrNoBudget = errors.New("fts5: memory budget exhausted")
	// ErrInternal: a caller's misuse (an Opts limit above its constant, a segment ParseStructure
	// never returns) or a recovered panic; never expected for any input.
	ErrInternal = errors.New("fts5: internal error")
)

// Error is the one error type of this package: the sentinel, the %_data rowid of the record
// being read, the byte offset in it where the failed read began and the part being read.
type Error struct {
	Err    error
	Rowid  int64
	Offset int
	Path   string
}

// Error names the sentinel, the record and the offset.
func (e *Error) Error() string {
	return fmt.Sprintf("%v at %%_data rowid %d offset %d (%s)", e.Err, e.Rowid, e.Offset, e.Path)
}

// Unwrap returns the sentinel.
func (e *Error) Unwrap() error { return e.Err }

func fail(err error, rowid int64, off int, path string) *Error {
	return &Error{Err: err, Rowid: rowid, Offset: off, Path: path}
}
