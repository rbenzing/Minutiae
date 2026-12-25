package androidgallery_test

import (
	"encoding/base64"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

// extra is a file of the case: its path, and its device and acquisition when they are not those of the database.
func extra(path, device, acquisition string) parsertest.ExtraFile {
	return parsertest.ExtraFile{RemotePath: path, Device: device, Acquisition: acquisition, ContentB64: base64.StdEncoding.EncodeToString([]byte(path))}
}

func parseWith(t *testing.T, variant, remote string, files ...parsertest.ExtraFile) map[string]records.Record {
	t.Helper()
	fx := parsertest.LoadFixture(t, "testdata", variant)
	fx.Expect.ExtraFiles = files
	h := parsertest.NewHarness(t)
	b := fx.Bundle(h, remote)
	p := androidgallery.Parser{}
	res := h.RunLenient(p, b.Input(h, p, false))
	if res.Err != nil || len(res.Violations) != 0 {
		t.Fatalf("err %v, violations %v", res.Err, res.Violations)
	}
	out := map[string]records.Record{}
	for _, r := range res.Records {
		out[r.Payload["source_id"].(string)] = r
	}
	return out
}

func raw(r records.Record) map[string]any { return r.Payload["raw"].(map[string]any) }

// After an upgrade to Android 11 the old provider's database stays: beside the module's store its rows are stale copies. Only a
// module store of the same device, acquisition and Android user says so.
func TestLegacyStoreBesideAModuleStoreIsAStaleCopy(t *testing.T) {
	google := "/data/data/com.google.android.providers.media.module/databases/external.db"
	for name, c := range map[string]struct {
		remote string
		module parsertest.ExtraFile
		stale  bool
	}{
		"the module's store":               {remoteLegacy, extra(remoteModule, "", ""), true},
		"the module's store, other form":   {remoteLegacy, extra("/data/user/0/com.android.providers.media.module/databases/external.db", "", ""), true},
		"the module's store, other name":   {remoteLegacy, extra(google, "", ""), true},
		"another user's":                   {remoteLegacy, extra("/data/user/10/com.android.providers.media.module/databases/external.db", "", ""), false},
		"another device's":                 {remoteLegacy, extra(remoteModule, "SER2", ""), false},
		"another acquisition's":            {remoteLegacy, extra(remoteModule, "", "acq9"), false},
		"the internal store of the module": {remoteLegacy, extra("/data/data/com.android.providers.media.module/databases/internal.db", "", ""), false},
		"the module's own store":           {remoteModule, extra(google, "", ""), false},
		"a second user's legacy store":     {"/data/user/10/com.android.providers.media/databases/external.db", extra(remoteModule, "", ""), false},
	} {
		r := parseWith(t, "gallery-900", c.remote, c.module)["1"]
		del, _ := r.Payload["deleted"].(map[string]any)
		if r.Deleted != c.stale || (del != nil) != c.stale {
			t.Errorf("%s: Deleted %v, deleted %v, want stale %v", name, r.Deleted, del, c.stale)
		}
		if c.stale && (del["source"] != "store" || del["relation"] != "pre-upgrade-copy") {
			t.Errorf("%s: deleted %v", name, del)
		}
	}
}

func TestPhotoIsLinkedToExactlyOneFile(t *testing.T) {
	const sd, name = "/sdcard/DCIM/Camera/", "IMG_1.jpg"
	for label, c := range map[string]struct {
		files []parsertest.ExtraFile
		state string
	}{
		"path as stored":              {[]parsertest.ExtraFile{extra("/storage/emulated/0/DCIM/Camera/"+name, "", "")}, "linked"},
		"data partition":              {[]parsertest.ExtraFile{extra("/data/media/0/DCIM/Camera/"+name, "", "")}, "linked"},
		"alias, one user":             {[]parsertest.ExtraFile{extra(sd+name, "", "")}, "linked"},
		"alias, two users":            {[]parsertest.ExtraFile{extra(sd+name, "", ""), extra("/data/user/10/com.android.providers.media.module/databases/external.db", "", "")}, "user-undecided"},
		"another user's file":         {[]parsertest.ExtraFile{extra("/data/media/10/DCIM/Camera/"+name, "", "")}, "missing"},
		"another device's file":       {[]parsertest.ExtraFile{extra("/data/media/0/DCIM/Camera/"+name, "SER2", "")}, "other-source"},
		"another acquisition's file":  {[]parsertest.ExtraFile{extra("/data/media/0/DCIM/Camera/"+name, "", "acq9")}, "other-source"},
		"two files under two aliases": {[]parsertest.ExtraFile{extra(sd+name, "", ""), extra("/data/media/0/DCIM/Camera/"+name, "", "")}, "ambiguous"},
		"another case of the letters": {[]parsertest.ExtraFile{extra("/data/media/0/DCIM/Camera/img_1.jpg", "", "")}, "missing"},
		"none":                        {nil, "missing"},
	} {
		r := parseWith(t, "gallery-1506", remoteModule, c.files...)["1"]
		if got := raw(r)["file_state"]; got != c.state || (r.Payload["file"] != nil) != (c.state == "linked") {
			t.Errorf("%s: file_state %v, file %v, want %s", label, got, r.Payload["file"], c.state)
		}
	}
}

// What a reader of the gallery must not get wrong, each on one row.
func TestGalleryStates(t *testing.T) {
	old, now := parseWith(t, "gallery-900", remoteLegacy), parseWith(t, "gallery-1506", remoteModule)
	if r := now["6"]; r.Payload["hidden"] != true || r.Payload["kind"] != "image" {
		t.Errorf("a photo in a hidden folder: %v", r.Payload)
	}
	if r := now["7"]; !r.Deleted || r.Payload["trashed"] != true || len(r.Times) != 2 {
		t.Errorf("a trashed photo: Deleted %v, trashed %v, times %v (the expiry is no time)", r.Deleted, r.Payload["trashed"], r.Times)
	}
	for _, key := range []string{"favorite", "trashed", "pending"} {
		if v, ok := old["1"].Payload[key]; ok {
			t.Errorf("Android 9 has no %s: stated %v, want unknown", key, v)
		}
	}
	if r := now["9"]; r.Time != nil {
		t.Errorf("a photo without a capture time has the time %v", r.Time)
	}
	if r := now["1"]; r.Payload["location"] != nil || raw(r)["location_state"] != "not-indexed" {
		t.Errorf("no stored position: location %v, state %v", r.Payload["location"], raw(r)["location_state"])
	}
	if l, _ := now["13"].Payload["location"].(map[string]any); l["latitude"] != -33.8567844 || l["longitude"] != -70.6482709 {
		t.Errorf("a position in the south west: %v", l)
	}
	if _, ok := now["17"]; ok {
		t.Error("a row that does not say what it is became a record")
	}
}

func TestGalleryProbe(t *testing.T) {
	probe := func(variant, remote string) parse.Applicability {
		h := parsertest.NewHarness(t)
		b := parsertest.LoadFixture(t, "testdata", variant).Bundle(h, remote)
		p := androidgallery.Parser{}
		a, err := p.Probe(t.Context(), b.Input(h, p, true))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for v, remote := range variants {
		if a := probe(v, remote); a.Status != parse.Applicable {
			t.Errorf("%s: %+v", v, a)
		}
	}
	if a := probe(noFiles, remoteModule); a.Status != parse.UnsupportedSchema {
		t.Errorf("a store without its table at the provider's path: %+v", a)
	}
	if a := probe(noFiles, "/data/data/x/databases/external.db"); a.Status != parse.NotApplicable {
		t.Errorf("another database: %+v", a)
	}
}

func TestGalleryGlobs(t *testing.T) {
	match := func(path string) bool {
		for _, g := range (androidgallery.Parser{}).Meta().Inputs[0].Globs {
			c, err := parse.CompileGlob(g)
			if err != nil {
				t.Fatal(err)
			}
			if c.Match(path) {
				return true
			}
		}
		return false
	}
	for path, want := range map[string]bool{
		"android:" + remoteLegacy: true, "android:" + remoteModule: true, "android:" + remoteModule + "-wal": false,
		"android:/data/user/10/com.google.android.providers.media.module/databases/external.db": true,
		"android:/data/data/com.android.providers.media/databases/external-1a2b3c4d.db":         true,
		"android:/data/data/com.android.providers.media/databases/internal.db":                  false,
		"android:/data/data/com.example/databases/external.db":                                  false,
	} {
		if match(path) != want {
			t.Errorf("match(%s) = %v", path, !want)
		}
	}
}
