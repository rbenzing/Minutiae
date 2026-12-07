package archtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fts5OracleModules are the only modules tools/fixtures/fts5_oracle.py may import (plan 4I6d Task 4, design 7.3,
// ruling Q8): the standard library pieces a segment reader needs to read the table store and build its own stores.
var fts5OracleModules = map[string]bool{
	"argparse": true, "json": true, "os": true, "sqlite3": true, "struct": true, "sys": true,
}

// fts5OracleBanned are the names and calls the FTS5 oracle never holds: the generator, the encoders, the Postbox oracle
// and the Go decoder it must be independent of, and every route that loads code other than an import statement.
func fts5OracleBanned() []string {
	return []string{
		"telegram_postbox_encode", "telegram_ios", "telephony_common", "telephony_gen", "telegram_postbox_oracle",
		"internal/decode/fts5",
		"__import__", "importlib", "runpy", "exec(", "eval(", "compile(", "sys.modules", "sys.path",
	}
}

// fts5OracleQueryWords are the words of the FTS5 module's query path (ruling Q8: the oracle reads the blobs by a plain
// SELECT of the table store, never through the module), banned in any case.
var fts5OracleQueryWords = []string{"match", "fts5vocab", "highlight", "snippet", "bm25"}

// fts5OracleFindings is oracleFindings with the FTS5 lists, plus a word of the module's query path in any case.
func fts5OracleFindings(src string) []string {
	out := oracleFindings(src, fts5OracleModules, fts5OracleBanned())
	low := strings.ToLower(src)
	for _, w := range fts5OracleQueryWords {
		if strings.Contains(low, w) {
			out = append(out, fmt.Sprintf("names %q in some case: the oracle never uses the module's query path", w))
		}
	}
	return out
}

// fts5OracleScript is the oracle's path.
func fts5OracleScript(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "tools", "fixtures", "fts5_oracle.py")
}

// TestFTS5OracleIsIndependent pins that the independent FTS5 segment oracle imports only the allowed standard modules,
// names neither the generator, the encoders, the Postbox oracle nor the Go decoder, loads no code by another route,
// reads no Go file and holds no word of the module's query path in any case (design 7.3: written from sqlite3.c and
// the plan before any Go reader; ruling Q8; plan "Oracle independence").
func TestFTS5OracleIsIndependent(t *testing.T) {
	src := calendarReadFile(t, fts5OracleScript(t))
	for _, b := range fts5OracleFindings(src) {
		t.Error("fts5_oracle.py: " + b)
	}
	if len(pyImportRE.FindAllString(src, -1)) == 0 {
		t.Error("fts5_oracle.py imports nothing: the import scan read no statement")
	}
	// the scan's own check (as TestPostboxOracleIsIndependent): each banned form is found
	for name, bad := range map[string]string{
		"the generator":        "from telegram_ios import STAGE_D\n",
		"the encoder":          "import telegram_postbox_encode\n",
		"the Postbox oracle":   "# see telegram_postbox_oracle\n",
		"telephony_common":     "# telephony_common\n",
		"a module":             "import re\n",
		"after a semicolon":    "x = 1; import tempfile\n",
		"the Go decoder":       "src = open('../../internal/decode/fts5/leaf.go').read()\n",
		"a Go file":            "open('x.go')\n",
		"exec":                 "exec(code)\n",
		"the module table":     "sys.modules['x'] = None\n",
		"a lower-case query":   "db.execute(\"SELECT rowid FROM ft41 WHERE ft41 match 'x'\")\n",
		"an upper-case query":  "db.execute(\"SELECT rowid FROM ft41 WHERE ft41 MATCH 'x'\")\n",
		"the vocabulary table": "db.execute(\"CREATE VIRTUAL TABLE v USING Fts5Vocab(ft41, 'instance')\")\n",
		"highlight":            "db.execute(\"SELECT HIGHLIGHT(ft41, 2, '[', ']') FROM ft41\")\n",
		"snippet":              "db.execute(\"SELECT snippet(ft41) FROM ft41\")\n",
		"bm25":                 "db.execute(\"SELECT rowid FROM ft41 ORDER BY Bm25(ft41)\")\n",
	} {
		if len(fts5OracleFindings(bad)) == 0 {
			t.Errorf("%s: %q passes the scan", name, bad)
		}
	}
}

// pythonCommand finds a Python 3.8+ interpreter (python3, python or py -3), as filesys/utf8fold's test does (a
// per-package copy, preflight F16(c): archtest had none).
func pythonCommand() ([]string, bool) {
	for _, c := range [][]string{{"python3"}, {"python"}, {"py", "-3"}} {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		args := append(append([]string(nil), c[1:]...), "-I", "-c", "import sys; sys.exit(0 if sys.version_info >= (3, 8) else 1)")
		if exec.Command(path, args...).Run() == nil { //nolint:gosec // path comes from LookPath
			return append([]string{path}, c[1:]...), true
		}
	}
	return nil, false
}

// fts5OracleNoFTS5Exit is the oracle's --self-test exit code when its vectors pass but the host's sqlite3 has no FTS5
// to build the stores with (ruling T4b): the one outcome that skips rather than fails.
const fts5OracleNoFTS5Exit = 3

// fts5SelfTestVerdict decides the outcome of a --self-test run from its error: nil passes, exit fts5OracleNoFTS5Exit
// skips (skip true), and any other error, another exit code or a run that never started, fails (fail non-nil).
func fts5SelfTestVerdict(err error) (skip bool, fail error) {
	if err == nil {
		return false, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == fts5OracleNoFTS5Exit {
		return true, nil
	}
	return false, err
}

// execPython runs py with args, its temporary files under tmp, and returns its standard output and error and the
// run's error.
func execPython(py []string, tmp string, args ...string) (stdout, stderr []byte, err error) {
	full := append(append([]string(nil), py[1:]...), args...)
	cmd := exec.Command(py[0], full...) //nolint:gosec // py comes from LookPath; the scripts are this repository's own
	cmd.Env = append(os.Environ(), "TMP="+tmp, "TEMP="+tmp, "TMPDIR="+tmp)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.Bytes(), errOut.Bytes(), err
}

// runFTS5Oracle runs the oracle with args, its temporary files under tmp, and returns its standard output; any error
// fails the test.
func runFTS5Oracle(t *testing.T, py []string, tmp string, args ...string) []byte {
	t.Helper()
	out, errOut, err := execPython(py, tmp, append([]string{"-I", "-B", fts5OracleScript(t)}, args...)...)
	if err != nil {
		t.Fatalf("fts5_oracle.py %s: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errOut)
	}
	return out
}

// TestFTS5SelfTestVerdict (ruling T4b) pins the seam TestFTS5OracleSelfTest decides by, over real process exits: 0
// passes, 3 skips, 1 and 2 (a failing vector, a usage error) and a run that never starts fail.
func TestFTS5SelfTestVerdict(t *testing.T) {
	py, ok := pythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	tmp := t.TempDir()
	for _, c := range []struct {
		code       int
		skip, fail bool
	}{{0, false, false}, {fts5OracleNoFTS5Exit, true, false}, {1, false, true}, {2, false, true}} {
		_, _, err := execPython(py, tmp, "-I", "-c", fmt.Sprintf("import sys; sys.exit(%d)", c.code))
		skip, fail := fts5SelfTestVerdict(err)
		if skip != c.skip || (fail != nil) != c.fail {
			t.Errorf("exit %d: skip %v, fail %v; want skip %v, fail %v", c.code, skip, fail, c.skip, c.fail)
		}
	}
	_, _, err := execPython([]string{filepath.Join(tmp, "no-such-interpreter")}, tmp)
	if skip, fail := fts5SelfTestVerdict(err); skip || fail == nil {
		t.Errorf("a run that never starts: skip %v, fail %v; want a failure", skip, fail)
	}
}

// TestFTS5OracleSelfTest (design 7.3 (b) and (c), plan 4I6d Task 4, preflight F6): the oracle's --self-test passes (its
// hand-written vectors of every record kind and its stores built by plain statements: residue before an annihilating
// merge and none after) and prints "self-test ok"; with --keep-stores it leaves its stores in the named directory, and
// --resolve over each prints the JSON Task 6 compares against, without changing the store. It is skipped without a
// Python 3 interpreter, and when the oracle exits 3 (its vectors pass, but the host's sqlite3 has no FTS5 to build the
// stores, ruling T4b); a failing vector or any other error fails it.
func TestFTS5OracleSelfTest(t *testing.T) {
	py, ok := pythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	tmp := t.TempDir()
	stores := filepath.Join(t.TempDir(), "stores")
	out, errOut, err := execPython(py, tmp, "-I", "-B", fts5OracleScript(t), "--self-test", "--keep-stores", stores)
	if skip, fail := fts5SelfTestVerdict(err); fail != nil {
		t.Fatalf("--self-test: %v\nstdout: %s\nstderr: %s", fail, out, errOut)
	} else if skip {
		t.Skipf("--self-test: %s", bytes.TrimSpace(out))
	}
	if !strings.Contains(string(out), "self-test ok") {
		t.Fatalf("--self-test printed %q, not \"self-test ok\"", out)
	}
	dbs, err := filepath.Glob(filepath.Join(stores, "*.db"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dbs) < 2 {
		t.Fatalf("--keep-stores left %d stores in %s, want at least the residue stores before and after the merge", len(dbs), stores)
	}
	sawResidue := false
	for _, db := range dbs {
		before, err := os.ReadFile(db)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			State      string            `json:"state"`
			Error      string            `json:"error"`
			Current    [][4]any          `json:"current"`
			Residue    []json.RawMessage `json:"residue"`
			MarkerOnly *int              `json:"marker_only"`
		}
		raw := runFTS5Oracle(t, py, tmp, "--resolve", db)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: --resolve printed no JSON object: %v: %s", filepath.Base(db), err, raw)
		}
		if got.State != "read" || got.Error != "" || got.MarkerOnly == nil || len(got.Current) == 0 {
			t.Errorf("%s: --resolve gave state %q, error %q, marker_only %v, %d current entries", filepath.Base(db),
				got.State, got.Error, got.MarkerOnly, len(got.Current))
		}
		sawResidue = sawResidue || len(got.Residue) > 0
		after, err := os.ReadFile(db)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(before) != sha256.Sum256(after) {
			t.Errorf("%s: --resolve changed the store it read", filepath.Base(db))
		}
	}
	if !sawResidue {
		t.Error("no kept store has a residue version: the comparison would test the current entries only")
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("the oracle left %d entries in its temporary directory", len(left))
	}
}
