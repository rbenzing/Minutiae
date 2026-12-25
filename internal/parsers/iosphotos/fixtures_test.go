package iosphotos_test

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

const (
	domain  = "CameraRollDomain"
	rel     = "Media/PhotoData/Photos.sqlite"
	noAsset = "photos-noasset"
)

// variants are the committed fixtures (tools/fixtures/photos_ios.py), placed as in a backup.
func variants() []string {
	return []string{"photos-12", "photos-13", "photos-15", "photos-17", "photos-deleted", "photos-deleted-12"}
}

func TestFixturesArePinnedAndListed(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.expect.json")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{noAsset: true}
	for _, v := range variants() {
		listed[v] = true
	}
	seen := map[string]bool{}
	for _, p := range paths {
		v := strings.TrimSuffix(filepath.Base(p), ".expect.json")
		if strings.HasSuffix(v, ".recover") {
			continue
		}
		if !listed[v] {
			t.Errorf("testdata/%s is not in the variant list", v)
		}
		for role, data := range parsertest.LoadFixture(t, "testdata", v).Files {
			key, sum := v+"."+role, sha256.Sum256(data)
			seen[key] = true
			if fixturePins[key] != hex.EncodeToString(sum[:]) {
				t.Errorf("%s: sha256 %x is not the pinned value %q (regenerate image, oracle and pin together)", key, sum, fixturePins[key])
			}
		}
	}
	for key := range fixturePins {
		if !seen[key] {
			t.Errorf("pin %s has no fixture file", key)
		}
	}
	if len(seen) < len(listed) {
		t.Errorf("only %d fixture files", len(seen))
	}
}

func TestIOSPhotosMatchesOracle(t *testing.T) {
	for _, v := range variants() {
		t.Run(v, func(t *testing.T) {
			fx := parsertest.LoadFixture(t, "testdata", v)
			h := parsertest.NewHarness(t)
			b := fx.BundleIOSBackup(h, domain, rel)
			p := iosphotos.Parser{}
			parsertest.AssertMatchesOracle(t, h.RunLenient(p, b.Input(h, p, false)), b, fx.Expect)
		})
	}
}

func TestMapperIsSourceAgnostic(t *testing.T) {
	for _, v := range variants() {
		h := parsertest.NewHarness(t)
		parsertest.AssertMapperSourceAgnostic(t, h, iosphotos.Parser{}, parsertest.LoadFixture(t, "testdata", v).BundleIOSBackup(h, domain, rel), 200)
	}
}
