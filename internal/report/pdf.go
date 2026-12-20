package report

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Printer prints a local HTML file as a PDF.
type Printer interface {
	// Print writes page as a PDF to out, which must not exist. It fails when the title of the PDF does not hold mark, which
	// stands in the title of page and of no other.
	Print(ctx context.Context, page, out, mark string) error
	// Unchanged reports an error when the printer is no longer the one that Options.PDFBy names.
	Unchanged() error
}

// link is how the templates start a link. Text of a device cannot look like one: its < and " are escaped.
var link = regexp.MustCompile(`<a href="[^"]*">`)

// onPaper is a page as it is printed. A browser would write a link into the PDF as the full path of the folder on this
// computer, and leave the stored data closed if it does not know the print style for it. The title names the HTML page by
// its hash, which tells the PDF of this page from any other: at its start, for a browser may cut a long title.
func onPaper(page []byte, sum string) []byte {
	s := link.ReplaceAllString(string(page), "<a>")
	s = strings.Replace(s, "<title>", "<title>HTML page SHA-256 "+sum+": ", 1)
	return []byte(strings.ReplaceAll(s, "<details>", "<details open>"))
}

// print adds a PDF of every page written so far.
func (w *writer) print(ctx context.Context) (err error) {
	tmp, err := os.MkdirTemp(w.f.dir, "printing-")
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	if tmp, err = filepath.Abs(tmp); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	for _, x := range slices.Clone(w.f.files) {
		stem, ok := strings.CutSuffix(x.Path, ".html")
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.printPage(ctx, tmp, x, path.Join("pdf", stem+".pdf")); err != nil {
			return fmt.Errorf("report: PDF of %s: %w", x.Path, err)
		}
	}
	return w.o.PDF.Unchanged()
}

func (w *writer) printPage(ctx context.Context, tmp string, x file, to string) (err error) {
	page, pdf := filepath.Join(tmp, "page.html"), filepath.Join(tmp, "page.pdf")
	b, err := os.ReadFile(filepath.Join(w.f.dir, filepath.FromSlash(x.Path))) //nolint:gosec // a page this report just wrote
	if err != nil {
		return err
	}
	if err := os.WriteFile(page, onPaper(b, x.SHA256), 0o600); err != nil { //nolint:gosec // in the temporary folder of print
		return err
	}
	if err := w.o.PDF.Print(ctx, page, pdf, x.SHA256); err != nil {
		return err
	}
	in, err := os.Open(pdf) //nolint:gosec // the file just printed
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.Close(), os.Remove(pdf)) }()
	out, err := w.f.create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
