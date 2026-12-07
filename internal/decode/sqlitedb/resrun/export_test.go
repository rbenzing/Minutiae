package resrun

import (
	"context"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

// MaxRunWarnings is the cap on forwarded library warnings.
const MaxRunWarnings = maxRunWarnings

// ForwardWarnings is forwardWarnings with the cap given.
func ForwardWarnings(ctx context.Context, out parse.RecoveryEmitter, ws []sqlitedb.Warning, maxWarn int) error {
	return forwardWarnings(ctx, out, ws, maxWarn)
}
