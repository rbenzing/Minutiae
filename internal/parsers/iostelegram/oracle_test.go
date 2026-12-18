package iostelegram_test

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// TestIOSTelegramMatchesOracle (design 15, plan Tasks 7-9, ruling F6; plan 4I6b ruling F14 adds the app-faithful
// tgios-securedelete; plan 4I6c Task 5 adds tgios-indextrace, plan 4I6d Task 8 the five text-index variants):
// tgios-main, tgios-hostile, tgios-securedelete, tgios-indextrace and ftsVariants, bundled at account-9876543210 of
// one app group container with their -wal, give the independent oracle's records of every type and table (the t7
// messages and calls in rowid order, then the t2 contacts by key, each compared whole), all its warnings (the per-row
// t2 warnings, the reader's, then the entry, object and peer summaries) and all its notes.
func TestIOSTelegramMatchesOracle(t *testing.T) {
	for _, variant := range append([]string{"tgios-main", "tgios-hostile", "tgios-securedelete", "tgios-indextrace"}, ftsVariants...) {
		t.Run(variant, func(t *testing.T) {
			f := parsertest.LoadFixture(t, "testdata", variant)
			h := parsertest.NewHarness(t)
			p := iostelegram.Parser{}
			b := bundleOf(h, variantFiles(t, variant, true), appRemote, appLogical)
			res := h.RunLenient(p, b.Input(h, p, false))
			parsertest.AssertMatchesOracle(t, res, b, f.Expect)
			for k, v := range f.Expect.Notes { // AssertMatchesOracle compares only the notes it can place in a table
				if res.Notes[k] != v {
					t.Errorf("note %s = %q, the oracle expects %q", k, res.Notes[k], v)
				}
			}
		})
	}
}
