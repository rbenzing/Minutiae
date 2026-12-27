package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/present"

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

var jobCols = []string{"started by entry", "parser", "version", "outcome", "reason", "records", "rejected", "warnings", "ingest", "inputs"}

// notFinished is the outcome of a parse job the audit log starts and never ends.
const notFinished = "never finished"

// parsing is what the audit log says about the parsers of the case.
type parsing struct {
	rows     [][]string     // every job that started, as a row of jobCols
	outcomes map[string]int // how many jobs ended in each way
	undone   int            // how many of them left data unread
	stopped  []field        // the runs that did not get to their last job
}

// parseJobs lists every parse job of the audit log with its outcome. A job that is not complete is data the case does not
// hold, so it is listed, also when a later run read the same file. A job that never started has no entry of its own: the
// run it belongs to says how many there are.
func parseJobs(entries []evidence.AuditEntry) (parsing, error) {
	var p parsing
	var runs []string            // the parse runs in order
	ended := map[string]string{} // a run by its id: how it stopped, "" when it ended as it should
	type key struct {
		analysis string
		job      int
	}
	at := map[key]int{}
	for _, e := range entries {
		switch e.Action {
		case artparse.ActionAnalysisStart:
			if op := e.Details["op"]; op == artparse.OpParse || op == artparse.OpParseRecover {
				id, _ := e.Details["analysis_id"].(string)
				runs, ended[id] = append(runs, id), notFinished+"; the jobs it did not start are in no list"
			}
		case artparse.ActionAnalysisEnd, artparse.ActionAnalysisError:
			id, _ := e.Details["analysis_id"].(string)
			if _, parse := ended[id]; !parse {
				continue // another kind of analysis
			}
			if ended[id] = ""; e.Action == artparse.ActionAnalysisError {
				d, err := evidence.DecodeDetails[artparse.AnalysisError](e.Details)
				if err != nil {
					return parsing{}, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
				}
				ended[id] = fmt.Sprintf("%s; %d job(s) never started", d.Error, d.NotRun)
			}
		case artparse.ActionParseJobStart:
			d, err := evidence.DecodeDetails[artparse.JobStart](e.Details)
			if err != nil {
				return parsing{}, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
			}
			inputs := make([]string, 0, len(d.Bundle))
			for _, role := range slices.Sorted(maps.Keys(d.Bundle)) {
				m := d.Bundle[role]
				inputs = append(inputs, role+": "+m.LogicalPath+" (artifact "+m.ArtifactID+")")
			}
			at[key{d.AnalysisID, d.Job}] = len(p.rows)
			p.rows = append(p.rows, []string{strconv.FormatInt(e.Seq, 10), d.Parser.Name, d.Parser.Version, notFinished, "", "", "", "", "", strings.Join(inputs, "\n")})
		case artparse.ActionParseJobEnd:
			d, err := evidence.DecodeDetails[artparse.JobEnd](e.Details)
			if err != nil {
				return parsing{}, fmt.Errorf("report: audit entry %d: %w", e.Seq, err)
			}
			i, ok := at[key{d.AnalysisID, d.Job}]
			if !ok {
				i = len(p.rows)
				p.rows = append(p.rows, []string{"", "start not in the log", "", "", "", "", "", "", "", ""})
			}
			reason := []string{d.Reason}
			if d.Error != d.Reason {
				reason = append(reason, d.Error)
			}
			if d.TimedOut {
				reason = append(reason, "timed out")
			}
			if d.Abandoned {
				reason = append(reason, "abandoned")
			}
			for _, id := range d.ArtifactIncomplete {
				reason = append(reason, "input is an incomplete artifact: "+id)
			}
			reason = slices.DeleteFunc(reason, func(s string) bool { return s == "" })
			r := p.rows[i]
			r[3], r[4], r[5] = d.Outcome, strings.Join(reason, "\n"), strconv.FormatInt(d.Records, 10)
			r[6], r[7], r[8] = strconv.Itoa(d.Rejected), strconv.Itoa(d.Warnings+d.WarningsSuppressed), d.IngestID
		}
	}
	p.outcomes = map[string]int{}
	for _, r := range p.rows {
		p.outcomes[r[3]]++
		// a skipped job has nothing to read (read before, or no file of this parser) unless its files were not the expected ones
		if r[3] != artparse.OutcomeComplete && (r[3] != artparse.OutcomeSkipped || strings.HasPrefix(r[4], artparse.ReasonBundleDiffers)) {
			p.undone++
		}
	}
	for _, id := range runs {
		if how := ended[id]; how != "" {
			p.stopped = append(p.stopped, field{"Parse run " + id, how})
		}
	}
	return p, nil
}

func orNone(s string) string {
	if s == "" {
		return present.NoneRecorded
	}
	return s
}
