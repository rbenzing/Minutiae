// Package report writes a case as a folder another person can read without Minutiae: HTML pages, CSV tables, the chain
// of custody and a hash list. It reads the case and never changes it, except for the audit entries of the report.
package report

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/present"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/hashsets"
	"github.com/rbenzing/minutiae/internal/keywords"
	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/records"
)

// The audit entries of a report: one before anything is written, one after.
const (
	ActionCreate = "report.create"
	ActionDone   = "report.done"
	ActionFailed = "report.failed"
)

// ErrInsideCase refuses an output folder inside the case directory.
var ErrInsideCase = errors.New("the report folder must be outside the case directory")

// Options say what a report holds.
type Options struct {
	Title      string
	Filter     records.Filter
	FilterText []string               // the filter as the examiner gave it, printed
	Verify     *evidence.VerifyReport // the result of the integrity check; nil: none was made for this report
	Created    time.Time
	PDF        Printer          // prints every page as a PDF too; nil: none
	PDFBy      string           // the program behind PDF, printed and audited
	Keywords   *keywords.List   // a keyword list to search the report's records for; nil: no keywords section
	Hashes     *hashsets.Result // the case's artifacts compared with hash sets; nil: no hash set section

	open func(name string) (io.WriteCloser, error) // a test seam
}

// Result says what was written.
type Result struct {
	Dir     string `json:"dir"`
	Records int64  `json:"records"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
	// SumsSHA256 is the SHA-256 of SHA256SUMS, which lists every other file.
	SumsSHA256 string `json:"sums_sha256"`
}

// Create writes the report of c into dir, which must not exist. The audit log says so before the folder is made, and how
// it ended after; a report that did not finish keeps the file INCOMPLETE.txt.
func Create(ctx context.Context, c *evidence.Case, dir string, o Options) (Result, error) {
	in, err := evidence.PathInside(c.Dir, dir)
	if err != nil {
		return Result{}, fmt.Errorf("report folder: %w", err)
	}
	if in {
		return Result{}, ErrInsideCase
	}
	r, err := records.NewReader(c)
	if err != nil {
		return Result{}, err
	}
	if id := c.LiveIngest(); id != "" {
		return Result{}, fmt.Errorf("report: %w: %s", evidence.ErrIngestActive, id)
	}
	w := &writer{c: c, r: r, o: o}
	if err := w.survey(ctx); err != nil {
		return Result{}, err
	}
	if o.Keywords != nil { // searched before anything is audited or written, so a report that cannot search is refused whole
		kw, err := keywords.Run(ctx, r, o.Filter, *o.Keywords, keywords.MaxListed)
		if err != nil {
			return Result{}, err
		}
		w.kw = &kw
	}
	if w.o.open == nil {
		w.o.open = createExclusive
	}
	w.o.Title = strings.TrimSpace(o.Title)
	if w.o.Title == "" {
		w.o.Title = "Report of case " + c.Meta.ID
	}
	details := map[string]any{
		"dir": dir, "title": w.o.Title, "filter": append([]string{}, o.FilterText...), "records": w.total, "integrity_checked": o.Verify != nil,
	}
	if o.PDF != nil {
		details["pdf_by"] = o.PDFBy
	}
	if l := o.Keywords; l != nil {
		details["keywords_list"], details["keywords_sha256"], details["keywords_mode"] = l.Name, l.SHA256, keywordMode(*l)
	}
	if o.Hashes != nil {
		details["hash_sets"] = hashSetDetails(o.Hashes)
	}
	_, err = c.Audit.Append(ActionCreate, "", details)
	if err != nil {
		return Result{}, fmt.Errorf("report: %w", err)
	}
	res, err := w.write(ctx, dir)
	if err != nil {
		_, aerr := c.Audit.Append(ActionFailed, "", map[string]any{"dir": dir, "error": err.Error()})
		return Result{}, errors.Join(err, aerr)
	}
	_, err = c.Audit.Append(ActionDone, "", map[string]any{
		"dir": dir, "records": res.Records, "files": res.Files, "bytes": res.Bytes, "sums_sha256": res.SumsSHA256,
	})
	if err != nil {
		return Result{}, fmt.Errorf("report: the files are written, but stay marked as unfinished, because the audit log took no closing entry: %w", err)
	}
	if err := w.f.unmark(); err != nil {
		_, aerr := c.Audit.Append(ActionFailed, "", map[string]any{"dir": dir, "error": err.Error()})
		return Result{}, errors.Join(err, aerr)
	}
	return res, nil
}

// writer is one report being written.
type writer struct {
	c     *evidence.Case
	r     *records.Reader
	o     Options
	f     *folder
	types []records.StatRow // the selected records by type, in the order shown
	over  records.Overview
	total int64 // selected
	all   int64 // stored, superseded runs included

	index      []indexed         // every record of the report and its page, for the timeline
	untimedAll int64             // selected records with no time at all
	states     map[string]string // one copy of each state text the index holds

	locs      []locationItem // the locations of the records written so far
	locTotals locations.Totals

	kw *keywords.Result // the keyword search, made before the report is audited; nil: no list
}

// survey reads the counts the report is checked against.
func (w *writer) survey(ctx context.Context) (err error) {
	if w.types, err = w.r.Stats(ctx, w.o.Filter, "type"); err != nil {
		return err
	}
	slices.SortFunc(w.types, func(a, b records.StatRow) int { return present.TypeOrder(a.Key, b.Key) })
	for _, t := range w.types {
		w.total += t.Count
	}
	if w.over, err = w.r.Overview(ctx, w.o.Filter); err != nil {
		return err
	}
	w.all, _, err = w.r.Count(ctx, records.Filter{IncludeSuperseded: true}, 0)
	return err
}

func (w *writer) head(title, what string) page {
	return page{Title: title, What: what, Report: w.o.Title, Case: w.c.Meta.ID}
}

func (w *writer) write(ctx context.Context, dir string) (Result, error) {
	f, err := newFolder(dir, w.o.open)
	if err != nil {
		return Result{}, err
	}
	w.f = f
	ov := overview{}
	for i, t := range w.types {
		l, err := w.writeType(ctx, i, t)
		if err != nil {
			return Result{}, err
		}
		ov.Records = append(ov.Records, l)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := w.writeTimeline(ctx, &ov); err != nil {
		return Result{}, err
	}
	if err := w.writeComms(ctx, &ov); err != nil {
		return Result{}, err
	}
	if err := w.writeLocations(&ov); err != nil {
		return Result{}, err
	}
	if err := w.writeKeywords(&ov); err != nil {
		return Result{}, err
	}
	if err := w.writeHashes(&ov); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := w.writeCustody(&ov); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	w.describe(&ov)
	out, err := f.create("report.html")
	if err != nil {
		return Result{}, err
	}
	if err := errors.Join(templates.ExecuteTemplate(out, "overview", ov), out.Close()); err != nil {
		return Result{}, err
	}
	if w.o.PDF != nil {
		if err := w.print(ctx); err != nil {
			return Result{}, err
		}
	}
	sums, err := f.sums()
	if err != nil {
		return Result{}, err
	}
	res := Result{Dir: dir, Records: w.total, Files: len(f.files), SumsSHA256: sums}
	for _, x := range f.files {
		res.Bytes += x.Size
	}
	return res, nil
}

var (
	recordCols    = []string{"id", "type", "time", "time end", "state", "summary", "body"}
	recordEndCols = []string{"cut or altered", "provenance problems", "stored data"}
)

// writeType writes the records of one type as pages and as a table.
func (w *writer) writeType(ctx context.Context, no int, t records.StatRow) (l listed, err error) {
	lay := present.LayoutOf(t.Key)
	name := fileName(no, t.Key)
	l = listed{Title: lay.Title, Count: t.Count, Table: "csv/" + name + ".csv"}
	csv, err := newTable(w.f, l.Table, slices.Concat(recordCols, lay.Fields, present.SourceNames, recordEndCols))
	if err != nil {
		return l, err
	}
	defer func() { err = errors.Join(err, csv.Close()) }()
	head := w.head(lay.Title, "records")
	head.Total = t.Count
	p := newPages(w.f, path.Join("records", name), "record", head)
	defer func() { err = errors.Join(err, p.end()) }()
	l.Page = p.first()
	flt := w.o.Filter
	flt.Types = []string{t.Key}
	var from, to *records.Time // as the records give them, with their basis
	err = w.r.EachFull(ctx, flt, func(full records.Full) error {
		if ts := full.TS; ts != nil {
			if from == nil || ts.T.Before(from.T) {
				from = ts
			}
			if to == nil || ts.T.After(to.T) {
				to = ts
			}
		}
		it := present.ItemOf(full)
		if err := p.add(it); err != nil {
			return err
		}
		w.index = append(w.index, indexed{id: full.ID, page: p.current(), state: w.intern(it.State)})
		if err := w.addLocations(full, p.current(), w.index[len(w.index)-1].state); err != nil {
			return err
		}
		return csv.add(rowOf(it))
	})
	if err != nil {
		return l, err
	}
	l.First, l.Last = present.TimeText(from), present.TimeText(to)
	return l, p.Close()
}

// row is the item as a row of its table.
func rowOf(it present.Item) []string {
	out := []string{strconv.FormatInt(it.ID, 10), it.Type, it.Time, it.Ended, it.State, it.Summary, it.Body}
	for _, f := range it.Fields {
		out = append(out, f.Value)
	}
	for _, f := range it.Source {
		out = append(out, f.Value)
	}
	problems := it.Problems
	if it.Unreadable != "" {
		problems = append([]string{it.Unreadable}, problems...)
	}
	return append(out, strings.Join(it.Altered, "\n"), strings.Join(problems, "\n"), it.Payload)
}

// fileName is a file name for a record type. A type name can come from a hostile database, so anything but plain
// characters is replaced, and the number keeps two such names apart.
func fileName(no int, typ string) string {
	if present.HasLayout(typ) {
		return typ
	}
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '-'
	}, typ)
	return fmt.Sprintf("other-%02d-%s", no+1, safe[:min(len(safe), 40)])
}

func (w *writer) writeCustody(ov *overview) error {
	man, err := w.c.Manifest()
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	entries, err := w.c.ReadAudit()
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	audit, err := auditRows(entries)
	if err != nil {
		return err
	}
	jobs, err := parseJobs(entries)
	if err != nil {
		return err
	}
	ov.artifacts, ov.jobs = man, jobs
	last := entries[len(entries)-1] // never empty: this report's own entry is in it
	ov.auditSeq, ov.auditHash = last.Seq, last.Hash
	for _, x := range []struct {
		title, what, name string
		cols              []string
		rows              [][]string
	}{
		{"Artifacts", "artifacts", "artifacts", artifactCols, artifactRows(man)},
		{"Parse jobs", "jobs", "jobs", jobCols, jobs.rows},
		{"Audit log", "entries", "audit", auditCols, audit},
	} {
		l, err := writeList(w.f, w.head(x.title, x.what), x.name, x.cols, x.rows)
		if err != nil {
			return err
		}
		ov.Custody = append(ov.Custody, l)
	}
	return nil
}
