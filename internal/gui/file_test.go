package gui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

func object(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "carve", "testdata", "objects", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// answer is the status, the type and the body of a response.
type answer struct {
	code      int
	typ, body string
}

// ranged asks for a part of a file, as a player does.
func (b *browser) ranged(path, part string) answer {
	b.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	if part != "" {
		req.Header.Set("Range", part)
	}
	var out answer
	send := b.http.Transport
	b.http.Transport = seen(func(typ string) { out.typ = typ })
	defer func() { b.http.Transport = send }()
	out.code, out.body = b.do(req)
	return out
}

// seen is told the type of every response.
type seen func(typ string)

func (s seen) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		s(res.Header.Get("Content-Type"))
	}
	return res, err
}

// A picture or a film of the case is served as it is stored, whole and in parts, with the type its bytes show: its name
// has no say.
func TestFileServesMedia(t *testing.T) {
	c := recordstest.NewCase(t)
	want := map[string]string{
		"jpeg-baseline.jpg": "image/jpeg", "png-rgb.png": "image/png", "gif87a.gif": "image/gif", "gif89a.gif": "image/gif",
		"webp-lossy.webp": "image/webp", "bmp-core24.bmp": "image/bmp", "avif.avif": "image/avif", "avis.avif": "image/avif",
		"mp4-h264.mp4": "video/mp4", "mov-h264.mov": "video/mp4", "3gp.3gp": "video/3gpp",
		"ogg-vorbis.ogg": "audio/ogg", "wav-pcm.wav": "audio/wav",
	}
	ids := map[string]string{}
	for name := range want {
		ids[name] = recordstest.AddArtifact(t, c, name+".html", object(t, name)).ID
	}
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for name, typ := range want {
			data := string(object(t, name))
			got := b.ranged("/file?id="+ids[name], "")
			if got.code != http.StatusOK || got.body != data || got.typ != typ {
				t.Errorf("%s: %d, %q, %d bytes of %d", name, got.code, got.typ, len(got.body), len(data))
			}
			got = b.ranged("/file?id="+ids[name], "bytes=10-19")
			if got.code != http.StatusPartialContent || got.body != data[10:20] {
				t.Errorf("%s, a part: %d, %q", name, got.code, got.body)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// What a browser could run, or cannot show, is not served, whatever it is called. The answer says why.
func TestFileRefusesTheRest(t *testing.T) {
	c := recordstest.NewCase(t)
	ids := map[string]string{}
	for name, data := range map[string][]byte{
		"a.jpg":   []byte("<!DOCTYPE html><script>alert(1)</script>"),
		"b.png":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"c.mp4":   object(t, "pdf-single.pdf"),
		"d.gif":   nil,
		"e.jpg":   {0xff},
		"f.heic":  object(t, "heic.heic"),
		"g.tif":   object(t, "tiff-le.tif"),
		"h.bmp":   []byte("BM<script>alert(1)</script>"),
		"i.db":    object(t, "sqlite.sqlite"),
		"j.unk":   []byte("\x00\x00\x00\x18ftypzzzz\x00\x00\x00\x00zzzzzzzz"),
		"k.short": []byte("\x00\x00\x00\x18fty"),
	} {
		ids[name] = recordstest.AddArtifact(t, c, name, data).ID
	}
	err := opened(t, c, func(address string) {
		b := open(t, address)
		for name, id := range ids {
			got := b.ranged("/file?id="+id, "")
			if got.code != http.StatusUnsupportedMediaType || !strings.HasPrefix(got.typ, "text/plain") || strings.Contains(got.body, "alert") || got.body == "" {
				t.Errorf("%s: %d %q %q", name, got.code, got.typ, got.body)
			}
		}
		for path, want := range map[string]int{"/file": http.StatusNotFound, "/file?id=x": http.StatusNotFound, "/file?id=x&a=b": http.StatusBadRequest} {
			if code, _ := b.get(path); code != want {
				t.Errorf("%s: %d, want %d", path, code, want)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

// A file whose bytes are not those of the manifest is never shown, not even in part and not when it changes after it was
// shown once. The window ends with the integrity failure.
func TestFileHashIsCheckedFirst(t *testing.T) {
	for _, later := range []bool{false, true} {
		c := recordstest.NewCase(t)
		art := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg"))
		change := func() {
			name := filepath.Join(c.Dir, filepath.FromSlash(art.Path))
			data := object(t, "jpeg-baseline.jpg")
			data[len(data)-10] ^= 1
			if err := os.Chmod(name, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if !later {
			change()
		}
		err := opened(t, c, func(address string) {
			b := open(t, address)
			if later {
				if code, _ := b.get("/file?id=" + art.ID); code != http.StatusOK {
					t.Fatalf("before the change: %d", code)
				}
				change()
			}
			for _, part := range []string{"bytes=0-9", ""} {
				if got := b.ranged("/file?id="+art.ID, part); got.code != http.StatusInternalServerError || strings.Contains(got.body, "JFIF") || !strings.Contains(got.body, "INTEGRITY") {
					t.Errorf("later %v, part %q: %d %q", later, part, got.code, got.body)
				}
			}
		})
		if !errors.Is(err, evidence.ErrIntegrity) {
			t.Errorf("later %v: the window ended with %v", later, err)
		}
	}
}
