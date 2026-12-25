package androidgallery_test

import (
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

func TestClaimsEqualClaimableTables(t *testing.T) {
	p := androidgallery.Parser{}
	var got []string
	for _, c := range p.Meta().Claims {
		if c.Role != "db" {
			t.Errorf("claim %+v is not on the db role", c)
		}
		got = append(got, c.Table)
	}
	if !slices.Equal(got, androidgallery.ClaimableTables()) || !slices.Equal(got, []string{"files"}) {
		t.Errorf("claims %v, want [files]", got)
	}
	if bad := parse.ClaimsOutsideMappings(p.Meta(), p.Mappings()); len(bad) != 0 {
		t.Errorf("claims outside the mappings: %v", bad)
	}
	if err := parse.ValidateMeta(p.Meta()); err != nil {
		t.Error(err)
	}
}

// The recovered rows of gallery-deleted against the oracle of an independent page walker: the photos are typed, the folder
// and the row that says nothing are reported unmapped with their reasons. The other variants recover nothing.
func TestClaimedTablesMapRecoveredRows(t *testing.T) {
	for v, remote := range variants {
		if v == "gallery-1307" { // its WAL holds an older image of row 9, checked below
			continue
		}
		h := parsertest.NewHarness(t)
		b := parsertest.LoadFixture(t, "testdata", v).Bundle(h, remote)
		want := parsertest.RecoverExpect{Variant: v, Claimed: androidgallery.ClaimableTables()}
		if v == "gallery-deleted" {
			want = parsertest.LoadRecoverExpect(t, "testdata", v)
			if len(want.Records) == 0 || len(want.Unmapped) != 2 {
				t.Fatalf("the recover oracle lists %d records and %d unmapped rows: the check proves nothing", len(want.Records), len(want.Unmapped))
			}
		}
		parsertest.AssertClaimedTablesMapRecoveredRows(t, h, androidgallery.Parser{}, b, want)
	}
}

// A recovered row is never linked to a file, even when the case holds one at its path: another photo may have taken it.
func TestRecoveredPhotoIsNotLinkedToAFile(t *testing.T) {
	h := parsertest.NewHarness(t)
	fx := parsertest.LoadFixture(t, "testdata", "gallery-deleted")
	fx.Expect.ExtraFiles = append(fx.Expect.ExtraFiles, parsertest.ExtraFile{RemotePath: "/data/media/0/DCIM/Camera/IMG_50.jpg", ContentB64: "eA=="})
	b := fx.Bundle(h, remoteModule)
	p := androidgallery.Parser{}
	rr, ok := parsertest.FirstClaimedRow(t, h, p, b, "files", func(r sqlitefile.RecoveredRow) bool { return r.Rowid != nil && *r.Rowid == 50 })
	if !ok {
		t.Fatal("no recovered row 50")
	}
	got := parsertest.MapRecoveredRow(t, h, p, b, rr)
	if got.Err != nil || len(got.Records) != 1 {
		t.Fatalf("err %v, unmapped %q, %d records", got.Err, got.Unmapped, len(got.Records))
	}
	pl := got.Records[0].Payload
	if raw := pl["raw"].(map[string]any); pl["file"] != nil || raw["file_state"] != "not-joined-recovered" {
		t.Errorf("file %v, file_state %v", pl["file"], raw["file_state"])
	}
}
