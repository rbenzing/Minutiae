package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/thirdparty"
)

func TestNoticesAreCurrent(t *testing.T) {
	want, err := build(t.Context(), filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if thirdparty.Notices() != want {
		t.Error("internal/thirdparty/notices.txt is stale: run go run ./tools/notices -write")
	}
	for _, s := range []string{
		"\ngithub.com/spf13/cobra v", "\nmodernc.org/sqlite v", "\nThe Go standard library", "\nUnicode Character Database",
		"Apache License", "Natural Earth", "Census Bureau",
	} {
		if !strings.Contains(want, s) {
			t.Errorf("the notices lack %q", s)
		}
	}
}

// A package of a module can have a license of its own, below the one of the module.
func TestLicenseFiles(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"LICENSE", "NOTICE.txt", "PATENTS", "README.md", "licenses.go", "a/COPYING", "a/b/x.go", "unused/LICENSE"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := licenseFiles(root, []string{filepath.Join(root, "a", "b"), root})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"LICENSE", "NOTICE.txt", "PATENTS", "a/COPYING"}; !slices.Equal(got, want) {
		t.Errorf("licenseFiles = %q, want %q", got, want)
	}
}

func TestAModuleWithoutALicenseIsAnError(t *testing.T) {
	dir := t.TempDir()
	if _, err := section("example.org/x v1.0.0", dir, []string{dir}); err == nil || !strings.Contains(err.Error(), "example.org/x") {
		t.Errorf("section without a license file: %v, want an error that names the module", err)
	}
}
