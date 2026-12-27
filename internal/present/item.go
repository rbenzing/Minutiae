package present

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
)

// NoneRecorded stands where the case holds no value, so that a gap never looks like a value.
const NoneRecorded = "none recorded"

// Field is one named value.
type Field struct{ Name, Value string }

// Item is one record as a reader is shown it.
type Item struct {
	ID                       int64
	Type, Time, Ended, State string
	Summary, Body            string
	Fields                   []Field  // the layout's fields, "" where the source says nothing
	Unreadable               string   // why the payload could not be laid out; "" when it was
	Source                   []Field  // where the record came from and how it can be checked
	Altered                  []string // the values the parser cut or altered
	Problems                 []string
	Payload                  string // the stored payload, canonical JSON
}

// ItemOf is the form of f a reader is shown. It drops nothing: a payload the layout cannot read is named as such and is still in
// Payload.
func ItemOf(f records.Full) Item {
	l := LayoutOf(f.Type)
	it := Item{
		ID: f.ID, Type: f.Type, Time: TimeText(f.TS), State: f.State(), Summary: f.Summary, Body: f.Body,
		Altered: alterations(f.Payload), Payload: string(f.Payload),
	}
	if f.TSEnd != nil {
		it.Ended = TimeText(f.TSEnd)
	}
	values := make([]string, len(l.Fields))
	if l.values != nil {
		got, err := l.values(f.PayloadV, f.Payload)
		if err != nil {
			it.Unreadable = "the stored data does not have the form of this type: " + err.Error()
		} else {
			values = got
		}
	}
	for i, name := range l.Fields {
		it.Fields = append(it.Fields, Field{name, values[i]})
	}
	it.Source = sourceOf(f)
	for _, p := range f.Provenance.Problems {
		it.Problems = append(it.Problems, string(p.Kind)+": "+p.Detail)
	}
	if n := f.Provenance.ProblemsSuppressed; n > 0 {
		it.Problems = append(it.Problems, fmt.Sprintf("%d more problems not listed", n))
	}
	return it
}

// The names of the source fields, in order; they are columns of every record table.
var SourceNames = []string{
	"artifact", "artifact path", "artifact sha256", "source path", "locator", "offset", "length", "image offsets",
	"parser", "parser version", "parser hash", "payload version", "ingest", "ingest outcome", "superseded by", "batch", "batch digest",
	"batch audit entry", "other times", "notes",
}

func sourceOf(f records.Full) []Field {
	offset, length := "", ""
	if f.Range != nil {
		offset, length = strconv.FormatInt(f.Range.Offset, 10), strconv.FormatInt(f.Range.Length, 10)
	}
	batch, seq := "", ""
	if f.Batch.IngestID != "" {
		batch = strconv.Itoa(f.Batch.BatchNo)
	}
	if f.Batch.AuditSeq != 0 {
		seq = strconv.FormatInt(f.Batch.AuditSeq, 10)
	}
	outcome := ""
	if f.Run != nil {
		outcome = f.Run.Outcome
	}
	times := make([]string, len(f.Times))
	for i, t := range f.Times {
		rt := records.Time{T: time.UnixMicro(t.TS), Basis: records.Basis(t.Basis)}
		if t.TZOffsetMin != nil {
			rt.OffsetMin = int(*t.TZOffsetMin)
		}
		times[i] = t.Kind + " " + rt.Display()
	}
	values := []string{
		f.Artifact.ID, f.Artifact.Path, f.Artifact.SHA256, f.SourcePath, f.Locator, offset, length, imageOffsets(f.Provenance.Offset),
		f.Parser.Name, f.Parser.Version, f.Parser.Hash, strconv.Itoa(f.PayloadV), f.IngestID, outcome, f.SupersededBy, batch, f.Batch.Digest, seq,
		strings.Join(times, "\n"), strings.Join(f.Provenance.Notes, "\n"),
	}
	out := make([]Field, len(values))
	for i, v := range values {
		if v == "" {
			v = NoneRecorded
		}
		out[i] = Field{SourceNames[i], v}
	}
	return out
}

// imageOffsets is where the record's bytes lie in the acquired image, or why that is not known.
func imageOffsets(o records.OffsetInfo) string {
	if len(o.Image) == 0 {
		return o.Reason
	}
	parts := make([]string, len(o.Image))
	for i, x := range o.Image {
		if x.Hole {
			parts[i] = fmt.Sprintf("hole of %d bytes", x.Length)
			continue
		}
		parts[i] = fmt.Sprintf("%d+%d", x.ImageOffset, x.Length)
	}
	if h := o.Hops; len(h) > 0 && h[len(h)-1].Truncated {
		parts = append(parts, fmt.Sprintf("%d in all, only the first %d are listed", h[len(h)-1].Total, len(o.Image)))
	}
	return strings.Join(parts, "\n")
}

func TimeText(t *records.Time) string {
	if t == nil {
		return "no time"
	}
	return t.Display()
}
