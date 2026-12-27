package browserpdf

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	mark    = "0123456789abcdef"
	goodPDF = "%PDF-1.4\n1 0 obj\n<</Type /Page /Parent 2 0 R>>\nendobj\n<</Title (x " + mark + ")>>\n%%EOF\n"
)

// TestMain makes the test binary a stand-in for the browser when the variable is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("BROWSERPDF_STANDIN"); mode != "" {
		os.Exit(standIn(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func standIn(mode string, args []string) int {
	get := func(name string) string {
		for _, a := range args {
			if v, ok := strings.CutPrefix(a, name+"="); ok {
				return v
			}
		}
		return ""
	}
	write := func(s string) {
		if get("--print-to-pdf") == "" {
			return // a window
		}
		if err := os.WriteFile(get("--print-to-pdf"), []byte(s), 0o600); err != nil { //nolint:gosec // the path the test gave the stand-in
			panic(err)
		}
	}
	switch mode {
	case "good":
		if err := os.WriteFile(filepath.Join(get("--user-data-dir"), "state"), []byte(strings.Join(args, "\n")), 0o600); err != nil { //nolint:gosec // the path the test gave the stand-in
			panic(err)
		}
		write(goodPDF)
	case "args": // the PDF tells the arguments
		write(strings.Replace(goodPDF, "1 0 obj", strings.Join(args, "\n"), 1))
	case "exit":
		write(goodPDF)
		fmt.Fprintln(os.Stderr, "cannot\x1b[2J print")
		return 7
	case "none":
	case "empty":
		write("")
	case "nostart":
		write("<html>/Type /Page \n%%EOF")
	case "cut":
		write(strings.TrimSuffix(goodPDF, "%%EOF\n"))
	case "nopage":
		write(strings.Replace(goodPDF, "/Type /Page ", "/Type /Pages ", 1))
	case "other": // what a browser does with an address it cannot open
		write(strings.Replace(goodPDF, mark, "New Tab", 1))
	case "wide":
		write(strings.Replace(goodPDF, "(x "+mark+")", "<FEFF05D0"+strings.ToUpper(hex.EncodeToString([]byte("\x00"+strings.Join(strings.Split(mark, ""), "\x00"))))+">", 1))
	case "hang", "leave": // with a child that holds a connection, which closes when the child is gone, and the output
		write(goodPDF)
		cmd := exec.Command(os.Args[0], "child") //nolint:gosec,noctx // the test binary
		cmd.Stderr = os.Stderr
		ready, err := cmd.StdoutPipe()
		if err != nil {
			panic(err)
		}
		cmd.Env = append(os.Environ(), "BROWSERPDF_STANDIN=child")
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		_, _ = io.ReadFull(ready, make([]byte, 1)) // the child is connected
		if mode == "hang" {
			time.Sleep(time.Hour)
		}
	case "child":
		c, err := net.Dial("tcp", os.Getenv("BROWSERPDF_ADDR")) //nolint:noctx,gosec // a stand-in; the address is of the test
		if err != nil {
			panic(err)
		}
		fmt.Print("x")
		_, _ = c.Read(make([]byte, 1))
	}
	return 0
}

// setup is the stand-in, a page and an output path in a folder whose name needs escaping in a URL.
func setup(t *testing.T, mode string) (b Browser, page, out string) {
	t.Helper()
	t.Setenv("BROWSERPDF_STANDIN", mode)
	dir := filepath.Join(t.TempDir(), "a b#1%20é")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	page = filepath.Join(dir, "p.html")
	if err := os.WriteFile(page, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Browser{Path: self}, page, filepath.Join(dir, "p.pdf")
}

// left is what stands in the folder of out but the page.
func left(t *testing.T, out string) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Dir(out))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		if e.Name() != "p.html" {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestPrint(t *testing.T) {
	b, page, out := setup(t, "good")
	if err := b.Print(t.Context(), page, out, mark); err != nil {
		t.Fatal(err)
	}
	if got := left(t, out); !slices.Equal(got, []string{"p.pdf"}) {
		t.Errorf("the folder holds %q", got)
	}
	if err := b.Print(t.Context(), page, out, mark); err == nil {
		t.Error("an existing file was written again")
	}
	if got, _ := os.ReadFile(out); string(got) != goodPDF { //nolint:gosec // a test file
		t.Error("the existing file was changed")
	}
	if err := b.Print(t.Context(), "p.html", out+"2", mark); err == nil {
		t.Error("a relative page path is no error")
	}
	if err := b.Print(t.Context(), page, out+"2", ""); err == nil {
		t.Error("a page without a mark is no error")
	}
	if b, page, out := setup(t, "wide"); b.Print(t.Context(), page, out, mark) != nil {
		t.Error("a mark in UTF-16 is not seen")
	}
}

func TestPrintArguments(t *testing.T) {
	b, page, out := setup(t, "args")
	if err := b.Print(t.Context(), page, out, mark); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(string(raw), "\n")
	for _, want := range []string{"--headless", "--disable-extensions", "--proxy-server=http://127.0.0.1:9", "--proxy-bypass-list=<-loopback>", "--do-not-de-elevate", "--no-pdf-header-footer", "--print-to-pdf=" + out} {
		if !slices.Contains(args, want) {
			t.Errorf("no argument %q", want)
		}
	}
	if !slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "--user-data-dir="+filepath.Join(filepath.Dir(out), "browser-"))
	}) {
		t.Error("the profile is not a new folder beside the output")
	}
	if !slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "file:///") && strings.HasSuffix(a, "/a%20b%231%2520%C3%A9/p.html")
	}) {
		t.Errorf("no escaped file URL in %q", args)
	}
}

func TestFileURL(t *testing.T) {
	for in, want := range map[string]string{
		`/a b.html`:                   "file:///a%20b.html",
		`C:/a b.html`:                 "file:///C:/a%20b.html",
		`//host/share/a b.html`:       "file://host/share/a%20b.html",
		`//?/C:/a b.html`:             "file:///C:/a%20b.html",
		`//?/UNC/host/share/a b.html`: "file://host/share/a%20b.html",
	} {
		if got := fileURL(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// What the browser leaves is no PDF of the page unless everything about it is right, and then nothing stays.
func TestPrintRefusesWhatIsNoPDF(t *testing.T) {
	for _, mode := range []string{"exit", "none", "empty", "nostart", "cut", "nopage", "other"} {
		b, page, out := setup(t, mode)
		err := b.Print(t.Context(), page, out, mark)
		if err == nil || !strings.Contains(err.Error(), "p.html") {
			t.Errorf("%s: %v", mode, err)
		}
		if mode == "exit" {
			if !strings.Contains(err.Error(), `cannot\x1b[2J print`) {
				t.Errorf("the error does not say what the browser said: %v", err)
			}
		} else if !errors.Is(err, ErrNotWhole) {
			t.Errorf("%s: %v", mode, err)
		}
		if got := left(t, out); len(got) != 0 {
			t.Errorf("%s: left behind %q", mode, got)
		}
	}
}

// A time limit, a cancel and the end of the browser itself end the processes it started; what is no whole PDF goes too.
func TestPrintEndsTheBrowser(t *testing.T) {
	for _, why := range []string{"limit", "cancel", "leave"} {
		l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("BROWSERPDF_ADDR", l.Addr().String())
		how := "hang"
		if why == "leave" {
			how = why
		}
		b, page, out := setup(t, how)
		ctx, cancel := context.WithCancel(t.Context())
		limit, want := time.Hour, context.Canceled
		if why == "limit" {
			limit, want = 10*time.Second, ErrPageLimit
		}
		var stays []string
		if why == "leave" {
			want, stays = nil, []string{"p.pdf"}
		}
		gone := make(chan error, 1)
		go func() {
			c, err := l.Accept() // the child runs
			if err != nil {
				gone <- err
				return
			}
			if why == "cancel" {
				cancel()
			}
			_ = c.SetReadDeadline(time.Now().Add(time.Minute))
			_, err = c.Read(make([]byte, 1)) // returns when the child is gone
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				gone <- err
				return
			}
			gone <- nil
		}()
		if err := b.print(ctx, page, out, mark, limit); !errors.Is(err, want) {
			t.Errorf("%s: %v", why, err)
		}
		_ = l.Close() // when no child ever came
		if err := <-gone; err != nil {
			t.Errorf("%s: the child of the browser: %v", why, err)
		}
		if got := left(t, out); !slices.Equal(got, stays) {
			t.Errorf("%s: left behind %q", why, got)
		}
		cancel()
	}
	b, page, out := setup(t, "good")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.Print(ctx, page, out, mark); !errors.Is(err, context.Canceled) || len(left(t, out)) != 0 {
		t.Errorf("an ended context: %v", err)
	}
}

func TestFind(t *testing.T) {
	if _, err := Find("chrome.exe"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("a relative path: %v", err)
	}
	dir := t.TempDir()
	if _, err := Find(filepath.Join(dir, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := Find(dir); err == nil {
		t.Error("a folder is no browser")
	}
	for _, p := range places() {
		if !filepath.IsAbs(p) {
			t.Errorf("%q is not absolute", p)
		}
	}
	name := filepath.Join(dir, "b")
	if err := os.WriteFile(name, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Find(name)
	if err != nil || b.Path != name || b.SHA256 != "7692c3ad3540bb803c020b3aee66cd8887123234ea0c6e7143c0add73ff431ed" {
		t.Fatalf("%+v %v", b, err)
	}
	if err := b.Unchanged(); err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(name, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.Unchanged(); err == nil {
		t.Error("another program at the same path is no error")
	}
}

// whole finds a page and a mark that lie across two of its blocks.
func TestWholeAcrossBlocks(t *testing.T) {
	for _, at := range []int{64<<10 - 5, 64<<10 + 64 - 5, 64<<10 + 64, 64<<10 + 64 + 4*len(mark) - 5, 128 << 10} {
		name := filepath.Join(t.TempDir(), "x.pdf")
		b := append([]byte("%PDF-"), bytes.Repeat([]byte("x"), at)...)
		b = append(append(b, "/Type /Page>>"+mark...), bytes.Repeat([]byte("y"), 200<<10)...)
		if err := os.WriteFile(name, append(b, "%%EOF"...), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := whole(name, mark); err != nil {
			t.Errorf("page at %d: %v", at, err)
		}
	}
}

func TestTail(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "said")) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if got := tail(f); got != "" {
		t.Error(got)
	}
	_, _ = f.WriteString(strings.Repeat("a", 3*maxOutput) + "end")
	if got := tail(f); len(got) != len("; the browser said: ")+maxOutput || !strings.HasSuffix(got, "aend") {
		t.Errorf("%d bytes", len(got))
	}
}
