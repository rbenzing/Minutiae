package mediafiles_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/mediafiles"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
)

// fixturesSHA256 pins testdata/files.json, written by tools/fixtures/media_files.py.
const fixturesSHA256 = "07e8f54310fe447c63f807330ca06bc8fab5d426fffc0b1f88c6c03d0c837374"

type expect struct {
	Time    string
	Times   map[string]string
	Payload map[string]any
	Raw     map[string]any
}

type fixture struct {
	Logical, Hex, Warning string
	Record                *expect
}

func fixtures(t testing.TB) []fixture {
	t.Helper()
	b, err := os.ReadFile("testdata/files.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != fixturesSHA256 {
		t.Fatalf("testdata/files.json has the SHA-256 %s, the pin is %s", got, fixturesSHA256)
	}
	var out []fixture
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// batch is a job over the files, with the artifact of each by its logical path.
func batch(t testing.TB, h *parsertest.Harness, list []fixture) (*parse.Input, map[string]parse.Artifact) {
	t.Helper()
	by, others := map[string]parse.Artifact{}, map[string]parse.Artifact{}
	var primary parse.Artifact
	for i, f := range list {
		data, err := hex.DecodeString(f.Hex)
		if err != nil {
			t.Fatal(err)
		}
		_, p, _ := strings.Cut(f.Logical, ":")
		rec := parsertest.AddAndroidFile(t, h.Case, "A1", "/"+strings.TrimPrefix(p, "/"), data)
		a := h.Artifact(rec, data)
		if strings.HasPrefix(f.Logical, "ios:") {
			a = h.IOSArtifact(rec, data, f.Logical)
		}
		by[f.Logical] = a
		if i == 0 {
			primary = a
		} else {
			others[parse.BatchRole(i)] = a
		}
	}
	return h.Input(mediafiles.Parser{}, primary, others, false), by
}

func recordOf(res parsertest.Result, id string) *records.Record {
	for i := range res.Records {
		if res.Records[i].ArtifactID == id {
			return &res.Records[i]
		}
	}
	return nil
}

// within reports whether got holds every value of want; numbers may differ by a rounding.
func within(got, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if !within(g[k], v) {
				return false
			}
		}
		return true
	case float64:
		switch g := got.(type) {
		case float64:
			return math.Abs(g-w) < 1e-9
		case int64:
			return float64(g) == w
		}
		return false
	}
	return reflect.DeepEqual(got, want)
}

// All fixtures are one batch, so each also shows that a damaged or foreign file leaves the others alone.
func TestFilesMatchTheOracle(t *testing.T) {
	h, list := parsertest.NewHarness(t), fixtures(t)
	in, by := batch(t, h, list)
	res := h.RunLenient(mediafiles.Parser{}, in)
	if res.Err != nil || res.Refused != 0 || len(res.Violations) != 0 {
		t.Fatal(res.Err, res.Refused, res.Violations)
	}
	n := 0
	for _, f := range list {
		a := by[f.Logical]
		r := recordOf(res, a.ID)
		warned := ""
		for _, w := range res.Warnings {
			if w.Locator == "file:artifact="+a.ID {
				warned = w.Reason
			}
		}
		if !strings.HasPrefix(warned, f.Warning) || (warned == "") != (f.Warning == "") {
			t.Errorf("%s: warning %q, want %q", f.Logical, warned, f.Warning)
		}
		if (r != nil) != (f.Record != nil) {
			t.Errorf("%s: record %v, want %v", f.Logical, r != nil, f.Record != nil)
		}
		if r == nil || f.Record == nil {
			continue
		}
		n++
		when := ""
		if r.Time != nil {
			when = r.Time.Display()
		}
		times := map[string]string{}
		for _, nt := range r.Times {
			times[nt.Kind] = nt.Time.Display()
		}
		if when != f.Record.Time || len(times)+len(f.Record.Times) > 0 && !reflect.DeepEqual(times, f.Record.Times) {
			t.Errorf("%s: time %q %v, want %q %v", f.Logical, when, times, f.Record.Time, f.Record.Times)
		}
		if !within(r.Payload, f.Record.Payload) || !within(r.Payload["raw"], f.Record.Raw) {
			t.Errorf("%s: payload %v\nwant %v and raw %v", f.Logical, r.Payload, f.Record.Payload, f.Record.Raw)
		}
		if file, _ := r.Payload["file"].(map[string]any); r.Payload["source"] != "file" || file["artifact_id"] != a.ID || file["sha256"] != a.SHA256 {
			t.Errorf("%s: source %v, file %v", f.Logical, r.Payload["source"], file)
		}
	}
	if len(res.Records) != n {
		t.Errorf("%d records, want %d", len(res.Records), n)
	}
	want := map[string]string{"with_metadata": fmt.Sprint(n), "no_metadata": "3", "not_media": "1", "no_picture_track": "1", "damaged": "3"}
	if !reflect.DeepEqual(res.Notes, want) {
		t.Errorf("notes %v, want %v", res.Notes, want)
	}
}

// No time is a guess: a photo without a readable capture date has none, whatever other dates it holds.
func TestNoOtherTimeTakesThePlaceOfTheCaptureTime(t *testing.T) {
	h, list := parsertest.NewHarness(t), fixtures(t)
	in, by := batch(t, h, list)
	res := h.RunLenient(mediafiles.Parser{}, in)
	for _, name := range []string{"zero-date.jpg", "null-island.jpg", "unix-epoch.mp4", "before-1970.jpg", "after-2099.jpg"} {
		if r := recordOf(res, by["android:/data/media/0/DCIM/Camera/"+name].ID); r == nil || r.Time != nil {
			t.Errorf("%s: record %+v, want one without a time", name, r)
		}
	}
}

func TestIncompleteFileSaysSo(t *testing.T) {
	h, list := parsertest.NewHarness(t), fixtures(t)
	in, _ := batch(t, h, list[:1])
	in.Primary.Incomplete = true
	in.Artifacts["file"] = in.Primary
	res := h.RunLenient(mediafiles.Parser{}, in)
	if len(res.Records) != 1 || res.Records[0].Payload["raw"].(map[string]any)["file_incomplete"] != true {
		t.Errorf("records %+v", res.Records)
	}
}

// The start of a photo that was never copied whole is not "no photo".
func TestStubOfACopyIsDamaged(t *testing.T) {
	h := parsertest.NewHarness(t)
	in, _ := batch(t, h, []fixture{{Logical: "android:/data/media/0/DCIM/Camera/a.jpg", Hex: "ff"}})
	in.Primary.Incomplete = true
	in.Artifacts["file"] = in.Primary
	res := h.RunLenient(mediafiles.Parser{}, in)
	if len(res.Warnings) != 1 || res.Notes["damaged"] != "1" || res.Notes["not_media"] != "" {
		t.Errorf("warnings %v, notes %v", res.Warnings, res.Notes)
	}
}

func TestProbe(t *testing.T) {
	h, list := parsertest.NewHarness(t), fixtures(t)
	for _, f := range list {
		in, _ := batch(t, h, []fixture{f})
		got, err := mediafiles.Parser{}.Probe(context.Background(), in)
		want := parse.Applicable
		if strings.HasSuffix(f.Logical, "not-a-photo.jpg") {
			want = parse.NotApplicable
		}
		if err != nil || got.Status != want {
			t.Errorf("%s: %v %v, want %s", f.Logical, got, err, want)
		}
	}
}

func TestGlobs(t *testing.T) {
	var globs []*parse.Glob
	for _, p := range (mediafiles.Parser{}).Meta().Inputs[0].Globs {
		g, err := parse.CompileGlob(p)
		if err != nil {
			t.Fatal(err)
		}
		globs = append(globs, g)
	}
	for logical, want := range map[string]bool{
		"android:/data/media/0/DCIM/Camera/a.jpg":                         true,
		"android:/storage/emulated/0/Pictures/a.PNG":                      true,
		"android:/sdcard/a.mp4":                                           true,
		"android:/media/0/DCIM/Camera/a.jpg":                              true, // the image of the data partition
		"android:/DCIM/100MEDIA/a.jpg":                                    true, // the image of a memory card
		"android:/Pictures/a.jpg":                                         true,
		"android:/system/media/a.png":                                     false,
		"android:/data/data/com.example/cache/a.jpg":                      false,
		"ios:CameraRollDomain/Media/DCIM/100APPLE/IMG_0001.HEIC":          true,
		"ios:MediaDomain/DCIM/100APPLE/IMG_0001.MOV":                      true,
		"ios:HomeDomain/Media/PhotoData/Mutations/DCIM/x/FullSize.jpg":    true,
		"ios:MediaDomain/Library/SMS/Attachments/ab/11/G/photo.jpeg":      true,
		"ios:HomeDomain/Library/SMS/Attachments/ab/11/G/photo.jpeg":       true,
		"ios:CameraRollDomain/Media/PhotoData/Thumbnails/V2/DCIM/a/b.JPG": false,
		"android:/data/media/0/DCIM/Camera/a.jpg.txt":                     false,
	} {
		got := false
		for _, g := range globs {
			got = got || g.Match(logical)
		}
		if got != want {
			t.Errorf("%s: matched %v, want %v", logical, got, want)
		}
	}
}

func TestIdentity(t *testing.T) {
	m := mediafiles.Parser{}.Meta()
	if m.Name != "media.files" || m.Version != "1.0.0" || m.Emits[0] != (parse.Emit{Type: media.Type, PayloadVersion: 1}) || m.Inputs[0].Batch != parse.MaxBatch {
		t.Errorf("%s %s %v %d", m.Name, m.Version, m.Emits, m.Inputs[0].Batch)
	}
	if err := parse.ValidateMeta(m); err != nil {
		t.Error(err)
	}
}

// Every record of hostile bytes satisfies the payload contract.
func FuzzParseMediaFiles(f *testing.F) {
	for _, x := range fixtures(f) {
		b, err := hex.DecodeString(x.Hex)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		a := parse.Artifact{ID: "a", SHA256: strings.Repeat("0", 64), Platform: parse.PlatformAndroid, Logical: "android:/sdcard/a.jpg", Size: int64(len(b)), R: bytes.NewReader(b)}
		in := &parse.Input{Primary: a, Artifacts: map[string]parse.Artifact{"file": a}}
		if err := (mediafiles.Parser{}).Parse(context.Background(), in, checker{t}); err != nil {
			t.Fatal(err)
		}
	})
}

func value(t *records.Time) records.Time {
	if t == nil {
		return records.Time{T: time.Unix(0, 0)}
	}
	return *t
}

type checker struct{ t *testing.T }

func (c checker) Emit(_ context.Context, r records.Record) error {
	if err := media.Validate(r.Payload); err != nil {
		c.t.Error(err)
	}
	for _, nt := range append(r.Times, records.NamedTime{Kind: "main", Time: value(r.Time)}) { // the writer refuses any other
		if u := nt.Time.T.Unix(); u < 0 || u >= 4102444800 || nt.Time.OffsetMin <= -1440 || nt.Time.OffsetMin >= 1440 {
			c.t.Errorf("%s time %s, offset %d", nt.Kind, nt.Time.T, nt.Time.OffsetMin)
		}
	}
	return nil
}
func (checker) Warn(context.Context, string, string) error { return nil }
func (checker) Note(string, string)                        {}
func (checker) Progress(int64, int64)                      {}
