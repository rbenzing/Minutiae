package postbox

import (
	"errors"
	"fmt"
)

// Sentinels (plan 4I6 design section 7). Every *Error wraps exactly one of them.
var (
	// ErrTruncated: fewer bytes remain in the value or the enclosing object than a primitive,
	// a length or a declared length needs. Declared and Remaining say how many were needed and
	// how many remained.
	ErrTruncated = errors.New("postbox: truncated")
	// ErrBadKeyLength: a key length byte of 0x80 or more (negative to the app's Int8 read).
	ErrBadKeyLength = errors.New("postbox: bad key length")
	// ErrBadType: a value type byte above 13.
	ErrBadType = errors.New("postbox: bad value type")
	// ErrNegativeLength: a negative int32 length or count.
	ErrNegativeLength = errors.New("postbox: negative length")
	// ErrCount: a count above MaxElements, a count whose elements at their minimum size cannot
	// fit the bytes that remain (refused before the first element), or an object of more than
	// MaxFields fields.
	ErrCount = errors.New("postbox: count out of bounds")
	// ErrDepth: object nesting above MaxDepth.
	ErrDepth = errors.New("postbox: nesting too deep")
	// ErrSteps: more than MaxSteps fields and elements in one value.
	ErrSteps = errors.New("postbox: step budget exhausted")
	// ErrTooLarge: a value above MaxValue, refused before any read.
	ErrTooLarge = errors.New("postbox: value too large")
	// ErrNoBudget: no budget was given, or the caller's budget refused a charge.
	ErrNoBudget = errors.New("postbox: memory budget exhausted")
	// ErrInternal: a caller's misuse or a recovered panic; never expected for any input.
	ErrInternal = errors.New("postbox: internal error")
	// ErrRoot: the value does not begin with one field "_" of type Object.
	ErrRoot = errors.New("postbox: root is not the object field _")
	// ErrEntryType: a message entry whose type byte is not 0 (the app traps on any other).
	ErrEntryType = errors.New("postbox: message entry type is not 0")
	// ErrKeySize: a message key that is not exactly 20 bytes. Declared is 20 and Remaining the
	// bytes given.
	ErrKeySize = errors.New("postbox: message key is not 20 bytes")
	// ErrKind: a t6 media entry type or a t14 read-state kind other than 0 and 1, the only ones
	// the app writes (plan 4I6b, ruling PL4).
	ErrKind = errors.New("postbox: entry kind is not 0 or 1")
	// ErrIndexKeySize: a message-index (t4) key that is not exactly 16 bytes. Declared is 16 and
	// Remaining the bytes given.
	ErrIndexKeySize = errors.New("postbox: message index key is not 16 bytes")
	// ErrMediaIDSize: a MediaId that is not exactly 12 bytes. Declared is 12 and Remaining the
	// bytes given.
	ErrMediaIDSize = errors.New("postbox: media id is not 12 bytes")
)

// Error is the one error type of this package: the sentinel, the offset in the value where the
// failed read began and the path of the object or field being read.
type Error struct {
	Err    error
	Offset int
	Path   string
	// Declared and Remaining are set on ErrTruncated (the bytes the read needed: the declared
	// length, or the size of the primitive or header), on a count refused by ErrCount (the
	// declared count and the bytes that remained after it), and on ErrKeySize,
	// ErrIndexKeySize and ErrMediaIDSize (the size the app reads and the bytes given). Both
	// are 0 on every other error.
	Declared, Remaining int64
}

// Error names the sentinel, the offset and the path, and the declared value and the bytes that
// remained when they are set.
func (e *Error) Error() string {
	if e.Declared != 0 || e.Remaining != 0 {
		return fmt.Sprintf("%v at offset %d (path %q; declared %d, %d bytes remain)", e.Err, e.Offset, e.Path, e.Declared, e.Remaining)
	}
	return fmt.Sprintf("%v at offset %d (path %q)", e.Err, e.Offset, e.Path)
}

// Unwrap returns the sentinel.
func (e *Error) Unwrap() error { return e.Err }

// Budget is charged for every Field that Find or Elem returns; Value.Release frees the total.
type Budget interface {
	Alloc(n int64) error
	Free(n int64)
}
