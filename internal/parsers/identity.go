package parsers

import (
	"reflect"
	"strings"

	"github.com/rbenzing/minutiae/internal/parse"
)

// anchor lets the package find its own import path without spelling it.
type anchor struct{}

// parsersPath is the import path of this package.
var parsersPath = reflect.TypeFor[anchor]().PkgPath()

// PackagePath is the import path of the package that defines p's dynamic type
// ("" for nil, a func type or an unnamed type). A pointer is followed to the type
// it points to.
func PackagePath(p parse.Parser) string {
	if p == nil {
		return ""
	}
	t := reflect.TypeOf(p)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Func || t.Name() == "" {
		return ""
	}
	return t.PkgPath()
}

// HashOf returns the generated source hash of p, looked up by name@version of
// p.Meta() and the package defining p: a different package cannot inherit
// another parser's identity.
func HashOf(p parse.Parser) (string, bool) { return hashOf(p, generated) }

// RecoveryRunnerPath is the import path of the typed recovery runner, whose source
// is hashed into every "<name>.recover" identity. It is derived from this package's
// own path (the runner lives under internal/decode), so a fork or rename of the module
// follows. TestRecoveryRunnerPathIsTheRunnerPackage pins it to the real package of
// recrun.Report, so the string cannot drift from the runner.
func RecoveryRunnerPath() string {
	return strings.TrimSuffix(parsersPath, "/parsers") + "/decode/sqlitedb/recrun"
}

// ResidueRunnerPath is the import path of the typed residue runner, whose source is hashed
// into the "<name>.recover" identity of every claiming parser that declares residue mappings
// (parse.ResidueMapper), and of no other. It is derived like RecoveryRunnerPath;
// TestResidueRunnerPathIsTheRunnerPackage pins it to the real package of resrun.Report.
func ResidueRunnerPath() string {
	return strings.TrimSuffix(parsersPath, "/parsers") + "/decode/sqlitedb/resrun"
}

// RecoveryHashOf returns the generated source hash of the typed recovery identity of
// p ("<name>.recover" at p's version, defined by p's package), false when p claims
// nothing or has none.
func RecoveryHashOf(p parse.Parser) (string, bool) {
	if p == nil {
		return "", false
	}
	return recoveryHashOfWith(p, p.Meta(), generated)
}

func recoveryHashOfWith(p parse.Parser, m parse.Meta, table map[string]identity) (string, bool) {
	id, ok := table[parse.RecoveryName(m.Name)+"@"+m.Version]
	if !ok || id.Package == "" || id.Package != PackagePath(p) {
		return "", false
	}
	return id.Hash, true
}

func hashOf(p parse.Parser, table map[string]identity) (string, bool) {
	if p == nil {
		return "", false
	}
	return hashOfWith(p, p.Meta(), table)
}

// hashOfMeta is HashOf for a caller that already holds p.Meta().
func hashOfMeta(p parse.Parser, m parse.Meta) (string, bool) { return hashOfWith(p, m, generated) }

func hashOfWith(p parse.Parser, m parse.Meta, table map[string]identity) (string, bool) {
	id, ok := table[m.Name+"@"+m.Version]
	if !ok || id.Package == "" || id.Package != PackagePath(p) {
		return "", false
	}
	return id.Hash, true
}
