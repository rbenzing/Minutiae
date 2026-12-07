package parsers

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/recrun"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
)

// RecoveryRunnerPath is derived from this package's own path; the runner package is a real
// package, so the two must agree, or the .recover hash would cover a package that is not the runner.
func TestRecoveryRunnerPathIsTheRunnerPackage(t *testing.T) {
	want := reflect.TypeFor[recrun.Report]().PkgPath()
	if got := RecoveryRunnerPath(); got != want {
		t.Fatalf("RecoveryRunnerPath() = %q, the package of recrun.Report is %q", got, want)
	}
}

// The package whose source the .recover identity hashes holds the code that runs the typed recovery.
func TestRecoveryRunnerPathHoldsTheCodeThatRunsTheRecovery(t *testing.T) {
	fn := runtime.FuncForPC(reflect.ValueOf(recrun.Run).Pointer())
	if fn == nil {
		t.Fatal("no function for recrun.Run")
	}
	if want := RecoveryRunnerPath() + ".Run"; fn.Name() != want {
		t.Errorf("recrun.Run is %q, want %q (the runner is not in the hashed package)", fn.Name(), want)
	}
	if !strings.HasSuffix(RecoveryRunnerPath(), "/decode/sqlitedb/recrun") {
		t.Errorf("runner path %q", RecoveryRunnerPath())
	}
}

// Plan 4I6d rulings Q1, BC1: ResidueRunnerPath is derived from this package's own path; it must be the real package
// of the residue runner, or the .recover hash of a residue mapper would cover a package that is not the runner.
func TestResidueRunnerPathIsTheRunnerPackage(t *testing.T) {
	want := reflect.TypeFor[resrun.Report]().PkgPath()
	if got := ResidueRunnerPath(); got != want {
		t.Fatalf("ResidueRunnerPath() = %q, the package of resrun.Report is %q", got, want)
	}
}

// The package whose source a residue mapper's .recover identity hashes holds the code that runs the residues.
func TestResidueRunnerPathHoldsTheCodeThatRunsTheResidues(t *testing.T) {
	fn := runtime.FuncForPC(reflect.ValueOf(resrun.Run).Pointer())
	if fn == nil {
		t.Fatal("no function for resrun.Run")
	}
	if want := ResidueRunnerPath() + ".Run"; fn.Name() != want {
		t.Errorf("resrun.Run is %q, want %q (the runner is not in the hashed package)", fn.Name(), want)
	}
	if !strings.HasSuffix(ResidueRunnerPath(), "/decode/sqlitedb/resrun") {
		t.Errorf("runner path %q", ResidueRunnerPath())
	}
}
