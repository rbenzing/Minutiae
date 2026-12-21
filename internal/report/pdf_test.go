package report

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	if len(mark) != 64 || !bytes.Contains(b, []byte("<title>HTML page SHA-256 "+mark+": ")) && !bytes.Contains(b, []byte("<title>Part SHA-256 "+mark+", part ")) {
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
	if ents, _ := os.ReadDir(dir); len(ents) != 7 { // report.html, SHA256SUMS, csv, custody, pdf, records, timeline (no address: no comms)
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

// A page of more entries than a PDF part holds is printed in parts, each of whole entries, in order, with the head and the
// foot of the page; together the parts hold every entry once. Each names the page and itself by hash, and an entry larger
// than a part is printed alone.
func TestReportPDFInParts(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recs := recordstest.Records(art.ID, partEntries+10, 1)
	for i := range recs {
		recs[i].Type, recs[i].Payload = "note", recordstest.ValidPayload("note")
	}
	recs[3].Payload["stored"] = strings.Repeat("stored data ", partBytes/12+1)
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	p := &fakePrinter{}
	dir, res := mustCreate(t, c, Options{PDF: p, PDFBy: "x"})
	files := tree(t, dir)
	stem := ""
	for rel := range files {
		if s, ok := strings.CutSuffix(rel, ".html"); ok && strings.HasPrefix(rel, "records/") {
			stem = s // the only page of records
		}
	}
	page := read(t, dir, stem+".html")
	if _, ok := files["pdf/"+stem+".pdf"]; ok {
		t.Fatal("a page in parts has a PDF of the whole too")
	}
	article := regexp.MustCompile(`<article id="r(\d+)"`)
	from, to := strings.Index(page, "<article"), strings.LastIndex(page, "</article>\n")+len("</article>\n")
	head, foot, blocks := page[:from], page[to:], map[string]string{}
	for _, b := range strings.SplitAfter(page[from:to], "</article>\n") {
		if m := article.FindStringSubmatch(b); m != nil {
			blocks[m[1]] = b
		}
	}
	var ids []string
	sums := read(t, dir, sumsName)
	n := strings.Count(sums, "  pdf/"+stem+"-part-")
	if n < 3 {
		t.Fatalf("%d parts", n)
	}
	for k := 1; k <= n; k++ {
		rel := fmt.Sprintf("pdf/%s-part-%04d.pdf", stem, k)
		if files[rel] == "" || !strings.Contains(sums, files[rel]+"  "+rel+"\n") {
			t.Errorf("%s is not in the hash list", rel)
		}
		got := strings.TrimPrefix(read(t, dir, rel), "%PDF-")
		m := regexp.MustCompile(`<title>Part SHA-256 ([0-9a-f]{64}), part (\d+) of ` + strconv.Itoa(n) + ` of HTML page SHA-256 ` + files[stem+".html"] + `: `).FindStringSubmatch(got)
		if m == nil || m[2] != strconv.Itoa(k) {
			t.Fatalf("%s: title %q", rel, got[:min(len(got), 400)])
		}
		if !strings.Contains(got, "<header><p class=\"note\">Printed in parts: this is part "+m[2]+" of "+strconv.Itoa(n)+" of the page.</p>") ||
			!strings.HasSuffix(got, link.ReplaceAllString(foot, "<a>")) || !strings.Contains(got, "<details open>") {
			t.Errorf("%s: no note, no foot or closed data", rel)
		}
		in := article.FindAllStringSubmatch(got, -1)
		if len(in) == 0 || len(in) > partEntries || len(in) > 1 && strings.Contains(got, "stored data stored data") {
			t.Errorf("%s: %d entries, the large one not alone", rel, len(in))
		}
		cut := head
		for _, id := range in {
			ids = append(ids, id[1])
			cut += blocks[id[1]]
		}
		if m[1] != sha(cut+foot) {
			t.Errorf("%s: the title does not hold the hash of the part as cut from the page", rel)
		}
	}
	want := article.FindAllStringSubmatch(page, -1)
	if len(ids) != len(want) {
		t.Fatalf("%d entries printed of %d", len(ids), len(want))
	}
	for i := range want {
		if ids[i] != want[i][1] {
			t.Fatalf("entry %d is %s, want %s", i, ids[i], want[i][1])
		}
	}
	if !strings.Contains(head, "<header>") || p.n != strings.Count(sums, "  pdf/") || len(files) != res.Files {
		t.Errorf("%d prints, %d files, %+v", p.n, len(files), res)
	}
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Cut at the places the page writer noted, the parts give back the page: its head, every entry once and in order, its foot.
func TestPDFPartsRejoin(t *testing.T) {
	head, foot := "<head><header>h</header>", "<nav>f</nav>"
	entries := []string{"<article>1</article>\n", "<article>22</article>\n", "<article>" + strings.Repeat("3", 40) + "</article>\n", "<tr>4</tr>\n"}
	page, cuts := head, []int64{}
	for _, e := range entries {
		cuts = append(cuts, int64(len(page)))
		page += e
	}
	cuts = append(cuts, int64(len(page)))
	page += foot
	for _, c := range []struct {
		bytes, entries int
		want           [][]int // the entries of each part
	}{
		{1 << 20, 100, [][]int{{0, 1, 2, 3}}},
		{1 << 20, 2, [][]int{{0, 1}, {2, 3}}},
		{45, 100, [][]int{{0, 1}, {2}, {3}}}, // the third is larger than a part
		{1, 100, [][]int{{0}, {1}, {2}, {3}}},
	} {
		parts, err := cutPage([]byte(page), cuts, c.bytes, c.entries)
		if err != nil {
			t.Fatal(err)
		}
		if len(parts) != len(c.want) {
			t.Fatalf("%d/%d: %d parts, want %d", c.bytes, c.entries, len(parts), len(c.want))
		}
		for i, idx := range c.want {
			want := head
			for _, e := range idx {
				want += entries[e]
			}
			if want += foot; string(parts[i]) != want {
				t.Errorf("%d/%d part %d: %q, want %q", c.bytes, c.entries, i, parts[i], want)
			}
		}
	}
	if parts, err := cutPage([]byte(page), nil, 1, 1); err != nil || len(parts) != 1 || string(parts[0]) != page {
		t.Errorf("a page without entries: %q %v", parts, err)
	}
	for _, bad := range [][]int64{{5}, {30, 10}, {int64(len(page)) + 1, int64(len(page)) + 2}, {-1, 3}} {
		if _, err := cutPage([]byte(page), bad, 1, 1); err == nil {
			t.Errorf("cuts %v accepted", bad)
		}
	}
}

// A page that changed on the disk after it was written and hashed is not printed under the hash it no longer has.
func TestReportPDFRefusesAChangedPage(t *testing.T) {
	c := pdfCase(t, 3)
	dir := filepath.Join(t.TempDir(), "report")
	p := &changing{fakePrinter: &fakePrinter{}, page: filepath.Join(dir, "custody", "audit-0001.html")}
	_, err := Create(ctx, c, dir, Options{Created: created, PDF: p, PDFBy: "x"})
	if err == nil || !strings.Contains(err.Error(), "custody/audit-0001.html") || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a changed page: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pdf", "custody", "audit-0001.pdf")); err == nil {
		t.Error("the changed page was printed")
	}
	if read(t, dir, markName) != markText {
		t.Error("not marked")
	}
}

// changing changes a page of the report while the first page is printed.
type changing struct {
	*fakePrinter
	page string
}

func (p *changing) Print(ctx context.Context, page, out, mark string) error {
	if p.n == 0 {
		b, err := os.ReadFile(p.page)
		if err != nil {
			return err
		}
		if err := os.WriteFile(p.page, bytes.Replace(b, []byte("Audit log"), []byte("Audit 1og"), 1), 0o600); err != nil { //nolint:gosec // the test's own folder
			return err
		}
	}
	return p.fakePrinter.Print(ctx, page, out, mark)
}
