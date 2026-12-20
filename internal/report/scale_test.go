//go:build scale

package report

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// TestScaleReport writes the report of a case with 100,000 records of about 1 KiB and logs its time, its size and the
// heap it needed. With MINUTIAE_SCALE_PDF set it prints the PDF files too. It is manual (docs/testing.md): set MINUTIAE_SCALE_DIR, with TMP, TEMP and TMPDIR under it, and run it
// alone. It asserts only that the report is whole.
func TestScaleReport(t *testing.T) {
	if os.Getenv("MINUTIAE_SCALE_DIR") == "" {
		t.Skip("set MINUTIAE_SCALE_DIR to run the report scale test; it is manual (see docs/testing.md)")
	}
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
		b, err := browserpdf.Find("")
		if err != nil {
			t.Fatal(err)
		}
		o.PDF, o.PDFBy = b, b.String()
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
	t.Logf("report of %d records: %s, %d files, %d bytes; live heap at the last collection %d bytes before, at most %d during",
		res.Records, wall.Round(time.Millisecond), res.Files, res.Bytes, held, peak)
}

// liveHeap is what the last finished garbage collection kept, so a peak between two collections is not seen.
func liveHeap() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}
