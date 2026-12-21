package records_test

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/records"
)

// Full.State names everything that qualifies a record, and says "live" only of a record nothing qualifies.
func TestFullStateNamesEveryQualifier(t *testing.T) {
	conf := 40
	done := &records.RunInfo{Outcome: records.RunComplete}
	live := func() records.Full { return records.Full{Payload: []byte(`{}`), Run: done} }
	with := func(change func(*records.Full)) records.Full { f := live(); change(&f); return f }
	if got := live().State(); got != "live" {
		t.Fatalf("a record nothing qualifies: %q, want live", got)
	}
	for want, f := range map[string]records.Full{
		"deleted": with(func(f *records.Full) { f.Deleted = true }),
		"recovered (method carve, confidence 40 of 100)": with(func(f *records.Full) {
			f.Recovered, f.Method, f.Confidence = true, "carve", &conf
		}),
		"confidence 40 of 100":                 with(func(f *records.Full) { f.Confidence = &conf }),
		"superseded by a later run":            with(func(f *records.Full) { f.Superseded = true }),
		"from an incomplete artifact":          with(func(f *records.Full) { f.ArtifactIncomplete = true }),
		"from an ingest that is not complete":  with(func(f *records.Full) { f.Gap = &records.IngestGap{} }),
		"the end of its ingest is not known":   with(func(f *records.Full) { f.Run = nil }),
		"from an ingest that ended incomplete": with(func(f *records.Full) { f.Run = &records.RunInfo{Outcome: "incomplete"} }),
		"from a snapshot":                      with(func(f *records.Full) { f.Payload = []byte(`{"snapshot":{}}`) }),
		"carries recovery data":                with(func(f *records.Full) { f.Payload = []byte(`{"recovery":{}}`) }),
		"carries a deletion mark":              with(func(f *records.Full) { f.Payload = []byte(`{"deleted":{}}`) }),
		"stored data not readable":             with(func(f *records.Full) { f.Payload = []byte(`not json`) }),
	} {
		if got := f.State(); !strings.Contains(got, want) || got == "live" {
			t.Errorf("%q: got %q", want, got)
		}
	}
	// the end of the ingest unknown is never live (formerly report.TestStateWithoutARun)
	if got := (records.Full{Payload: []byte(`{}`)}).State(); got != "the end of its ingest is not known" {
		t.Error(got)
	}
}
