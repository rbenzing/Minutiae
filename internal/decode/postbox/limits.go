package postbox

// Limits (plan 4I6 design section 7). They are constants, never parameters a caller can widen.
const (
	// MaxValue is the largest value read (16 MiB); a larger one is ErrTooLarge before any read.
	MaxValue = 16 << 20
	// MaxDepth is the deepest object nesting checked; the root object is depth 1.
	MaxDepth = 32
	// MaxElements is the largest count of an array or dictionary.
	MaxElements = 100_000
	// MaxFields is the most fields one object holds.
	MaxFields = 4096
	// MaxSteps is the work budget of one value: every field and every element walked is one step.
	MaxSteps = 1_000_000
)

// FieldOverhead is the fixed part of what one returned Field charges to the budget (the Field
// itself, 152 bytes on 64-bit, less the share the path's own charge leaves uncharged; the gap is
// the liveFactor of the budget test, as in decode/tl). Each Field also charges its path's length.
const FieldOverhead = 128
