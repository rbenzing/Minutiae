package iostelegram

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

const schemasDir = "../../../tools/fixtures/schemas/telegram-ios"

// tsvRows reads the registry rows of typehashes.tsv (header class, hash, rendering, status, tags, source): every row
// but those of status site, which name an element class typed by its container's pinned site (sites.tsv, plan 4I6b
// P3) and never enter the registry table (design 6.3, ruling F1).
func tsvRows(t *testing.T) [][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemasDir, "typehashes.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if lines[0] != "class\thash\trendering\tstatus\ttags\tsource" {
		t.Fatalf("typehashes.tsv header %q", lines[0])
	}
	var out [][]string
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if len(f) != 6 {
			t.Fatalf("typehashes.tsv row %q", l)
		}
		if f[3] == "site" {
			continue
		}
		out = append(out, f)
	}
	return out
}

func hashOf(t *testing.T, s string) uint32 {
	t.Helper()
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 32)
	if err != nil {
		t.Fatalf("hash %q: %v", s, err)
	}
	return uint32(v)
}

// TestTelegramIOSTypeTableMatchesFacts (design 8, P4; plan 4I6b Task 7: the site table, siteTableMatchesFacts): the
// generated rows equal typehashes.tsv's registry rows both ways, row for row in its order (every TSV row is a literal,
// every literal a TSV row), the table built from them names exactly the top-level declared and historical classes, and
// newSiteTable equals sites.tsv both ways.
func TestTelegramIOSTypeTableMatchesFacts(t *testing.T) {
	rows, gen := tsvRows(t), typeRows()
	if len(rows) != len(gen) {
		t.Fatalf("typehashes.tsv has %d rows, typehashes.go %d", len(rows), len(gen))
	}
	for i, r := range rows {
		want := typeRow{Hash: hashOf(t, r[1]), Row: classRow{Name: r[0], Rendering: r[2], Status: r[3], Source: r[5]}}
		if gen[i] != want {
			t.Errorf("row %d: typehashes.go %+v, typehashes.tsv %+v", i, gen[i], want)
		}
	}
	tab := newTypeTable()
	for _, g := range gen {
		name, state := tab.classOf(g.Hash)
		wantName, wantState := "", itemUnknownClass
		switch {
		case g.Row.Status == "sealed":
			wantState = itemSealed
		case g.Row.Status == "ambiguous":
			wantState = itemAmbiguous
		case g.Row.Rendering == "top-level" && (g.Row.Status == "declared" || g.Row.Status == "historical"):
			wantName, wantState = g.Row.Name, ""
		}
		if name != wantName || state != wantState {
			t.Errorf("%s: classOf %q %q, want %q %q", g.Row.Name, name, state, wantName, wantState)
		}
	}
	if name, state := tab.classOf(0xdeadbeef); name != "" || state != itemUnknownClass {
		t.Errorf("a hash outside the table: %q %q", name, state)
	}
	if name, _ := tab.classOf(postbox.TypeHash("TelegramUser")); name != "TelegramUser" {
		t.Errorf("TelegramUser is %q", name)
	}
	siteTableMatchesFacts(t)
}

// siteTableMatchesFacts (plan 4I6b Task 7, design 6.3, rulings Q4, T2c; plan 4I6c Tasks 1, 9): newSiteTable equals the
// rows of sites.tsv both ways: every row present at the pin, of either form, is one entry, keyed by its container and
// key, with its element, its source, its form and the hash and rendering of the element's typehashes.tsv row (a site
// row, or the declared row of a registered element), and the table holds no other entry; a site row's class is never
// named by the registry table.
func siteTableMatchesFacts(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemasDir, "sites.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	all, err := os.ReadFile(filepath.Join(schemasDir, "typehashes.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	elem := map[string][]string{}
	for _, l := range strings.Split(strings.TrimRight(string(all), "\n"), "\n")[1:] {
		f := strings.Split(l, "\t")
		elem[f[0]] = f
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if !strings.HasPrefix(lines[0], "container\tkey\telement\tsource\t") || !strings.HasSuffix(lines[0], "\tform") {
		t.Fatalf("sites.tsv header %q, want the form column last", lines[0])
	}
	s, tab := newSiteTable(), newTypeTable()
	n, fields := 0, 0
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if !strings.HasSuffix(f[3], "@24638bc") {
			continue
		}
		form := f[len(f)-1]
		switch form {
		case "array":
		case "field":
			fields++
		default:
			t.Errorf("sites.tsv %s.%s: form %q, want array or field", f[0], f[1], form)
			continue
		}
		n++
		row, ok := elem[f[2]]
		if !ok {
			t.Errorf("sites.tsv %s.%s: element %s has no typehashes.tsv row", f[0], f[1], f[2])
			continue
		}
		want := siteRow{Element: f[2], Hash: hashOf(t, row[1]), Rendering: row[2], Source: f[3], Form: form}
		if got, ok := s[siteKey{Container: f[0], Key: f[1]}]; !ok || got != want {
			t.Errorf("sites.tsv %s.%s: newSiteTable %+v (present %v), want %+v", f[0], f[1], got, ok, want)
		}
		if row[3] == "site" {
			if name, _ := tab.classOf(want.Hash); name != "" {
				t.Errorf("the site element %s is named %q by the registry table", f[2], name)
			}
		}
	}
	if n == 0 || len(s) != n {
		t.Errorf("newSiteTable has %d entries, sites.tsv %d rows at the pin", len(s), n)
	}
	if fields == 0 {
		t.Error("sites.tsv has no field row at the pin (plan 4I6c P5)")
	}
	if got := s[siteKey{Container: "TelegramMediaWebpage", Key: "attr"}]; got.Hash != postbox.TypeHash("TelegramMediaWebpageAttribute") || got.Rendering != renderTopLevel {
		t.Errorf("TelegramMediaWebpage.attr: %+v, want the declared row's hash (ruling T2c)", got)
	}
}

// TestPostboxTypeHashRecomputes (design 8): postbox.TypeHash of every top-level class name equals the TSV's hash.
func TestPostboxTypeHashRecomputes(t *testing.T) {
	n := 0
	for _, r := range tsvRows(t) {
		if r[2] != "top-level" {
			continue
		}
		n++
		if got := postbox.TypeHash(r[0]); got != hashOf(t, r[1]) {
			t.Errorf("%s: TypeHash %#08x, typehashes.tsv %s", r[0], got, r[1])
		}
	}
	if n < 250 {
		t.Errorf("%d top-level rows", n)
	}
}

// TestTelegramIOSTypeTableHasNoCollision (design 8, Q6): two names of one hash are both ambiguous and neither is named;
// the committed table has no two rows of one hash.
func TestTelegramIOSTypeTableHasNoCollision(t *testing.T) {
	tab := buildTypeTable([]typeRow{
		{Hash: 0x1234, Row: classRow{Name: "A", Rendering: "top-level", Status: "declared"}},
		{Hash: 0x1234, Row: classRow{Name: "B", Rendering: "top-level", Status: "declared"}},
		{Hash: 0x5678, Row: classRow{Name: "C", Rendering: "top-level", Status: "declared"}},
	})
	if name, state := tab.classOf(0x1234); name != "" || state != itemAmbiguous {
		t.Errorf("a shared hash: %q %q, want no name and ambiguous", name, state)
	}
	if name, state := tab.classOf(0x5678); name != "C" || state != "" {
		t.Errorf("C: %q %q", name, state)
	}
	seen := map[uint32]string{}
	for _, g := range typeRows() {
		if prev, dup := seen[g.Hash]; dup {
			t.Errorf("%s and %s share %#08x", prev, g.Row.Name, g.Hash)
		}
		seen[g.Hash] = g.Row.Name
	}
}

// pythonCommand finds a Python 3.8+ interpreter (python3, python or py -3), as filesys/utf8fold's test does.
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

// TestTelegramIOSTypeTableIsGenerated (P4, ruling F4; plan 4I6b Task 7: the site table and the entity facts):
// typehashes.go (with newSiteTable) and facts.go are gofmt-stable and equal the output of the facts script's --go mode
// over the committed TSVs (skipped only without a Python 3 interpreter).
func TestTelegramIOSTypeTableIsGenerated(t *testing.T) {
	for _, f := range []string{"typehashes.go", "facts.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(src, []byte("// Code generated by tools/fixtures/telegram_ios_facts.py; DO NOT EDIT.\n")) {
			t.Errorf("%s lacks the generated header", f)
		}
		if out, err := format.Source(src); err != nil || !bytes.Equal(out, src) {
			t.Errorf("%s is not gofmt-stable (%v)", f, err)
		}
	}
	// plan 4I6b Task 7: the site table is generated with the type table, in typehashes.go
	if src, err := os.ReadFile("typehashes.go"); err != nil || !bytes.Contains(src, []byte("\nfunc newSiteTable() siteTable {\n\treturn buildSiteTable([]siteEntry{\n")) {
		t.Errorf("typehashes.go does not generate newSiteTable (%v)", err)
	}
	py, ok := pythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	dir := t.TempDir()
	script := filepath.Join("..", "..", "..", "tools", "fixtures", "telegram_ios_facts.py")
	args := append(append([]string(nil), py[1:]...), "-I", script, "--go", filepath.Join(dir, "typehashes.go"), schemasDir)
	if out, err := exec.Command(py[0], args...).CombinedOutput(); err != nil { //nolint:gosec // py comes from LookPath; the script is this repository's own
		t.Fatalf("--go: %v: %s", err, out)
	}
	for _, f := range []string{"typehashes.go", "facts.go"} {
		want, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the --go output: regenerate it", f)
		}
	}
}

// TestTelegramIOSFactsDupkeySelfTest (plan 4I6c Task 2, ruling T1b M3): the facts script's --self-test passes. Its
// fictional encode bodies pin which two writes of one key are branches of one if/else (no dupkey row) and that a bare
// else whose if does not hold the first write leaves both writes sequential (a dupkey row); plan 4I6c Task 5 (ruling
// T2b M1, ruling T5c): so does a `} else` or `} else if` line (the depth test), and an if whose condition runs over
// several lines, continued after a comma or an `&&`, holds its branch.
func TestTelegramIOSFactsDupkeySelfTest(t *testing.T) {
	py, ok := pythonCommand()
	if !ok {
		t.Skip("no usable Python 3 (python3, python or py -3)")
	}
	script := filepath.Join("..", "..", "..", "tools", "fixtures", "telegram_ios_facts.py")
	args := append(append([]string(nil), py[1:]...), "-I", script, "--self-test")
	if out, err := exec.Command(py[0], args...).CombinedOutput(); err != nil { //nolint:gosec // py comes from LookPath; the script is this repository's own
		t.Fatalf("--self-test: %v: %s", err, out)
	}
}

// TestTelegramIOSSealedIsAGeneratedConstantSet (design 12, P5, rulings B10, B11): the decoder's Opts.Sealed that the
// parser passes is sealedHash, a switch over constants in the generated file (a fixed set, pure), true exactly for the
// hashes of the nine classes design 12 seals.
func TestTelegramIOSSealedIsAGeneratedConstantSet(t *testing.T) {
	sealedNames := []string{
		"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
		"SecretChatIncomingEncryptedOperation", "SecretChatIncomingDecryptedOperation", "SecretChatOutgoingOperation",
		"AuthorizedAccountState", "UnauthorizedAccountState",
	}
	opts := postboxOpts(nil)
	tab := newTypeTable()
	for _, r := range tsvRows(t) {
		h := hashOf(t, r[1])
		want := slices.Contains(sealedNames, r[0])
		if want != (r[3] == "sealed") {
			t.Errorf("%s: status %s", r[0], r[3])
		}
		if sealedHash(h) != want || opts.Sealed(h) != want || tab.sealed(h) != want {
			t.Errorf("%s (%s): sealedHash %v, Opts.Sealed %v, table %v, want %v", r[0], r[1], sealedHash(h), opts.Sealed(h), tab.sealed(h), want)
		}
	}
	for _, n := range sealedNames {
		if !opts.Sealed(postbox.TypeHash(n)) {
			t.Errorf("%s is not sealed", n)
		}
	}
	if opts.Sealed(0) || opts.Sealed(0xdeadbeef) {
		t.Error("a hash outside the set is sealed")
	}
	// the set is a switch of hex constants in the generated file, nothing else
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "typehashes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "sealedHash" {
			continue
		}
		sw, ok := fd.Body.List[0].(*ast.SwitchStmt)
		if !ok || len(fd.Body.List) != 2 {
			t.Fatal("sealedHash is not one switch and a return")
		}
		for _, s := range sw.Body.List {
			for _, e := range s.(*ast.CaseClause).List {
				if lit, ok := e.(*ast.BasicLit); !ok || lit.Kind != token.INT {
					t.Errorf("sealedHash case %T is not a constant", e)
				}
				cases++
			}
		}
	}
	if cases != len(sealedNames) {
		t.Errorf("sealedHash has %d constant cases, want %d", cases, len(sealedNames))
	}
}

// TestTelegramIOSTablesAllowlisted (design 6, 6.10, rulings B9, F3, F12; extended in plan Task 8 and plan 4I6b Tasks 6
// and 10, rulings B2, A1, F17): the tables whose rows are read (t0, t2, t6, t7, t14, t16, t18), the one only counted (t4) and the one only
// looked for (ft41) are the only table names in the package's source; the two tables that hold key material and the
// key file are never named in a non-test file, not even in a comment, and no string literal of a non-test file is
// either of those two names (go/ast walk); every MapContext Get of the package reads tableMeta (key 1, the store
// check), tablePeers (the peer join), tableReadState (a peer's read states) or tableCachedPeer (a user's about, plan 4I6c Task 11), every Match tableMessages (the live key, an embedding message) or tableMedia
// (a media ref), nothing else; and t4 never reaches a Get, a Match or a Step: tableIndex is named only by its
// declaration, the two count lists (countedTables, rowNoteTables) and, plan 4I6c Task 8, the claim (ClaimableTables),
// the store check's pinned definition (indexTable), index.go, whose mapping reads t4 only as the recovered rows the
// typed pass hands it, content.go, which names it in a reason and a note only (plan 4I6d Task 10), and residueview.go,
// whose one GetByKey asks t4 for a message's key (plan 4I6d Task 11); the one Match in the text index is content.go's, by
// the item of a recovered ft41_content row; the one Get in it is the residue view's, of the leaves of tableTextData; and
// only contacts.go (t2) and residueview.go (ft41_config, ft41_data) scan a table.
func TestTelegramIOSTablesAllowlisted(t *testing.T) {
	if got := readTables(); !slices.Equal(got, []string{"t0", "t2", "t6", "t7", "t14", "t16", "t18"}) {
		t.Errorf("rows read from %v", got)
	}
	if got := countedTables(); !slices.Equal(got, []string{"t4"}) {
		t.Errorf("counted %v", got)
	}
	if got := presenceTables(); !slices.Equal(got, []string{"ft41"}) {
		t.Errorf("looked for %v", got)
	}
	allowed := slices.Concat(readTables(), countedTables(), presenceTables())
	tableName := regexp.MustCompile(`^f?t[0-9]+$`)
	forbidden := regexp.MustCompile(`\bt1\b|\bt13\b|\.tempkey`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keyTables := []string{"t" + "1", "t" + "13"}
	n, gets, matches := 0, 0, 0
	var reads []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		n++
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if loc := forbidden.FindIndex(src); loc != nil {
			t.Errorf("%s names %q (rulings B9, F3)", name, src[loc[0]:loc[1]])
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		// tableIndex (t4) is named only where it is declared, in the two count lists, the claim, the pinned definition
		// and index.go (ruling A1: no live t4 reader; plan 4I6c: the typed pass maps its recovered rows)
		for _, d := range f.Decls {
			if name == "index.go" || name == "content.go" || name == "residueview.go" {
				break
			}
			fn, isFunc := d.(*ast.FuncDecl)
			if isFunc && slices.Contains([]string{"countedTables", "rowNoteTables", "ClaimableTables", "indexTable"}, fn.Name.Name) {
				continue
			}
			ast.Inspect(d, func(nd ast.Node) bool {
				if vs, ok := nd.(*ast.ValueSpec); ok && len(vs.Names) == 1 && vs.Names[0].Name == "tableIndex" {
					return false // its declaration
				}
				if id, ok := nd.(*ast.Ident); ok && id.Name == "tableIndex" {
					t.Errorf("%s: tableIndex is named outside its declaration, the count lists, the claim, the pinned definition, index.go, content.go and residueview.go", name)
				}
				return true
			})
		}
		ast.Inspect(f, func(nd ast.Node) bool {
			if lit, ok := nd.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err == nil && tableName.MatchString(s) && !slices.Contains(allowed, s) {
					t.Errorf("%s names table %q, outside the allowlist", name, s)
				}
				if err == nil && slices.Contains(keyTables, s) {
					t.Errorf("%s holds the string literal %q (ruling B9)", name, s)
				}
			}
			if call, ok := nd.(*ast.CallExpr); ok {
				// a MapContext Get is Get(table, rowid); a sqlitedb table's Get(ctx, key) is not one
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Get" && len(call.Args) == 2 && types.ExprString(call.Args[0]) != "ctx" {
					gets++
					if id, ok := call.Args[0].(*ast.Ident); !ok || (id.Name != "tableMeta" && id.Name != "tablePeers" && id.Name != "tableReadState" && id.Name != "tableCachedPeer" && (name != "residueview.go" || id.Name != "tableTextData")) {
						t.Errorf("%s: a Get reads %s, none of tableMeta, tablePeers, tableReadState, tableCachedPeer and (residueview.go) tableTextData", name, types.ExprString(call.Args[0]))
					}
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "GetByKey" || sel.Sel.Name == "Scan") {
					reads = append(reads, name+" "+sel.Sel.Name)
				}
				// a MapContext Match is Match(table, col, key)
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Match" && len(call.Args) == 3 {
					matches++
					if id, ok := call.Args[0].(*ast.Ident); !ok || (id.Name != "tableMessages" && id.Name != "tableMedia" && (name != "content.go" || id.Name != "tableTextContent")) {
						t.Errorf("%s: a Match reads %s, none of tableMessages, tableMedia and (content.go) tableTextContent", name, types.ExprString(call.Args[0]))
					}
				}
			}
			return true
		})
	}
	if n < 8 {
		t.Errorf("%d non-test files scanned", n)
	}
	if want := []string{"contacts.go Scan", "residueview.go Scan", "residueview.go Scan", "residueview.go GetByKey"}; !slices.Equal(reads, want) {
		t.Errorf("table scans and key lookups %q, want %q", reads, want)
	}
	if gets < 3 {
		t.Errorf("%d MapContext Gets found: the Get check proves nothing", gets)
	}
	if matches < 3 {
		t.Errorf("%d MapContext Matches found: the Match check proves nothing", matches)
	}
}
