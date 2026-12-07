package archtest

import (
	"fmt"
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
	tgiosSitesHeader      = "container\tkey\telement\tsource\trelease-5.11\trelease-7.3.1\trelease-9.4.1\trelease-11.5\trelease-12.6\tform"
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

// tgiosStageBKeys are the (class, key) pairs of plan 4I6b design §4.8 and §4.9 (Task 2): every key Stage B reads,
// never th (ruling A3) and never a key of the design's "Never read" list.
var tgiosStageBKeys = map[string][]string{
	"MessageTextEntity": {
		"start", "end", "_rawValue", "language", "url", "peerId", "cl", "s", "f", "format", "date", "type",
	},
	"MessageReaction":                                  {"v", "star", "cfid", "c", "cord", "s"},
	"ReactionsMessageAttribute":                        {"vl", "tg", "r", "rp", "tp"},
	"ReactionsMessageAttribute.RecentPeer":             {"v", "star", "cfid", "l", "u", "my", "p", "ts"},
	"ReactionsMessageAttribute.TopPeer":                {"p", "c", "t", "m", "anon"},
	"PendingReactionsMessageAttribute":                 {"reac"},
	"PendingReactionsMessageAttribute.PendingReaction": {"val", "sa"},
	"TextEntitiesMessageAttribute":                     {"entities"},
	"TelegramMediaImage":                               {"i", "r", "fl", "vid"},
	"TelegramMediaImageRepresentation":                 {"dx", "dy", "hv", "ip"},
	"TelegramMediaMap":                                 {"la", "lo", "hdg", "acc", "bt", "pnr", "ve", "adr"},
	"MapVenue":                                         {"ti", "ad", "pr", "id", "ty"},
	"MapGeoAddress":                                    {"gp_co", "gp_sta", "gp_ci", "gp_str"},
	"TelegramMediaContact":                             {"n.f", "n.l", "pn", "p", "vc"},
	"TelegramMediaDice":                                {"e", "v", "ta"},
	"TelegramMediaStory":                               {"pid", "sid", "mns"},
	"TelegramMediaWebpage": {
		"i", "ct", "pendingDate", "pendingUrl", "u", "d", "ty", "ws", "ti", "tx", "au", "du", "im", "fi", "stry", "attr",
	},
	"TelegramMediaPoll":             {"pb", "kn", "t", "te", "os", "rs", "ic", "dd"},
	"TelegramMediaPollKind":         {"_v", "m"},
	"TelegramMediaPollOption":       {"t", "et"},
	"TelegramMediaPollResults":      {"v", "t"},
	"TelegramMediaPollOptionVoters": {"c"},
}

// tgiosNeverRead are the (class, key) pairs plan 4I6b design §4.9 and plan 4I6c design §2 never read (key material,
// Bytes, resource bodies, opaque ids). Plan 4I6c ruling Q9 reads the poll's i (emitted as poll_id) and an option's i
// (compared as bytes, never emitted), so those two left this list in plan 4I6c Task 1.
var tgiosNeverRead = [][2]string{
	{"TelegramMediaImage", "itd"},
	{"TelegramMediaImageRepresentation", "th"},
	{"TelegramMediaImage", "rf"},
	{"TelegramMediaImage", "prf"},
	{"TelegramMediaImage", "em"},
	{"TelegramMediaImage", "vr"},
	{"TelegramMediaImageRepresentation", "r"},
	{"TelegramMediaPoll", "ca"},
	{"TelegramMediaPoll", "ph"},
	{"TelegramMediaPoll", "sub"},
	{"TelegramMediaPoll", "cnt"},
	{"TelegramMediaPoll", "rd"},
	{"TelegramMediaPoll", "sa"},
	{"TelegramMediaPoll", "hr"},
	{"TelegramMediaDice", "gos"},
	{"TelegramMediaDice", "goa"},
	{"TelegramMediaWebpage", "ipd"},
	{"TelegramMediaWebpage", "ip"},
}

// tgiosSites are the element sites of plan 4I6b design §4.7 (P3): container, key, element.
var tgiosSites = [][3]string{
	{"TextEntitiesMessageAttribute", "entities", "MessageTextEntity"},
	{"ReactionsMessageAttribute", "r", "MessageReaction"},
	{"ReactionsMessageAttribute", "rp", "ReactionsMessageAttribute.RecentPeer"},
	{"ReactionsMessageAttribute", "tp", "ReactionsMessageAttribute.TopPeer"},
	{"PendingReactionsMessageAttribute", "reac", "PendingReactionsMessageAttribute.PendingReaction"},
	{"TelegramMediaPoll", "te", "MessageTextEntity"},
	{"TelegramMediaPoll", "os", "TelegramMediaPollOption"},
	{"TelegramMediaWebpage", "attr", "TelegramMediaWebpageAttribute"},
}

// tgiosRootClasses are classes the app decodes as a root, a field object or a registry-typed element: never a site row.
var tgiosRootClasses = []string{
	"TelegramMediaImage", "TelegramMediaMap", "TelegramMediaContact", "TelegramMediaDice", "TelegramMediaStory",
	"TelegramMediaWebpage", "TelegramMediaPoll", "TextEntitiesMessageAttribute", "ReactionsMessageAttribute",
	"PendingReactionsMessageAttribute", "TelegramMediaImageRepresentation", "MapVenue",
}

// tgiosStageBTables are the tables of plan 4I6b design §4.1 whose id is pinned at six commits.
var tgiosStageBTables = []string{"t4", "t6", "t14", "ft41"}

// tgiosHandLaid are the rows a regular expression cannot read (design §7.1, B11 precedent): read by hand first in
// Task 2, again by the oracle task.
var tgiosHandLaid = []string{
	"layout.t6.key", "layout.t6.direct", "layout.t6.reference", "layout.t14.entry.kind0", "layout.t14.entry.kind1",
	"layout.t4.value", "lookup.typed",
}

// tgiosStageBUnits are the units of plan 4I6b ruling Q16: seconds with a consumer line, else unestablished.
var tgiosStageBUnits = []string{
	"unit.map_live_period", "unit.poll_deadline", "unit.webpage_duration", "unit.webpage_pending_date",
	"unit.reaction_time", "unit.entity_date",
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
	tgiosFactSourceRE = regexp.MustCompile(`^[A-Za-z0-9_/.+-]+\.(swift|c):[0-9]+(-[0-9]+)?$`) // .c: sqlite3.c (plan 4I6c)
	tgiosSHARowRE     = regexp.MustCompile(`(?m)^\| file \| [^|]+ \| [0-9a-f]{64} \|$`)
	tgiosRenderings   = []string{"top-level", "nested-unverified", "generic-unverified"}
	tgiosStatuses     = []string{"declared", "historical", "sealed", "ambiguous", "site"}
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
		` \| (verified|MANUAL, read by hand at [A-Za-z0-9_/.+-]+\.(swift|c):[0-9]+(-[0-9]+)?) \|`)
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
	sitesSrc := calendarReadFile(t, filepath.Join(dir, "sites.tsv"))

	// No URL in any of the five files: sources are cited by repository, commit, path and SHA-256 (design header).
	for name, src := range map[string]string{
		"typehashes.tsv": thSrc, "keys.tsv": keysSrc, "facts.tsv": factsSrc,
		"CROSSCHECK.md": cross, "sites.tsv": sitesSrc,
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
			t.Errorf("facts.tsv %s@%s: source %q is not <path>.swift:<line> or <path>.c:<line>", key, pin, source)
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

	sb := tgiosStageB{
		th: th, keys: keys, facts: facts, fact: fact, factSource: factSource,
		sites: tgTSV(t, "sites.tsv", sitesSrc, tgiosSitesHeader), sections: sections, preamble: parts[0],
	}
	tgiosCheckStageB(t, sb)
	tgiosCheckStageC(t, sb)
	tgiosCheckStageD(t, sb)
}

// tgiosStageB holds the parsed facts files for the plan 4I6b Task 2 checks.
type tgiosStageB struct {
	th, keys, facts, sites [][]string
	fact                   map[string]map[string]string // key -> pin -> value
	factSource             map[string]string            // key at the pin -> source
	sections               map[string]string            // pin -> its CROSSCHECK.md section
	preamble               string                       // CROSSCHECK.md before the first pin section
}

// tgiosCheckStageB pins the Stage B facts of plan 4I6b Task 2 (design §4, §6.3, §7.1; P3; rulings A1, A3, A5, F1,
// F8, F22, Q11, Q15, Q16, Q18): table ids, compaction and key types at six commits, the hand-laid layouts, the
// secure-delete flag of every remove site, read state, the typed lookup and its Nil rule, the keys written twice, the
// units, the labels, the element sites and their site-status type rows, and the first hand read.
func tgiosCheckStageB(t *testing.T, s tgiosStageB) {
	t.Helper()
	const pin = "24638bc"
	atPin := func(key string) string {
		v, ok := s.fact[key][pin]
		if !ok {
			t.Errorf("facts.tsv: no %s at the pin", key)
		}
		return v
	}
	six := func(key string) {
		if len(s.fact[key]) != 6 {
			t.Errorf("facts.tsv: %s at %d pins, want 6", key, len(s.fact[key]))
		}
	}

	// §4.1, ruling F8: ids, compaction and key types at all six commits.
	wantID := map[string]string{"t4": "4", "t6": "6", "t14": "14", "ft41": "41"}
	for _, tbl := range tgiosStageBTables {
		six("table.id." + tbl)
		for p, v := range s.fact["table.id."+tbl] {
			if v != wantID[tbl] {
				t.Errorf("facts.tsv: table.id.%s@%s is %q, want %s", tbl, p, v, wantID[tbl])
			}
		}
	}
	for tbl, want := range map[string][2]string{
		"t4": {"without-rowid", "binary"}, "t6": {"rowid", "binary"}, "t14": {"rowid", "int64"},
	} {
		six("table.compact." + tbl)
		six("table.keytype." + tbl)
		for p, v := range s.fact["table.compact."+tbl] {
			if v != want[0] {
				t.Errorf("facts.tsv: table.compact.%s@%s is %q, want %s (design §4.2, §4.3, §4.5)", tbl, p, v, want[0])
			}
		}
		for p, v := range s.fact["table.keytype."+tbl] {
			if v != want[1] {
				t.Errorf("facts.tsv: table.keytype.%s@%s is %q, want %s (ruling F8)", tbl, p, v, want[1])
			}
		}
	}

	// §4.2, §4.3, §4.5, ruling A5: layouts at the pin; kind 1 of t14 is 53 bytes.
	for _, key := range append(slices.Clone(tgiosHandLaid), "layout.t4.key", "layout.media_id", "order.message_index",
		"lookup.nil", "secure.pragma", "read.predicate.id", "read.predicate.index", "read.no_state",
		"poll.public", "webpage.content.0", "webpage.content.1", "entity.offset_unit") {
		atPin(key)
	}
	if v := atPin("layout.t14.entry.kind1"); !strings.HasSuffix(v, ";53") {
		t.Errorf("facts.tsv: layout.t14.entry.kind1 is %q, want 53 bytes (ruling A5)", v)
	}
	if v := atPin("layout.t14.entry.kind0"); !strings.HasSuffix(v, ";25") {
		t.Errorf("facts.tsv: layout.t14.entry.kind0 is %q, want 25 bytes", v)
	}
	if v := atPin("layout.media_id"); v != "namespace:int32le,id:int64le" {
		t.Errorf("facts.tsv: layout.media_id is %q", v)
	}
	if v := atPin("order.message_index"); v != "timestamp,namespace,id,peer" {
		t.Errorf("facts.tsv: order.message_index is %q", v)
	}
	if v := atPin("read.no_state"); v != "unread" {
		t.Errorf("facts.tsv: read.no_state is %q, want unread", v)
	}
	if v := atPin("lookup.typed"); v != "key-and-type" {
		t.Errorf("facts.tsv: lookup.typed is %q, want key-and-type", v)
	}
	// The re-pin of limitation item 11: a same-key Nil ends the typed lookup as absent.
	if v := atPin("lookup.nil"); v != "absent" {
		t.Errorf("facts.tsv: lookup.nil is %q, want absent", v)
	}
	if src := s.factSource["lookup.nil"]; !strings.HasPrefix(src, "submodules/Postbox/Sources/Coding.swift:979") {
		t.Errorf("facts.tsv: lookup.nil cites %q, want Coding.swift:979", src)
	}

	// §4.4: the secure flag of every remove site of t4, t6, t7, t14 and the text index, at six commits.
	for _, tbl := range []string{"t4", "t6", "t7", "t14", "ft41"} {
		for _, p := range slices.Concat([]string{pin}, tgiosTags) {
			n := 0
			for key, pins := range s.fact {
				if rest, ok := strings.CutPrefix(key, "secure."+tbl+"."); ok && regexp.MustCompile(`^[0-9]+$`).MatchString(rest) {
					if v, ok := pins[p]; ok {
						n++
						if v != "true" && v != "false" && v != "inherited" {
							t.Errorf("facts.tsv: %s@%s is %q", key, p, v)
						}
						if tbl == "t7" && p == pin && v != "true" {
							t.Errorf("facts.tsv: %s at the pin is %q, want true (design §4.4)", key, v)
						}
						if (tbl == "t4" || tbl == "t6" || tbl == "t14") && v != "false" {
							t.Errorf("facts.tsv: %s@%s is %q, want false (design §4.4)", key, p, v)
						}
					}
				}
			}
			if n == 0 {
				t.Errorf("facts.tsv: no secure.%s.* row at %s", tbl, p)
			}
		}
	}

	// §4.4, per commit: the remove-site count of each table (the same at all six commits) and the flags the design
	// names: t7 true at the pin, release-9.4.1 and release-12.6; at release-5.11 the remove true and the re-index
	// false; the text index true at the pin and inherited at release-5.11, whose fullTextRemove sets no pragma.
	sites := map[string]int{"t4": 2, "t6": 4, "t7": 2, "t14": 1, "ft41": 1}
	for _, p := range slices.Concat([]string{pin}, tgiosTags) {
		for tbl, want := range sites {
			n := 0
			for i := 1; ; i++ {
				if _, ok := s.fact[fmt.Sprintf("secure.%s.%d", tbl, i)][p]; !ok {
					break
				}
				n++
			}
			if n != want {
				t.Errorf("facts.tsv: %d secure.%s.* rows at %s, want %d (design §4.4)", n, tbl, p, want)
			}
		}
	}
	for _, c := range []struct{ key, pin, want string }{
		{"secure.t7.1", pin, "true"},
		{"secure.t7.2", pin, "true"},
		{"secure.t7.1", "release-9.4.1", "true"},
		{"secure.t7.2", "release-9.4.1", "true"},
		{"secure.t7.1", "release-12.6", "true"},
		{"secure.t7.2", "release-12.6", "true"},
		{"secure.t7.1", "release-5.11", "true"},
		{"secure.t7.2", "release-5.11", "false"},
		{"secure.ft41.1", pin, "true"},
		{"secure.ft41.1", "release-5.11", "inherited"},
	} {
		if v := s.fact[c.key][c.pin]; v != c.want {
			t.Errorf("facts.tsv: %s@%s is %q, want %s (design §4.4)", c.key, c.pin, v, c.want)
		}
	}

	// Ruling Q16 and Q11: units and the offset unit.
	for _, key := range tgiosStageBUnits {
		if v := atPin(key); v != "seconds" && v != "unestablished" {
			t.Errorf("facts.tsv: %s is %q, want seconds or unestablished (ruling Q16)", key, v)
		}
	}
	if v := atPin("entity.offset_unit"); v != "utf16" && v != "unestablished" {
		t.Errorf("facts.tsv: entity.offset_unit is %q, want utf16 or unestablished (ruling Q11)", v)
	}

	// §4.8 labels.
	entityTypes := 0
	for key := range s.fact {
		if strings.HasPrefix(key, "entity.type.") {
			entityTypes++
		}
	}
	if entityTypes != 21 {
		t.Errorf("facts.tsv: %d entity.type.* rows, want 21 (design §4.8)", entityTypes)
	}
	for n, label := range map[string]string{"1": "mention", "10": "text-url", "19": "formatted-date", "2147483647": "custom"} {
		if v := atPin("entity.type." + n); v != label {
			t.Errorf("facts.tsv: entity.type.%s is %q, want %s", n, v, label)
		}
	}
	for n, label := range map[string]string{"0": "poll", "1": "quiz"} {
		if v := atPin("poll.kind." + n); v != label {
			t.Errorf("facts.tsv: poll.kind.%s is %q, want %s", n, v, label)
		}
	}
	if v := atPin("image.flag.0"); v == "" {
		t.Errorf("facts.tsv: image.flag.0 is empty")
	}

	// keys.tsv: every Stage B key; never th or a key of the "Never read" list (ruling A3, design §4.9).
	have := map[[2]string]bool{}
	for _, r := range s.keys {
		have[[2]string{r[0], r[1]}] = true
	}
	for cls, keys := range tgiosStageBKeys {
		for _, k := range keys {
			if !have[[2]string{cls, k}] {
				t.Errorf("keys.tsv: no row for %s %s (design §4.8, §4.9)", cls, k)
			}
		}
	}
	for _, id := range tgiosNeverRead {
		if have[id] {
			t.Errorf("keys.tsv: %v is a row; the design never reads it", id)
		}
	}

	// Ruling A3: every (class, key) a pinned writer writes twice is a dupkey row and never a keys.tsv row.
	dup := 0
	for key, pins := range s.fact {
		rest, ok := strings.CutPrefix(key, "dupkey.")
		if !ok {
			continue
		}
		dup++
		i := strings.LastIndex(rest, ".")
		if i < 0 {
			t.Errorf("facts.tsv: %s is not dupkey.<class>.<key>", key)
			continue
		}
		if have[[2]string{rest[:i], rest[i+1:]}] {
			t.Errorf("keys.tsv: %s %s is a row, but facts.tsv %s says a writer writes it twice (ruling A3)", rest[:i], rest[i+1:], key)
		}
		if !strings.Contains(pins[pin], ",") {
			t.Errorf("facts.tsv: %s is %q, want the types in write order", key, pins[pin])
		}
	}
	if v := atPin("dupkey.TelegramMediaImageRepresentation.th"); v != "bytes|nil,int32" {
		t.Errorf("facts.tsv: dupkey.TelegramMediaImageRepresentation.th is %q, want bytes|nil,int32 (design §4.6)", v)
	}
	if dup == 0 {
		t.Error("facts.tsv: no dupkey.* row")
	}

	// sites.tsv (P3, design §6.3) and its typehashes.tsv rows of status site (ruling F22).
	byClass := map[string][]string{}
	for _, r := range s.th {
		byClass[r[0]] = r
	}
	siteRow := map[[2]string][]string{}
	for _, r := range s.sites {
		siteRow[[2]string{r[0], r[1]}] = r
		if !tgiosSourceOK(r[3]) || !strings.HasSuffix(r[3], "@"+pin) {
			t.Errorf("sites.tsv %s %s: source %q is not <path>.swift:<line>@%s", r[0], r[1], r[3], pin)
		}
		for i, tag := range tgiosTags {
			if !tgiosCellRE.MatchString(r[4+i]) {
				t.Errorf("sites.tsv %s %s: %s cell %q is not <path>:<line>, absent or differs", r[0], r[1], tag, r[4+i])
			}
		}
		if !have[[2]string{r[0], r[1]}] {
			t.Errorf("sites.tsv %s %s: the container key is no keys.tsv row", r[0], r[1])
		}
		e, ok := byClass[r[2]]
		switch {
		case !ok:
			t.Errorf("sites.tsv %s %s: element %s has no typehashes.tsv row", r[0], r[1], r[2])
		case e[3] == "site":
		case e[3] == "declared" && e[2] == "top-level":
			// a registry-declared element: the site still types it, the declared row gives its hash
		default:
			t.Errorf("sites.tsv %s %s: element %s is a %s row, want site (ruling F22)", r[0], r[1], r[2], e[3])
		}
		for p, sec := range s.sections {
			if !tgiosCrossRow(sec, "site", r[0]+" "+r[1]) {
				t.Errorf("CROSSCHECK.md %s: no verdict for site %s %s", p, r[0], r[1])
			}
			// membership: where the site exists, the key read there is a sites.tsv row
			cell := r[3]
			if i := slices.Index(tgiosTags, p); i >= 0 {
				cell = r[4+i]
			}
			if r[len(r)-1] == "array" && cell != "absent" && !tgiosCrossRow(sec, "site-member", r[0]+" "+r[1]) {
				t.Errorf("CROSSCHECK.md %s: no membership verdict for site %s %s", p, r[0], r[1])
			}
		}
	}
	for _, want := range tgiosSites {
		r, ok := siteRow[[2]string{want[0], want[1]}]
		if !ok || r[2] != want[2] {
			t.Errorf("sites.tsv: %s %s is %v, want element %s", want[0], want[1], r, want[2])
		}
	}
	elements := map[string]bool{}
	for _, r := range s.sites {
		elements[r[2]] = true
	}
	nSite := 0
	for _, r := range s.th {
		if r[3] != "site" {
			continue
		}
		nSite++
		if r[4] != "-" {
			t.Errorf("typehashes.tsv %s: a site row names tags %q, want -", r[0], r[4])
		}
		if !elements[r[0]] {
			t.Errorf("typehashes.tsv %s: a site row no sites.tsv row names", r[0])
		}
		if slices.Contains(tgiosRootClasses, r[0]) {
			t.Errorf("typehashes.tsv %s: a site row names a root class (design §6.3)", r[0])
		}
		want := "top-level"
		if strings.Contains(r[0], ".") {
			want = "nested-unverified"
		}
		if r[2] != want {
			t.Errorf("typehashes.tsv %s: site rendering %q, want %s", r[0], r[2], want)
		}
		if !tgiosCrossRow(s.sections[pin], "hash", r[0]) {
			t.Errorf("CROSSCHECK.md %s: no verdict for the site row %s", pin, r[0])
		}
	}
	for _, cls := range []string{
		"MessageTextEntity", "MessageReaction", "TelegramMediaPollOption", "ReactionsMessageAttribute.RecentPeer",
		"ReactionsMessageAttribute.TopPeer", "PendingReactionsMessageAttribute.PendingReaction",
	} {
		if r, ok := byClass[cls]; !ok || r[3] != "site" {
			t.Errorf("typehashes.tsv: %s is %v, want status site", cls, r)
		}
	}
	if nSite < 6 {
		t.Errorf("typehashes.tsv: %d site rows, want at least 6", nSite)
	}

	// CROSSCHECK.md: the first hand read names the hand-laid rows, each MANUAL at the pin.
	const handHead = "## First hand read (plan 4I6b Task 2)"
	_, hand, ok := strings.Cut(s.preamble, handHead)
	if !ok {
		t.Fatalf("CROSSCHECK.md: no section %q", handHead)
	}
	for _, key := range tgiosHandLaid {
		if !strings.Contains(hand, "`"+key+"`") {
			t.Errorf("CROSSCHECK.md: the first hand read does not name %s", key)
		}
		if !tgiosManualRow(s.sections[pin], key, s.factSource[key]) {
			t.Errorf("CROSSCHECK.md %s: no row \"MANUAL, read by hand at %s\" for %s", pin, s.factSource[key], key)
		}
	}

	// CROSSCHECK.md: the second hand read (plan 4I6b Task 5, design §7.1, ruling B3) re-reads the four hand-laid rows
	// (the t6 writer, the t14 writer, the t4 value, the typed lookup), one bullet each, every hand-laid key named in
	// one of them, each bullet's verdict agrees (a difference is a stop, never committed).
	const secondHead = "## Second hand read (plan 4I6b Task 5)"
	_, second, ok := strings.Cut(s.preamble, secondHead)
	if !ok {
		t.Fatalf("CROSSCHECK.md: no section %q", secondHead)
	}
	second, _, _ = strings.Cut(second, "\n## ")
	bullets := strings.Split(second, "\n- ")[1:]
	if len(bullets) != 4 {
		t.Errorf("CROSSCHECK.md: the second hand read has %d rows, want 4", len(bullets))
	}
	for _, b := range bullets {
		if !strings.Contains(b, "Verdict `agrees`.") {
			t.Errorf("CROSSCHECK.md: a second-read row does not agree: %.80q", b)
		}
	}
	for _, key := range tgiosHandLaid {
		n := 0
		for _, b := range bullets {
			if strings.Contains(b, "`"+key+"`") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("CROSSCHECK.md: the second hand read names %s in %d rows, want 1", key, n)
		}
	}
}

// tgiosStageCKeys are the (class, key) pairs plan 4I6c design §4.4, §4.6 and §6.6 add to keys.tsv (Task 1): every key
// the poll detail and the about lookup read, at six commits, beside the Stage B rows.
var tgiosStageCKeys = map[string][]string{
	"TelegramMediaPoll":             {"i", "pb", "kn", "t", "te", "os", "rs", "ic", "dt", "dd", "oa", "cr", "am"},
	"TelegramMediaPollKind":         {"_v", "m"},
	"TelegramMediaPollOption":       {"t", "et", "i", "md", "d", "ab"},
	"TelegramMediaPollResults":      {"v", "t", "rv", "sol", "solent", "solmd", "uns", "cvs"},
	"TelegramMediaPollOptionVoters": {"s", "i", "c", "cr", "orv"},
	"CachedUserData":                {"a"},
}

// tgiosStageCHandRead are the rows of the first hand read of plan 4I6c Task 1 (design §7.1; the oracle task reads them a
// second time).
var tgiosStageCHandRead = []string{"layout.t4.value", "layout.t4.flags", "lookup.closure"}

// tgiosCheckStageC pins the Stage C facts of plan 4I6c Task 1 (design §4.1-§4.7, §6.5, §7.1; P5; rulings Q7, Q9, Q18):
// the form column of sites.tsv with the poll's two field sites and the results' solution entities, the three t4 write
// paths and the t18 table at six commits, the poll units, the generator's photo key, the facts for 4I6d (FTS5 shadow
// tables, the text index's ids and namespace set, the account manager), the Stage C keys at six commits and the first
// hand read.
func tgiosCheckStageC(t *testing.T, s tgiosStageB) {
	t.Helper()
	const pin = "24638bc"
	atPin := func(key string) string {
		v, ok := s.fact[key][pin]
		if !ok {
			t.Errorf("facts.tsv: no %s at the pin", key)
		}
		return v
	}
	allSix := func(key, want string) {
		if len(s.fact[key]) != 6 {
			t.Errorf("facts.tsv: %s at %d pins, want 6", key, len(s.fact[key]))
		}
		for p, v := range s.fact[key] {
			if v != want {
				t.Errorf("facts.tsv: %s@%s is %q, want %s", key, p, v, want)
			}
		}
	}

	// sites.tsv: the form column (P5; design §4.5, §6.5).
	forms := map[[2]string]string{}
	elems := map[[2]string]string{}
	for _, r := range s.sites {
		form := r[len(r)-1]
		if form != "array" && form != "field" {
			t.Errorf("sites.tsv %s %s: form %q, want array or field", r[0], r[1], form)
		}
		forms[[2]string{r[0], r[1]}], elems[[2]string{r[0], r[1]}] = form, r[2]
	}
	for _, w := range [][4]string{
		{"TelegramMediaPoll", "kn", "TelegramMediaPollKind", "field"},
		{"TelegramMediaPoll", "rs", "TelegramMediaPollResults", "field"},
		{"TelegramMediaPollResults", "solent", "MessageTextEntity", "array"},
	} {
		id := [2]string{w[0], w[1]}
		if forms[id] != w[3] || elems[id] != w[2] {
			t.Errorf("sites.tsv: %s %s is element %q form %q, want %s %s", w[0], w[1], elems[id], forms[id], w[2], w[3])
		}
	}
	for _, w := range tgiosSites {
		if f := forms[[2]string{w[0], w[1]}]; f != "array" {
			t.Errorf("sites.tsv: %s %s form %q, want array", w[0], w[1], f)
		}
	}
	byClass := map[string][]string{}
	for _, r := range s.th {
		byClass[r[0]] = r
	}
	for _, cls := range []string{"TelegramMediaPollKind", "TelegramMediaPollResults"} {
		if r, ok := byClass[cls]; !ok || r[3] != "site" || r[2] != "top-level" {
			t.Errorf("typehashes.tsv: %s is %v, want a top-level site row", cls, r)
		}
	}

	// §4.1: the t4 write paths at six commits.
	allSix("t4.supersession", "id-change-unjoinable")
	allSix("t4.rekey.timestamp", "same-key")
	allSix("t4.rekey.reinsert", "same-key")
	if v := atPin("layout.t4.flags"); v != "bit0:entry-type(0=message),bit1:incoming" {
		t.Errorf("facts.tsv: layout.t4.flags is %q", v)
	}
	if v := atPin("layout.t4.value"); v != "flags:int8,timestamp:int32le,tail:bytes" {
		t.Errorf("facts.tsv: layout.t4.value is %q", v)
	}
	if src := s.factSource["layout.t4.value"]; src != "submodules/Postbox/Sources/MessageHistoryIndexTable.swift:20-27" {
		t.Errorf("facts.tsv: layout.t4.value cites %q, want the reader :20-27", src)
	}
	// §4.5: a field object read through a closure is typed by its site.
	if v := atPin("lookup.closure"); v != "site-typed" {
		t.Errorf("facts.tsv: lookup.closure is %q, want site-typed", v)
	}
	if src := s.factSource["lookup.closure"]; src != "submodules/Postbox/Sources/Coding.swift:1282-1298" {
		t.Errorf("facts.tsv: lookup.closure cites %q", src)
	}

	// §4.6: t18 at six commits; no remove site of t18 at any commit (stated in CROSSCHECK.md).
	allSix("table.id.t18", "18")
	allSix("table.keytype.t18", "int64")
	allSix("table.compact.t18", "rowid")
	for key := range s.fact {
		if strings.HasPrefix(key, "secure.t18.") {
			t.Errorf("facts.tsv: %s, but CROSSCHECK.md states t18 has no remove site", key)
		}
	}
	if v := atPin("cached_user.photo_key"); v == "" {
		t.Error("facts.tsv: cached_user.photo_key is empty")
	}

	// §4.4, §6.6: the poll units are seconds with a consumer line, else unestablished.
	for _, key := range []string{"unit.poll_deadline_timeout", "unit.poll_option_date"} {
		if v := atPin(key); v != "seconds" && v != "unestablished" {
			t.Errorf("facts.tsv: %s is %q, want seconds or unestablished", key, v)
		}
	}

	// §4.7: the facts for 4I6d, at the pin.
	for _, key := range []string{
		"ddl.fts5.data", "ddl.fts5.idx", "ddl.fts5.content", "ddl.fts5.docsize", "ddl.fts5.config",
		"fts.collectionid", "fts.itemid", "fts.tags", "fts.namespaces", "am.atomic_state.keys", "am.record.keys",
		"am.tables", "am.backup.keys",
	} {
		if v := atPin(key); v == "" {
			t.Errorf("facts.tsv: %s is empty", key)
		}
	}
	// plan 4I6c Task 2 (ruling T1b M4): secure.fts.remove states the mechanism (the pragma follows fullTextRemove's
	// secure argument); the text index's flag is its remove site's, secure.ft41.1 true
	for key, want := range map[string]string{
		"fts5.version": "4", "secure.fts.remove": "follows-argument", "secure.ft41.1": "true", "am.db.encryption": "none",
	} {
		if v := atPin(key); v != want {
			t.Errorf("facts.tsv: %s is %q, want %s", key, v, want)
		}
	}
	for _, key := range []string{"ddl.fts5.idx", "ddl.fts5.config"} {
		if v := atPin(key); !strings.HasSuffix(v, " WITHOUT ROWID") {
			t.Errorf("facts.tsv: %s is %q, want a WITHOUT ROWID table", key, v)
		}
	}

	// keys.tsv: every Stage C key; of CachedUserData only a (design §2).
	have := map[[2]string]bool{}
	for _, r := range s.keys {
		have[[2]string{r[0], r[1]}] = true
		if r[0] == "CachedUserData" && r[1] != "a" {
			t.Errorf("keys.tsv: CachedUserData %s is a row; the design reads only a", r[1])
		}
	}
	for cls, keys := range tgiosStageCKeys {
		for _, k := range keys {
			if !have[[2]string{cls, k}] {
				t.Errorf("keys.tsv: no row for %s %s (design §4.4, §4.6)", cls, k)
			}
		}
	}

	// CROSSCHECK.md: the first hand read of plan 4I6c names its rows, each MANUAL at the pin, and states t18's remove
	// sites and Q18's outcome.
	const handHead = "## First hand read (plan 4I6c Task 1)"
	_, hand, ok := strings.Cut(s.preamble, handHead)
	if !ok {
		t.Fatalf("CROSSCHECK.md: no section %q", handHead)
	}
	hand, _, _ = strings.Cut(hand, "\n## ")
	for _, key := range append(slices.Clone(tgiosStageCHandRead), "secure.t18", "fts.namespaces") {
		if !strings.Contains(hand, "`"+key+"`") {
			t.Errorf("CROSSCHECK.md: the plan 4I6c first hand read does not name %s", key)
		}
	}
	for _, key := range tgiosStageCHandRead {
		if !tgiosManualRow(s.sections[pin], key, s.factSource[key]) {
			t.Errorf("CROSSCHECK.md %s: no row \"MANUAL, read by hand at %s\" for %s", pin, s.factSource[key], key)
		}
	}
}

// tgiosStageDValues are the Stage D facts of plan 4I6d Task 1 (design §4.1-§4.3, §7.1; rulings Q8, Q14, BC4): the
// FTS5 format at the pin's sqlite3.c and the app's use of ft41, each with the value the plan fixes; an empty value is
// a hand-read layout or rule whose value is checked for presence only.
var tgiosStageDValues = map[string]string{
	"fts5.rowid.averages":        "1",
	"fts5.rowid.structure":       "10",
	"fts5.rowid.leaf":            "segid<<37|dlidx<<36|height<<31|pgno",
	"fts5.rowid.tombstone":       "segid+65536",
	"fts5.structure.max_segment": "2000",
	"fts5.structure.v2":          "FF000001",
	"fts5.term.prefix":           "0",
	"fts5.term.max":              "32768",
	"fts5.dlidx.min":             "4",
	"fts5.default.pgsz":          "4050",
	"fts5.default.automerge":     "4",
	"fts5.default.usermerge":     "4",
	"fts5.default.crisismerge":   "16",
	"fts5.default.hashsize":      "1048576",
	"fts5.default.deletemerge":   "10",
	"fts5.version":               "4",
	"fts5.version.securedelete":  "5",
	"fts.tokenizer":              "unicode61",
	"fts.config_commands":        "none",
	"ddl.fts.stored":             "CREATE VIRTUAL TABLE ft<id> USING fts5(collectionId, itemId, contents, tags)",
	"ddl.fts5.content.stored":    "CREATE TABLE 'ft<id>_content'(id INTEGER PRIMARY KEY, c0, c1, c2, c3)",
	"ddl.fts5.config.stored":     "CREATE TABLE 'ft<id>_config'(k PRIMARY KEY, v) WITHOUT ROWID",
	"ddl.fts5.data.stored":       "CREATE TABLE 'ft<id>_data'(id INTEGER PRIMARY KEY, block BLOB)",
	"fts.write.insert":           "INSERT INTO ft<id> (collectionId, itemId, contents, tags) VALUES(?, ?, ?, ?)",
	"fts.write.remove":           "DELETE FROM ft<id> WHERE itemId=?",
	"fts5.structure.layout":      "",
	"fts5.leaf.header":           "",
	"fts5.leaf.footer":           "",
	"fts5.term.layout":           "",
	"fts5.doclist.layout":        "",
	"fts5.doclist.continuation":  "",
	"fts5.poslist.layout":        "",
	"fts5.poslist.delete_flag":   "",
	"fts5.poslist.split":         "",
	"fts5.idx.interior":          "",
	"fts5.varint":                "",
	"fts5.newest_wins":           "",
	"fts5.annihilation":          "",
	"fts5.segment.empty":         "",
	"fts5.segment.age":           "",
	"fts5.source_id":             "",
	"fts.remove.paths":           "",
}

var tgiosFTS5SourceIDRE = regexp.MustCompile(`^fts5: \d{4}-\d{2}-\d{2} `)

// tgiosCheckStageD pins the Stage D facts of plan 4I6d Task 1 (design §4.1-§4.3, §7.1, §14 D1; rulings Q8, Q14, BC4;
// preflight F20): every row at the pin only, citing one line range of the pin's sqlite3.c or of a Postbox source, read
// by hand there; the fts5.version note corrected (version 5 is written by a removal under secure-delete, not by setting
// the option); the stored forms of ft41 and its shadow tables as the engine writes them (no IF NOT EXISTS, the shadow
// name quoted); the pin's fts5_source_id; and the first hand read of the format comment and the merge loop.
func tgiosCheckStageD(t *testing.T, s tgiosStageB) {
	t.Helper()
	const pin = "24638bc"
	note := map[string]string{}
	for _, r := range s.facts {
		if r[2] == pin {
			note[r[0]] = r[4]
		}
	}
	for key, want := range tgiosStageDValues {
		v, ok := s.fact[key][pin]
		switch {
		case !ok:
			t.Errorf("facts.tsv: no %s at the pin (plan 4I6d Task 1)", key)
			continue
		case len(s.fact[key]) != 1:
			t.Errorf("facts.tsv: %s at %d commits, want the pin only", key, len(s.fact[key]))
		case want != "" && v != want:
			t.Errorf("facts.tsv: %s is %q, want %q", key, v, want)
		case v == "":
			t.Errorf("facts.tsv: %s is empty", key)
		}
		src := s.factSource[key]
		if !strings.HasPrefix(src, "submodules/sqlcipher/Sources/sqlite3.c:") && !strings.HasPrefix(src, "submodules/Postbox/Sources/") {
			t.Errorf("facts.tsv: %s cites %q, not the pin's sqlite3.c or a Postbox source (preflight F20)", key, src)
		}
		if !tgiosManualRow(s.sections[pin], key, src) {
			t.Errorf("CROSSCHECK.md %s: no row \"MANUAL, read by hand at %s\" for %s", pin, src, key)
		}
	}
	// Design §14 D1, ruling Q14: version 5 follows a removal with secure-delete set; setting the option leaves 4.
	if n := note["fts5.version"]; !strings.Contains(n, "a removal") || strings.Contains(n, "ever set") {
		t.Errorf("facts.tsv: the fts5.version note %q does not state that a removal writes 5 (design D1)", n)
	}
	// Ruling BC4: the stored forms, as the engine writes them into sqlite_master.
	if v := s.fact["ddl.fts.stored"][pin]; strings.Contains(v, "IF NOT EXISTS") {
		t.Errorf("facts.tsv: ddl.fts.stored %q keeps IF NOT EXISTS", v)
	}
	for _, shadow := range []string{"content", "config", "data"} {
		v := s.fact["ddl.fts5."+shadow+".stored"][pin]
		if !strings.HasPrefix(v, "CREATE TABLE 'ft<id>_"+shadow+"'(") {
			t.Errorf("facts.tsv: ddl.fts5.%s.stored %q does not quote the shadow name", shadow, v)
		}
	}
	if v := s.fact["fts5.source_id"][pin]; !tgiosFTS5SourceIDRE.MatchString(v) {
		t.Errorf("facts.tsv: fts5.source_id %q is not an fts5_source_id string", v)
	}

	// CROSSCHECK.md: the first hand read of plan 4I6d (design §7.1; the oracle task reads it a second time).
	const handHead = "## First hand read (plan 4I6d Task 1)"
	_, hand, ok := strings.Cut(s.preamble, handHead)
	if !ok {
		t.Fatalf("CROSSCHECK.md: no section %q", handHead)
	}
	hand, _, _ = strings.Cut(hand, "\n## ")
	for _, want := range []string{"257000-257234", "261698-261810", "fts5MultiIterNew"} {
		if !strings.Contains(hand, want) {
			t.Errorf("CROSSCHECK.md: the plan 4I6d first hand read does not name %s", want)
		}
	}
}
