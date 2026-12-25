package iosphotos_test

import (
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	rec "github.com/rbenzing/minutiae/internal/records"
)

func run(t *testing.T, fx parsertest.Fixture, place func(*parsertest.Harness, parsertest.Fixture) parsertest.Bundle) parsertest.Result {
	t.Helper()
	h := parsertest.NewHarness(t)
	b := place(h, fx)
	p := iosphotos.Parser{}
	res := h.RunLenient(p, b.Input(h, p, false))
	if res.Err != nil || len(res.Violations) != 0 {
		t.Fatalf("err %v, violations %v", res.Err, res.Violations)
	}
	return res
}

func inBackup(h *parsertest.Harness, fx parsertest.Fixture) parsertest.Bundle {
	return fx.BundleIOSBackup(h, domain, rel)
}

func byID(res parsertest.Result) map[string]rec.Record {
	out := map[string]rec.Record{}
	for _, r := range res.Records {
		out[r.Payload["source_id"].(string)] = r
	}
	return out
}

func records(t *testing.T, variant string, files ...parsertest.ExtraFile) map[string]rec.Record {
	t.Helper()
	fx := parsertest.LoadFixture(t, "testdata", variant)
	fx.Expect.ExtraFiles = files
	return byID(run(t, fx, inBackup))
}

func raw(r rec.Record) map[string]any { return r.Payload["raw"].(map[string]any) }

func extra(domain, path, device string) parsertest.ExtraFile {
	return parsertest.ExtraFile{Domain: domain, RelativePath: path, Device: device, ContentB64: base64.StdEncoding.EncodeToString([]byte(path))}
}

// edited is the lookup of the case with every artifact at path changed by edit, for the facts an ExtraFile cannot state.
type edited struct {
	parse.Lookuper
	path string
	edit func([]parse.Artifact) []parse.Artifact
}

func (e edited) Find(glob string) []parse.Artifact {
	got := e.Lookuper.Find(glob)
	if len(got) > 0 && got[0].Logical == e.path {
		return e.edit(got)
	}
	return got
}

func each(f func(*parse.Artifact)) func([]parse.Artifact) []parse.Artifact {
	return func(in []parse.Artifact) []parse.Artifact {
		for i := range in {
			f(&in[i])
		}
		return in
	}
}

// The link needs the same acquisition, partition, snapshot and backup folder and exactly one file; a partly copied one is said to be so.
func TestPhotoFileMustBeOfTheSameSource(t *testing.T) {
	const path = "Media/DCIM/100APPLE/IMG_0001.HEIC"
	for label, c := range map[string]struct {
		edit  func([]parse.Artifact) []parse.Artifact
		state string
	}{
		"unchanged":           {each(func(*parse.Artifact) {}), "linked"},
		"another acquisition": {each(func(a *parse.Artifact) { a.Acquisition = "other" }), "other-source"},
		"unknown acquisition": {each(func(a *parse.Artifact) { a.Acquisition = "" }), "other-source"},
		"another partition":   {each(func(a *parse.Artifact) { a.Source.Partition = "p9" }), "other-source"},
		"a snapshot":          {each(func(a *parse.Artifact) { a.Source.Snapshot = &parse.SnapshotInfo{} }), "other-source"},
		"incomplete":          {each(func(a *parse.Artifact) { a.Incomplete = true }), "linked"},
		"another backup folder": {each(func(a *parse.Artifact) {
			a.Source.RemotePath = "UDID1-old" + strings.TrimPrefix(a.Source.RemotePath, "UDID1")
		}), "other-source"},
		"two files": {func(in []parse.Artifact) []parse.Artifact { return append(in, in[0]) }, "ambiguous"},
	} {
		fx := parsertest.LoadFixture(t, "testdata", "photos-15")
		fx.Expect.ExtraFiles = []parsertest.ExtraFile{extra(domain, path, "")}
		r := linked(t, fx, nil, edited{nil, "ios:" + domain + "/" + path, c.edit})
		if got := raw(r)["file_state"]; got != c.state || (r.Payload["file"] != nil) != (c.state == "linked") {
			t.Errorf("%s: file_state %v, file %v, want %s", label, got, r.Payload["file"], c.state)
		}
		if got := raw(r)["file_incomplete"]; (got == true) != (label == "incomplete") {
			t.Errorf("%s: file_incomplete %v", label, got)
		}
		if label == "unchanged" {
			r = linked(t, fx, &parse.SnapshotInfo{Name: "a"}, edited{nil, "ios:" + domain + "/" + path, each(func(a *parse.Artifact) { a.Source.Snapshot = &parse.SnapshotInfo{Name: "b"} })})
			if got := raw(r)["file_state"]; got != "other-source" {
				t.Errorf("a file of another snapshot: %v", got)
			}
		}
	}
}

// linked is record 1 of a library whose lookup is changed by e.
func linked(t *testing.T, fx parsertest.Fixture, snap *parse.SnapshotInfo, e edited) rec.Record {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iosphotos.Parser{}
	in := inBackup(h, fx).Input(h, p, false)
	in.Primary.Source.Snapshot = snap
	e.Lookuper = in.Lookup
	in.Lookup = e
	res := h.RunLenient(p, in)
	if res.Err != nil || len(res.Violations) != 0 {
		t.Fatalf("err %v, violations %v", res.Err, res.Violations)
	}
	return byID(res)["1"]
}

// Only a file of the library's own backup at the stored folder and name is the photo.
func TestPhotoIsLinkedToExactlyOneFile(t *testing.T) {
	for label, c := range map[string]struct {
		file  parsertest.ExtraFile
		state string
	}{
		"its own":                   {extra(domain, "Media/DCIM/100APPLE/IMG_0001.HEIC", ""), "linked"},
		"of another backup":         {extra(domain, "Media/DCIM/100APPLE/IMG_0001.HEIC", "IOS9"), "other-source"},
		"of another folder":         {extra(domain, "Media/DCIM/101APPLE/IMG_0001.HEIC", ""), "missing"},
		"of another domain":         {extra("MediaDomain", "Media/DCIM/100APPLE/IMG_0001.HEIC", ""), "missing"},
		"without the DCIM it names": {extra(domain, "Media/100APPLE/IMG_0001.HEIC", ""), "missing"},
	} {
		r := records(t, "photos-15", c.file)["1"]
		if got := raw(r)["file_state"]; got != c.state || (r.Payload["file"] != nil) != (c.state == "linked") {
			t.Errorf("a file %s: file_state %v, file %v, want %s", label, got, r.Payload["file"], c.state)
		}
	}
}

// A folder that leaves the Media folder is never followed, even to a file the case holds.
func TestFolderOutsideMediaIsRefused(t *testing.T) {
	got := records(t, "photos-15", extra(domain, "Media/../../Library/SMS/sms.db", ""), extra(domain, "Media//private/etc/passwd", ""),
		extra(domain, "Media/DCIM/100APPLE/a/b.JPG", ""))
	for _, id := range []string{"15", "16", "17"} {
		if r := got[id]; r.Payload["file"] != nil || raw(r)["file_state"] != "not-searchable" {
			t.Errorf("row %s (%v): file %v, state %v", id, r.Payload["path"], r.Payload["file"], raw(r)["file_state"])
		}
	}
}

// What a reader of the library must not get wrong, each on one row.
func TestPhotoStates(t *testing.T) {
	got := records(t, "photos-17")
	if r := got["2"]; !r.Deleted || r.Payload["trashed"] != true || len(r.Times) != 3 {
		t.Errorf("a photo in Recently Deleted: Deleted %v, trashed %v, times %v", r.Deleted, r.Payload["trashed"], r.Times)
	}
	if r := got["19"]; r.Deleted || len(r.Times) != 2 {
		t.Errorf("a photo with a trash date that is not in the trash: Deleted %v, times %v", r.Deleted, r.Times)
	}
	if r := got["7"]; r.Payload["hidden"] != true {
		t.Errorf("a hidden photo: %v", r.Payload)
	}
	if r := got["2"]; r.Payload["location"] != nil || raw(r)["location_state"] != "none-recorded" {
		t.Errorf("-180, -180: location %v, state %v", r.Payload["location"], raw(r)["location_state"])
	}
	if l, _ := got["8"].Payload["location"].(map[string]any); l["coordinate_state"] != "invalid" || l["latitude"] != nil {
		t.Errorf("half of -180, -180: %v", l)
	}
	if l, _ := got["9"].Payload["location"].(map[string]any); l["latitude"] != -33.8567844 || l["longitude"] != -70.6482709 {
		t.Errorf("a position in the south west: %v", l)
	}
	if r := got["5"]; r.Payload["kind"] != "unknown" || raw(r)["ZKIND"] != int64(2) || raw(r)["ZKINDSUBTYPE"] != int64(77) {
		t.Errorf("a kind no source names: %v", r.Payload)
	}
	if r := got["12"]; raw(r)["attributes_state"] != "mismatch" || r.Payload["original_name"] != nil || r.Payload["creator_app"] != nil {
		t.Errorf("attributes that point to another photo were used: %v", r.Payload)
	}
	if r := got["23"]; r.Payload["path"] != nil || raw(r)["file_state"] != "not-searchable" {
		t.Errorf("a path was made of a cut folder: %d bytes, state %v", len(r.Payload["path"].(string)), raw(r)["file_state"])
	}
}

// The library of a disk image and of files pulled from the device lie under other names than in a backup.
func TestLibraryIsReadAtEveryPlace(t *testing.T) {
	for _, logical := range []string{pulledLogical, "ios:HomeDomain/Media/PhotoData/Photos.sqlite"} {
		fx := parsertest.LoadFixture(t, "testdata", "photos-15")
		fx.Expect.ExtraFiles = nil
		got := byID(run(t, fx, func(h *parsertest.Harness, fx parsertest.Fixture) parsertest.Bundle {
			return fx.BundleIOS(h, pulledRemote, logical)
		}))
		if len(got) != 25 || raw(got["1"])["file_state"] != "missing" {
			t.Errorf("%s: %d records, file_state %v", logical, len(got), raw(got["1"])["file_state"])
		}
		found := false
		for _, g := range (iosphotos.Parser{}).Meta().Inputs[0].Globs {
			c, err := parse.CompileGlob(g)
			if err != nil {
				t.Fatal(err)
			}
			found = found || c.Match(logical) && !c.Match(logical+"-wal")
		}
		if !found {
			t.Errorf("no glob finds %s", logical)
		}
	}
}

func TestPhotosProbe(t *testing.T) {
	probe := func(variant, logical string) parse.Applicability {
		h := parsertest.NewHarness(t)
		fx := parsertest.LoadFixture(t, "testdata", variant)
		fx.Expect.ExtraFiles = nil
		p := iosphotos.Parser{}
		a, err := p.Probe(t.Context(), fx.BundleIOS(h, pulledRemote, logical).Input(h, p, true))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for _, v := range variants() {
		if a := probe(v, pulledLogical); a.Status != parse.Applicable {
			t.Errorf("%s: %+v", v, a)
		}
	}
	if a := probe(noAsset, pulledLogical); a.Status != parse.UnsupportedSchema {
		t.Errorf("a library without its table at the library's path: %+v", a)
	}
	if a := probe(noAsset, "ios:AppDomain-com.example/Photos.sqlite"); a.Status != parse.NotApplicable {
		t.Errorf("another database: %+v", a)
	}
}

// altered is the photos-15 library after the statements.
func altered(t *testing.T, statements ...string) parsertest.Fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p.db")
	fx := parsertest.LoadFixture(t, "testdata", "photos-15")
	if err := os.WriteFile(path, fx.Files["db"], 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range statements {
		if _, err := db.ExecContext(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return parsertest.Fixture{Name: "altered", Files: map[string][]byte{"db": data}}
}

func warned(res parsertest.Result, text string) bool {
	for _, w := range res.Warnings {
		if strings.Contains(w.Reason, text) {
			return true
		}
	}
	return false
}

func TestSecondAssetTableIsStated(t *testing.T) {
	res := run(t, altered(t, "create table ZGENERICASSET as select * from ZASSET limit 3"), inBackup)
	if len(res.Records) != 25 || !warned(res, "photos-second-asset-table: ZASSET exists, so 3 rows") {
		t.Errorf("%d records, warnings %v", len(res.Records), res.Warnings)
	}
}

// Without the table of the attributes the photos are read, and nothing is said to be absent that is not known.
func TestMissingAttributesAreUndecided(t *testing.T) {
	res := run(t, altered(t, "alter table ZADDITIONALASSETATTRIBUTES rename to ZOTHER"), inBackup)
	r := byID(res)["1"]
	if len(res.Records) != 25 || raw(r)["attributes_state"] != "undecided" || r.Payload["size"] != nil || !warned(res, "photos-attributes-not-joined") {
		t.Errorf("%d records, row 1 %v, warnings %v", len(res.Records), r.Payload, res.Warnings)
	}
}
