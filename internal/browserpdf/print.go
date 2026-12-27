package browserpdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// PageLimit is how long the browser may take for one page.
const PageLimit = 5 * time.Minute

// ErrPageLimit ends a page that took longer.
var ErrPageLimit = errors.New("the browser did not finish the page in time")

// maxOutput is how much of what the browser printed an error repeats.
const maxOutput = 4 << 10

// Print writes the local HTML file page as a PDF to out, which must not exist; both paths are absolute. The title of the
// page holds mark, ASCII letters and digits that no other page has: a browser that cannot open an address prints a page
// of its own and reports no error. The browser is started without a window, with a new profile beside out, and told to
// use no extensions and no network; a policy of the computer can overrule that. When Print returns, its processes and its
// profile are gone, and out exists only if it is a whole PDF of page.
func (b Browser) Print(ctx context.Context, page, out, mark string) error {
	return b.print(ctx, page, out, mark, PageLimit)
}

func (b Browser) print(ctx context.Context, page, out, mark string, limit time.Duration) (err error) {
	if !aMark.MatchString(mark) {
		return fmt.Errorf("print %q: %q is no mark", page, mark)
	}
	if !filepath.IsAbs(page) || !filepath.IsAbs(out) {
		return fmt.Errorf("print %q to %q: both paths must be absolute", page, out)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(fmt.Errorf("print to %q: it must not exist", out), err)
	}
	profile, err := os.MkdirTemp(filepath.Dir(out), "browser-")
	if err != nil {
		return fmt.Errorf("browser profile: %w", err)
	}
	defer func() {
		err = errors.Join(err, removeAll(profile))
		if err != nil {
			if rerr := os.Remove(out); !errors.Is(rerr, fs.ErrNotExist) {
				err = errors.Join(err, rerr)
			}
		}
	}()

	ctx, cancel := context.WithTimeoutCause(ctx, limit, ErrPageLimit)
	defer cancel()
	// a file, not a pipe: a child that holds it does not keep Wait from returning
	said, err := os.OpenFile(filepath.Join(profile, "said.txt"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("browser profile: %w", err)
	}
	defer func() { err = errors.Join(err, said.Close()) }()
	cmd := exec.Command(b.Path, arguments(profile, page, out)...) //nolint:gosec,noctx // the browser of Find; run ends it with its children
	cmd.Dir = profile
	cmd.Stdout, cmd.Stderr = said, said
	if err := run(ctx, cmd); err != nil {
		return fmt.Errorf("print %q: %w%s", page, err, tail(said))
	}
	if err := whole(out, mark); err != nil {
		return fmt.Errorf("print %q: %w%s", page, err, tail(said))
	}
	return nil
}

// arguments start the browser for one page. The dead proxy takes every request, those to this computer included: a page
// of a report asks for nothing, and the browser shall not either.
func arguments(profile, page, out string) []string {
	return append(quiet(profile, "<-loopback>"),
		"--headless", "--disable-gpu", "--no-pdf-header-footer", "--print-to-pdf="+out, fileURL(page))
}

// quiet are the arguments of every start: a profile of its own, no extension, and a dead proxy for every address but those
// of except. A browser started as administrator could start itself again without those rights, as a process that is not
// ours: --do-not-de-elevate keeps it from that.
func quiet(profile, except string) []string {
	return []string{
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-sync",
		"--disable-background-networking", "--disable-component-update", "--disable-breakpad", "--do-not-de-elevate",
		"--proxy-server=http://127.0.0.1:9", "--proxy-bypass-list=" + except,
		"--user-data-dir=" + profile,
	}
}

func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if rest, ok := strings.CutPrefix(p, "//?/UNC/"); ok { // the long form of a share
		p = "//" + rest
	} else if rest, ok := strings.CutPrefix(p, "//?/"); ok { // the long form of a path on a drive
		p = rest
	}
	u := url.URL{Scheme: "file", Path: p}
	if rest, ok := strings.CutPrefix(p, "//"); ok { // a share: \\host\share\...
		host, share, _ := strings.Cut(rest, "/")
		u.Host, u.Path = host, "/"+share
	} else if !strings.HasPrefix(p, "/") {
		u.Path = "/" + p
	}
	return u.String()
}

// run starts cmd and waits for it. When ctx ends first, or cmd ends, every process it started is ended too.
func run(ctx context.Context, cmd *exec.Cmd) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	t, err := hold(cmd)
	if err != nil {
		return errors.Join(err, cmd.Process.Kill(), cmd.Wait())
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
		t.end()
		return err
	case <-ctx.Done():
		t.end()
		<-done
		return context.Cause(ctx)
	}
}

// removeAll removes dir. Windows keeps a file of an ended process open for a moment, so it tries for a while.
func removeAll(dir string) error {
	var err error
	for wait := 10 * time.Millisecond; wait < 4*time.Second; wait *= 2 {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(wait)
	}
	return fmt.Errorf("browser profile left behind: %w", err)
}

// ErrNotWhole says that the browser wrote no PDF, a part of one, or one of another page.
var ErrNotWhole = errors.New("the browser wrote no whole PDF of the page")

var aMark = regexp.MustCompile(`^[0-9A-Za-z]{16,}$`)

// aPage matches the dictionary of a page, not that of the page tree.
var aPage = regexp.MustCompile(`/Type\s*/Page[^s]`)

// whole checks the two ends of the file, that it holds a page and that its title holds mark: as it is, or in UTF-16 when
// the title has other than ASCII characters.
func whole(name, mark string) error {
	f, err := os.Open(name) //nolint:gosec // the file the browser was told to write
	if err != nil {
		return errors.Join(ErrNotWhole, err)
	}
	defer func() { _ = f.Close() }()
	var wide strings.Builder
	for _, c := range []byte(mark) {
		fmt.Fprintf(&wide, "%04X", c)
	}
	const block = 64 << 10
	over := 64 + wide.Len() // a match is shorter
	buf, n, first, pages, marked := make([]byte, over+block), 0, true, false, false
	for {
		m, err := io.ReadFull(f, buf[n:])
		n += m
		if first && !bytes.HasPrefix(buf[:n], []byte("%PDF-")) {
			return fmt.Errorf("%w: it does not start as one", ErrNotWhole)
		}
		first = false
		pages = pages || aPage.Match(buf[:n])
		marked = marked || bytes.Contains(buf[:n], []byte(mark)) || bytes.Contains(buf[:n], []byte(wide.String()))
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
		n = copy(buf, buf[n-over:n])
	}
	if !bytes.HasSuffix(bytes.TrimRight(buf[:n], "\r\n"), []byte("%%EOF")) {
		return fmt.Errorf("%w: its end is missing", ErrNotWhole)
	}
	if !pages {
		return fmt.Errorf("%w: it holds no page", ErrNotWhole)
	}
	if !marked {
		return fmt.Errorf("%w: its title is of another page", ErrNotWhole)
	}
	return nil
}

// tail is the end of what the browser said, as a part of an error.
func tail(f *os.File) string {
	fi, err := f.Stat()
	if err != nil {
		return "; what the browser said is lost: " + err.Error()
	}
	b, err := io.ReadAll(io.NewSectionReader(f, max(0, fi.Size()-maxOutput), maxOutput))
	if err != nil {
		return "; what the browser said is lost: " + err.Error()
	}
	if b = bytes.TrimSpace(b); len(b) == 0 {
		return ""
	}
	return "; the browser said: " + safetext.Line(string(b))
}
