package report

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// fakePrinter writes the page it got into the "PDF".
type fakePrinter struct {
	fail    string // the page whose heading holds it fails
	changed error
	n       int
}

func (p *fakePrinter) Print(_ context.Context, page, out, mark string) error {
	p.n++
	b, err := os.ReadFile(page) //nolint:gosec // the test's own folder
	if err != nil {
		return err
	}
	if len(mark) != 64 || !bytes.Contains(b, []byte("<title>HTML page SHA-256 "+mark+": ")) {
		return errors.New("the title of the page does not hold the mark")
	}
	if p.fail != "" && bytes.Contains(b, []byte(p.fail)) {
		return errors.New("printer on fire")
	}
	return os.WriteFile(out, append([]byte("%PDF-"), b...), 0o600) //nolint:gosec // the test's own folder
}

func (p *fakePrinter) Unchanged() error { return p.changed }

func pdfCase(t *testing.T, n int) *evidence.Case {
	t.Helper()
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recordstest.Ingest(t, c, parser, []string{art.ID}, recordstest.Records(art.ID, n, 1))
	return c
}

// Every page has a PDF that is hashed, counted and listed like any other file. What is printed holds no link, which would
// carry the folder of the examiner, and shows the stored data.
func TestReportPDF(t *testing.T) {
	c := pdfCase(t, 30)
	p := &fakePrinter{}
	dir, res := mustCreate(t, c, Options{PDF: p, PDFBy: "a browser 1.2"})
	files, sums, pages := tree(t, dir), read(t, dir, sumsName), 0
	for rel := range files {
		stem, ok := strings.CutSuffix(rel, ".html")
		if !ok {
			continue
		}
		pages++
		pdf := "pdf/" + stem + ".pdf"
		if files[pdf] == "" || !strings.Contains(sums, files[pdf]+"  "+pdf+"\n") {
			t.Fatalf("%s has no PDF in the hash list", rel)
		}
		if !strings.Contains(read(t, dir, pdf), "<title>HTML page SHA-256 "+files[rel]+": ") {
			t.Errorf("%s: the PDF does not name its page by the hash", rel)
		}
		got, page := read(t, dir, pdf), read(t, dir, rel)
		if strings.Contains(got, "href") || strings.Contains(got, "<details>") {
			t.Errorf("%s: printed with a link or with closed data", rel)
		}
		if strings.Count(got, "<details open>") != strings.Count(page, "<details>") || strings.Count(got, "<a>") != strings.Count(page, "<a ") ||
			strings.Count(got, "<article") != strings.Count(page, "<article") {
			t.Errorf("%s: the printed page is another one", rel)
		}
	}
	if pages < 4 || p.n != pages || len(files) != res.Files {
		t.Errorf("%d pages, %d printed, %d files, %+v", pages, p.n, len(files), res)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 6 { // report.html, SHA256SUMS, csv, custody, pdf, records
		t.Errorf("left in the folder: %v", ents)
	}
	if !strings.Contains(read(t, dir, "report.html"), "a browser 1.2") {
		t.Error("the first page does not say what made the PDF files")
	}
	es, _ := c.ReadAudit()
	for _, e := range es {
		if e.Action == ActionCreate && e.Details["pdf_by"] != "a browser 1.2" {
			t.Errorf("audit: %v", e.Details)
		}
	}
}

func TestReportWithoutPDF(t *testing.T) {
	c := pdfCase(t, 3)
	dir, _ := mustCreate(t, c, Options{})
	if _, err := os.Stat(filepath.Join(dir, "pdf")); err == nil || strings.Contains(read(t, dir, "report.html"), "PDF") {
		t.Error("a report without PDF files speaks of them")
	}
	es, _ := c.ReadAudit()
	for _, e := range es {
		if _, ok := e.Details["pdf_by"]; ok {
			t.Errorf("audit: %v", e.Details)
		}
	}
}

// A page that is not printed, or a browser that changed on the way, leaves the report marked as unfinished.
func TestReportPDFFailure(t *testing.T) {
	for name, p := range map[string]*fakePrinter{
		"a page":              {fail: "<h1><bdi>Audit log"},
		"the browser changed": {changed: errors.New("it changed")},
	} {
		c := pdfCase(t, 3)
		dir := filepath.Join(t.TempDir(), "report")
		_, err := Create(ctx, c, dir, Options{Created: created, PDF: p, PDFBy: "x"})
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		if p.fail != "" && !strings.Contains(err.Error(), "custody/audit-0001.html") {
			t.Errorf("the error does not name the page: %v", err)
		}
		if read(t, dir, markName) != markText {
			t.Errorf("%s: not marked", name)
		}
		if got := auditActions(t, c); len(got) != 2 || got[1] != ActionFailed {
			t.Errorf("%s: audit %v", name, got)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "printing-*")); len(left) != 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
	c := pdfCase(t, 3)
	cctx, cancel := context.WithCancel(ctx)
	p := &fakePrinter{}
	_, err := Create(cctx, c, filepath.Join(t.TempDir(), "r"), Options{Created: created, PDF: cancelling{p, cancel}, PDFBy: "x"})
	if !errors.Is(err, context.Canceled) || p.n != 1 {
		t.Errorf("a cancel: %v after %d pages", err, p.n)
	}
}

type cancelling struct {
	*fakePrinter
	cancel func()
}

func (p cancelling) Print(ctx context.Context, page, out, mark string) error {
	defer p.cancel()
	return p.fakePrinter.Print(ctx, page, out, mark)
}

// sheets is the size of the largest page tree of a PDF: the root.
func sheets(pdf string) int {
	n := 0
	for _, m := range regexp.MustCompile(`/Type /Pages\s+/Count (\d+)`).FindAllStringSubmatch(pdf, -1) {
		k, _ := strconv.Atoi(m[1])
		n = max(n, k)
	}
	return n
}

// The browser of the computer prints a report: short records share sheets, the data stored with a record is on paper
// though the page shows it closed, and no link carries the folder. That each PDF is of its own page is checked by the
// browser package, by the mark in the title.
func TestRealBrowserPrints(t *testing.T) {
	b, err := browserpdf.Find("")
	if errors.Is(err, browserpdf.ErrNoBrowser) {
		t.Skip("no browser found")
	}
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("the browser refuses to run as root")
	}
	const n = 80
	dir, _ := mustCreate(t, pdfCase(t, n), Options{PDF: b, PDFBy: b.String()})
	onRecords, printed := 0, 0
	for rel := range tree(t, dir) {
		if !strings.HasPrefix(rel, "pdf/") {
			continue
		}
		printed++
		pdf := read(t, dir, rel)
		if strings.Contains(pdf, "/URI") || strings.Contains(pdf, "file://") {
			t.Errorf("%s holds a link", rel)
		}
		if strings.HasPrefix(rel, "pdf/records/") {
			onRecords += sheets(pdf)
		}
	}
	t.Logf("%s: %d files, %d records on %d sheets", b, printed, n, onRecords)
	if printed < 4 || onRecords == 0 || onRecords > n*2/3 {
		t.Errorf("%d files, %d records on %d sheets", printed, n, onRecords)
	}

	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recs := recordstest.Records(art.ID, 1, 1)
	recs[0].Payload["only_stored"] = strings.Repeat("stored data ", 8000)
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	dir = filepath.Join(t.TempDir(), "report") // with a long title that is not ASCII
	if runtime.GOOS == "windows" {
		dir = `\\?\` + dir // the long form of a path
	}
	if _, err := Create(ctx, c, dir, Options{Created: created, Title: strings.Repeat("תיק ", 2000), PDF: b, PDFBy: b.String()}); err != nil {
		t.Fatal(err)
	}
	stored := 0
	for rel := range tree(t, dir) {
		if strings.HasPrefix(rel, "pdf/records/") {
			stored += sheets(read(t, dir, rel))
		}
	}
	if stored < 6 {
		t.Errorf("96,000 letters of stored data are on %d sheets", stored)
	}
}
