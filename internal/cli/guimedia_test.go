package cli

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/gui"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// browserFile is a file for the tests of the real browser: one of the carver, or of testdata/media (made by
// tools/fixtures/window_media.py).
func browserFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "carve", "testdata", "objects", name))
	if errors.Is(err, os.ErrNotExist) {
		b, err = os.ReadFile(filepath.Join("testdata", "media", name))
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func installedBrowser(t *testing.T) string {
	t.Helper()
	found, err := browserpdf.Find("")
	if errors.Is(err, browserpdf.ErrNoBrowser) {
		t.Skip("no browser is installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	return found.Path
}

// The installed browser really shows the pictures and the first frame of the videos under the policy of the window: on a
// photo of the page, most of the place of each is coloured, which no text is. The HTML alone would not prove that.
func TestRealBrowserShowsMedia(t *testing.T) {
	browser := installedBrowser(t)
	c := recordstest.NewCase(t)
	ids := map[string]string{}
	for _, name := range []string{"jpeg-baseline.jpg", "png-rgb.png", "gif89a.gif", "webp-lossy.webp", "mp4-h264.mp4", "mov-h264.mov", "3gp.3gp", "heic.heic", "heic-grid.heic", "hevc.mp4"} {
		ids[name] = recordstest.AddArtifact(t, c, name, browserFile(t, name)).ID
	}
	s, err := gui.New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		photo := func(path string, change func(string) string) image.Image {
			return photoOf(ctx, t, browser, address, path, change)
		}
		probe := photo("/probe", nil)
		r, g, b, _ := probe.At(450, 350).RGBA()
		hevc := g > 0xF000 && r < 0x1000 && b < 0x1000
		for name, id := range ids {
			if !hevc && strings.HasPrefix(name, "he") {
				t.Logf("%s NOT TESTED: this browser has no HEVC decoder", name)
				continue
			}
			img := photo("/artifact?id="+id, nil)
			n := coloured(img, image.Rect(24, 100, 88, 200))
			t.Logf("%s: %d coloured pixels", name, n)
			if n < 64*48/2 {
				t.Errorf("%s: %d coloured pixels where it should be", name, n)
			}
			if name == "heic-grid.heic" {
				gridInPlace(t, img)
			}
		}
		// the last frame of this video differs from its first in the coloured band at the bottom: both playing and a jump show it
		film := "/artifact?id=" + ids["mp4-h264.mp4"]
		still := photo(film, nil)
		for what, change := range map[string]func(string) string{
			"played": func(page string) string { return strings.ReplaceAll(page, "<video ", "<video autoplay muted ") },
			"jumped": func(page string) string { return strings.ReplaceAll(page, `"></video>`, `#t=0.95"></video>`) },
		} {
			other, n := photo(film, change), 0
			for y := 113; y < 353; y++ {
				for x := 24; x < 340; x++ {
					if still.At(x, y) != other.At(x, y) {
						n++
					}
				}
			}
			t.Logf("%s: %d pixels changed", what, n)
			if n < 5000 { // the clock and the buttons are far fewer
				t.Errorf("the video is not %s: %d pixels changed", what, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// gridInPlace fails unless every tile of heic-grid.heic is where another decoder (that of Windows) puts it: a quarter turn
// against the clock, then left to right, of red, green, blue over yellow, magenta, cyan, cut to 160 x 112.
func gridInPlace(t *testing.T, img image.Image) {
	t.Helper()
	top := 0
	for y := 60; y < 200 && top == 0; y++ {
		if colourAt(img, 26, y) == "cyan" {
			top = y
		}
	}
	for _, x := range []struct {
		x, y int
		want string
	}{
		{2, 2, "cyan"},
		{40, 25, "cyan"},
		{56, 25, "blue"},
		{108, 2, "blue"},
		{10, 40, "magenta"},
		{40, 90, "magenta"},
		{56, 40, "green"},
		{108, 90, "green"},
		{10, 102, "yellow"},
		{40, 156, "yellow"},
		{56, 102, "red"},
		{108, 156, "red"},
		{116, 80, ""},
		{50, 164, ""},
	} {
		if got := colourAt(img, 24+x.x, top+x.y); got != x.want {
			t.Errorf("the picture of tiles is %q at %d, %d, want %q", got, x.x, x.y, x.want)
		}
	}
}

// colourAt names a full colour, "" for any other.
func colourAt(img image.Image, x, y int) string {
	r, g, b, _ := img.At(x, y).RGBA()
	key := ""
	for _, v := range []uint32{r, g, b} {
		switch {
		case v > 0xE000:
			key += "1"
		case v < 0x2000:
			key += "0"
		default:
			return ""
		}
	}
	return map[string]string{"100": "red", "010": "green", "001": "blue", "110": "yellow", "101": "magenta", "011": "cyan"}[key]
}

// Where a picture or a video is not shown, the script of the window puts the reason, and no empty player stays. A file that
// is not what was recorded is told from one that is damaged.
func TestRealBrowserSaysWhyNot(t *testing.T) {
	browser := installedBrowser(t)
	c := recordstest.NewCase(t)
	damaged := browserFile(t, "mp4-h264.mp4")
	clear(damaged[64:])
	broken := browserFile(t, "jpeg-baseline.jpg")[:40]
	add := func(name string, b []byte) evidence.ManifestRecord { return recordstest.AddArtifact(t, c, name, b) }
	add("good.jpg", browserFile(t, "jpeg-baseline.jpg"))
	add("sound.ogg", browserFile(t, "ogg-vorbis.ogg"))
	add("damaged.mp4", damaged)
	add("broken.jpg", broken)
	for name, from := range map[string]string{"changed.mp4": "mp4-h264.mp4", "changed.jpg": "jpeg-baseline.jpg", "changed.heic": "heic.heic"} {
		b := browserFile(t, from)
		a := add(name, b)
		b[len(b)-20] ^= 1
		file := filepath.Join(c.Dir, filepath.FromSlash(a.Path))
		if err := errors.Join(os.Chmod(file, 0o600), os.WriteFile(file, b, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := gui.New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		page := string(visit(ctx, t, browser, address, "/files", func(page string) string {
			return strings.ReplaceAll(page, `<video controls preload="none"`, `<video controls preload="metadata"`) // as if each was played
		}, "--dump-dom"))
		if _, body, ok := strings.Cut(page, "</script>"); ok {
			page = body // the script holds the words too
		}
		for what, n := range map[string]int{"INTEGRITY FAILURE": 3, "The browser cannot show this file": 2, "<video": 0, "<img": 1 + 1, "<audio": 1} { // one more for the slow picture
			if got := strings.Count(page, what); got != n {
				t.Errorf("%q is there %d times, want %d", what, got, n)
			}
		}
		if t.Failed() {
			t.Log(page)
		}
		return nil
	})
	if !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("the window ended with %v", err)
	}
}

// A video whose end is damaged keeps its player: what is before the damage is evidence, and can be played again.
func TestRealBrowserKeepsAVideoThatBreaksOff(t *testing.T) {
	browser := installedBrowser(t)
	c := recordstest.NewCase(t)
	film := browserFile(t, "long.mp4")
	clear(film[len(film)/5:]) // of 20 seconds
	id := recordstest.AddArtifact(t, c, "film.mp4", film).ID
	s, err := gui.New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		play := func(page string) string { return strings.ReplaceAll(page, "<video ", "<video autoplay muted ") } // and so again after each break
		page := string(visit(ctx, t, browser, address, "/artifact?id="+id, play, "--dump-dom"))
		if _, body, ok := strings.Cut(page, "</script>"); !ok || strings.Count(body, "<video") != 1 || !strings.Contains(body, "It broke off at ") || !strings.Contains(body, "can be played again") {
			t.Errorf("the page is %s", body)
		}
		n := 0
		for i := 0; i < 3 && n < 64*48/2; i++ { // a photo can fall on the moment in which it starts again
			n = coloured(photoOf(ctx, t, browser, address, "/artifact?id="+id, play), image.Rect(24, 100, 88, 200))
		}
		if n < 64*48/2 {
			t.Errorf("%d coloured pixels where the video should be", n)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

var windowJar = map[string]http.CookieJar{} // address to the cookies of its one session

// probePage is green when the browser can decode the HEVC pictures of the test files.
const probePage = `<!DOCTYPE html><body><script>VideoDecoder.isConfigSupported({codec: "hvc1.1.6.L30.90"}).then((x) => { document.body.style.background = x.supported ? "#0f0" : "#f00"; });</script><img src="/slow" width="1" height="1">`

// photoOf is a photo of the page at path.
func photoOf(ctx context.Context, t *testing.T, browser, address, path string, change func(string) string) image.Image {
	t.Helper()
	return photoSized(ctx, t, browser, address, path, "900,700", change)
}

func photoSized(ctx context.Context, t *testing.T, browser, address, path, size string, change func(string) string) image.Image {
	t.Helper()
	photo := filepath.Join(t.TempDir(), "page.png")
	visit(ctx, t, browser, address, path, change, "--window-size="+size, "--screenshot="+photo)
	f, err := os.Open(photo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// visit opens the page at path in a headless browser with args and returns what that prints. change is done to the page
// first, as if the reader had pressed a button. The browser asks a stand-in that has the session, as the key opens it only
// once.
func visit(ctx context.Context, t *testing.T, browser, address, path string, change func(string) string, args ...string) []byte {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if windowJar[address] == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http.Client{Jar: jar, Timeout: time.Minute}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		windowJar[address] = jar
	}
	base := &url.URL{Scheme: u.Scheme, Host: u.Host}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(base)
			for _, k := range windowJar[address].Cookies(base) {
				r.Out.AddCookie(k)
			}
		},
		ModifyResponse: func(r *http.Response) error { // the photo is taken when the page has loaded: a slow picture gives the script time
			if strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
				page, err := io.ReadAll(r.Body)
				if err != nil {
					return err
				}
				text := string(page) + `<img src="/slow" width="1" height="1">`
				if change != nil {
					text = change(text)
				}
				r.Body = io.NopCloser(strings.NewReader(text))
				r.ContentLength = -1
				r.Header.Del("Content-Length")
			}
			return nil
		},
	}
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(2 * time.Second)
			return
		}
		if r.URL.Path == "/probe" {
			_, _ = io.WriteString(w, probePage)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer own.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args = append([]string{"--headless", "--no-first-run", "--disable-extensions", "--user-data-dir=" + filepath.Join(t.TempDir(), "profile")}, args...)
	out, err := exec.CommandContext(ctx, browser, append(args, own.URL+path)...).Output() //nolint:gosec // the browser of Find
	if err != nil {
		t.Fatalf("the browser: %v: %s", err, out)
	}
	return out
}

// coloured counts the pixels in part that are not grey.
func coloured(img image.Image, part image.Rectangle) int {
	n := 0
	for y := part.Min.Y; y < part.Max.Y; y++ {
		for x := part.Min.X; x < part.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if max(r, g, b)-min(r, g, b) > 0x3000 {
				n++
			}
		}
	}
	return n
}

// The installed browser really draws the map and the graph under the policy of the window: the circles have their colour
// where the numbers of the page say, and the names of the graph are written beside them.
func TestRealBrowserDrawsMapAndGraph(t *testing.T) {
	browser := installedBrowser(t)
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, recordstest.ArtifactSize)).ID
	var recs []records.Record
	for i, p := range [][2]float64{{52.5, 13.4}, {-33.9, 18.4}, {-33.8, 151.2}, {40.7, -74}, {52.5, 13.4}, {51.5, -0.1}} {
		m := message.Message{Channel: "sms", Direction: "in", Kind: "text", Thread: &message.Thread{ID: strconv.Itoa(i / 2)}, Locations: []message.Location{message.NewLocation("shared", p[0], p[1])}}
		for j, role := range []string{message.RoleFrom, message.RoleTo, message.RoleTo} {
			m.Participants = append(m.Participants, message.Participant{Role: role, Address: fmt.Sprintf("+49 170 %07d", i*j), Name: []string{"Ann", "Bob with a long name that has no room beside its circle in the drawing", "שלום"}[j]})
		}
		recs = append(recs, records.Record{Type: message.Type, ArtifactID: art, Payload: m.Payload(), Deleted: i == 2})
	}
	recordstest.Ingest(t, c, records.Parser{Name: "test-parser", Version: "1"}, []string{art}, recs)
	s, err := gui.New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		for path, class := range map[string]string{"/map": "circle", "/graph": "spot", "/person?no=1": "spot"} {
			// the drawing alone, at its own size: a unit of it is a pixel
			box := map[bool]string{true: "-60 -34 1090 560", false: "0 0 1000 760"}[path == "/map"]
			var spots [][2]float64
			img := photoSized(ctx, t, browser, address, path, "1200,800", func(page string) string {
				for _, m := range regexp.MustCompile(`<a class="`+class+`" .*?<circle cx="([\d.]+)" cy="([\d.]+)"`).FindAllStringSubmatch(page, -1) {
					x, _ := strconv.ParseFloat(m[1], 64)
					y, _ := strconv.ParseFloat(m[2], 64)
					spots = append(spots, [2]float64{x, y})
				}
				_, rest, _ := strings.Cut(page, `viewBox="`+box+`"`)
				drawing, _, _ := strings.Cut(rest, "</svg>\n<p")
				return `<!DOCTYPE html><html><head><link rel="stylesheet" href="/style.css"></head><body><svg viewBox="0 0 1200 800" width="1200" height="800"` + drawing + `</svg><img src="/slow" width="1" height="1"></body></html>`
			})
			if len(spots) < 3 {
				t.Fatalf("%s: %d circles", path, len(spots))
			}
			for _, p := range spots {
				below := 0
				if path == "/map" {
					below = 7 // the number is in the middle
				}
				r, g, b, _ := img.At(int(p[0]), int(p[1])+below).RGBA()
				if r>>8 != 0x1d || g>>8 != 0x5f || b>>8 != 0xa8 {
					t.Errorf("%s: no circle at %v: %x %x %x", path, p, r>>8, g>>8, b>>8)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}
