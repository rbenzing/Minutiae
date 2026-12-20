package report

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// A browser needs memory and time that grow with the entries of what it prints (docs/performance.md), so a page of more
// is printed in parts of whole entries: at most partEntries entries and partBytes bytes of them, or one entry alone.
const (
	partEntries = 250
	partBytes   = 512 << 10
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
// computer, and leave the stored data closed if it does not know the print style for it. The title starts with name, which
// tells the PDF of this page from any other: at its start, for a browser may cut a long title. A note goes at the top.
func onPaper(page []byte, name, note string) []byte {
	s := link.ReplaceAllString(string(page), "<a>")
	s = strings.Replace(s, "<title>", "<title>"+name, 1)
	if note != "" {
		s = strings.Replace(s, "<header>", "<header>"+note, 1)
	}
	return []byte(strings.ReplaceAll(s, "<details>", "<details open>"))
}

func partNote(k, n int) string {
	return fmt.Sprintf(`<p class="note">Printed in parts: this is part %d of %d of the page.</p>`, k, n)
}

// cutPage cuts a page at cuts, where its entries start and then its foot, into parts of the head, a run of entries and the
// foot. A page without cuts is one part.
func cutPage(page []byte, cuts []int64, maxBytes, maxEntries int) ([][]byte, error) {
	if len(cuts) == 0 {
		return [][]byte{page}, nil
	}
	if len(cuts) < 2 || cuts[0] < 0 || cuts[len(cuts)-1] > int64(len(page)) {
		return nil, fmt.Errorf("the entries of the page are not where they were written: %v", cuts)
	}
	for i := 1; i < len(cuts); i++ {
		if cuts[i] <= cuts[i-1] {
			return nil, fmt.Errorf("the entries of the page are not where they were written: %v", cuts)
		}
	}
	head, foot := page[:cuts[0]], page[cuts[len(cuts)-1]:]
	var parts [][]byte
	for from := 0; from < len(cuts)-1; {
		to := from + 1
		for to < len(cuts)-1 && to-from < maxEntries && cuts[to+1]-cuts[from] <= int64(maxBytes) {
			to++
		}
		parts = append(parts, slices.Concat(head, page[cuts[from]:cuts[to]], foot))
		from = to
	}
	return parts, nil
}

// print adds a PDF of every page written so far, or a PDF of each of its parts.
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
		if err := w.printPage(ctx, tmp, x, path.Join("pdf", stem)); err != nil {
			return fmt.Errorf("report: PDF of %s: %w", x.Path, err)
		}
	}
	return w.o.PDF.Unchanged()
}

// printPage writes to.pdf, or to-part-0001.pdf and on for a page printed in parts.
func (w *writer) printPage(ctx context.Context, tmp string, x file, to string) error {
	b, err := os.ReadFile(filepath.Join(w.f.dir, filepath.FromSlash(x.Path))) //nolint:gosec // a page this report just wrote
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != x.SHA256 {
		return errors.New("the page changed on the disk after it was written")
	}
	parts, err := cutPage(b, x.cuts, partBytes, partEntries)
	if err != nil {
		return err
	}
	if len(parts) == 1 {
		return w.printPart(ctx, tmp, onPaper(b, "HTML page SHA-256 "+x.SHA256+": ", ""), x.SHA256, to+".pdf")
	}
	for i, part := range parts {
		sum := sha256.Sum256(part)
		mark, k := hex.EncodeToString(sum[:]), i+1
		name := fmt.Sprintf("Part SHA-256 %s, part %d of %d of HTML page SHA-256 %s: ", mark, k, len(parts), x.SHA256)
		if err := w.printPart(ctx, tmp, onPaper(part, name, partNote(k, len(parts))), mark, fmt.Sprintf("%s-part-%04d.pdf", to, k)); err != nil {
			return fmt.Errorf("part %d of %d: %w", k, len(parts), err)
		}
	}
	return nil
}

func (w *writer) printPart(ctx context.Context, tmp string, paper []byte, mark, to string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	page, pdf := filepath.Join(tmp, "page.html"), filepath.Join(tmp, "page.pdf")
	if err := os.WriteFile(page, paper, 0o600); err != nil { //nolint:gosec // in the temporary folder of print
		return err
	}
	if err := w.o.PDF.Print(ctx, page, pdf, mark); err != nil {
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
