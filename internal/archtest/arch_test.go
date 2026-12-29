// Package archtest enforces the package dependency rule from the spec §4.
package archtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

const module = "github.com/rbenzing/minutiae/"

// allowed lists, per package (relative to module root), the Minutiae packages
// it may import from non-test files. A package missing here may import nothing
// from Minutiae — add it deliberately.
var allowed = map[string][]string{
	"cmd/minutiae":                         {"internal/cli"},
	"internal/version":                     {},
	"internal/thirdparty":                  {},
	"internal/safetext":                    {},
	"internal/browserpdf":                  {"internal/childproc", "internal/safetext"},
	"internal/childproc":                   {},
	"internal/llm":                         {"internal/childproc", "internal/safetext"},
	"internal/llm/llmtest":                 {},
	"internal/ask":                         {"internal/comms", "internal/evidence", "internal/llm", "internal/records", "internal/recordtypes/call", "internal/recordtypes/contact", "internal/recordtypes/message", "internal/safetext"},
	"internal/image":                       {"internal/image/ewf"},
	"internal/image/ewf":                   {},
	"internal/image/ewf/ewftest":           {},
	"internal/volume":                      {},
	"internal/volume/volumetest":           {"internal/volume"},
	"internal/filesys":                     {},
	"internal/filesys/fstest":              {"internal/filesys"},
	"internal/filesys/detect":              {"internal/filesys", "internal/filesys/apfs", "internal/filesys/ext4", "internal/filesys/f2fs", "internal/filesys/exfat", "internal/filesys/hfsplus", "internal/filesys/fat"},
	"internal/filesys/decmpfs":             {"internal/filesys"},
	"internal/filesys/apfs":                {"internal/filesys"},
	"internal/filesys/apfs/apfstest":       {"internal/filesys", "internal/filesys/apfs"},
	"internal/filesys/ext4":                {"internal/filesys", "internal/filesys/utf8fold"},
	"internal/filesys/ext4/ext4test":       {"internal/filesys", "internal/filesys/ext4"},
	"internal/filesys/f2fs":                {"internal/filesys", "internal/filesys/utf8fold"},
	"internal/filesys/f2fs/f2fstest":       {"internal/filesys", "internal/filesys/f2fs"},
	"internal/filesys/fat":                 {"internal/filesys"},
	"internal/filesys/fat/fattest":         {"internal/filesys", "internal/filesys/fat"},
	"internal/filesys/exfat":               {"internal/filesys"},
	"internal/filesys/exfat/exfattest":     {"internal/filesys", "internal/filesys/exfat"},
	"internal/filesys/hfsplus":             {"internal/filesys", "internal/filesys/decmpfs"},
	"internal/filesys/hfsplus/hfsplustest": {"internal/filesys", "internal/filesys/hfsplus"},
	"internal/filesys/utf8fold":            {},
	"internal/evidence":                    {"internal/version"},
	"internal/evidence/evidencetest":       {"internal/evidence"},
	"internal/examine":                     {"internal/evidence", "internal/version", "internal/device", "internal/image", "internal/volume", "internal/filesys", "internal/filesys/detect", "internal/carve", "internal/decode/sqlcipher", "internal/decode/backupcrypt", "internal/decode/iosbackup", "internal/decode/keychain", "internal/decode/plist", "internal/decode/sqlitedb"},
	"internal/device":                      {"internal/evidence", "internal/version"},
	"internal/transport/serial":            {"internal/device", "internal/evidence", "internal/version"},
	"internal/hostdriver":                  {},
	"internal/protocol":                    {"internal/device", "internal/evidence", "internal/version"},
	"internal/android/adb":                 {},
	"internal/android/adb/adbtest":         {},
	"internal/android":                     {"internal/android/adb", "internal/device", "internal/evidence", "internal/version"},
	"internal/ios/mb2":                     {"internal/decode/plist"},
	"internal/ios/mb2/mb2test":             {"internal/ios/mb2"},
	"internal/ios":                         {"internal/ios/mb2", "internal/ios/manifestdb", "internal/ios/afc", "internal/device", "internal/evidence", "internal/version"},
	"internal/ios/manifestdb":              {"internal/ios/mb2", "internal/sqlitefile"},
	"internal/ios/afc":                     {},
	"internal/ios/afc/afctest":             {},
	"internal/ios/iostest":                 {"internal/ios", "internal/ios/mb2/mb2test"},
	"internal/archtest":                    {},
	"internal/sqlitefile":                  {},
	"internal/sqlitefile/sqlitetest":       {"internal/sqlitefile"},
	"internal/carve":                       {},
	"internal/carve/carvetest":             {},
	"internal/dbrecover":                   {"internal/evidence", "internal/records", "internal/sqlitefile"},
	"internal/decode/sqlitedb":             {"internal/sqlitefile", "internal/parse", "internal/records"},
	"internal/decode/sqlitedb/rowrun":      {"internal/decode/sqlitedb", "internal/decode/ts", "internal/parse", "internal/records"},
	"internal/decode/sqlitedb/census":      {"internal/decode/sqlitedb", "internal/parse", "internal/sqlitefile"},
	"internal/decode/sqlitedb/cellx":       {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse"},
	"internal/decode/sqlitedb/rowcell":     {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/decode/sqlitedb/recrun":      {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/sqlitefile"},
	"internal/decode/sqlitedb/resrun":      {"internal/decode/sqlitedb", "internal/parse", "internal/records"},
	"internal/records":                     {"internal/evidence", "internal/recordtypes/common", "internal/version"},
	"internal/decode/ts":                   {},
	"internal/decode/chat":                 {"internal/decode/jsontext", "internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/decode/flatbuf":              {},
	"internal/decode/jsontext":             {},
	"internal/decode/protomsg":             {},
	"internal/decode/wajid":                {},
	"internal/decode/photometa":            {},
	"internal/decode/plist":                {},
	"internal/decode/plist/keyed":          {"internal/decode/plist"},
	"internal/decode/typedstream":          {},
	"internal/decode/tl":                   {},
	"internal/decode/postbox":              {},
	"internal/decode/fts5":                 {},
	"internal/decode/sqlcipher":            {"internal/sqlitefile"},
	"internal/decode/backupcrypt":          {},
	"internal/decode/keychain":             {"internal/decode/plist"},
	"internal/decode/iosbackup":            {"internal/decode/sqlitedb", "internal/decode/plist", "internal/decode/plist/keyed"},
	"internal/records/recordstest":         {"internal/records", "internal/evidence"},
	"internal/parse":                       {"internal/records"},
	"internal/parsers":                     {"internal/parse", "internal/records", "internal/parsers/androidmms", "internal/parsers/androidcalllog", "internal/parsers/androidcontacts", "internal/parsers/iossms", "internal/parsers/ioscalls", "internal/parsers/iosaddressbook", "internal/parsers/chromium", "internal/parsers/mediafiles", "internal/parsers/safari", "internal/parsers/androidwhatsapp", "internal/parsers/androidwacontacts", "internal/parsers/ioswhatsapp", "internal/parsers/ioswacalls", "internal/parsers/ioswacontacts", "internal/parsers/androidcalendar", "internal/parsers/ioscalendar", "internal/parsers/androidtelegram", "internal/parsers/androidgooglemessages", "internal/parsers/iostelegram", "internal/parsers/androidgallery", "internal/parsers/iosphotos", "internal/parsers/androidsignal", "internal/parsers/iossignal", "internal/parsers/instagram", "internal/parsers/snapchat", "internal/parsers/messenger"},
	"internal/recordtypes/common":          {},
	"internal/recordtypes/calendar":        {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/call":            {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/contact":         {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/media":           {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/message":         {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/web":             {"internal/records", "internal/recordtypes/common"},
	"internal/recordtypes/all":             {"internal/recordtypes/message", "internal/recordtypes/call", "internal/recordtypes/contact", "internal/recordtypes/web", "internal/recordtypes/calendar", "internal/recordtypes/media"},
	"internal/parsers/parsertest":          {"internal/parse", "internal/records", "internal/evidence", "internal/recordtypes/common", "internal/recordtypes/message", "internal/recordtypes/call", "internal/recordtypes/contact", "internal/recordtypes/web", "internal/decode/plist", "internal/decode/sqlitedb", "internal/decode/sqlitedb/recrun", "internal/decode/sqlitedb/resrun", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/sqlitefile"},
	"internal/parsers/androidmms":          {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/parsers/androidcalllog":      {"internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common"},
	"internal/parsers/androidcalendar":     {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/calendar", "internal/recordtypes/common"},
	"internal/parsers/ioscalendar":         {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/calendar", "internal/recordtypes/common"},
	"internal/parsers/instagram":           {"internal/decode/chat", "internal/decode/plist/keyed", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/snapchat":            {"internal/decode/chat", "internal/decode/flatbuf", "internal/decode/protomsg", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/messenger":           {"internal/decode/chat", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/iossignal":           {"internal/decode/jsontext", "internal/decode/plist", "internal/decode/plist/keyed", "internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/androidsignal":       {"internal/decode/protomsg", "internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowcell", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/androidtelegram":     {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowrun", "internal/decode/tl", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/parsers/androidcontacts":     {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/contact"},
	"internal/parsers/chromium":            {"internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/web"},
	"internal/parsers/androidwhatsapp":     {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/decode/wajid", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/parsers/androidwacontacts":   {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowrun", "internal/decode/wajid", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/contact"},
	"internal/parsers/ioswhatsapp":         {"internal/decode/plist", "internal/decode/sqlitedb", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/decode/wajid", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/parsers/ioswacontacts":       {"internal/decode/plist", "internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/decode/wajid", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/contact"},
	"internal/parsers/ioswacalls":          {"internal/decode/plist", "internal/decode/sqlitedb", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common"},
	"internal/parsers/ioscalls":            {"internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common"},
	"internal/parsers/iosaddressbook":      {"internal/decode/sqlitedb", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/contact"},
	"internal/parsers/iossms":              {"internal/decode/plist", "internal/decode/sqlitedb", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/decode/typedstream", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/parsers/safari":              {"internal/decode/sqlitedb", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/web", "internal/sqlitefile"},
	"internal/artparse":                    {"internal/dbrecover", "internal/decode/iosbackup", "internal/decode/sqlitedb", "internal/decode/sqlitedb/recrun", "internal/decode/sqlitedb/resrun", "internal/evidence", "internal/version", "internal/records", "internal/parse", "internal/recordtypes/all"},
	"internal/comms":                       {"internal/evidence", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message"},
	"internal/locations":                   {"internal/evidence", "internal/records", "internal/recordtypes/calendar", "internal/recordtypes/media", "internal/recordtypes/message"},
	"internal/keywords":                    {"internal/evidence", "internal/records"},
	"internal/hashsets":                    {"internal/evidence"},
	"internal/present":                     {"internal/locations", "internal/records", "internal/recordtypes/calendar", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/media", "internal/recordtypes/message", "internal/recordtypes/web", "internal/safetext"},
	"internal/draw":                        {},
	"internal/gui":                         {"internal/ask", "internal/comms", "internal/decode/photometa", "internal/draw", "internal/evidence", "internal/locations", "internal/present", "internal/records", "internal/recordtypes/call", "internal/recordtypes/media", "internal/recordtypes/message", "internal/safetext"},
	"internal/report":                      {"internal/artparse", "internal/comms", "internal/evidence", "internal/hashsets", "internal/keywords", "internal/locations", "internal/present", "internal/records", "internal/safetext", "internal/version"},
	"tools/check":                          {},
	"tools/notices":                        {},
	"tools/fuzzcampaign":                   {},
	"tools/recoveryaccept":                 {},
	"tools/usbphone":                       {},
	"tools/parserhash":                     {"internal/parse", "internal/parsers"},

	// plan 4I5: the Google Messages parser (its imports are added as its code lands)
	"internal/parsers/androidgooglemessages": {"internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/message"},
	"internal/parsers/iostelegram":           {"internal/decode/fts5", "internal/decode/plist", "internal/decode/postbox", "internal/decode/sqlitedb", "internal/decode/sqlitedb/census", "internal/decode/sqlitedb/rowrun", "internal/decode/ts", "internal/parse", "internal/records", "internal/recordtypes/call", "internal/recordtypes/common", "internal/recordtypes/contact", "internal/recordtypes/message", "internal/sqlitefile"},
	"internal/parsers/mediafiles":            {"internal/decode/photometa", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/media", "internal/recordtypes/message"},
	"internal/parsers/androidgallery":        {"internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/media", "internal/recordtypes/message"}, // plan 4K1
	"internal/parsers/iosphotos":             {"internal/decode/sqlitedb", "internal/decode/sqlitedb/cellx", "internal/decode/sqlitedb/rowrun", "internal/parse", "internal/records", "internal/recordtypes/common", "internal/recordtypes/media", "internal/recordtypes/message"},
}

// "internal/cli" may import anything.
const unrestricted = "internal/cli"

// moduleImports parses the import clauses of every non-test Go file under the module root and
// returns, per package directory (slash form, relative to the root), the Minutiae packages it
// imports: the real import graph the architecture tests are judged against.
func moduleImports(t *testing.T) (root string, imports map[string]map[string]bool) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	imports = map[string]map[string]bool{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); strings.HasPrefix(name, ".") || name == "docs" || name == "bin" || name == "cases" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		pkg := filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		if imports[pkg] == nil {
			imports[pkg] = map[string]bool{}
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, module) {
				imports[pkg][strings.TrimPrefix(path, module)] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return root, imports
}

func TestArchitectureDependencyRule(t *testing.T) {
	root, imports := moduleImports(t)
	pkgs := make([]string, 0, len(imports))
	for p := range imports {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		if pkg == unrestricted {
			continue
		}
		allow, known := allowed[pkg]
		if !known {
			t.Errorf("package %s is not listed in archtest.allowed; add it with its permitted imports", pkg)
			continue
		}
		ok := map[string]bool{}
		for _, a := range allow {
			ok[a] = true
		}
		for imp := range imports[pkg] {
			if !ok[imp] {
				t.Errorf("%s must not import %s", pkg, imp)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("root detection failed: %v", err)
	}
}

// TestBackendsImportDecodeOnlyThroughMb2 pins the one backend -> decode edge the architecture
// rule allows (CLAUDE.md section 5): internal/ios/mb2 imports internal/decode/plist and nothing
// else under internal/decode; no other backend package has any edge into internal/decode.
func TestBackendsImportDecodeOnlyThroughMb2(t *testing.T) {
	_, imports := moduleImports(t)
	backendPrefixes := []string{
		"internal/transport", "internal/protocol", "internal/android", "internal/ios", "internal/device",
	}
	isBackend := func(pkg string) bool {
		for _, p := range backendPrefixes {
			if pkg == p || strings.HasPrefix(pkg, p+"/") {
				return true
			}
		}
		return false
	}
	var edges []string
	for pkg, imps := range imports {
		if !isBackend(pkg) {
			continue
		}
		for imp := range imps {
			if imp == "internal/decode" || strings.HasPrefix(imp, "internal/decode/") {
				edges = append(edges, pkg+" -> "+imp)
			}
		}
	}
	sort.Strings(edges)
	want := []string{"internal/ios/mb2 -> internal/decode/plist"}
	if !slices.Equal(edges, want) {
		t.Fatalf("backend -> decode edges = %v, want exactly %v", edges, want)
	}
}
