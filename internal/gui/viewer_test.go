package gui

import (
	"errors"
	"os"
	"path/filepath"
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
		if strings.Contains(page, "<script") {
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
	tiff := recordstest.AddArtifact(t, c, "a.tif", object(t, "tiff-le.tif")).ID
	empty := recordstest.AddArtifact(t, c, "a.jpg", nil).ID
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "HEIC", b.must("/artifact?id="+heic), "HEIC")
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
