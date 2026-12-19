package report

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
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
	Incomplete        []field
	Reading           []string

	artifacts []evidence.ManifestRecord
	outcomes  map[string]int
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
			count(int64(v.ArtifactsChecked)), count(int64(v.AuditEntries)), count(int64(v.RecordsChecked)))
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

	filter := "none: every current record"
	if len(w.o.FilterText) > 0 {
		filter = strings.Join(w.o.FilterText, "\n")
	}
	ov.Scope = []field{
		{"Filter", filter},
		{"Records in this report", count(w.total)},
		{"Records left out", fmt.Sprintf("%s of %s stored", count(w.all-w.total), count(w.all))},
		{"Deleted", count(w.over.Deleted) + " (recovered ones included)"},
		{"Recovered", count(w.over.Recovered)},
		{"Without a time", count(w.over.Untimed)},
		{"From superseded runs", count(w.over.SupersededRecords) + " selected by the filter; they are left out unless all runs were asked for"},
	}
	if len(ov.outcomes) > 0 {
		parts := make([]string, 0, len(ov.outcomes))
		for _, k := range slices.Sorted(maps.Keys(ov.outcomes)) {
			parts = append(parts, fmt.Sprintf("%s: %d", k, ov.outcomes[k]))
		}
		ov.Scope = append(ov.Scope, field{"Parse jobs by outcome", strings.Join(parts, "\n")})
	} else {
		ov.Scope = append(ov.Scope, field{"Parse jobs by outcome", "no parser was run on this case"})
	}

	ov.Incomplete = w.incomplete(ov)
	ov.Reading = []string{
		"Times end in Z when they are UTC, in ~local when the source gives a local time of an unknown zone, and in ~local with an offset when the zone is known.",
		"live means present in the source as an ordinary entry. deleted, recovered, superseded and incomplete are always written out next to the record.",
		"A recovered record was rebuilt from leftover data. Its confidence is an estimate of the method, not a probability that the event took place.",
		`"` + noneRecorded + `" means the case holds no value. An empty or absent field means the source says nothing, not that the answer is no.`,
		"Control and invisible characters in text from a device are shown as codes such as \\u202e, so hidden text cannot mislead.",
		"In the CSV tables the column " + escapedColumn + " names the cells that were changed to be safe in a spreadsheet: a leading apostrophe, or such a code.",
		"Links and pictures from the device are never opened or loaded: addresses are printed as text.",
		"Image offsets are byte offset + length in the acquired image.",
	}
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
	n := 0
	for k, v := range ov.outcomes {
		if k != artparse.OutcomeComplete {
			n += v
		}
	}
	if n > 0 {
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
