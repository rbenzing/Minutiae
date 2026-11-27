package archtest

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// postboxOracleModules are the only modules tools/fixtures/telegram_postbox_oracle.py may import (plan 4I6 Task 5,
// 4I6-P2, design 15 "Independent oracle"): the standard library pieces a Postbox reader needs to read the facts, the
// committed bytes and the store through the engine. Nothing of the encoder, the generator, telephony_common,
// telephony_gen or the Go decoder.
var postboxOracleModules = map[string]bool{
	"argparse": true, "base64": true, "hashlib": true, "json": true, "math": true, "os": true, "sqlite3": true,
	"struct": true, "sys": true,
}

// postboxOracleBanned are the names and calls the oracle never holds: the modules it must be independent of, and every
// route that loads code other than an import statement.
func postboxOracleBanned() []string {
	return []string{
		"telegram_postbox_encode", "telegram_ios", "telephony_common", "telephony_gen", "internal/decode/postbox",
		"__import__", "importlib", "runpy", "exec(", "eval(", "compile(", "sys.modules", "sys.path",
	}
}

// pyOpenGoRE finds a Go source path in the oracle (a ".go" string end): the oracle reads no Go file.
var pyOpenGoRE = regexp.MustCompile(`\.go["']`)

// postboxOracleFindings lists what breaks the oracle's independence in src: an import of a module outside
// postboxOracleModules wherever it stands, a banned name or call, a .py or .go path.
func postboxOracleFindings(src string) []string {
	var out []string
	joined := strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\\\n", " ")
	var mods []string
	for _, m := range pyFromImportRE.FindAllStringSubmatch(joined, -1) {
		mods = append(mods, m[1])
	}
	for _, m := range pyImportRE.FindAllStringSubmatch(pyFromImportRE.ReplaceAllString(joined, ""), -1) {
		for _, part := range strings.Split(m[1], ",") {
			if f := strings.Fields(part); len(f) > 0 {
				mods = append(mods, f[0])
			}
		}
	}
	for _, mod := range mods {
		top, _, _ := strings.Cut(mod, ".")
		if !postboxOracleModules[top] || top != mod {
			out = append(out, fmt.Sprintf("imports %q: only the modules of postboxOracleModules are allowed", mod))
		}
	}
	for _, banned := range postboxOracleBanned() {
		if strings.Contains(src, banned) {
			out = append(out, fmt.Sprintf("names %q", banned))
		}
	}
	for _, re := range []*regexp.Regexp{pyOpenPyRE, pyOpenGoRE} {
		if loc := re.FindStringIndex(src); loc != nil {
			out = append(out, fmt.Sprintf("names a source path (%q)", src[max(0, loc[0]-20):loc[1]]))
		}
	}
	return out
}

// TestPostboxOracleIsIndependent pins that the independent Postbox oracle imports only the allowed standard modules,
// names neither the encoder, the generator, telephony_common, telephony_gen nor the Go decoder, loads no code by another
// route and reads no Go file (design 15: written from design 4.4-4.7 and 5 and the facts by a different task than the Go
// decoder; 4I6-P2; coordinator ruling for Task 5: it shares only the TSV facts).
func TestPostboxOracleIsIndependent(t *testing.T) {
	src := calendarReadFile(t, filepath.Join(repoRoot(t), "tools", "fixtures", "telegram_postbox_oracle.py"))
	for _, b := range postboxOracleFindings(src) {
		t.Error("telegram_postbox_oracle.py: " + b)
	}
	if len(pyImportRE.FindAllString(src, -1)) == 0 {
		t.Error("telegram_postbox_oracle.py imports nothing: the import scan read no statement")
	}
	// the scan's own check (as TestTLOracleIndependenceScanCatchesEvasions): each banned form is found
	for name, bad := range map[string]string{
		"the encoder":       "import telegram_postbox_encode\n",
		"the generator":     "from telegram_ios import SCENARIOS\n",
		"telephony_gen":     "# telephony_gen\n",
		"a module":          "import re\n",
		"the Go decoder":    "src = open('../../internal/decode/postbox/entry.go').read()\n",
		"after a semicolon": "x = 1; import csv\n",
	} {
		if len(postboxOracleFindings(bad)) == 0 {
			t.Errorf("%s: %q passes the scan", name, bad)
		}
	}
}
