package iostelegram_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// TestTelegramIOSStoreNotes (plan "Notes", rulings B9, F12, F14): tgios-main with its -wal gives every store note
// with the census values of the oracle; unmapped_tables names t1, t13 and t18 (t18 until plan 4I6c Task 11) as
// found, never a table the parser reads, counts or looks for, nor ft41's shadow tables; plan 4I6b Task 6 adds
// t6_unreferenced (B2).
func TestTelegramIOSStoreNotes(t *testing.T) {
	f := parsertest.LoadFixture(t, "testdata", "tgios-main")
	res := parseOf(t, variantFiles(t, "tgios-main", true), appRemote, appLogical)
	if res.Err != nil {
		t.Fatalf("Parse: %v", res.Err)
	}
	for _, k := range []string{
		"header_verdict", "header_source", "reserved_bytes", "postbox_version", "account", "rows.t2", "rows.t7", "rows.t16",
		"rows.t6", "rows.t14", "ft41_present", "unmapped_tables", "t6_unreferenced",
	} {
		want, ok := f.Expect.Notes[k]
		if !ok {
			t.Errorf("the oracle states no note %s", k)
		}
		if got := res.Notes[k]; got != want {
			t.Errorf("note %s = %q, oracle %q", k, got, want)
		}
	}
	// plan 4I6b Task 4 (ruling PL2): the filler rows became the scenario's MR1-MR8 and RS1-RS5
	// plan 4I6c Task 5: MR9, the t6 Direct poll M64 names
	if res.Notes["rows.t6"] != "9" || res.Notes["rows.t14"] != "5" {
		t.Errorf("rows.t6 %q, rows.t14 %q, want 9 and 5", res.Notes["rows.t6"], res.Notes["rows.t14"])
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

// TestTelegramIOSTwoAccountsAreKeptApart (Review Focus 2, design 9.1; extended in plan Task 7): tgios-main bundled at
// account-1 and account-2 of one container are two primaries, each matched by the app group glob, each its own job with
// its own account note; each job's records carry its own raw.account, and no record of one job equals the other's but
// for the account: the two are never merged.
func TestTelegramIOSTwoAccountsAreKeptApart(t *testing.T) {
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	g, err := parse.CompileGlob(p.Meta().Inputs[0].Globs[0])
	if err != nil {
		t.Fatal(err)
	}
	files := variantFiles(t, "tgios-main", true)
	var jobs [][]records.Record
	for _, acct := range []string{"1", "2"} {
		remote, logical := appPath(testUUID, acct)
		if !g.Match(logical) {
			t.Errorf("the app group glob does not match %s", logical)
		}
		res := h.RunLenient(p, bundleOf(h, files, remote, logical).Input(h, p, false))
		if res.Err != nil || res.Notes["account"] != acct {
			t.Errorf("account-%s: %v, note account %q", acct, res.Err, res.Notes["account"])
		}
		if len(res.Records) == 0 {
			t.Fatalf("account-%s: no record", acct)
		}
		for _, r := range res.Records {
			if got := rawOf(r)["account"]; got != acct {
				t.Errorf("account-%s: %s carries raw.account %v", acct, r.Locator, got)
			}
		}
		jobs = append(jobs, res.Records)
	}
	if len(jobs[0]) != len(jobs[1]) {
		t.Fatalf("%d and %d records", len(jobs[0]), len(jobs[1]))
	}
	for i := range jobs[0] {
		a, b := jobs[0][i].Payload, jobs[1][i].Payload
		if reflect.DeepEqual(a, b) {
			t.Errorf("record %d is equal in both jobs", i)
		}
		if !reflect.DeepEqual(withoutAccount(a), withoutAccount(b)) {
			t.Errorf("record %d differs between the jobs beyond raw.account", i)
		}
	}
}

// withoutAccount is a payload without raw.account.
func withoutAccount(p map[string]any) map[string]any {
	out := maps.Clone(p)
	raw := maps.Clone(rawOfPayload(p))
	delete(raw, "account")
	out["raw"] = raw
	return out
}
