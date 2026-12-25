package androidgallery_test

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

const (
	remoteLegacy = "/data/data/com.android.providers.media/databases/external.db"
	remoteModule = "/data/data/com.android.providers.media.module/databases/external.db"
)

// variants are the committed fixtures (tools/fixtures/gallery_android.py) and the path the oracle states for each.
var variants = map[string]string{
	"gallery-900": remoteLegacy, "gallery-1023": remoteLegacy, "gallery-1307": remoteModule,
	"gallery-1023-upgraded-1307": remoteModule, "gallery-1506": remoteModule, "gallery-deleted": remoteModule,
}

const noFiles = "gallery-nofiles"

func TestFixturesArePinnedAndListed(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.expect.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		v := strings.TrimSuffix(filepath.Base(p), ".expect.json")
		if strings.HasSuffix(v, ".recover") {
			continue
		}
		if _, ok := variants[v]; !ok && v != noFiles {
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
	if len(seen) < len(variants) {
		t.Errorf("only %d fixture files", len(seen))
	}
}

func TestAndroidGalleryMatchesOracle(t *testing.T) {
	for v, remote := range variants {
		t.Run(v, func(t *testing.T) {
			fx := parsertest.LoadFixture(t, "testdata", v)
			h := parsertest.NewHarness(t)
			b := fx.Bundle(h, remote)
			p := androidgallery.Parser{}
			parsertest.AssertMatchesOracle(t, h.RunLenient(p, b.Input(h, p, false)), b, fx.Expect)
		})
	}
}

func TestMapperIsSourceAgnostic(t *testing.T) {
	for v, remote := range variants {
		h := parsertest.NewHarness(t)
		parsertest.AssertMapperSourceAgnostic(t, h, androidgallery.Parser{}, parsertest.LoadFixture(t, "testdata", v).Bundle(h, remote), 200)
	}
}
