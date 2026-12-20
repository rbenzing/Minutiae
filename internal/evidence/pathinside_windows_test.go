package evidence

import (
	"os"
	"path/filepath"
	"testing"
)

// Windows has more than one name for a folder; each of them is inside.
func TestPathInsideOtherNamesOfTheVolume(t *testing.T) {
	root := t.TempDir()
	d, other := filepath.Join(root, "case"), filepath.Join(root, "other")
	for _, p := range []string{d, other} {
		if err := os.Mkdir(p, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, prefix := range []string{`\\?\`, `\\.\`} {
		for p, want := range map[string]bool{d: true, filepath.Join(d, "new", "report"): true, other: false, filepath.Join(other, "r"): false} {
			if got, err := PathInside(d, prefix+p); err != nil || got != want {
				t.Errorf("PathInside(%q, %q) = %v, %v; want %v", d, prefix+p, got, err, want)
			}
			if got, err := PathInside(prefix+d, p); err != nil || got != want {
				t.Errorf("PathInside(%q, %q) = %v, %v; want %v", prefix+d, p, got, err, want)
			}
		}
	}
}
