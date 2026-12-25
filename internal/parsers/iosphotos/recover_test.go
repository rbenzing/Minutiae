package iosphotos_test

import (
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

func TestClaimsEqualClaimableTables(t *testing.T) {
	p := iosphotos.Parser{}
	var got []string
	for _, c := range p.Meta().Claims {
		if c.Role != "db" {
			t.Errorf("claim %+v is not on the db role", c)
		}
		got = append(got, c.Table)
	}
	if !slices.Equal(got, iosphotos.ClaimableTables()) || !slices.Equal(got, []string{"ZASSET", "ZGENERICASSET"}) {
		t.Errorf("claims %v", got)
	}
	if bad := parse.ClaimsOutsideMappings(p.Meta(), p.Mappings()); len(bad) != 0 {
		t.Errorf("claims outside the mappings: %v", bad)
	}
	if err := parse.ValidateMeta(p.Meta()); err != nil {
		t.Error(err)
	}
}

// The recovered rows of the two deleted variants against the oracle of an independent page walker. The variants with neither a
// deletion nor a WAL recover nothing.
func TestClaimedTablesMapRecoveredRows(t *testing.T) {
	for _, v := range variants() {
		if v == "photos-17" { // its WAL holds an older image of row 2
			continue
		}
		h := parsertest.NewHarness(t)
		b := parsertest.LoadFixture(t, "testdata", v).BundleIOSBackup(h, domain, rel)
		want := parsertest.RecoverExpect{Variant: v, Claimed: iosphotos.ClaimableTables()}
		if v == "photos-deleted" || v == "photos-deleted-12" {
			want = parsertest.LoadRecoverExpect(t, "testdata", v)
			if len(want.Records) != 8 {
				t.Fatalf("the recover oracle lists %d records: the check proves nothing", len(want.Records))
			}
		}
		parsertest.AssertClaimedTablesMapRecoveredRows(t, h, iosphotos.Parser{}, b, want)
	}
}

// A recovered row uses neither the attributes that still exist under its key nor the file that lies at its path.
func TestRecoveredPhotoJoinsNothing(t *testing.T) {
	h := parsertest.NewHarness(t)
	b := parsertest.LoadFixture(t, "testdata", "photos-deleted").BundleIOSBackup(h, domain, rel)
	p := iosphotos.Parser{}
	rr, ok := parsertest.FirstClaimedRow(t, h, p, b, "ZASSET", func(r sqlitefile.RecoveredRow) bool { return r.Rowid != nil && *r.Rowid == 50 })
	if !ok {
		t.Fatal("no recovered row 50")
	}
	got := parsertest.MapRecoveredRow(t, h, p, b, rr)
	if got.Err != nil || len(got.Records) != 1 {
		t.Fatalf("err %v, unmapped %q, %d records", got.Err, got.Unmapped, len(got.Records))
	}
	pl := got.Records[0].Payload
	r := pl["raw"].(map[string]any)
	if pl["path"] != "DCIM/100APPLE/IMG_0001.HEIC" || pl["file"] != nil || pl["original_name"] != nil ||
		r["file_state"] != "not-joined-recovered" || r["attributes_state"] != "not-joined-recovered" {
		t.Errorf("payload %v", pl)
	}
}
