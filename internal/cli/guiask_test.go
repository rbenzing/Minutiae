package cli

import (
	"context"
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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/childproc"
	"github.com/rbenzing/minutiae/internal/gui"
	"github.com/rbenzing/minutiae/internal/llm/llmtest"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// inWindow puts window in place of the browser.
func inWindow(t *testing.T, window func(ctx context.Context, address string) error) {
	t.Helper()
	find, open := findBrowser, openWindow
	t.Cleanup(func() { findBrowser, openWindow = find, open })
	findBrowser = func(string) (browserpdf.Browser, error) { return browserpdf.Browser{Path: "b"}, nil }
	openWindow = func(_ browserpdf.Browser, ctx context.Context, address string) error { return window(ctx, address) }
}

// askInWindow puts a question on the page Ask as the window does and returns the page that has want.
func askInWindow(ctx context.Context, t *testing.T, address, question, want string) string {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Jar: jar, Timeout: time.Minute}
	base, _, _ := strings.Cut(address, "/open")
	do := func(method, address, body string) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	do(http.MethodGet, address, "")
	until := func(want string) string {
		t.Helper()
		var page string
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if page = do(http.MethodGet, base+"/ask", ""); strings.Contains(page, want) {
				return page
			}
		}
		t.Fatalf("no %q in %s", want, page)
		return ""
	}
	token := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(until("<textarea"))[1]
	do(http.MethodPost, base+"/ask", url.Values{"token": {token}, "question": {question}}.Encode())
	return until(want)
}

func TestGUICommandAsks(t *testing.T) {
	dir, model, args := askCase(t, llmtest.Script(finds, tells))
	args[0] = "gui"
	inWindow(t, func(ctx context.Context, address string) error {
		page := askInWindow(ctx, t, address, "What about the lake?", "Records cited")
		for _, want := range []string{`<a href="/record?id=1">[1]</a>`, "[citation removed]", "77 (not checked)", "Counted by Minutiae", "2026-03-03", "live"} {
			if !strings.Contains(page, want) {
				t.Errorf("no %q in %s", want, page)
			}
		}
		if strings.Contains(page, "\x1b") {
			t.Error("a control character is on the page")
		}
		return nil
	})
	if out, errOut, code := runCLI(t, args...); code != ExitOK {
		t.Errorf("%d %s %s", code, out, errOut)
	}
	if got := aiActions(t, dir); !slices.Equal(got, []string{"ai.start", "ai.question", "ai.answer"}) {
		t.Errorf("%v", got)
	}
	serverGone(t, model)
	stillWhole(t, dir)
}

// A window that is closed while the model works ends the question in the audit log too, and leaves no server.
func TestGUICommandClosedDuringAQuestion(t *testing.T) {
	dir, model, args := askCase(t, "hangs")
	args[0] = "gui"
	inWindow(t, func(ctx context.Context, address string) error {
		askInWindow(ctx, t, address, "q?", "The model is searching")
		return nil
	})
	if _, errOut, code := runCLI(t, args...); code != ExitOK {
		t.Errorf("%d %s", code, errOut)
	}
	if got := aiActions(t, dir); !slices.Equal(got, []string{"ai.start", "ai.question", "ai.failed"}) {
		t.Errorf("%v", got)
	}
	serverGone(t, model)
	stillWhole(t, dir)
}

func TestGUICommandModelThatEnds(t *testing.T) {
	dir, _, args := askCase(t, "ends")
	args[0] = "gui"
	inWindow(t, func(ctx context.Context, address string) error {
		askInWindow(ctx, t, address, "q?", "No more questions can be asked")
		return nil
	})
	if _, errOut, code := runCLI(t, args...); code != ExitError || errOut == "" {
		t.Errorf("%d %s", code, errOut)
	}
	stillWhole(t, dir)
}

func TestGUICommandModelFlags(t *testing.T) {
	dir, model, args := askCase(t, "echo")
	inWindow(t, func(context.Context, string) error {
		t.Error("a window was opened")
		return nil
	})
	args[0] = "gui"
	sum := args[len(args)-1]
	for name, x := range map[string][]string{
		"no server":    {"gui", "--case", dir, "--model", model, "--model-sha256", sum},
		"no model":     {"gui", "--case", dir, "--server", os.Args[0]},
		"only a place": {"gui", "--case", dir, "--device", "x"},
		"no hash":      args[:len(args)-2],
		"half a hash":  append(slices.Clone(args[:len(args)-1]), "abc"),
	} {
		_, errOut, code := runCLI(t, x...)
		if code != ExitUsage || name == "no hash" && !strings.Contains(errOut, sum) {
			t.Errorf("%s: %d %s", name, code, errOut)
		}
	}
	if _, err := os.Stat(model + ".seen"); err == nil || len(aiActions(t, dir)) != 0 {
		t.Error("something was started")
	}
}

// The installed browser sends the form under the policy of the window and loads the page again by itself until the answer is
// there. A stand-in between the two presses the button, with a script that only it allows.
func TestRealBrowserAsks(t *testing.T) {
	browser := installedBrowser(t)
	s, err := gui.New(recordstest.NewCase(t), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var waited, asked atomic.Int64
	seen := make(chan struct{})
	s.AskWith(func(context.Context) (gui.Asker, func() error, error) {
		return func(ctx context.Context, _ string) (ask.Exchange, error) {
			asked.Add(1)
			for waited.Load() < 2 && ctx.Err() == nil { // the page came back by itself
				time.Sleep(20 * time.Millisecond)
			}
			return ask.Exchange{Answer: ask.Answer{Text: "the answer", Supported: true}}, ctx.Err()
		}, func() error { return nil }, nil
	})
	err = s.Run(t.Context(), func(ctx context.Context, address string) error {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		u, err := url.Parse(address)
		if err != nil {
			return err
		}
		pressed := false
		between := httptest.NewServer(&httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(&url.URL{Scheme: u.Scheme, Host: u.Host}) },
			ModifyResponse: func(r *http.Response) error {
				if r.Request.URL.Path == "/open" {
					r.Header.Set("Location", "/ask")
				}
				if r.Request.URL.Path != "/ask" || r.StatusCode != http.StatusOK {
					return nil
				}
				b, err := io.ReadAll(r.Body)
				if err != nil {
					return err
				}
				page := string(b)
				switch {
				case strings.Contains(page, "the answer"):
					close(seen)
					cancel()
				case strings.Contains(page, "The model is searching"):
					waited.Add(1)
				case strings.Contains(page, "<textarea") && !pressed:
					pressed = true
					csp := r.Header.Get("Content-Security-Policy")
					r.Header.Set("Content-Security-Policy", regexp.MustCompile("script-src [^;]*").ReplaceAllString(csp, "script-src 'unsafe-inline'"))
					page += `<script>document.querySelector("textarea").value="q?";document.querySelector("form button").click()</script>`
				}
				r.Body, r.ContentLength = io.NopCloser(strings.NewReader(page)), -1
				r.Header.Del("Content-Length")
				return nil
			},
		})
		defer between.Close()
		profile := filepath.Join(t.TempDir(), "profile")
		//nolint:gosec,noctx // the browser of Find; childproc ends it with its children
		cmd := exec.Command(browser, "--headless", "--no-first-run", "--disable-extensions", "--user-data-dir="+profile, between.URL+u.RequestURI())
		_ = childproc.Run(ctx, cmd)
		return nil
	})
	select {
	case <-seen:
	default:
		t.Errorf("the browser did not come to the answer; it waited on %d pages", waited.Load())
	}
	if err != nil || asked.Load() != 1 {
		t.Errorf("%v, asked %d times", err, asked.Load())
	}
}
