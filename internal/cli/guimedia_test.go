package cli

import (
	"context"
	"errors"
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
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/gui"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// The installed browser really shows the pictures and the first frame of the videos under the policy of the window: on a
// photo of the page, most of the place of each is coloured, which no text is. The HTML alone would not prove that.
func TestRealBrowserShowsMedia(t *testing.T) {
	found, err := browserpdf.Find("")
	if errors.Is(err, browserpdf.ErrNoBrowser) {
		t.Skip("no browser is installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	c := recordstest.NewCase(t)
	ids := map[string]string{}
	for _, name := range []string{"jpeg-baseline.jpg", "webp-lossy.webp", "mp4-h264.mp4", "mov-h264.mov", "3gp.3gp", "heic.heic"} {
		data, err := os.ReadFile(filepath.Join("..", "carve", "testdata", "objects", name))
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = recordstest.AddArtifact(t, c, name, data).ID
	}
	s, err := gui.New(c, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		for name, id := range ids {
			n := colouredIn(ctx, t, found.Path, address, "/artifact?id="+id)
			t.Logf("%s: %d coloured pixels", name, n)
			if n < 64*48/2 {
				t.Errorf("%s: %d coloured pixels where it should be", name, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

var windowJar = map[string]http.CookieJar{} // address to the cookies of its one session

// colouredIn opens the page at path in a headless browser and counts the pixels of its photo, where a picture of 64 x 48 is, that are not grey. The browser
// asks a stand-in that has the session, as the key opens it only once.
func colouredIn(ctx context.Context, t *testing.T, browser, address, path string) int {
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
				r.Body = io.NopCloser(io.MultiReader(r.Body, strings.NewReader(`<img src="/slow" width="1" height="1">`)))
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
		proxy.ServeHTTP(w, r)
	}))
	defer own.Close()
	dir := t.TempDir()
	photo := filepath.Join(dir, "page.png")
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, browser, "--headless", "--no-first-run", "--disable-extensions", "--user-data-dir="+filepath.Join(dir, "profile"), //nolint:gosec // the browser of Find
		"--window-size=900,700", "--screenshot="+photo, own.URL+path).CombinedOutput()
	if err != nil {
		t.Fatalf("the browser: %v: %s", err, out)
	}
	f, err := os.Open(photo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for y := 100; y < 200; y++ { // below the title, where the picture begins
		for x := 24; x < 88; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if max(r, g, b)-min(r, g, b) > 0x3000 {
				n++
			}
		}
	}
	return n
}
