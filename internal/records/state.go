package records

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// RunComplete is the outcome of an ingest that stored everything it read.
const RunComplete = "complete"

// State says in words what kind of record f is: everything that qualifies it, joined with "; ", or "live" only when
// nothing does. It is the one rule of what is live: the report shows it and the analytics count by it.
func (f Full) State() string {
	var s []string
	if f.Deleted {
		s = append(s, "deleted")
	}
	if f.Recovered {
		w := "recovered (method " + f.Method
		if f.Confidence != nil {
			w += fmt.Sprintf(", confidence %d of 100", *f.Confidence)
		}
		s = append(s, w+")")
	} else if f.Confidence != nil {
		s = append(s, fmt.Sprintf("confidence %d of 100", *f.Confidence))
	}
	if f.Superseded {
		s = append(s, "superseded by a later run")
	}
	if f.ArtifactIncomplete {
		s = append(s, "from an incomplete artifact")
	}
	switch {
	case f.Gap != nil:
		s = append(s, "from an ingest that is not complete")
	case f.Run == nil:
		s = append(s, "the end of its ingest is not known")
	case f.Run.Outcome != RunComplete:
		s = append(s, "from an ingest that ended "+f.Run.Outcome)
	}
	if n := len(f.Provenance.Problems) + f.Provenance.ProblemsSuppressed; n > 0 {
		s = append(s, fmt.Sprintf("%d provenance problem(s)", n))
	}
	// the payload's own provenance: presence counts, as in common.IsLive
	var p struct{ Recovery, Snapshot, Deleted map[string]any }
	if err := json.Unmarshal(f.Payload, &p); err != nil {
		s = append(s, "stored data not readable")
	} else if !common.IsLive(p.Recovery, p.Snapshot, p.Deleted) {
		if p.Snapshot != nil {
			s = append(s, "from a snapshot")
		}
		if p.Recovery != nil && !f.Recovered {
			s = append(s, "carries recovery data")
		}
		if p.Deleted != nil && !f.Deleted {
			s = append(s, "carries a deletion mark")
		}
	}
	if len(s) == 0 {
		return "live"
	}
	return strings.Join(s, "; ")
}
