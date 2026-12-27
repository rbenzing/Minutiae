package browserpdf

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tempFolder is an empty folder that stands for the one for temporary files.
func tempFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, dir)
	}
	return dir
}

func empty(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 0 {
		t.Errorf("left behind %v %v", ents, err)
	}
}

// The window reaches the address it was given and no other, keeps nothing, and an error of the browser is told.
func TestWindow(t *testing.T) {
	b, _, _ := setup(t, "none")
	dir := tempFolder(t)
	const address = "http://127.0.0.1:4321/open?key=k"
	if err := b.Window(t.Context(), address); err != nil {
		t.Error(err)
	}
	empty(t, dir)
	args := windowArguments("P", "127.0.0.1:4321", address)
	for _, want := range []string{"--user-data-dir=P", "--proxy-server=http://127.0.0.1:9", "--proxy-bypass-list=<-loopback>;127.0.0.1:4321", "--disable-extensions", "--incognito", "--inprivate", "--do-not-de-elevate"} {
		if !slices.Contains(args, want) {
			t.Errorf("no argument %q", want)
		}
	}
	if args[len(args)-1] != address || slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--headless") }) {
		t.Errorf("%q", args)
	}
	for _, bad := range []string{"https://example.com/", "http://127.0.0.1/", "http://localhost:1/", "file:///x", "--version"} {
		if err := b.Window(t.Context(), bad); err == nil {
			t.Errorf("%s was opened", bad)
		}
	}
	t.Setenv("BROWSERPDF_STANDIN", "exit")
	if err := b.Window(t.Context(), address); err == nil || !strings.Contains(err.Error(), "cannot") {
		t.Errorf("a browser that fails: %v", err)
	}
	empty(t, dir)
}

// A cancel ends the browser with the processes it started, and its profile goes.
func TestWindowEnds(t *testing.T) {
	b, _, _ := setup(t, "hang")
	dir := tempFolder(t)
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	t.Setenv("BROWSERPDF_ADDR", l.Addr().String())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gone := make(chan error, 1)
	go func() {
		c, err := l.Accept() // the child runs
		if err != nil {
			gone <- err
			return
		}
		cancel()
		_ = c.SetReadDeadline(time.Now().Add(time.Minute))
		_, err = c.Read(make([]byte, 1)) // returns when the child is gone
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			gone <- err
			return
		}
		gone <- nil
	}()
	if err := b.Window(ctx, "http://127.0.0.1:4321/"); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancel: %v", err)
	}
	if err := <-gone; err != nil {
		t.Errorf("the child of the browser: %v", err)
	}
	empty(t, dir)
}

// The installed browser opens the address, keeps the cookie of it, loads the style sheet, and asks no other address.
func TestRealBrowserReachesOnlyTheWindow(t *testing.T) {
	b, err := Find("")
	if errors.Is(err, ErrNoBrowser) {
		t.Skip("no browser is installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	dir := tempFolder(t)
	var strangers atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { strangers.Add(1) }))
	defer other.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var styled atomic.Bool
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("c")
		switch known := err == nil && c.Value == "v"; {
		case r.URL.Path == "/open":
			http.SetCookie(w, &http.Cookie{Name: "c", Value: "v", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}) //nolint:gosec // as the window does
			http.Redirect(w, r, "/", http.StatusSeeOther)
		case known && r.URL.Path == "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<link rel="stylesheet" href="` + other.URL + `/x.css"><link rel="stylesheet" href="/style.css"><img src="` + other.URL + `/x.png"><img src="/last">`))
		case known && r.URL.Path == "/style.css":
			styled.Store(true)
		case known && r.URL.Path == "/last":
			time.AfterFunc(2*time.Second, cancel) // the others were asked for before
		}
	}))
	defer own.Close()
	if err := b.window(ctx, own.URL+"/open", "--headless", "--disable-gpu"); !errors.Is(err, context.Canceled) {
		t.Errorf("the window: %v", err)
	}
	if !styled.Load() || strangers.Load() != 0 {
		t.Errorf("style sheet loaded: %v; requests to another address: %d", styled.Load(), strangers.Load())
	}
	empty(t, dir)
}
