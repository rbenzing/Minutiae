package artparse_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// batchParser emits one record per file of its job and names the files it saw.
type batchParser struct {
	version string
	size    int
	probes  *int
}

func (p batchParser) Meta() parse.Meta {
	m := parsertest.FakeMeta("batch", p.version)
	m.Inputs = []parse.InputSpec{{Role: "file", Required: true, Batch: p.size, Globs: []string{"android:/data/media/**/*.jpg"}}}
	return m
}

func (p batchParser) Probe(context.Context, *parse.Input) (parse.Applicability, error) {
	if p.probes != nil {
		*p.probes++
	}
	return parse.Applicability{Status: parse.Applicable}, nil
}

func (p batchParser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	for _, role := range slices.Sorted(func(yield func(string) bool) {
		for r := range in.Artifacts {
			if !yield(r) {
				return
			}
		}
	}) {
		a := in.Artifacts[role]
		one := *in
		one.Primary = a
		if err := out.Emit(ctx, rxRecord(&one, 0)); err != nil {
			return err
		}
	}
	return nil
}

func photo(i int) string { return fmt.Sprintf("/data/media/0/DCIM/%03d.jpg", i) }

// filesOf lists the artifacts of a job, the primary first, then the others by role.
func filesOf(j artparse.Job) []string {
	out := []string{j.Primary.Artifact.ID}
	roles := make([]string, 0, len(j.Others))
	for r := range j.Others {
		roles = append(roles, r)
	}
	slices.Sort(roles)
	for _, r := range roles {
		out = append(out, j.Others[r].Artifact.ID)
	}
	return out
}

func sizes(jobs []artparse.Job) []int {
	var out []int
	for _, j := range jobs {
		out = append(out, len(filesOf(j)))
	}
	return out
}

func TestBatchGroupsFilesOfOneSource(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	var a []string
	for i := range 5 {
		a = append(a, putFile(t, c, "D1", "A1", photo(i), "x").ID)
	}
	b := putFile(t, c, "D1", "A2", photo(0), "x").ID
	h := newHost(t, c, rxReg(t, batchParser{version: "1.0.0", size: 3}))
	jobs, _ := discover(t, h, artparse.Selection{})
	seen := map[string]int{}
	for n, j := range jobs {
		if !j.Batch || j.N != n+1 || j.Status != artparse.StatusNew {
			t.Errorf("job %d: batch %v, number %d, status %s", n, j.Batch, j.N, j.Status)
		}
		acq := map[string]bool{}
		for _, id := range filesOf(j) {
			seen[id]++
			acq[map[bool]string{true: "A2", false: "A1"}[id == b]] = true
		}
		if len(acq) != 1 {
			t.Errorf("job %d mixes two acquisitions", n)
		}
	}
	got := sizes(jobs)
	slices.Sort(got)
	if !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("jobs of %v files, want 3 and 2 of the first acquisition and 1 of the second", got)
	}
	for _, id := range append(a, b) {
		if seen[id] != 1 {
			t.Errorf("file %s is in %d jobs", id, seen[id])
		}
	}
}

func TestBatchIsCutByBytes(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	for i, n := range []int{40, 40, 40, 200, 10} {
		putFile(t, c, "D1", "A1", photo(i), strings.Repeat("x", n))
	}
	h := hostWith(t, c, func(o *artparse.Options) { artparse.WithBatchBytes(o, 100) }, rxReg(t, batchParser{version: "1.0.0", size: 200}))
	jobs, _ := discover(t, h, artparse.Selection{})
	for _, j := range jobs {
		total := j.Primary.Artifact.Size
		for _, m := range j.Others {
			total += m.Artifact.Size
		}
		if total > 100 && len(j.Others) > 0 {
			t.Errorf("a job of %d files holds %d bytes, over the limit of 100", 1+len(j.Others), total)
		}
	}
	n := 0
	for _, s := range sizes(jobs) {
		n += s
	}
	if n != 5 {
		t.Errorf("%d files in all jobs, want 5", n)
	}
}

// A recovered file stamps every record of its job, and a file the examiner names is judged by its own probe.
func TestRecoveredAndExplicitFilesAreAlone(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	var ids []string
	for i := range 3 {
		ids = append(ids, putFile(t, c, "D1", "A1", photo(i), "x").ID)
	}
	rec := put(t, c, "D1", "A1", "data/media/0/DCIM/900.jpg", evidence.Source{
		Kind: "recover", RemotePath: photo(900),
		Derived: &evidence.Derivation{ParentID: "p", ParentSHA256: strings.Repeat("0", 64), FSType: "ext4", FSPath: photo(900), Recovery: &evidence.Recovery{Class: evidence.ClassDeletedFile}},
	}, "x")
	h := newHost(t, c, rxReg(t, batchParser{version: "1.0.0", size: 200}))
	jobs, _ := discover(t, h, artparse.Selection{IncludeRecovered: true})
	found := 0
	for _, j := range jobs {
		if files := filesOf(j); slices.Contains(files, rec.ID) {
			found++
			if len(files) != 1 {
				t.Errorf("the recovered file shares a job with %d others", len(files)-1)
			}
		}
	}
	if found != 1 {
		t.Errorf("the recovered file is in %d jobs, want 1", found)
	}
	jobs, _ = discover(t, h, artparse.Selection{Artifacts: ids[:2]})
	if got := sizes(jobs); !slices.Equal(got, []int{1, 1}) {
		t.Errorf("explicit files in jobs of %v, want one each", got)
	}
}

func TestBatchIsParsedOnceAndGrowsByNewFiles(t *testing.T) {
	f := newRx(t)
	for i := range 4 {
		putFile(t, f.c, "D1", "A1", photo(i), "x")
	}
	p := batchParser{version: "1.0.0", size: 200}
	sum := f.run(f.host(nil, p), artparse.Selection{})
	if len(sum.Jobs) != 1 || sum.Records != 4 {
		t.Fatalf("first run: %d jobs, %d records, want 1 and 4", len(sum.Jobs), sum.Records)
	}
	putFile(t, f.c, "D1", "A1", photo(4), "x")
	sum = f.run(f.host(nil, p), artparse.Selection{})
	var out []string
	for _, j := range sum.Jobs {
		out = append(out, j.Outcome)
	}
	slices.Sort(out)
	if sum.Records != 1 || !slices.Equal(out, []string{artparse.OutcomeComplete, artparse.OutcomeSkipped}) {
		t.Errorf("second run: %d records, outcomes %v, want only the new file parsed", sum.Records, out)
	}
	// a new version reads every file again and supersedes per file, whatever the batches were
	p.version = "1.1.0"
	sum = f.run(f.host(nil, p), artparse.Selection{})
	if sum.Records != 5 {
		t.Errorf("the new version wrote %d records, want 5", sum.Records)
	}
	if n := len(f.rows(false)); n != 5 {
		t.Errorf("%d current records, want 5", n)
	}
	if n := len(f.rows(true)); n != 10 {
		t.Errorf("%d records with the superseded ones, want 10", n)
	}
}

func TestPlanDoesNotOpenABatch(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	for i := range 3 {
		putFile(t, c, "D1", "A1", photo(i), "x")
	}
	probes, opened := 0, 0
	h := hostWith(t, c, func(o *artparse.Options) { artparse.WithOnOpen(o, func(string) { opened++ }) }, rxReg(t, batchParser{version: "1.0.0", size: 200, probes: &probes}))
	p := planOf(t, h, artparse.Selection{})
	if len(p.Rows) != 1 || p.Rows[0].Status != artparse.StatusNew || p.Rows[0].Reason != "3 files, not opened by a plan" {
		t.Errorf("rows %+v", p.Rows)
	}
	if probes+opened != 0 {
		t.Errorf("the plan opened %d files and probed %d times", opened, probes)
	}
}

func TestScanSkipsBatchParsers(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	putFile(t, c, "D1", "A1", "/data/other/place.bin", "x")
	probes := 0
	h := newHost(t, c, rxReg(t, batchParser{version: "1.0.0", size: 200, probes: &probes}))
	if p := scanPlan(t, h, artparse.Selection{}); probes != 0 || len(p.Rows) != 0 {
		t.Errorf("the scan probed %d times and made %d rows", probes, len(p.Rows))
	}
}

func TestChangedFileRefusesItsBatch(t *testing.T) {
	f := newRx(t)
	var recs []evidence.ManifestRecord
	for i := range 3 {
		recs = append(recs, putFile(t, f.c, "D1", "A1", photo(i), "x"))
	}
	file := filepath.Join(f.c.Dir, filepath.FromSlash(recs[1].Path))
	if err := errors.Join(os.Chmod(file, 0o600), os.WriteFile(file, []byte("y"), 0o600)); err != nil {
		t.Fatal(err)
	}
	sum := f.run(f.host(nil, batchParser{version: "1.0.0", size: 200}), artparse.Selection{})
	if len(sum.Jobs) != 1 || sum.Jobs[0].Outcome != artparse.OutcomeRefused || !sum.Jobs[0].Integrity || !strings.Contains(sum.Jobs[0].Reason, recs[1].ID) {
		t.Errorf("jobs %+v, want one refused for integrity that names %s", sum.Jobs, recs[1].ID)
	}
	if got := len(f.rows(true)); got != 0 {
		t.Errorf("%d records written", got)
	}
}

// A file that cannot be read says nothing about the evidence, and never hides one that was changed.
func TestUnreadableFileNeverHidesAChangedOne(t *testing.T) {
	f := newRx(t)
	var recs []evidence.ManifestRecord
	for i := range 4 {
		recs = append(recs, putFile(t, f.c, "D1", "A1", photo(i), "x"))
	}
	slices.SortFunc(recs, func(a, b evidence.ManifestRecord) int { return strings.Compare(a.ID, b.ID) })
	bad, last := recs[0], recs[3]
	run := func() artparse.JobResult {
		open := ""
		h := f.host(func(o *artparse.Options) {
			artparse.WithOnOpen(o, func(id string) { open = id })
			artparse.WithWrapFile(o, func(rf artparse.ReadFile) artparse.ReadFile {
				if open == bad.ID {
					return failingFile{rf, errors.New("disk read error")}
				}
				return rf
			})
		}, batchParser{version: "1.0.0", size: 200})
		return f.run(h, artparse.Selection{}).Jobs[0]
	}
	if j := run(); j.Outcome != artparse.OutcomeUnparsed || j.Integrity || !strings.Contains(j.Reason, "disk read error") || !strings.Contains(j.Reason, bad.ID) {
		t.Errorf("job %+v, want one unparsed that names %s", j, bad.ID)
	}
	file := filepath.Join(f.c.Dir, filepath.FromSlash(last.Path))
	if err := errors.Join(os.Chmod(file, 0o600), os.WriteFile(file, []byte("y"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if j := run(); j.Outcome != artparse.OutcomeRefused || !j.Integrity || !strings.Contains(j.Reason, last.ID) {
		t.Errorf("job %+v, want one refused for integrity that names %s", j, last.ID)
	}
}
