package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/hashsets"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

func hexSHA256(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// hashesDataset is a closed case of three artifacts: one.bin, two.bin and the incomplete cut.bin, each holding its own name.
func hashesDataset(t *testing.T) string {
	t.Helper()
	c := recordstest.NewCase(t)
	recordstest.AddArtifact(t, c, "one.bin", []byte("one.bin"))
	recordstest.AddArtifact(t, c, "two.bin", []byte("two.bin"))
	recordstest.AddIncompleteArtifact(t, c, "cut.bin", []byte("cut.bin"))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return c.Dir
}

// hashFile writes a hash set outside the case and returns its path.
func hashFile(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCaseHashesText(t *testing.T) {
	dir := hashesDataset(t)
	before := dirDigest(t, dir, true) // opening a case adds an audit entry
	known := hashFile(t, "known, set.txt", hexSHA256("one.bin")+"  \x1b[31mevil\u202e\n")
	notable := hashFile(t, "notable.txt", hexSHA256("two.bin")+"\n"+strings.Repeat("a", 40)+"\n")
	code, out := run(t, Deps{}, "case", "hashes", "--case", dir, "--known-hashes", known, "--notable-hashes", notable)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, w := range []string{
		"NOTABLE", "two.bin", "known", "one.bin", `\x1b[31mevil\u202e`, "SHA-256", "line 1",
		"# set 1: notable notable.txt", "# set 2: known known, set.txt", "sha256 " + hexSHA256(hexSHA256("two.bin")+"\n"+strings.Repeat("a", 40)+"\n"),
		"1 SHA-1 only, NOT compared",
		"# artifacts compared: 3\n", "# in a notable set: 1\n", "# in a known set: 1\n", "# in no set: 0\n", "# undecided: 1\n",
		"known does not mean harmless", "not extracted",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in:\n%s", w, out)
		}
	}
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Error("hostile text reached the terminal")
	}
	if strings.Contains(out, "cut.bin") {
		t.Error("an artifact in no set is listed without --unmatched")
	}
	if dirDigest(t, dir, true) != before {
		t.Error("the command changed the case")
	}
	_, out = run(t, Deps{}, "case", "hashes", "--case", dir, "--known-hashes", known, "--unmatched")
	if !strings.Contains(out, "in no set") || !strings.Contains(out, "undecided") || !strings.Contains(out, "cut.bin") || !strings.Contains(out, "INCOMPLETE") {
		t.Errorf("--unmatched:\n%s", out)
	}
}

func TestCaseHashesJSON(t *testing.T) {
	dir := hashesDataset(t)
	set := hashFile(t, "s.txt", hexSHA256("one.bin")+"  x\n")
	var stderr bytes.Buffer
	code, text := run(t, Deps{Err: &stderr}, "case", "hashes", "--case", dir, "--notable-hashes", set, "--json")
	var got struct {
		Sets []struct {
			Name, Role, SHA256 string
			Entries            int64
			SHA1Only           *int64 `json:"sha1_only"`
			MD5Conflicts       *int64 `json:"md5_conflicts"`
		}
		Matches []struct {
			Set      int
			By       string
			Artifact struct{ ID, Path, State string }
			Entry    struct {
				Line int64
				Name string
			}
		}
		Unmatched []struct {
			Path, State string
			Undecided   bool
		}
		Totals map[string]int
	}
	if err := json.Unmarshal([]byte(text), &got); code != 0 || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, text)
	}
	if len(got.Sets) != 1 || got.Sets[0].Role != "notable" || got.Sets[0].SHA1Only == nil || got.Sets[0].MD5Conflicts == nil ||
		len(got.Matches) != 1 || got.Matches[0].By != "SHA-256" || !strings.HasSuffix(got.Matches[0].Artifact.Path, "one.bin") || got.Matches[0].Entry.Name != "x" {
		t.Fatalf("got %+v", got)
	}
	// JSON always holds the artifacts in no set
	if len(got.Unmatched) != 2 || got.Unmatched[0].Undecided || !got.Unmatched[1].Undecided ||
		got.Totals["artifacts"] != 3 || got.Totals["notable"] != 1 || got.Totals["known"] != 0 || got.Totals["in_no_set"] != 1 || got.Totals["undecided"] != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestCaseHashesRefusals(t *testing.T) {
	dir := hashesDataset(t)
	good := hashFile(t, "g.txt", hexSHA256("one.bin")+"\n")
	for name, tc := range map[string]struct {
		args []string
		code int
		want string
	}{
		"no set":       {nil, 2, "--known-hashes"},
		"empty path":   {[]string{"--known-hashes", ""}, 2, "path"},
		"bad list":     {[]string{"--known-hashes", good, "--notable-hashes", hashFile(t, "bad.txt", "hello\n")}, 2, "bad.txt: line 1:"},
		"missing file": {[]string{"--known-hashes", good + ".no"}, 1, "hash set"},
	} {
		code, out := run(t, Deps{}, append([]string{"case", "hashes", "--case", dir}, tc.args...)...)
		if code != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out, "# artifacts") {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
}

func TestCaseHashesVerify(t *testing.T) {
	dir := hashesDataset(t)
	set := hashFile(t, "s.txt", hexSHA256("one.bin")+"\n")
	var stderr bytes.Buffer
	if code, _ := run(t, Deps{Err: &stderr}, "case", "hashes", "--case", dir, "--known-hashes", set); code != 0 || !strings.Contains(stderr.String(), "NOTICE: not verified: the hashes compared are those recorded at acquisition") {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	p := filepath.Join(dir, "artifacts")
	var victim string
	err := filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "one.bin" {
			victim = path
		}
		return err
	})
	if err != nil || victim == "" {
		t.Fatalf("no one.bin: %v", err)
	}
	if err := os.WriteFile(victim, []byte("ONE.bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := run(t, Deps{}, "case", "hashes", "--case", dir, "--known-hashes", set, "--verify"); code != 4 || strings.Contains(out, "# artifacts") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestReportHashSetFlags(t *testing.T) {
	dir := hashesDataset(t)
	out := filepath.Join(t.TempDir(), "rep")
	for name, args := range map[string][]string{
		"empty path": {"--known-hashes", ""}, "bad list": {"--notable-hashes", hashFile(t, "bad.txt", "hello\n")},
	} {
		if code, msg := run(t, Deps{}, append([]string{"report", "create", "--case", dir, "--out", out}, args...)...); code != 2 {
			t.Fatalf("%s: exit %d %s", name, code, msg)
		}
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("a refused report made the folder: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "audit.jsonl")); err != nil || strings.Contains(string(b), "report.create") {
		t.Fatalf("a refused report was audited: %v", err)
	}
	set := hashFile(t, "set.txt", hexSHA256("two.bin")+"\n")
	if code, msg := run(t, Deps{}, "report", "create", "--case", dir, "--out", out, "--notable-hashes", set); code != 0 {
		t.Fatalf("exit %d %s", code, msg)
	}
	if rows := reportTable(t, out, "csv/hashes-matches.csv"); len(rows) != 1 || rows[0]["role"] != "notable" {
		t.Fatalf("matches %v", rows)
	}
	if ov := reportFile(t, out, "report.html"); strings.Contains(ov, "--notable-hashes") {
		t.Error("the filter text names the hash set flag")
	}
}

// The manifest is evidence that can be edited: no field of it reaches the terminal raw.
func TestPrintHashesEscapesEveryField(t *testing.T) {
	a := hashsets.Artifact{ID: "i\x1b[2J", Path: "p\x1b[2J", State: "s\x1b[2J"}
	var b bytes.Buffer
	printHashes(&b, hashsets.Result{
		Sets:    []hashsets.Set{{Name: "n\x1b[2J", Role: hashsets.Notable}},
		Matches: []hashsets.Match{{Artifact: a, By: hashsets.ByMD5, Name: "e\x1b[2J"}}, Unmatched: []hashsets.Artifact{a},
	}, true)
	if strings.Contains(b.String(), "\x1b") {
		t.Errorf("raw escape in %q", b.String())
	}
}
