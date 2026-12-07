package parsertest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// ResidueExpect is a <variant>.residue.expect.json: what the host's residue runner (resrun.Run) must make of a
// fixture with the parser's residue mappings (plan 4I6d, ruling BC2). The generator computes it from the COMMITTED
// fixture files: the scenario oracle states what each residue version becomes, and the writer
// (telephony_common.residue_expect) adds the live cell of the row that holds it, read by the independent page walker.
// Records are the versions that must come back as records, Unmapped those that must be reported unmapped; Warnings and
// Notes are what the run must raise and note.
type ResidueExpect struct {
	Generator Generator               `json:"generator"` // Files: the SHA-256 of the fixture files this oracle was computed from
	Variant   string                  `json:"variant"`
	Mappings  []string                `json:"mappings"` // the residue mapping names, in run order
	Records   []ResidueExpectRecord   `json:"records"`
	Unmapped  []ResidueExpectUnmapped `json:"unmapped"`
	Warnings  []ResidueExpectWarning  `json:"warnings"`
	Notes     map[string]string       `json:"notes"`
}

// ResidueExpectRecord is one residue version that must come back as a record: its finding (table, rowid, blob offset),
// the live cell of that row (file, page, offset, length, and the 1-based WAL frame, 0 outside the WAL), the facts the
// host stamps and the digest of the record (recordDigest). Record, when set, is compared in full too.
type ResidueExpectRecord struct {
	Table      string     `json:"table"`
	Rowid      int64      `json:"rowid"`
	BlobOffset int64      `json:"blob_offset"`
	File       string     `json:"file"`
	Page       uint32     `json:"page"`
	Offset     int64      `json:"offset"`
	Length     int64      `json:"length"`
	Frame      uint32     `json:"frame"`
	Method     string     `json:"method"`
	Relation   string     `json:"relation"`
	Origin     string     `json:"origin"`
	Basis      string     `json:"basis"`
	Confidence int        `json:"confidence"`
	Notes      []string   `json:"notes"`
	Digest     string     `json:"digest"`
	Record     *ExpRecord `json:"record"` // Deleted, SourcePath, artifact and range are the host's, not compared
}

// ResidueExpectUnmapped is a residue version that must be reported unmapped with a reason containing Contains.
type ResidueExpectUnmapped struct {
	Table      string `json:"table"`
	Rowid      int64  `json:"rowid"`
	BlobOffset int64  `json:"blob_offset"`
	Contains   string `json:"contains"`
}

// ResidueExpectWarning is a warning the run must raise at Locator, with a reason containing Contains.
type ResidueExpectWarning struct {
	Locator  string `json:"locator"`
	Contains string `json:"contains"`
}

// decodeResidueExpect decodes a residue oracle; a key the types do not have is refused, so a misspelt key never
// silently disables the check it states.
func decodeResidueExpect(raw []byte) (ResidueExpect, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	var x ResidueExpect
	err := dec.Decode(&x)
	return x, err
}

// LoadResidueExpect reads <dir>/<variant>.residue.expect.json and requires it to have been computed from the fixture
// files that are committed now (the SHA-256 of every file equals the one in <variant>.expect.json).
func LoadResidueExpect(t testing.TB, dir, variant string) ResidueExpect {
	t.Helper()
	fx := LoadFixture(t, dir, variant) // checks the files against their own oracle first
	raw, err := os.ReadFile(filepath.Join(dir, variant+".residue.expect.json"))
	if err != nil {
		t.Fatal(err)
		return ResidueExpect{}
	}
	x, err := decodeResidueExpect(raw)
	if err != nil {
		t.Fatalf("%s residue oracle: %v", variant, err)
		return ResidueExpect{}
	}
	if x.Variant != variant {
		t.Fatalf("%s residue oracle is for variant %q", variant, x.Variant)
	}
	if !reflect.DeepEqual(x.Generator.Files, fx.Expect.Generator.Files) {
		t.Fatalf("%s residue oracle was computed from other fixture files (%v) than the committed ones (%v): regenerate it",
			variant, x.Generator.Files, fx.Expect.Generator.Files)
	}
	return x
}

// AssertResidueMapsLiveRows runs the host's residue runner (resrun.Run) with the parser's Residues over the bundle,
// with the kit's strict recovery emitter (every record validated by the writer's rules after the host's stamps, no
// live Emit, no Recovery or Confidence set by the mapping), and reports every residueProblems line.
func AssertResidueMapsLiveRows(t testing.TB, h *Harness, p parse.ResidueMapper, b Bundle, want ResidueExpect) {
	t.Helper()
	in := b.Input(h, p, false)
	ids := []string{in.Primary.ID}
	for _, a := range in.Artifacts {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	validate, err := records.NewValidator(h.Case, slices.Compact(ids))
	if err != nil {
		t.Fatalf("parsertest: %v", err)
		return
	}
	e := &recoverRecorder{t: t, validate: validate, notes: map[string]string{}}
	rep, err := resrun.Run(context.Background(), in, e, p.Residues())
	if err != nil {
		t.Errorf("parsertest: the residue runner failed: %v", err)
		return
	}
	for _, pr := range residueProblems(want, e.recs, e.unmapped, e.warns, e.notes, rep) {
		t.Errorf("%s", pr)
	}
}

// residueProblems compares a residue run with its oracle:
//
//	(r1) every want record has exactly one emitted record whose facts' locator is resrun.Locator of its table, rowid,
//	     blob offset, file and frame, with the oracle's method, relation, origin, basis, confidence, notes, cell (file,
//	     page, offset, length) and digest, and, when Record is set, the oracle's type, times, summary, body and payload;
//	(r2) no emitted residue record (origin live-structure) is left that no want takes;
//	(r3) every unmapped want takes one unmapped residue report at its locator (in any file) whose reason contains
//	     Contains, and no unmapped residue report is left over;
//	(r4) the run's mappings are want.Mappings, nothing was skipped, and per mapping Versions == Emitted + Unmapped;
//	(r5) every want warning takes one warning at its locator whose reason contains Contains;
//	(r6) every want note was noted with that value.
func residueProblems(want ResidueExpect, recs []recoverEmitted, un []recoverUnmapped, warns []Warning, notes map[string]string, rep resrun.Report) []string {
	var out []string
	// (r1), (r2)
	takenRec := make([]bool, len(recs))
	for _, w := range want.Records {
		loc := resrun.Locator(w.Table, w.Rowid, w.BlobOffset, parse.FileRole(w.File), w.Frame)
		var at []int
		for i, g := range recs {
			if g.facts.Locator == loc {
				at = append(at, i)
			}
		}
		if len(at) != 1 {
			if len(at) == 0 {
				out = append(out, fmt.Sprintf("residue %s: no residue record at that locator", loc))
			} else {
				out = append(out, fmt.Sprintf("residue %s: %d residue records at that locator, the oracle expects one", loc, len(at)))
			}
			for _, i := range at {
				takenRec[i] = true
			}
			continue
		}
		takenRec[at[0]] = true
		out = append(out, residueRecordProblems(loc, recs[at[0]], w)...)
	}
	for i, g := range recs {
		if !takenRec[i] && g.facts.Origin == parse.OriginLiveStructure {
			out = append(out, fmt.Sprintf("residue %s: a residue record that the oracle does not list (relation %s)", g.facts.Locator, g.facts.Relation))
		}
	}
	// (r3)
	takenUn := make([]bool, len(un))
	for _, u := range want.Unmapped {
		loc := resrun.Locator(u.Table, u.Rowid, u.BlobOffset, "", 0)
		found := false
		for i, g := range un {
			at := g.facts.Locator == loc || strings.HasPrefix(g.facts.Locator, loc+";wal_frame=")
			if !takenUn[i] && at && strings.Contains(g.reason, u.Contains) {
				takenUn[i], found = true, true
				break
			}
		}
		if !found {
			out = append(out, fmt.Sprintf("residue %s: no residue version was reported unmapped there with a reason containing %q", loc, u.Contains))
		}
	}
	for i, g := range un {
		if !takenUn[i] && g.facts.Origin == parse.OriginLiveStructure {
			out = append(out, fmt.Sprintf("residue %s: reported unmapped (%q), which the oracle does not list", g.facts.Locator, g.reason))
		}
	}
	// (r4)
	names := make([]string, 0, len(rep.Mappings))
	for _, m := range rep.Mappings {
		names = append(names, m.Name)
		if m.Versions != m.Emitted+m.Unmapped {
			out = append(out, fmt.Sprintf("residue mapping %s: %d versions, %d emitted and %d unmapped: a version was dropped", m.Name, m.Versions, m.Emitted, m.Unmapped))
		}
	}
	if !slices.Equal(names, want.Mappings) {
		out = append(out, fmt.Sprintf("residue mappings %q ran, the oracle expects %q", names, want.Mappings))
	}
	if rep.Skipped != 0 {
		out = append(out, fmt.Sprintf("residue: %d versions skipped (the host could not locate or validate them)", rep.Skipped))
	}
	// (r5)
	takenWarn := make([]bool, len(warns))
	for _, w := range want.Warnings {
		found := false
		for i, g := range warns {
			if !takenWarn[i] && g.Locator == w.Locator && strings.Contains(g.Reason, w.Contains) {
				takenWarn[i], found = true, true
				break
			}
		}
		if !found {
			out = append(out, fmt.Sprintf("residue: no warning at %s with a reason containing %q", w.Locator, w.Contains))
		}
	}
	// (r6)
	for _, k := range sortedKeys(want.Notes) {
		if got, ok := notes[k]; !ok || got != want.Notes[k] {
			out = append(out, fmt.Sprintf("residue: note %s = %q (noted %v), the oracle expects %q", k, got, ok, want.Notes[k]))
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// residueRecordProblems compares one emitted residue record with the want at its locator.
func residueRecordProblems(loc string, g recoverEmitted, w ResidueExpectRecord) []string {
	var out []string
	f := g.facts
	if f.Method != w.Method || f.Relation != w.Relation || f.Origin != w.Origin || f.Basis != w.Basis || f.Confidence != w.Confidence {
		out = append(out, fmt.Sprintf("residue %s: facts method %q relation %q origin %q basis %q confidence %d, the oracle expects %q %q %q %q %d",
			loc, f.Method, f.Relation, f.Origin, f.Basis, f.Confidence, w.Method, w.Relation, w.Origin, w.Basis, w.Confidence))
	}
	if !slices.Equal(f.Notes, w.Notes) {
		out = append(out, fmt.Sprintf("residue %s: notes %q, the oracle expects %q", loc, f.Notes, w.Notes))
	}
	if string(f.Role) != w.File || f.Page != w.Page || f.Range.Offset != w.Offset || f.Range.Length != w.Length {
		out = append(out, fmt.Sprintf("residue %s: cell %s page %d %d+%d, the oracle expects the live cell %s page %d %d+%d",
			loc, f.Role, f.Page, f.Range.Offset, f.Range.Length, w.File, w.Page, w.Offset, w.Length))
	}
	if got := recordDigest(g.rec); got != w.Digest {
		out = append(out, fmt.Sprintf("residue %s: record digest %s is not the oracle's (type, time, body or payload differ)", loc, got))
	}
	if w.Record != nil {
		out = append(out, expRecordProblems("residue "+loc, g.rec, *w.Record)...)
	}
	return out
}

// expRecordProblems compares the typed fields of a record with an oracle record: type, time, time_end, times (instants
// in RFC 3339), summary (when stated), body and payload. The place (artifact, source path, range) and Deleted are the
// host's and are not compared.
func expRecordProblems(id string, r records.Record, e ExpRecord) []string {
	var out []string
	if r.Type != e.Type {
		out = append(out, fmt.Sprintf("%s: Type %q, want %q", id, r.Type, e.Type))
	}
	instant := func(label string, got *records.Time, want *string) {
		switch {
		case got == nil && want == nil:
		case got == nil || want == nil:
			out = append(out, fmt.Sprintf("%s: %s %v, want %v", id, label, got, want))
		default:
			wt, err := time.Parse(time.RFC3339Nano, *want)
			if err != nil || !got.T.Equal(wt) || (got.Basis != "" && got.Basis != records.BasisUTC) {
				out = append(out, fmt.Sprintf("%s: %s %v (%q), want the instant %s", id, label, got.T, got.Basis, *want))
			}
		}
	}
	instant("time", r.Time, e.Time)
	instant("time_end", r.TimeEnd, e.TimeEnd)
	if len(r.Times) != len(e.Times) {
		out = append(out, fmt.Sprintf("%s: %d Times, want %d", id, len(r.Times), len(e.Times)))
	}
	for _, nt := range r.Times {
		s, ok := e.Times[nt.Kind]
		if !ok {
			out = append(out, fmt.Sprintf("%s: time %s is not the oracle's", id, nt.Kind))
			continue
		}
		instant("time "+nt.Kind, &nt.Time, &s)
	}
	if e.Summary != nil && r.Summary != *e.Summary {
		out = append(out, fmt.Sprintf("%s: Summary %q, want %q", id, r.Summary, *e.Summary))
	}
	wantBody := ""
	if e.Body != nil {
		wantBody = *e.Body
	}
	if r.Body != wantBody {
		out = append(out, fmt.Sprintf("%s: Body %q, want %q", id, clip(r.Body), clip(wantBody)))
	}
	if gp, wp := normalize(r.Payload), normalize(e.Payload); !reflect.DeepEqual(gp, wp) {
		gj, _ := json.Marshal(gp)
		wj, _ := json.Marshal(wp)
		out = append(out, fmt.Sprintf("%s: payload differs\n got %s\nwant %s", id, clip(string(gj)), clip(string(wj))))
	}
	return out
}
