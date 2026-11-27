package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The Telegram iOS Postbox facts of plan 4I6 (Task 1; design §4, §8, §12, §19.1; rulings Q6, Q15, B1, B11 and the
// coordinator's Task 1 rulings F4, F10). The type-hash table, the key table and the other pinned facts are data files
// under tools/fixtures/schemas/telegram-ios, each row citing <path>.swift:<line> at the pin 24638bc or one of five
// release tags of the app source; CROSSCHECK.md holds the script's report of every row at each of the six commits.

const (
	tgiosTypehashesHeader = "class\thash\trendering\tstatus\ttags\tsource"
	tgiosKeysHeader       = "class\tkey\ttype\tsource\trelease-5.11\trelease-7.3.1\trelease-9.4.1\trelease-11.5\trelease-12.6"
	tgiosFactsHeader      = "key\tvalue\tpin\tsource\tnote"
)

// tgiosPins are the six commits of design §8 (the pin and the five tags peeled with ls-remote).
var tgiosPins = map[string]string{
	"24638bc":       "24638bc69bd083981b178dd1e7f921eebbf7fc46",
	"release-5.11":  "97eca304f8cee20fad75185bce2189cdb3e98005",
	"release-7.3.1": "42a48b83602fecc6ba2d2173d14b4f0116404b30",
	"release-9.4.1": "5bb8089449f1dbd1558a6cf3501fe05f9d3cf6ae",
	"release-11.5":  "8b6389e2a8a5aacba7971fc2fc7cace7fba937f2",
	"release-12.6":  "b3d4c97da45b8932dbbfdde498138bf6fb152f27",
}

var tgiosTags = []string{"release-5.11", "release-7.3.1", "release-9.4.1", "release-11.5", "release-12.6"}

// tgiosRequiredHashes are the writer's six hashes of design §4.6, re-derived by Task 1.
var tgiosRequiredHashes = map[string]string{ //nolint:gosec // G101: class names and their type hashes, not credentials
	"TelegramUser": "0x9e68a52b", "TelegramGroup": "0x66a17d51", "TelegramChannel": "0x636b11da",
	"TelegramSecretChat": "0x21c96e5a", "TelegramMediaAction": "0xbc780781", "TelegramMediaFile": "0x27ae4838",
}

// tgiosSealed are the nine sealed classes of design §12.
var tgiosSealed = []string{
	"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
	"SecretChatIncomingEncryptedOperation", "SecretChatIncomingDecryptedOperation", "SecretChatOutgoingOperation",
	"AuthorizedAccountState", "UnauthorizedAccountState",
}

// tgiosSpecKeys are the (class, key) pairs of design §4.8 (TelegramCommunity's come from community.keys).
var tgiosSpecKeys = map[string][]string{
	"TelegramUser":                      {"i", "fn", "ln", "un", "p", "fl", "bi", "ah"},
	"TelegramGroup":                     {"i", "t", "pc", "m", "d"},
	"TelegramChannel":                   {"i", "t", "un", "d", "ps", "fl"},
	"TelegramCommunity":                 {"t"},
	"TelegramSecretChat":                {"i", "r", "d", "o", "s", "at", "h"},
	"TelegramMediaAction":               {"_rawValue", "i", "dr", "d", "vc"},
	"TelegramMediaFile":                 {"mt", "s64", "s", "at"},
	"TelegramMediaFileAttribute":        {"t", "fn"},
	"EditedMessageAttribute":            {"d", "h"},
	"ReplyMessageAttribute":             {"i", "p"},
	"AutoremoveTimeoutMessageAttribute": {"t", "c"},
}

// tgiosQ15Units are the units ruling Q15 needs a consumer line for; tgiosRawUnits stay raw (design §10.5).
var (
	tgiosQ15Units = []string{
		"unit.key_timestamp", "unit.edit_date", "unit.call_duration", "unit.autoremove_timeout",
		"unit.autoremove_countdown",
	}
	tgiosRawUnits = []string{"unit.forward_date", "unit.secret_chat_date", "unit.group_date", "unit.channel_date"}
)

var (
	tgiosHashRE       = regexp.MustCompile(`^0x[0-9a-f]{8}$`)
	tgiosSourceRE     = regexp.MustCompile(`^[A-Za-z0-9_/.+-]+\.swift:[0-9]+@([A-Za-z0-9.-]+)$`)
	tgiosCellRE       = regexp.MustCompile(`^([A-Za-z0-9_/.+-]+\.swift:[0-9]+|absent|differs: .+)$`)
	tgiosFactSourceRE = regexp.MustCompile(`^[A-Za-z0-9_/.+-]+\.swift:[0-9]+(-[0-9]+)?$`)
	tgiosSHARowRE     = regexp.MustCompile(`(?m)^\| file \| [^|]+ \| [0-9a-f]{64} \|$`)
	tgiosRenderings   = []string{"top-level", "nested-unverified", "generic-unverified"}
	tgiosStatuses     = []string{"declared", "historical", "sealed", "ambiguous"}
	tgiosTypes        = []string{
		"int32", "int64", "bool", "double", "string", "object", "int32array", "int64array",
		"objectarray", "objectdict", "bytes", "nil", "stringarray", "bytesarray",
	}
	tgiosSiteForms = []string{
		"field-object", "array-element", "dict-key", "dict-value", "encode-codable", "root",
		"never-encoded",
	}
)

// tgiosSourceOK reports whether a source is <path>.swift:<line>@<pin> with <pin> one of the six of tgiosPins (Task 1
// review, carried to Task 6: a tag outside the six is refused).
func tgiosSourceOK(s string) bool {
	m := tgiosSourceRE.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	_, ok := tgiosPins[m[1]]
	return ok
}

// tgiosManualRow reports whether a pin's section of CROSSCHECK.md has the row "| fact | <key> | MANUAL, read by hand
// at <source> |" for a hand-read fact citing source (Task 1 review, carried to Task 6: a Q15 unit is read by hand at
// the very line facts.tsv cites).
func tgiosManualRow(section, key, source string) bool {
	return strings.Contains("\n"+section, "\n| fact | "+key+" | MANUAL, read by hand at "+source+" |")
}

// tgiosGoConsts reads the string, int and bool constants of a Go file by name, as their literal text unquoted.
func tgiosGoConsts(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			for i, n := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				switch v := vs.Values[i].(type) {
				case *ast.BasicLit:
					if u, err := strconv.Unquote(v.Value); err == nil {
						out[n.Name] = u
					} else {
						out[n.Name] = v.Value
					}
				case *ast.Ident:
					out[n.Name] = v.Name
				}
			}
		}
	}
	return out
}

// tgiosGoName is the facts.go constant of a Q15 unit: unit.key_timestamp is unitKeyTimestamp.
func tgiosGoName(key string) string {
	parts := strings.Split(strings.TrimPrefix(key, "unit."), "_")
	for i, p := range parts {
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return "unit" + strings.Join(parts, "")
}

// tgiosCrossRow reports whether a pin's section of CROSSCHECK.md has a row "| <kind> | <row> | <verdict> |" whose
// verdict is verified or MANUAL, anchored at the start of its line.
func tgiosCrossRow(section, kind, row string) bool {
	re := regexp.MustCompile(`(?m)^\| ` + regexp.QuoteMeta(kind) + ` \| ` + regexp.QuoteMeta(row) +
		` \| (verified|MANUAL, read by hand at [A-Za-z0-9_/.+-]+\.swift:[0-9]+) \|`)
	return re.MatchString(section)
}

// TestTelegramIOSFactsCiteTheirSource pins the shape and the load-bearing values of the Telegram iOS facts (plan 4I6
// Task 1; design §8; rulings Q15, B1, B11, F4, F10).
func TestTelegramIOSFactsCiteTheirSource(t *testing.T) {
	dir := calendarSchemaDir(t, "telegram-ios")
	thSrc := calendarReadFile(t, filepath.Join(dir, "typehashes.tsv"))
	keysSrc := calendarReadFile(t, filepath.Join(dir, "keys.tsv"))
	factsSrc := calendarReadFile(t, filepath.Join(dir, "facts.tsv"))
	cross := calendarReadFile(t, filepath.Join(dir, "CROSSCHECK.md"))

	// No URL in any of the four files: sources are cited by repository, commit, path and SHA-256 (design header).
	for name, src := range map[string]string{
		"typehashes.tsv": thSrc, "keys.tsv": keysSrc, "facts.tsv": factsSrc,
		"CROSSCHECK.md": cross,
	} {
		if l := calendarURLLines(src); len(l) > 0 {
			t.Errorf("%s holds a URL: %q", name, l[0])
		}
	}

	// typehashes.tsv (design §8, P3)
	th := tgTSV(t, "typehashes.tsv", thSrc, tgiosTypehashesHeader)
	byClass := map[string][]string{}
	byHash := map[string][][]string{}
	declared := 0
	for _, r := range th {
		cls, hash, rend, status, source := r[0], r[1], r[2], r[3], r[5]
		if _, dup := byClass[cls]; dup {
			t.Errorf("typehashes.tsv: class %s is two rows", cls)
		}
		byClass[cls] = r
		byHash[hash] = append(byHash[hash], r)
		if !tgiosHashRE.MatchString(hash) {
			t.Errorf("typehashes.tsv %s: hash %q is not 0x + 8 lowercase hex", cls, hash)
		}
		if !slices.Contains(tgiosRenderings, rend) {
			t.Errorf("typehashes.tsv %s: rendering %q", cls, rend)
		}
		if !slices.Contains(tgiosStatuses, status) {
			t.Errorf("typehashes.tsv %s: status %q", cls, status)
		}
		if !tgiosSourceOK(source) {
			t.Errorf("typehashes.tsv %s: source %q is not <path>.swift:<line>@<pin> of the six pins", cls, source)
		}
		if status == "declared" {
			declared++
		}
	}
	if declared < 165 {
		t.Errorf("typehashes.tsv: %d declared rows, want at least 165 (design §4.6)", declared)
	}
	for cls, hash := range tgiosRequiredHashes {
		if r, ok := byClass[cls]; !ok || r[1] != hash {
			t.Errorf("typehashes.tsv: %s is %v, want hash %s (design §4.6)", cls, r, hash)
		}
	}
	for _, cls := range tgiosSealed {
		if r, ok := byClass[cls]; !ok || r[3] != "sealed" {
			t.Errorf("typehashes.tsv: sealed class %s is %v, want status sealed (design §12)", cls, r)
		}
	}
	for cls := range tgiosSpecKeys {
		if r, ok := byClass[cls]; !ok || r[3] != "declared" {
			t.Errorf("typehashes.tsv: §4.8 class %s is %v, want status declared", cls, r)
		}
	}
	for hash, rs := range byHash {
		if len(rs) < 2 {
			continue
		}
		for _, r := range rs {
			if r[3] != "ambiguous" {
				t.Errorf("typehashes.tsv: hash %s is shared and %s is %s, not ambiguous", hash, r[0], r[3])
			}
		}
	}

	// facts.tsv (P3; rulings Q15, B1, B11, F4, F10)
	facts := tgTSV(t, "facts.tsv", factsSrc, tgiosFactsHeader)
	fact := map[string]map[string]string{} // key -> pin -> value
	factSource := map[string]string{}      // key at the pin -> source
	for _, r := range facts {
		key, val, pin, source := r[0], r[1], r[2], r[3]
		if _, ok := tgiosPins[pin]; !ok {
			t.Errorf("facts.tsv %s: pin %q is none of the six", key, pin)
		}
		if !tgiosFactSourceRE.MatchString(source) {
			t.Errorf("facts.tsv %s@%s: source %q is not <path>.swift:<line>", key, pin, source)
		}
		if fact[key] == nil {
			fact[key] = map[string]string{}
		}
		if _, dup := fact[key][pin]; dup {
			t.Errorf("facts.tsv: %s@%s is two rows", key, pin)
		}
		fact[key][pin] = val
		if pin == "24638bc" {
			factSource[key] = source
		}
	}
	atPin := func(key string) string {
		v, ok := fact[key]["24638bc"]
		if !ok {
			t.Errorf("facts.tsv: no %s at the pin", key)
		}
		return v
	}
	for _, tbl := range []string{"t0", "t2", "t7", "t16"} {
		key := "table.compact." + tbl
		if len(fact[key]) != 6 {
			t.Errorf("facts.tsv: %s at %d pins, want 6 (ruling B1)", key, len(fact[key]))
		}
		values := map[string]bool{}
		for pin, v := range fact[key] {
			values[v] = true
			if v != "rowid" && v != "without-rowid" {
				t.Errorf("facts.tsv: %s@%s is %q", key, pin, v)
			}
			// Ruling F10: t0, t2 and t7 are read by a rowid Get; t16 WITHOUT ROWID is expected.
			if tbl != "t16" && v != "rowid" {
				t.Errorf("facts.tsv: %s@%s is %q, want rowid (rulings B1, F10)", key, pin, v)
			}
		}
		if len(values) != 1 {
			t.Errorf("facts.tsv: %s differs across the pins: %v (ruling F10)", key, fact[key])
		}
	}
	for _, key := range []string{
		"ddl.binary", "ddl.binary.compact", "ddl.int64", "ddl.fts", "community.keys",
		"action.raw.phone_call", "action.raw.fixture_other",
	} {
		atPin(key)
	}
	if v := atPin("action.raw.phone_call"); v != "14" {
		t.Errorf("facts.tsv: action.raw.phone_call is %q, want 14", v)
	}
	if v := atPin("action.raw.fixture_other"); v == "14" || v == "" {
		t.Errorf("facts.tsv: action.raw.fixture_other is %q, want another pinned _rawValue", v)
	}
	if v := atPin("ddl.binary.compact"); !strings.HasSuffix(v, " WITHOUT ROWID") {
		t.Errorf("facts.tsv: ddl.binary.compact is %q", v)
	}
	for _, key := range []string{"postbox.version", "entry.layout"} {
		if len(fact[key]) != 6 {
			t.Errorf("facts.tsv: %s at %d pins, want 6", key, len(fact[key]))
		}
	}
	for pin, v := range fact["postbox.version"] {
		if v != "25" {
			t.Errorf("facts.tsv: postbox.version@%s is %q, want 25 (design Q2)", pin, v)
		}
	}
	// Ruling F4: a unit is seconds or unestablished, never asserted to be seconds; a Q15 unit cites its consumer line.
	for _, key := range append(slices.Clone(tgiosQ15Units), tgiosRawUnits...) {
		if v := atPin(key); v != "seconds" && v != "unestablished" {
			t.Errorf("facts.tsv: %s is %q, want seconds or unestablished (ruling F4)", key, v)
		}
	}
	// Ruling F4 (Task 6): each Q15 unit equals its facts.go constant, which the parser follows.
	consts := tgiosGoConsts(t, filepath.Join("..", "parsers", "iostelegram", "facts.go"))
	for _, key := range tgiosQ15Units {
		if got, ok := consts[tgiosGoName(key)]; !ok || got != atPin(key) {
			t.Errorf("facts.go %s = %q (present %v), facts.tsv %s = %q (ruling F4)", tgiosGoName(key), got, ok, key, atPin(key))
		}
	}
	for key := range fact {
		if strings.HasPrefix(key, "unit.") && !slices.Contains(tgiosQ15Units, key) && !slices.Contains(tgiosRawUnits, key) {
			if v := fact[key]["24638bc"]; v != "seconds" && v != "unestablished" {
				t.Errorf("facts.tsv: %s is %q", key, v)
			}
		}
	}
	for _, cls := range tgiosSealed {
		n := 0
		for key, pins := range fact {
			if rest, ok := strings.CutPrefix(key, "sealed."+cls+"."); ok && regexp.MustCompile(`^[0-9]+$`).MatchString(rest) {
				n++
				if !slices.Contains(tgiosSiteForms, pins["24638bc"]) {
					t.Errorf("facts.tsv: %s is %q, outside the site forms (ruling B11)", key, pins["24638bc"])
				}
			}
		}
		if n == 0 {
			t.Errorf("facts.tsv: sealed class %s has no sealed.* site row (ruling B11)", cls)
		}
	}
	for bit, label := range map[string]string{"0": "verified", "1": "support", "2": "scam", "3": "fake", "4": "premium"} {
		if v := atPin("user.flag." + bit); v != label {
			t.Errorf("facts.tsv: user.flag.%s is %q, want %s", bit, v, label)
		}
	}
	for n, label := range map[string]string{"0": "missed", "1": "disconnect", "2": "hangup", "3": "busy"} {
		if v := atPin("call.reason." + n); v != label {
			t.Errorf("facts.tsv: call.reason.%s is %q, want %s", n, v, label)
		}
	}
	for _, n := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"} {
		atPin("namespace.message." + n)
	}
	for _, n := range []string{"0", "1", "2", "3", "7"} {
		atPin("namespace.peer." + n)
	}

	// keys.tsv (design §4.8, P3)
	want := map[[2]string]bool{}
	for cls, keys := range tgiosSpecKeys {
		for _, k := range keys {
			want[[2]string{cls, k}] = true
		}
	}
	for k := range strings.SplitSeq(atPin("community.keys"), ",") {
		want[[2]string{"TelegramCommunity", k}] = true
	}
	keys := tgTSV(t, "keys.tsv", keysSrc, tgiosKeysHeader)
	have := map[[2]string]bool{}
	for _, r := range keys {
		id := [2]string{r[0], r[1]}
		if have[id] {
			t.Errorf("keys.tsv: %v is two rows", id)
		}
		have[id] = true
		if !slices.Contains(tgiosTypes, r[2]) {
			t.Errorf("keys.tsv %v: type %q is none of the 14 names", id, r[2])
		}
		if !tgiosSourceOK(r[3]) || !strings.HasSuffix(r[3], "@24638bc") {
			t.Errorf("keys.tsv %v: source %q is not <path>.swift:<line>@24638bc", id, r[3])
		}
		for i, tag := range tgiosTags {
			if !tgiosCellRE.MatchString(r[4+i]) {
				t.Errorf("keys.tsv %v: %s cell %q is not <path>:<line>, absent or differs", id, tag, r[4+i])
			}
		}
	}
	for id := range want {
		if !have[id] {
			t.Errorf("keys.tsv: no row for %v (design §4.8)", id)
		}
	}

	// CROSSCHECK.md: per pin, its commit, the fetched files with SHA-256 and a verdict for every row of the pin.
	if strings.Contains(cross, "MISMATCH") {
		t.Errorf("CROSSCHECK.md reports a MISMATCH")
	}
	sections := map[string]string{}
	parts := regexp.MustCompile(`(?m)^## Pin `).Split(cross, -1)
	for _, p := range parts[1:] {
		name, body, _ := strings.Cut(p, "\n")
		sections[strings.TrimSpace(name)] = body
	}
	// Ruling Q15: each Q15 unit is read by hand at its cited consumer line, at the pin.
	for _, key := range tgiosQ15Units {
		if !tgiosManualRow(sections["24638bc"], key, factSource[key]) {
			t.Errorf("CROSSCHECK.md 24638bc: no row \"MANUAL, read by hand at %s\" for %s (ruling Q15)", factSource[key], key)
		}
	}
	for pin, commit := range tgiosPins {
		sec, ok := sections[pin]
		if !ok {
			t.Errorf("CROSSCHECK.md: no section for %s", pin)
			continue
		}
		if !strings.Contains(sec, commit) {
			t.Errorf("CROSSCHECK.md %s: the commit %s is not named", pin, commit)
		}
		if !tgiosSHARowRE.MatchString(sec) {
			t.Errorf("CROSSCHECK.md %s: no fetched file with its SHA-256", pin)
		}
		for _, r := range keys {
			if !tgiosCrossRow(sec, "key", r[0]+" "+r[1]) {
				t.Errorf("CROSSCHECK.md %s: no verdict for key %s %s", pin, r[0], r[1])
			}
		}
		for _, r := range facts {
			if r[2] == pin && !tgiosCrossRow(sec, "fact", r[0]) {
				t.Errorf("CROSSCHECK.md %s: no verdict for fact %s", pin, r[0])
			}
		}
		for _, r := range th {
			if slices.Contains(strings.Split(r[4], ","), pin) && !tgiosCrossRow(sec, "member", r[0]) {
				t.Errorf("CROSSCHECK.md %s: no membership row for %s", pin, r[0])
			}
		}
	}
}
