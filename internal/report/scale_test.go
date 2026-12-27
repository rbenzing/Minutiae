//go:build scale

package report

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// TestScaleReport writes the report of a case with 100,000 records of about 1 KiB and logs its time, its size and the
// heap it needed. With MINUTIAE_SCALE_PDF set it prints the PDF files too. It is manual (docs/testing.md): set
// MINUTIAE_SCALE_DIR, with TMP, TEMP and TMPDIR under it, and run it alone. It asserts only that the report is whole.
func TestScaleReport(t *testing.T) {
	if os.Getenv("MINUTIAE_SCALE_DIR") == "" {
		t.Skip("set MINUTIAE_SCALE_DIR to run the report scale test; it is manual (see docs/testing.md)")
	}
	scaleReport(t, 0)
}

// TestScaleReportNamedTimes is TestScaleReport with 8 named times on each timed record, so the timeline reads 9 streams.
// It asserts that the heap the report needs does not grow with the number of streams: at most 64 MiB live.
func TestScaleReportNamedTimes(t *testing.T) {
	if os.Getenv("MINUTIAE_SCALE_DIR") == "" {
		t.Skip("set MINUTIAE_SCALE_DIR to run the report scale test; it is manual (see docs/testing.md)")
	}
	if peak := scaleReport(t, 8); peak > 64<<20 {
		t.Errorf("live heap reached %d bytes, want at most 64 MiB", peak)
	}
}

// scaleReport writes the report of 100,000 generated records, each timed one with kinds named times, checks that it is
// whole, logs its cost and returns the peak live heap seen while it was written.
func scaleReport(t *testing.T, kinds int) uint64 {
	t.Helper()
	const total, block = 100_000, 5_000
	c := recordstest.NewCase(t)
	arts := recordstest.AddScaleArtifacts(t, c, 8)
	gen := recordstest.NewScale(recordstest.ScaleConfig{Seed: 7, Artifacts: arts})
	w, err := records.NewWriter(c, parser, records.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(ctx, records.StartOptions{Artifacts: arts}); err != nil {
		t.Fatal(err)
	}
	for from := int64(0); from < total; from += block {
		for _, r := range gen.Block(from, block) {
			for k := range kinds {
				if r.Time != nil {
					r.Times = append(r.Times, records.NamedTime{
						Kind: fmt.Sprintf("k%d", k+1), Time: records.Time{T: r.Time.T.Add(time.Duration(k) * time.Hour), Basis: r.Time.Basis, OffsetMin: r.Time.OffsetMin},
					})
				}
			}
			if err := w.Add(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := w.End(ctx); err != nil {
		t.Fatal(err)
	}

	o := Options{Created: created}
	if os.Getenv("MINUTIAE_SCALE_PDF") != "" {
		o.PDF, o.PDFBy = timedBrowser(t)
	}
	runtime.GC()
	held := liveHeap()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	peak := held
	wg.Go(func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				peak = max(peak, liveHeap())
			}
		}
	})
	dir := filepath.Join(t.TempDir(), "report")
	start := time.Now()
	res, err := Create(ctx, c, dir, o)
	wall := time.Since(start)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if res.Records != total {
		t.Errorf("%d records, want %d", res.Records, total)
	}
	var placed, unplaced int64
	err = c.ReadTx(ctx, func(h evidence.ReadHandle) error {
		const q = `SELECT (SELECT present.Count(*) FROM records WHERE ts IS NOT NULL AND ts_basis %[1]s 'local-unknown') +
			(SELECT present.Count(*) FROM record_times WHERE ts_basis %[1]s 'local-unknown')`
		if err := h.QueryRow(fmt.Sprintf(q, "<>")).Scan(&placed); err != nil {
			return err
		}
		return h.QueryRow(fmt.Sprintf(q, "=")).Scan(&unplaced)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		rel  string
		want int64
	}{{"csv/timeline.csv", placed}, {"csv/timeline-unplaced.csv", unplaced}} {
		if got := int64(len(rowsOf(t, dir, x.rel))); got != x.want {
			t.Errorf("%s holds %d events, the case stores %d", x.rel, got, x.want)
		}
	}
	t.Logf("timeline: %d events placed, %d of unknown zone", placed, unplaced)
	t.Logf("comms: %d addresses, %d links", len(rowsOf(t, dir, "csv/comms-addresses.csv")), len(rowsOf(t, dir, "csv/comms-links.csv")))
	t.Logf("report of %d records: %s, %d files, %d bytes; live heap at the last collection %d bytes before, at most %d during",
		res.Records, wall.Round(time.Millisecond), res.Files, res.Bytes, held, peak)
	return peak
}

// TestScaleReportLargeRecords prints one page of 1,000 records, with records of 4, 16 and 64 KiB, and logs the time and
// the sizes. It is manual like TestScaleReport. A page the browser does not finish in time is logged, not failed.
func TestScaleReportLargeRecords(t *testing.T) {
	if os.Getenv("MINUTIAE_SCALE_DIR") == "" || os.Getenv("MINUTIAE_SCALE_PDF") == "" {
		t.Skip("set MINUTIAE_SCALE_DIR and MINUTIAE_SCALE_PDF to run it; it is manual (see docs/testing.md)")
	}
	for _, size := range []int{4 << 10, 16 << 10, 64 << 10} {
		c := recordstest.NewCase(t)
		art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
		recs := recordstest.Records(art.ID, perPage, 1)
		for i := range recs {
			recs[i].Type, recs[i].Payload = "note", recordstest.ValidPayload("note")
			recs[i].Payload["stored"] = strings.Repeat("stored data ", size/12)
		}
		recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
		o := Options{Created: created}
		o.PDF, o.PDFBy = timedBrowser(t)
		start := time.Now()
		_, err := Create(ctx, c, filepath.Join(t.TempDir(), "report"), o)
		t.Logf("%d records of %d bytes: %s, %v", perPage, size, time.Since(start).Round(time.Millisecond), err)
		if err != nil && !errors.Is(err, browserpdf.ErrPageLimit) {
			t.Error(err)
		}
	}
}

// timedPrinter logs each page it prints.
type timedPrinter struct {
	Printer
	t *testing.T
}

func timedBrowser(t *testing.T) (Printer, string) {
	t.Helper()
	b, err := browserpdf.Find("")
	if err != nil {
		t.Fatal(err)
	}
	return timedPrinter{b, t}, b.String()
}

func (p timedPrinter) Print(ctx context.Context, page, out, mark string) error {
	start := time.Now()
	err := p.Printer.Print(ctx, page, out, mark)
	size := func(name string) int64 {
		fi, err := os.Stat(name)
		if err != nil {
			return -1
		}
		return fi.Size()
	}
	p.t.Logf("page: %s, HTML %d bytes, PDF %d bytes", time.Since(start).Round(time.Millisecond), size(page), size(out))
	return err
}

// liveHeap is what the last finished garbage collection kept, so a peak between two collections is not seen.
func liveHeap() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}
