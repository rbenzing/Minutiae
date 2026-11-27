package iostelegram

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
)

// TestTelegramIOSPlaces (design 9.1, Q9, 4I-R21): both globs compile and match their paths and classifyPlace agrees
// with them; accounts-metadata and a store one directory too high match neither; the account is the digits as
// written (1 to 20), else undecided; a -wal path is never a primary.
func TestTelegramIOSPlaces(t *testing.T) {
	globs := Parser{}.Meta().Inputs[0].Globs
	if len(globs) != 2 {
		t.Fatalf("%d primary globs, want 2", len(globs))
	}
	var gs []*parse.Glob
	for _, g := range globs {
		c, err := parse.CompileGlob(g)
		if err != nil {
			t.Fatalf("%s: %v", g, err)
		}
		gs = append(gs, c)
	}
	matches := func(p string) bool { return gs[0].Match(p) || gs[1].Match(p) }
	ag := appGroupRoot + "ABCD-1234/telegram-data/"
	dom := "ios:" + domainTelegram + "/telegram-data/"
	digits20 := strings.Repeat("9", 20)
	for _, c := range []struct {
		path     string
		place    place
		account  string
		globHits bool
	}{
		{ag + "account-1/postbox/db/db_sqlite", placeAppGroup, "1", true},
		{ag + "account-" + digits20 + "/postbox/db/db_sqlite", placeAppGroup, digits20, true},
		{ag + "account-007/postbox/db/db_sqlite", placeAppGroup, "007", true},
		{ag + "account-12a/postbox/db/db_sqlite", placeAppGroup, "undecided", true},
		{ag + "account-" + digits20 + "1/postbox/db/db_sqlite", placeAppGroup, "undecided", true},
		{dom + "account-9876543210/postbox/db/db_sqlite", placeDomain, "9876543210", true},
		{ag + "accounts-metadata/db/db_sqlite", placeOther, "", false},
		{ag + "accounts-metadata/postbox/db/db_sqlite", placeOther, "", false},
		{ag + "account-1/postbox/db_sqlite", placeOther, "", false},
		{ag + "account-1/postbox/db/db_sqlite-wal", placeOther, "", false},
		{ag + "account-1/postbox/db/db_sqlite-journal", placeOther, "", false},
		{dom + "account-1/postbox/db/db_sqlite-wal", placeOther, "", false},
		{ag + "account-1/x/postbox/db/db_sqlite", placeOther, "", false},
		{appGroupRoot + "A/B/telegram-data/account-1/postbox/db/db_sqlite", placeOther, "", false},
		{"ios:HomeDomain/Documents/db_sqlite", placeOther, "", false},
	} {
		got := classifyPlace(c.path)
		if got.Place != c.place || got.Account != c.account {
			t.Errorf("%s: %+v, want place %d account %q", c.path, got, c.place, c.account)
		}
		if m := matches(c.path); m != c.globHits {
			t.Errorf("%s: the globs match %v, want %v", c.path, m, c.globHits)
		}
	}
	// "account-" with no id is undecided, never an account
	if got := classifyPlace(ag + "account-/postbox/db/db_sqlite"); got.Place != placeAppGroup || got.Account != accountUndecided {
		t.Errorf("account-: %+v, want the app group and account undecided", got)
	}
	if p := classifyPlace(ag + "account-1/postbox/db/db_sqlite"); p.Container != appGroupRoot+"ABCD-1234" || p.note() != "app_group" || p.accountNote() != "1" {
		t.Errorf("app group: %+v", p)
	}
	if p := classifyPlace(dom + "account-1/postbox/db/db_sqlite"); p.Container != "ios:"+domainTelegram || p.note() != "backup_domain" {
		t.Errorf("domain: %+v", p)
	}
	if p := classifyPlace("ios:x"); p.note() != "other" || p.accountNote() != "unknown" || p.app() {
		t.Errorf("other: %+v", p)
	}
}
