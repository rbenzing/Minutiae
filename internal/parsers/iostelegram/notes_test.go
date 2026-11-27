package iostelegram_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// TestTelegramIOSStoreNotes (plan "Notes", rulings B9, F12, F14): tgios-main with its -wal gives every store note
// with the census values of the oracle; unmapped_tables names t1 and t13 as found, never a table the parser reads,
// counts or looks for, nor ft41's shadow tables. The run has no mapping step yet: it emits the notes and no error.
func TestTelegramIOSStoreNotes(t *testing.T) {
	f := parsertest.LoadFixture(t, "testdata", "tgios-main")
	res := parseOf(t, variantFiles(t, "tgios-main", true), appRemote, appLogical)
	if res.Err != nil || len(res.Records) != 0 {
		t.Fatalf("Parse: %v, %d records", res.Err, len(res.Records))
	}
	for _, k := range []string{
		"header_verdict", "header_source", "reserved_bytes", "postbox_version", "account", "rows.t2", "rows.t7", "rows.t16",
		"rows.t6", "rows.t14", "ft41_present", "unmapped_tables",
	} {
		want, ok := f.Expect.Notes[k]
		if !ok {
			t.Errorf("the oracle states no note %s", k)
		}
		if got := res.Notes[k]; got != want {
			t.Errorf("note %s = %q, oracle %q", k, got, want)
		}
	}
	if _, ok := res.Notes["rows.t4"]; ok {
		t.Error("rows.t4 is stated: tgios-main has no t4")
	}
	if res.Notes["place"] != "app_group" || res.Notes["table_count"] == "" {
		t.Errorf("place %q, table_count %q", res.Notes["place"], res.Notes["table_count"])
	}
	unmapped := strings.Split(res.Notes["unmapped_tables"], ",")
	for _, want := range []string{"t1", "t13"} {
		if !slices.Contains(unmapped, want) {
			t.Errorf("unmapped_tables %v lacks %s", unmapped, want)
		}
	}
	for _, n := range unmapped {
		if slices.Contains([]string{"t0", "t2", "t7", "t16", "t4", "t6", "t14", "ft41"}, n) || strings.HasPrefix(n, "ft41_") {
			t.Errorf("unmapped_tables names %s", n)
		}
	}
}

// TestTelegramIOSTwoAccountsAreKeptApart (Review Focus 2, design 9.1): tgios-main bundled at account-1 and account-2 of
// one container are two primaries, each matched by the app group glob, each its own job with its own account note.
func TestTelegramIOSTwoAccountsAreKeptApart(t *testing.T) {
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	g, err := parse.CompileGlob(p.Meta().Inputs[0].Globs[0])
	if err != nil {
		t.Fatal(err)
	}
	files := variantFiles(t, "tgios-main", true)
	for _, acct := range []string{"1", "2"} {
		remote, logical := appPath(testUUID, acct)
		if !g.Match(logical) {
			t.Errorf("the app group glob does not match %s", logical)
		}
		res := h.RunLenient(p, bundleOf(h, files, remote, logical).Input(h, p, false))
		if res.Err != nil || res.Notes["account"] != acct {
			t.Errorf("account-%s: %v, note account %q", acct, res.Err, res.Notes["account"])
		}
	}
}
