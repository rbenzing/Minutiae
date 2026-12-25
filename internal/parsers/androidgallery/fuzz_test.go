package androidgallery_test

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// FuzzParseAndroidGallery mutates whole databases and requires the contract to hold: no panic, no refused record and only
// typed errors. The seeds run under go test; go test -fuzz is run by hand.
func FuzzParseAndroidGallery(f *testing.F) {
	for _, v := range []string{"gallery-900", "gallery-deleted", "gallery-1307", noFiles} {
		fx := parsertest.LoadFixture(f, "testdata", v)
		if len(fx.Files["db"]) > 64<<10 {
			f.Fatalf("seed %s is %d bytes: too large to explore", v, len(fx.Files["db"]))
		}
		f.Add(fx.Files["db"], fx.Files["wal"], []byte(nil))
	}
	f.Fuzz(func(t *testing.T, db, wal, journal []byte) {
		parsertest.FuzzParse(t, androidgallery.Parser{}, remoteModule, db, wal, journal)
	})
}

// A database cut anywhere gives a typed error or fewer rows with a warning, never fewer rows in silence.
func TestTruncatedGalleryIsStated(t *testing.T) {
	db := parsertest.LoadFixture(t, "testdata", "gallery-1506").Files["db"]
	p, stated := androidgallery.Parser{}, 0
	whole := len(parseWith(t, "gallery-1506", remoteModule))
	for cut := len(db) - 4096; cut > 0; cut -= 4096 {
		h := parsertest.NewHarness(t)
		b := parsertest.Fixture{Files: map[string][]byte{"db": db[:cut]}}.Bundle(h, remoteModule)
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
