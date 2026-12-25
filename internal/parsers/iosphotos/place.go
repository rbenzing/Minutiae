package iosphotos

import (
	"errors"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
)

// env is what the rows of one library share. It is nil for recovered rows.
type env struct {
	in                *parse.Input
	root              string // the logical path of the library's Media folder, "" when the database lies elsewhere
	attributes, files map[string]int64
	skipped           int64 // rows of ZGENERICASSET beside a ZASSET
}

// States of the join to the attributes of an asset (raw.attributes_state).
const (
	joinDone      = "joined"
	joinNoKey     = "no-key"
	joinNoRow     = "no-row"
	joinMismatch  = "mismatch" // the row does not point back to the asset: it is not used
	joinUndecided = "undecided"
	notJoined     = "not-joined-recovered"
)

// States of the lookup of an asset's file (raw.file_state).
const (
	fileLinked        = "linked"
	fileMissing       = "missing"        // the case holds no file at the path
	fileOtherSource   = "other-source"   // only from another device, acquisition, backup, partition or snapshot
	fileAmbiguous     = "ambiguous"      // several files at the path
	fileNotSearchable = "not-searchable" // the stored folder and name cannot be searched for exactly, or leave the Media folder
	fileNoPath        = "no-path"
)

// damaged says an error is the database's damage, not a budget, context or I/O fact.
func damaged(err error) bool {
	var us *sqlitedb.UnsupportedSchemaError
	return errors.As(err, &us) || errors.Is(err, sqlitedb.ErrNoSuchTable) || errors.Is(err, sqlitedb.ErrCorrupt) ||
		errors.Is(err, sqlitedb.ErrEngineRefuses) || errors.Is(err, sqlitedb.ErrLiveUnavailable) ||
		errors.Is(err, sqlitedb.ErrKeyUndecidable) || errors.Is(err, sqlitedb.ErrWithoutRowid)
}

// sameSource reports whether a comes from the device, acquisition, partition, snapshot and backup of the library. An empty device
// or acquisition is unknown and never the same.
func sameSource(a, db parse.Artifact) bool {
	if a.Source.DeviceID == "" || a.Source.DeviceID != db.Source.DeviceID || a.Acquisition == "" || a.Acquisition != db.Acquisition ||
		a.Source.Partition != db.Source.Partition || a.Source.Kind != db.Source.Kind {
		return false
	}
	x, y := a.Source.Snapshot, db.Source.Snapshot
	if (x == nil) != (y == nil) || x != nil && *x != *y {
		return false
	}
	if a.Source.Kind != "backup" {
		return true
	}
	da, _, _ := strings.Cut(a.Source.RemotePath, "/")
	dd, _, _ := strings.Cut(db.Source.RemotePath, "/")
	return da != "" && da == dd // the folder of the backup
}

// inside reports whether folder and name lead to exactly one place below the Media folder. The path is searched for as it is:
// a "DCIM/" the library does not store is never added.
func inside(folder, name string) bool {
	path := folder + "/" + name
	if strings.Contains(name, "/") || strings.ContainsAny(path, "*\\\x00\uFFFD") {
		return false
	}
	for _, e := range strings.Split(path, "/") {
		if e == "" || e == "." || e == ".." {
			return false
		}
	}
	return true
}

func (e *env) file(folder, name string) (*parse.Artifact, string) {
	want := e.root + "/" + folder + "/" + name
	if e.root == "" || e.in.Lookup == nil || !inside(folder, name) {
		return nil, fileNotSearchable
	}
	if _, err := parse.CompileGlob(want); err != nil {
		return nil, fileNotSearchable
	}
	var found, same int
	var hit parse.Artifact
	for _, a := range e.in.Lookup.Find(want) {
		if a.Logical != want {
			continue
		}
		found++
		if sameSource(a, e.in.Primary) {
			same++
			hit = a
		}
	}
	switch {
	case same == 1:
		return &hit, fileLinked
	case same > 1:
		return nil, fileAmbiguous
	case found > 0:
		return nil, fileOtherSource
	}
	return nil, fileMissing
}
