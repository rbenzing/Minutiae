package gui

import (
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// flip changes one byte of a file of the case, as a fault of a disk does: its size stays.
func flip(t *testing.T, c *evidence.Case, a evidence.ManifestRecord, at int) {
	t.Helper()
	name := filepath.Join(c.Dir, filepath.FromSlash(a.Path))
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	b[at] ^= 0x55
	if err := errors.Join(os.Chmod(name, 0o600), os.WriteFile(name, b, 0o600)); err != nil { //nolint:gosec // a file of the test
		t.Fatal(err)
	}
}

// rawPhoto is a TIFF file whose one directory names the JPEG picture in it, as raw camera files do.
func rawPhoto(jpeg []byte) []byte {
	le := binary.LittleEndian
	b := append([]byte("II*\x00\x08\x00\x00\x00"), 2, 0)
	for tag, v := range map[uint16]uint32{0x0201: 38, 0x0202: uint32(len(jpeg))} { //nolint:gosec // small
		b = le.AppendUint32(le.AppendUint32(le.AppendUint16(le.AppendUint16(b, tag), 4), 1), v)
	}
	return append(le.AppendUint32(b, 0), jpeg...)
}

// Every picture, video and sound of the case is on one page, whether or not a record names it: what the bytes or the name
// say is one. A file that cannot be shown is there with the reason.
func TestFilesPage(t *testing.T) {
	c := recordstest.NewCase(t)
	add := func(name string, b []byte) string { return recordstest.AddArtifact(t, c, name, b).ID }
	want := []string{
		add("a.jpg", object(t, "jpeg-baseline.jpg")), add("no-name", object(t, "webp-lossy.webp")), add("b.wav", object(t, "wav-pcm.wav")),
		add("c.heic", object(t, "heic.heic")), add("d.tif", object(t, "tiff-le.tif")), add("text.jpg", []byte("<script>alert(1)</script>")),
		add("voice.amr", []byte("#!AMR\nxxxx")), add("voice", []byte("#!AMR\nxxxx")), add("e.dng", rawPhoto(object(t, "jpeg-baseline.jpg"))),
	}
	db := add("d.db", object(t, "sqlite.sqlite"))
	lost := recordstest.AddArtifact(t, c, "lost", []byte("x"))
	want = append(want, lost.ID)
	name := filepath.Join(c.Dir, filepath.FromSlash(lost.Path))
	if err := errors.Join(os.Chmod(name, 0o600), os.Remove(name)); err != nil {
		t.Fatal(err)
	}
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "the page of the records", b.must("/media"), `href="/files"`)
		page := b.must("/files")
		contains(t, "the page", page, "10 files", `<img loading="lazy" src="/file?id=`+want[0]+`"`, `<img loading="lazy" src="/file?id=`+want[1]+`"`, `<audio controls preload="none"`,
			`<canvas data-heic="`+want[3]+`"`, "browsers do not show", "does not show files of this format", "sound of a phone", `src="/file?id=`+want[8]+`&amp;part=preview"`, "INTEGRITY FAILURE", `href="/media"`)
		for _, id := range want {
			if strings.Count(page, `href="/artifact?id=`+id+`"`) != 1 {
				t.Errorf("%s is not there once", id)
			}
		}
		if strings.Contains(page, db) || strings.Contains(page, "<script>alert") {
			t.Error("the page holds what it should not")
		}
		if code, _ := b.get("/files?page=2"); code != http.StatusNotFound {
			t.Errorf("a page past the end: %d", code)
		}
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// A file that is lost is an integrity failure of the window also when the page that names it was not opened.
func TestFilesPageTellsOfAnotherPage(t *testing.T) {
	c := recordstest.NewCase(t)
	for i := range tilesPerPage {
		recordstest.AddArtifact(t, c, strconv.Itoa(i)+".jpg", object(t, "jpeg-baseline.jpg"))
	}
	lost := recordstest.AddArtifact(t, c, "lost.jpg", []byte("x"))
	name := filepath.Join(c.Dir, filepath.FromSlash(lost.Path))
	if err := errors.Join(os.Chmod(name, 0o600), os.Remove(name)); err != nil {
		t.Fatal(err)
	}
	err := opened(t, c, func(address string) {
		page := open(t, address).must("/files")
		contains(t, "the page", page, "61 files", "1 file cannot be opened as it was recorded")
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// The JPEG picture inside a raw file is shown, and called what it is.
func TestPreviewOfARawPhoto(t *testing.T) {
	c := recordstest.NewCase(t)
	jpeg := object(t, "jpeg-baseline.jpg")
	raw := recordstest.AddArtifact(t, c, "a.dng", rawPhoto(jpeg)).ID
	photo := recordstest.AddArtifact(t, c, "a.jpg", jpeg).ID
	err := opened(t, c, func(address string) {
		b := open(t, address)
		contains(t, "the raw photo", b.must("/artifact?id="+raw), `src="/file?id=`+raw+`&amp;part=preview"`, "JPEG picture inside this TIFF or raw camera file, 64 x 48 pixels")
		if got := b.ranged("/file?id="+raw+"&part=preview", ""); got.code != http.StatusOK || got.typ != "image/jpeg" || got.body != string(jpeg) {
			t.Errorf("%d %q, %d bytes", got.code, got.typ, len(got.body))
		}
		for path, want := range map[string]int{"/file?id=" + raw: 415, "/file?id=" + photo + "&part=preview": 415, "/file?id=" + raw + "&part=x": 400} {
			if code, _ := b.get(path); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A changed byte can make a photo look like another format, or like a damaged one. That is an integrity failure, and never
// the reason "damaged" for a file that the manifest calls complete.
func TestReasonsAreOfCheckedFiles(t *testing.T) {
	for name, x := range map[string]struct {
		file string
		at   int
	}{"the first byte of a JPEG": {"jpeg-baseline.jpg", 0}, "the structure of a HEIC": {"heic.heic", 40}} {
		c := recordstest.NewCase(t)
		db := recordstest.AddArtifact(t, c, "d.db", make([]byte, 64)).ID
		a := recordstest.AddArtifact(t, c, "a"+filepath.Ext(x.file), object(t, x.file))
		r := note(db, "photo", time.Unix(1e9, 0))
		r.Type, r.Payload = "media", map[string]any{"source": "test", "kind": "image", "file": map[string]any{"artifact_id": a.ID}}
		recordstest.Ingest(t, c, parser, []string{db}, []records.Record{r})
		flip(t, c, a, x.at)
		err := opened(t, c, func(address string) {
			b := open(t, address)
			for _, path := range []string{"/media", "/files", "/record?id=1", "/artifact?id=" + a.ID} {
				contains(t, name+" on "+path, b.must(path), "INTEGRITY FAILURE")
			}
		})
		if !errors.Is(err, evidence.ErrIntegrity) {
			t.Errorf("%s: the window ended with %v", name, err)
		}
	}
}

// touching changes the time of a file while it is being sent.
type touching struct {
	http.ResponseWriter
	do func()
}

func (w touching) Write(b []byte) (int, error) {
	w.do()
	return w.ResponseWriter.Write(b)
}

// A file that changes while it is sent is an integrity failure of the window: what was sent of it is not vouched for. One
// that another program only touched is not: its bytes are compared again.
func TestAChangeWhileSending(t *testing.T) {
	c := recordstest.NewCase(t)
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg"))
	heic := recordstest.AddArtifact(t, c, "a.heic", object(t, "heic.heic"))
	s, err := New(c, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		a    evidence.ManifestRecord
		path string
		h    http.HandlerFunc
	}{{photo, "/file?id=" + photo.ID, s.raw(s.file)}, {heic, "/heic?data=yes&id=" + heic.ID, s.raw(s.heic)}} {
		name := filepath.Join(c.Dir, filepath.FromSlash(x.a.Path))
		if err := os.Chmod(name, 0o600); err != nil {
			t.Fatal(err)
		}
		for i, changed := range []bool{false, true} {
			s.integrity = nil
			done := false
			w := touching{httptest.NewRecorder(), func() {
				if done {
					return
				}
				done = true
				if changed {
					flip(t, c, x.a, 30)
				}
				if err := os.Chtimes(name, time.Time{}, time.Unix(int64(1+i), 0)); err != nil {
					t.Error(err)
				}
			}}
			x.h(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, x.path, nil))
			if !done || errors.Is(s.integrity, evidence.ErrIntegrity) != changed {
				t.Errorf("%s, its bytes changed: %v: %v", x.path, changed, s.integrity)
			}
		}
	}
}

// The first bytes of sound files without a name for themselves are told from other data.
func TestSoundTypes(t *testing.T) {
	for head, want := range map[string]string{
		"fLaC\x00\x00\x00\x22": "audio/flac", "\xff\xfb\x90\x64": "audio/mpeg", "\xff\xf3\x40\xc4": "audio/mpeg", "\xff\xf1\x50\x80": "audio/aac", "\xff\xf9\x50\x80": "audio/aac",
		"\xff\xfeh\x00": "", "\xff\xff\xff\xff": "", "\xff\xfb\xff\xff": "", "#!AMR\n": "", "caff\x00\x01": "",
	} {
		if got := mediaType([]byte(head)); got != want {
			t.Errorf("%q: %q, want %q", head, got, want)
		}
	}
	if r := []string{whyNot([]byte("#!AMR\n")), whyNot([]byte("caff\x00\x01"))}; slices.Contains(r, notShown) {
		t.Errorf("%q", r)
	}
}
