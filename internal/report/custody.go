package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
)

// listed is one list of the report as the overview names it.
type listed struct {
	Title, Page, Table string
	Count              int64
	First, Last        string
}

// writeList writes rows as numbered HTML pages and as one CSV file.
func writeList(f *folder, head page, name string, cols []string, rows [][]string) (l listed, err error) {
	l = listed{Title: head.Title, Table: "csv/" + name + ".csv", Count: int64(len(rows))}
	head.Total, head.Cols = l.Count, cols
	t, err := newTable(f, l.Table, cols)
	if err != nil {
		return l, err
	}
	defer func() { err = errors.Join(err, t.Close()) }()
	p := newPages(f, "custody/"+name, "row", head)
	defer func() { err = errors.Join(err, p.end()) }()
	l.Page = p.first()
	for _, r := range rows {
		if err := t.add(r); err != nil {
			return l, err
		}
		if err := p.add(r); err != nil {
			return l, err
		}
	}
	return l, p.Close()
}

var artifactCols = []string{"id", "path", "state", "size", "sha256", "md5", "kind", "device", "origin", "derived from", "started", "finished"}

func artifactRows(man []evidence.ManifestRecord) [][]string {
	out := make([][]string, len(man))
	for i, m := range man {
		state := "complete"
		if m.Incomplete {
			state = "INCOMPLETE: " + orNone(m.Error)
		}
		s := m.Source
		origin := s.OriginalPath
		for _, o := range []string{s.RemotePath, s.Partition} {
			if o != "" {
				origin = strings.TrimPrefix(origin+"\n"+o, "\n")
			}
		}
		if s.Segments > 1 {
			origin += fmt.Sprintf("\nsegment %d of %d", s.Segment, s.Segments)
		}
		parent := ""
		if s.Derived != nil {
			parent = s.Derived.ParentID
		}
		out[i] = []string{
			m.ID, m.Path, state, strconv.FormatInt(m.Size, 10), m.SHA256, m.MD5, s.Kind, orNone(s.DeviceID), orNone(origin), parent, m.Started, m.Finished,
		}
	}
	return out
}

var auditCols = []string{"entry", "time", "actor", "tool version", "action", "device", "details", "previous hash", "hash"}

func auditRows(entries []evidence.AuditEntry) ([][]string, error) {
	out := make([][]string, len(entries))
	for i, e := range entries {
		details := ""
		if len(e.Details) > 0 {
			b, err := json.Marshal(e.Details)
			if err != nil {
				return nil, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
			}
			details = string(b)
		}
		out[i] = []string{strconv.FormatInt(e.Seq, 10), e.Time, e.Actor, e.ToolVersion, e.Action, e.DeviceID, details, e.PrevHash, e.Hash}
	}
	return out, nil
}

var jobCols = []string{"started by entry", "parser", "version", "outcome", "reason", "records", "warnings", "ingest", "inputs"}

// notFinished is the outcome of a parse job the audit log starts and never ends.
const notFinished = "never finished"

// jobRows lists every parse job of the audit log with its outcome, and counts the outcomes. A job that is not complete
// is data the case does not hold, so it is listed, also when a later run read the same file.
func jobRows(entries []evidence.AuditEntry) (rows [][]string, outcomes map[string]int, err error) {
	type key struct {
		analysis string
		job      int
	}
	at := map[key]int{}
	for _, e := range entries {
		switch e.Action {
		case artparse.ActionParseJobStart:
			d, err := evidence.DecodeDetails[artparse.JobStart](e.Details)
			if err != nil {
				return nil, nil, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
			}
			inputs := make([]string, 0, len(d.Bundle))
			for _, role := range slices.Sorted(maps.Keys(d.Bundle)) {
				m := d.Bundle[role]
				inputs = append(inputs, role+": "+m.LogicalPath+" (artifact "+m.ArtifactID+")")
			}
			at[key{d.AnalysisID, d.Job}] = len(rows)
			rows = append(rows, []string{strconv.FormatInt(e.Seq, 10), d.Parser.Name, d.Parser.Version, notFinished, "", "", "", "", strings.Join(inputs, "\n")})
		case artparse.ActionParseJobEnd:
			d, err := evidence.DecodeDetails[artparse.JobEnd](e.Details)
			if err != nil {
				return nil, nil, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
			}
			i, ok := at[key{d.AnalysisID, d.Job}]
			if !ok {
				i = len(rows)
				rows = append(rows, []string{"", "start not in the log", "", "", "", "", "", "", ""})
			}
			reason := d.Reason
			if d.Error != "" && d.Error != d.Reason {
				reason = strings.TrimPrefix(reason+"\n"+d.Error, "\n")
			}
			r := rows[i]
			r[3], r[4], r[5] = d.Outcome, reason, strconv.FormatInt(d.Records, 10)
			r[6], r[7] = strconv.Itoa(d.Warnings+d.WarningsSuppressed), d.IngestID
		}
	}
	outcomes = map[string]int{}
	for _, r := range rows {
		outcomes[r[3]]++
	}
	return rows, outcomes, nil
}

func orNone(s string) string {
	if s == "" {
		return noneRecorded
	}
	return s
}
