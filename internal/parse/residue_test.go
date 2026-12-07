package parse

import (
	"errors"
	"testing"
)

func liveStructureFacts() RecoveredFacts {
	return RecoveredFacts{
		Table: "d", Method: "fts5-segment-residue", Basis: "schema", Relation: "absent-from-live", Origin: OriginLiveStructure,
		Confidence: 50, Role: RoleDB, Locator: "sqlite:table=d;rowid=7;blob_offset=4", Page: 2, Cell: 0,
	}
}

// Plan 4I6d design §6.3, ruling Q1 and P4: residue facts name a live cell (basis schema, role db or wal), state no
// WAL or journal record (the live view states no salts, and none are invented) and are never uncommitted or truncated.
func TestRecoveredFactsLiveStructure(t *testing.T) {
	for _, rel := range []string{"absent-from-live", "superseded-version", "unknown"} {
		for _, role := range []FileRole{RoleDB, RoleWAL} {
			f := liveStructureFacts()
			f.Relation, f.Role = rel, role
			if err := f.Validate(); err != nil {
				t.Errorf("relation %s, role %s: %v", rel, role, err)
			}
		}
	}
	bad := []struct {
		name string
		mut  func(*RecoveredFacts)
	}{
		{"basis fit", func(f *RecoveredFacts) { f.Basis = "fit" }},
		{"role journal", func(f *RecoveredFacts) { f.Role = RoleJournal }},
		{"wal set on role wal", func(f *RecoveredFacts) { f.Role, f.WAL = RoleWAL, &RecoveredWAL{Frame: 1} }},
		{"wal set on role db", func(f *RecoveredFacts) { f.WAL = &RecoveredWAL{Frame: 1} }},
		{"journal set", func(f *RecoveredFacts) { f.Journal = &RecoveredJournal{Record: 1} }},
		{"relation uncommitted", func(f *RecoveredFacts) { f.Relation = "uncommitted" }},
		{"truncated", func(f *RecoveredFacts) { f.Truncated = true }},
	}
	for _, c := range bad {
		f := liveStructureFacts()
		c.mut(&f)
		if err := f.Validate(); !errors.Is(err, ErrBadRecoveredFacts) {
			t.Errorf("%s: Validate = %v, want ErrBadRecoveredFacts", c.name, err)
		}
	}
	// the relation is an allow-list: absent-from-live, superseded-version or unknown, nothing else
	for _, rel := range []string{"uncommitted", "live", "", "Unknown", "absent-from-live "} {
		f := liveStructureFacts()
		f.Relation = rel
		if err := f.Validate(); !errors.Is(err, ErrBadRecoveredFacts) {
			t.Errorf("relation %q: Validate = %v, want ErrBadRecoveredFacts", rel, err)
		}
	}
	// the rule binds the live-structure origin only: a history row of another origin keeps its own rules
	f := validFacts()
	f.Basis, f.Relation, f.Truncated = "fit", "uncommitted", true
	if err := f.Validate(); err != nil {
		t.Errorf("a history row of origin %q: %v", f.Origin, err)
	}
}
