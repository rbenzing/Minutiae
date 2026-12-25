package iosphotos_test

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

const (
	pulledRemote  = "/PhotoData/Photos.sqlite"
	pulledLogical = "ios:MediaDomain/PhotoData/Photos.sqlite"
)

// FuzzParseIOSPhotos mutates whole libraries and requires the contract to hold: no panic, no refused record and only typed
// errors. The seeds run under go test; go test -fuzz is run by hand.
func FuzzParseIOSPhotos(f *testing.F) {
	for _, v := range []string{"photos-12", "photos-17", "photos-deleted", noAsset} {
		fx := parsertest.LoadFixture(f, "testdata", v)
		if len(fx.Files["db"]) > 64<<10 {
			f.Fatalf("seed %s is %d bytes: too large to explore", v, len(fx.Files["db"]))
		}
		f.Add(fx.Files["db"], fx.Files["wal"], []byte(nil))
	}
	f.Fuzz(func(t *testing.T, db, wal, journal []byte) {
		parsertest.FuzzParseIOS(t, iosphotos.Parser{}, pulledRemote, pulledLogical, db, wal, journal)
	})
}

// A library cut anywhere gives a typed error or fewer rows with a warning, never fewer rows in silence.
func TestTruncatedLibraryIsStated(t *testing.T) {
	db := parsertest.LoadFixture(t, "testdata", "photos-15").Files["db"]
	p, stated := iosphotos.Parser{}, 0
	whole := len(records(t, "photos-15"))
	for cut := len(db) - 4096; cut > 0; cut -= 4096 {
		h := parsertest.NewHarness(t)
		b := parsertest.Fixture{Files: map[string][]byte{"db": db[:cut]}}.BundleIOS(h, pulledRemote, pulledLogical)
		res := h.RunLenient(p, b.Input(h, p, false))
		if res.Err != nil && !parsertest.HostileOK(res.Err) || len(res.Violations) != 0 || res.Refused != 0 {
			t.Fatalf("cut at %d: err %v, violations %v", cut, res.Err, res.Violations)
		}
		if res.Err != nil || len(res.Records) < whole {
			stated++
			if res.Err == nil && len(res.Warnings) == 0 {
				t.Errorf("cut at %d: %d of %d records and no warning", cut, len(res.Records), whole)
			}
		}
	}
	if stated == 0 {
		t.Error("no cut lost a row: the check proves nothing")
	}
}
