package artparse

import (
	"fmt"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
)

// TestFailureReasonOfADecoderBudgetRefusal (plan 4I6c ruling T11c): a decoder's own budget sentinel (postbox's, which
// does not wrap parse.ErrBudget) alone is "parser failed"; the fatal error ios.telegram returns for a refused field
// read wraps parse.ErrBudget beside it, and the host gives the memory-budget reason for it.
func TestFailureReasonOfADecoderBudgetRefusal(t *testing.T) {
	const budget = "memory budget exceeded (raise --mem-budget)"
	refusal := &postbox.Error{Err: postbox.ErrNoBudget, Offset: 11, Path: "_.d"}
	wrapped := fmt.Errorf("ios.telegram: a refused budget reading key %q: %w: %w", "d", parse.ErrBudget, refusal)
	if got := failureReason(wrapped); got != budget {
		t.Errorf("failureReason(%v) = %q, want %q", wrapped, got, budget)
	}
	if got := failureReason(refusal); got == budget {
		t.Errorf("failureReason(%v) = %q: the decoder's sentinel alone is not parse.ErrBudget", refusal, got)
	}
}
