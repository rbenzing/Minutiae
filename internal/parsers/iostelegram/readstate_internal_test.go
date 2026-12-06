package iostelegram

import (
	"errors"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
)

// countingCtx is a fuzzCtx that counts its Gets.
type countingCtx struct {
	*fuzzCtx
	gets int
}

func (c *countingCtx) Get(table string, rowid int64) (parse.Row, bool, error) {
	c.gets++
	return c.fuzzCtx.Get(table, rowid)
}

// TestTelegramIOSReadCacheWithoutBudget (plan 4I6b ruling T10b M1): a read-state cache with no budget refuses every
// lookup with postbox.ErrNoBudget before any t14 Get, whatever t14 would answer (a row, a clean miss, a missing table,
// a damaged table), and never panics.
func TestTelegramIOSReadCacheWithoutBudget(t *testing.T) {
	for rmode := range byte(4) {
		m := &countingCtx{fuzzCtx: &fuzzCtx{rmode: rmode}}
		e := &env{stats: newCounters()}
		c := newReadCache(nil)
		_, err := c.get(m, e, 1)
		if !errors.Is(err, postbox.ErrNoBudget) {
			t.Errorf("rmode %d: err %v, want ErrNoBudget", rmode, err)
		}
		if m.gets != 0 || e.stats.readStateGets != 0 {
			t.Errorf("rmode %d: %d Gets, %d counted; want none", rmode, m.gets, e.stats.readStateGets)
		}
		if len(c.m) != 0 {
			t.Errorf("rmode %d: %d cached entries, want none", rmode, len(c.m))
		}
	}
}
