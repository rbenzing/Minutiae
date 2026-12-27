package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// windowCase is a closed case, with window in place of the browser.
func windowCase(t *testing.T, window func(ctx context.Context, address string) error) string {
	t.Helper()
	c := recordstest.NewCase(t)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	find, open := findBrowser, openWindow
	t.Cleanup(func() { findBrowser, openWindow = find, open })
	findBrowser = func(string) (browserpdf.Browser, error) { return browserpdf.Browser{Path: "b"}, nil }
	openWindow = func(_ browserpdf.Browser, ctx context.Context, address string) error { return window(ctx, address) }
	return c.Dir
}

func firstPage(ctx context.Context, address string) (string, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Jar: jar, Timeout: time.Minute}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	return string(b), err
}

func TestGUICommand(t *testing.T) {
	var page string
	var dir string
	dir = windowCase(t, func(ctx context.Context, address string) (err error) {
		if c, err := evidence.Open(dir); err == nil {
			_ = c.Close()
			t.Error("the case can be opened while the window shows it")
		}
		page, err = firstPage(ctx, address)
		return err
	})
	out, errOut, code := runCLI(t, "gui", "--case", dir)
	if code != ExitOK || !strings.Contains(page, "RECCASE") || !strings.Contains(out, "held until the window is closed") || strings.Contains(out+errOut, "key=") {
		t.Errorf("exit %d\n%s\n%s\n%s", code, out, errOut, page)
	}
	if _, errOut, code := runCLI(t, "case", "verify", "--case", dir); code != ExitOK { // it is let go, and whole
		t.Errorf("verify after the window: %d %s", code, errOut)
	}
}

func TestGUICommandErrors(t *testing.T) {
	broken := errors.New("no display")
	dir := windowCase(t, func(context.Context, string) error { return broken })
	if _, errOut, code := runCLI(t, "gui", "--case", dir); code != ExitError || !strings.Contains(errOut, "no display") {
		t.Errorf("a window that fails: %d %s", code, errOut)
	}
	for _, args := range [][]string{{"gui"}, {"gui", "--case", dir, "x"}, {"gui", "--case", dir, "--browser", ""}, {"--json", "gui", "--case", dir}} {
		if _, errOut, code := runCLI(t, args...); code != ExitUsage {
			t.Errorf("%q: %d %s", args, code, errOut)
		}
	}
	findBrowser = func(string) (browserpdf.Browser, error) { return browserpdf.Browser{}, browserpdf.ErrNoBrowser }
	if _, errOut, code := runCLI(t, "gui", "--case", dir); code != ExitUsage || !strings.Contains(errOut, "--browser") {
		t.Errorf("no browser: %d %s", code, errOut)
	}
}

// What the window met is the result of the command: an integrity failure exits 4, however the window ended.
func TestGUICommandIntegrity(t *testing.T) {
	var dir string
	dir = windowCase(t, func(ctx context.Context, address string) error {
		if err := os.WriteFile(filepath.Join(dir, "manifest.jsonl"), []byte("no json\n"), 0o600); err != nil {
			return err
		}
		page, err := firstPage(ctx, address)
		if err != nil || !strings.Contains(page, "INTEGRITY") {
			t.Errorf("%v %s", err, page)
		}
		return errors.New("closed badly")
	})
	if _, errOut, code := runCLI(t, "gui", "--case", dir); code != ExitIntegrity {
		t.Errorf("exit %d %s", code, errOut)
	}
}

// Ctrl-C ends the window without an error, but does not hide what went wrong while it ended.
func TestGUICommandCancelled(t *testing.T) {
	left := errors.New("browser profile left behind: X")
	for _, tc := range []struct {
		also error
		code int
	}{{nil, ExitOK}, {left, ExitError}} {
		ctx, cancel := context.WithCancel(context.Background())
		dir := windowCase(t, func(ctx context.Context, address string) error {
			if _, err := firstPage(ctx, address); err != nil {
				return err
			}
			cancel()
			<-ctx.Done()
			return errors.Join(fmt.Errorf("window: %w", context.Cause(ctx)), tc.also)
		})
		var o, e strings.Builder
		root := newRootCmd(Deps{In: strings.NewReader(""), Out: &o, Err: &e})
		root.SetArgs([]string{"gui", "--case", dir})
		err := root.ExecuteContext(ctx)
		cancel()
		if ExitCode(err) != tc.code || errors.Is(err, context.Canceled) || errors.Is(err, left) != (tc.also != nil) {
			t.Errorf("%v: exit %d, %v", tc.also, ExitCode(err), err)
		}
	}
}

func runCLI(t *testing.T, args ...string) (out, errOut string, code int) {
	t.Helper()
	var o, e strings.Builder
	code = Run(args, Deps{In: strings.NewReader(""), Out: &o, Err: &e})
	return o.String(), e.String(), code
}
