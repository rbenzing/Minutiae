package report

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/present"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/version"
)

// maxFindings is how many problems, notices and incomplete things the first page lists of each kind; the rest are counted.
const maxFindings = 200

// notChecked is what a report says when no integrity check was made for it. It must never read like a pass.
const notChecked = "Integrity was not checked for this report. The hashes shown are the ones recorded at acquisition; nothing here says the files still match them."

// overview is the first page.
type overview struct {
	Title, Integrity  string
	Verified          bool
	Findings, Notices []string
	Case, Scope       []field
	Records, Custody  []listed
	Timeline          []listed // the placed events, then the events of unknown zone
	Comms             []listed // the addresses, then the links (none when the summary was not made)
	CommsTotals       []field
	CommsNote         string   // why the communication summary was not made
	Locations         []listed // the locations of the records
	LocationTotals    []field
	LocationNote      string   // why the list of locations may lack some
	Keywords          []listed // the terms, then the listed hits (none when no list was given)
	KeywordsList      []field  // the list searched: its name, size, SHA-256, lines, terms and mode
	KeywordsNote      string   // what a search of that mode ignores and misses
	Hashes            []listed // the hash sets, the matches, then the artifacts without one (none when no set was given)
	HashSets          []field  // the sets compared and the totals
	Incomplete        []field
	Reading           []string

	artifacts []evidence.ManifestRecord
	jobs      parsing
	auditSeq  int64
	auditHash string
}

func (w *writer) describe(ov *overview) {
	ov.Title = w.o.Title
	switch v := w.o.Verify; {
	case v == nil:
		ov.Integrity = notChecked
	case v.OK():
		ov.Verified = true
		ov.Integrity = fmt.Sprintf("Integrity checked for this report, no problem found: %s artifacts, %s audit entries and %s records.",
			present.Count(int64(v.ArtifactsChecked)), present.Count(int64(v.AuditEntries)), present.Count(int64(v.RecordsChecked)))
	default:
		ov.Integrity = fmt.Sprintf("THE INTEGRITY CHECK FAILED: %d problem(s). What this report shows cannot be relied on until they are explained.", len(v.Problems))
	}
	if v := w.o.Verify; v != nil {
		ov.Findings, ov.Notices = capped(v.Problems), capped(v.Notices)
	}

	m := w.c.Meta
	ov.Case = []field{
		{"Case", m.ID},
		{"Examiner", orNone(m.Examiner)},
		{"Description", orNone(m.Description)},
		{"Case created", m.Created},
		{"Report created", w.o.Created.UTC().Format(time.RFC3339)},
		{"Tool version", version.String() + " (case created with " + m.ToolVersion + ")"},
		{"Audit log at this point", fmt.Sprintf("entry %d, hash %s", ov.auditSeq, ov.auditHash)},
	}

	if w.o.PDF != nil {
		ov.Case = append(ov.Case, field{"PDF files", "the folder pdf holds every page as a PDF without its links, a long page in numbered parts, printed by " + w.o.PDFBy})
	}

	filter := "none: every current record"
	if len(w.o.FilterText) > 0 {
		filter = strings.Join(w.o.FilterText, "\n")
	}
	ov.Scope = []field{
		{"Filter", filter},
		{"Records in this report", present.Count(w.total)},
		{"Records left out", fmt.Sprintf("%s of %s stored", present.Count(w.all-w.total), present.Count(w.all))},
		{"Deleted", present.Count(w.over.Deleted) + " (recovered ones included)"},
		{"Recovered", present.Count(w.over.Recovered)},
		{"Without a time", present.Count(w.over.Untimed)},
		{"Without any time (not in the timeline)", present.Count(w.untimedAll)},
		{"From superseded runs", present.Count(w.over.SupersededRecords) + " match the filter; without --all-runs or --ingest they are left out"},
	}
	ov.Scope = append(ov.Scope,
		field{"Ingest runs by outcome", byOutcome(w.over.Runs, "the database holds no ended run")},
		field{"Parse jobs by outcome", byOutcome(ov.jobs.outcomes, "the audit log holds no parse job")})

	ov.Incomplete = w.incomplete(ov)
	ov.Reading = []string{
		"Times end in Z when they are UTC, in ~local when the source gives a local time of an unknown zone, and in ~local with an offset when the zone is known. Earliest and latest compare a local time of an unknown zone as if it were UTC.",
		"live means present in the source as an ordinary entry. deleted, recovered, superseded and incomplete are always written out next to the record.",
		"A recovered record was rebuilt from leftover data. Its confidence is an estimate of the method, not a probability that the event took place.",
		`"` + present.NoneRecorded + `" means the case holds no value. An empty or absent field means the source says nothing, not that the answer is no.`,
		"Control and invisible characters in text from a device are shown as codes such as \\u202e, so hidden text cannot mislead.",
		"In the CSV tables the column " + escapedColumn + " names, with ; between them, the cells that were changed to be safe in a spreadsheet: a leading apostrophe, or such a code.",
		"Links and pictures from the device are never opened or loaded: addresses are printed as text.",
		"Image offsets are byte offset + length in the acquired image.",
	}
}

// byOutcome is one line for each outcome, or none when there is no outcome.
func byOutcome[N int | int64](m map[string]N, none string) string {
	if len(m) == 0 {
		return none
	}
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, fmt.Sprintf("%s: %d", k, m[k]))
	}
	return strings.Join(parts, "\n")
}

// incomplete lists what the case holds only in part.
func (w *writer) incomplete(ov *overview) []field {
	var out []field
	for _, a := range ov.artifacts {
		if a.Incomplete {
			out = append(out, field{"Artifact " + a.ID + " (" + a.Path + ")", "incomplete: " + orNone(a.Error)})
		}
	}
	for _, g := range w.over.Gaps {
		s := "never concluded"
		if g.Recovered {
			s = "interrupted, closed by a later run"
		}
		if n := len(g.AbsentBatches); n > 0 {
			s += fmt.Sprintf("; %d batch(es) in the audit log are not in the database", n)
		}
		out = append(out, field{"Ingest " + g.IngestID + " (" + g.Parser + " " + g.ParserVersion + ")", s})
	}
	for _, k := range slices.Sorted(maps.Keys(w.over.Runs)) {
		if k != records.RunComplete {
			out = append(out, field{"Ingest runs", fmt.Sprintf("%d ended %s: the records they stored say so in their state", w.over.Runs[k], k)})
		}
	}
	out = append(out, ov.jobs.stopped...)
	if n := ov.jobs.undone; n > 0 {
		out = append(out, field{"Parse jobs", fmt.Sprintf("%d did not end complete: their reasons are in the list of parse jobs", n)})
	}
	if len(out) > maxFindings {
		more := len(out) - maxFindings
		out = append(out[:maxFindings:maxFindings], field{"More", fmt.Sprintf("%d more are in the lists of artifacts and of the audit log", more)})
	}
	return out
}

// capped is the first maxFindings of ss and a line that counts the rest.
func capped(ss []string) []string {
	if len(ss) <= maxFindings {
		return ss
	}
	return append(slices.Clone(ss[:maxFindings]), fmt.Sprintf("%d more not listed here: run case verify to see them all", len(ss)-maxFindings))
}
