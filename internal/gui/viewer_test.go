package gui

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// contains fails for each of want that page does not hold.
func contains(t *testing.T, what, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("%s has no %q:\n%s", what, w, page)
		}
	}
}

// The page of a photo, a video or a sound shows it, on the artifact's page and on the pages of the records that name the
// file, each with the state of the file.
func TestPagesShowMedia(t *testing.T) {
	c := recordstest.NewCase(t)
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg")).ID
	film := recordstest.AddIncompleteArtifact(t, c, "b.mov", object(t, "mov-h264.mov")).ID
	sound := recordstest.AddArtifact(t, c, "c.ogg", object(t, "ogg-vorbis.ogg")).ID
	db := recordstest.AddArtifact(t, c, "d.db", object(t, "sqlite.sqlite")).ID
	of := func(p map[string]any) records.Record {
		r := note(db, "x", time.Unix(1e9, 0))
		r.Payload = p
		return r
	}
	recordstest.Ingest(t, c, parser, []string{db}, []records.Record{
		of(map[string]any{"file": map[string]any{"artifact_id": photo}}),
		of(map[string]any{"attachments": []any{
			map[string]any{"artifact_id": film, "name": "</figcaption><script>alert(1)</script>"}, map[string]any{"artifact_id": sound}, map[string]any{"name": "gone.jpg"},
		}}),
		of(map[string]any{"attachments": "text", "file": []any{"artifact_id"}}),
	})
	img, video, audio := `<img src="/file?id=`+photo+`"`, `<video controls preload="metadata" src="/file?id=`+film+`"`, `<audio controls preload="metadata" src="/file?id=`+sound+`"`
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "the photo", b.must("/artifact?id="+photo), img, "complete")
		contains(t, "the film", b.must("/artifact?id="+film), video, "incomplete")
		contains(t, "the sound", b.must("/artifact?id="+sound), audio)
		contains(t, "the record of the photo", b.must("/record?id=1"), img, "/artifact?id="+photo)
		page := b.must("/record?id=2")
		contains(t, "the message", page, video, "incomplete", audio, "gone.jpg", "The case does not hold this file")
		if strings.Contains(page, "<script>alert") {
			t.Error("a name became markup")
		}
		for _, p := range []string{"/record?id=3", "/artifact?id=" + db} {
			if page := b.must(p); strings.Contains(page, "<figure") {
				t.Errorf("%s shows a file:\n%s", p, page)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A picture that is not shown says why, and the reasons are not the same.
func TestViewerSaysWhyNot(t *testing.T) {
	c := recordstest.NewCase(t)
	heic := recordstest.AddArtifact(t, c, "a.heic", object(t, "heic.heic")).ID
	cut := recordstest.AddArtifact(t, c, "b.heic", object(t, "heic.heic")[:300]).ID
	tiff := recordstest.AddArtifact(t, c, "a.tif", object(t, "tiff-le.tif")).ID
	empty := recordstest.AddArtifact(t, c, "a.jpg", nil).ID
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "HEIC", b.must("/artifact?id="+heic), `<canvas data-heic="`+heic+`"`, "Drawn by the browser from the HEIC original")
		contains(t, "a damaged HEIC", b.must("/artifact?id="+cut), "This HEIC picture cannot be read")
		if page := b.must("/artifact?id=" + tiff); strings.Contains(page, "<script") {
			t.Error("a script where nothing is shown")
		}
		contains(t, "TIFF", b.must("/artifact?id="+tiff), "TIFF")
		contains(t, "an empty file", b.must("/artifact?id="+empty), "The file is empty")
	})
	if err != nil {
		t.Error(err)
	}
}

// A file that is gone is an integrity failure on the page of its record, which is still shown.
func TestViewerOfALostFile(t *testing.T) {
	c := recordstest.NewCase(t)
	db := recordstest.AddArtifact(t, c, "d.db", make([]byte, 64)).ID
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg"))
	r := note(db, "the holiday", time.Unix(1e9, 0))
	r.Payload = map[string]any{"file": map[string]any{"artifact_id": photo.ID}}
	recordstest.Ingest(t, c, parser, []string{db}, []records.Record{r})
	name := filepath.Join(c.Dir, filepath.FromSlash(photo.Path))
	if err := errors.Join(os.Chmod(name, 0o600), os.Remove(name)); err != nil {
		t.Fatal(err)
	}
	err := opened(t, c, func(address string) {
		contains(t, "the record", open(t, address).must("/record?id=1"), "the holiday", "INTEGRITY FAILURE")
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// The parts of a HEIC picture are served for the script that draws it, only after the hash of the file was checked.
func TestHEICParts(t *testing.T) {
	c := recordstest.NewCase(t)
	data := object(t, "heic.heic")
	good := recordstest.AddArtifact(t, c, "a.heic", data).ID
	jpeg := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg")).ID
	bad := recordstest.AddArtifact(t, c, "b.heic", data)
	name := filepath.Join(c.Dir, filepath.FromSlash(bad.Path))
	data[len(data)-1] ^= 1
	if err := errors.Join(os.Chmod(name, 0o600), os.WriteFile(name, data, 0o600)); err != nil {
		t.Fatal(err)
	}
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "the structure", b.must("/heic?id="+good), `"width":64`, `"height":48`, `"codec":"hvc1.3.e.L30"`, `"sizes":[`)
		if got := b.ranged("/heic?id="+good+"&data=yes", ""); got.typ != "application/octet-stream" || got.body == "" || !strings.HasSuffix(string(object(t, "heic.heic")), got.body) {
			t.Errorf("the tiles: %q, %d bytes", got.typ, len(got.body))
		}
		for path, want := range map[string]int{
			"/heic?id=" + jpeg: 415, "/heic?id=x": 404, "/heic?id=" + good + "&data=1": 400,
			"/heic?id=" + bad.ID: 500, "/heic?id=" + bad.ID + "&data=yes": 500,
		} {
			if code, _ := b.get(path); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// The page of photos and videos shows every media record on exactly one of its pages, with its state, its file or the
// reason why there is none; a video is not read before it is played.
func TestMediaPage(t *testing.T) {
	c := recordstest.NewCase(t)
	db := recordstest.AddArtifact(t, c, "d.db", make([]byte, 64)).ID
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg")).ID
	film := recordstest.AddArtifact(t, c, "b.mov", object(t, "mov-h264.mov")).ID
	heic := recordstest.AddArtifact(t, c, "c.heic", object(t, "heic.heic")).ID
	recs := make([]records.Record, 0, 131)
	for i := range 130 {
		r := note(db, "photo", time.Unix(int64(1e9+i), 0))
		r.Type, r.Payload = "media", map[string]any{"source": "test", "kind": "image"}
		if id := []string{photo, film, heic}; i < len(id) {
			r.Payload["file"] = map[string]any{"artifact_id": id[i]}
		}
		recs = append(recs, r)
	}
	recs = append(recs, note(db, "no photo", time.Unix(1e9, 0)))
	recordstest.Ingest(t, c, parser, []string{db}, recs)
	next := regexp.MustCompile(`<a rel="next" href="([^"]+)"`)
	err := opened(t, c, func(address string) {
		b := open(t, address)
		first := b.must("/media")
		contains(t, "the page", first, "130 records", `<img loading="lazy" src="/file?id=`+photo+`"`, `<video controls preload="none" src="/file?id=`+film+`"`,
			`<canvas data-heic="`+heic+`" data-small="yes"`, "[<bdi>live</bdi>]", "does not name its file", `href="/media"`)
		if strings.Count(first, "<script") != 1 {
			t.Error("not one script")
		}
		var got []int
		pages := 0
		for path := "/media"; path != ""; pages++ {
			page := b.must(path)
			got = append(got, listed(page)...)
			path = ""
			if m := next.FindStringSubmatch(page); m != nil {
				path = strings.ReplaceAll(m[1], "&amp;", "&")
			}
		}
		slices.Sort(got)
		if pages != 3 || len(got) != 130 || len(slices.Compact(got)) != 130 {
			t.Errorf("%d pages, %d records", pages, len(got))
		}
		if page := b.must("/media?to=2001-09-09T01:46:41Z"); len(listed(page)) != 1 || !strings.Contains(page, "Until before") {
			t.Errorf("a period: %s", page)
		}
		if code, page := b.get("/media?order=x"); code != 400 || !strings.Contains(page, "Order") || len(listed(page)) != 0 {
			t.Errorf("a bad value: %d", code)
		}
	})
	if err != nil {
		t.Error(err)
	}
}
