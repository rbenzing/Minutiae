// Command notices writes internal/thirdparty/notices.txt: the license files of every module that the program links in on
// any of its platforms, of the Go standard library and of the data inside the program. "-write" writes the file;
// without it the text goes to the standard output. TestNoticesAreCurrent fails when the file is stale.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	out     = "internal/thirdparty/notices.txt"
	unicode = "internal/filesys/utf8fold/testdata/ucd-12.1.0/LICENSE-unicode.txt"
	intro   = `Software and data of others in Minutiae
=======================================

Minutiae contains the software and the data below. Each part keeps its own license, given here in full.

The map data is in the public domain: the coast lines are those of Natural Earth (1:110 million), the map of the
United States is made from files of the United States Census Bureau, which does not endorse this program.
`
)

func main() {
	write := flag.Bool("write", false, "write "+out)
	flag.Parse()
	text, err := build(context.Background(), ".")
	switch {
	case err != nil:
	case *write:
		err = os.WriteFile(filepath.FromSlash(out), []byte(text), 0o644) //nolint:gosec // a source file, readable like the others
	default:
		_, err = os.Stdout.WriteString(text)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

// build returns the notices of the program whose source is in root.
func build(ctx context.Context, root string) (string, error) {
	mods := map[string]map[string]bool{} // "path version\x00folder" -> the folders of its packages that are linked in
	for _, goos := range []string{"windows", "linux", "darwin"} {
		text, err := goTool(ctx, root, goos, "list", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}\t{{$.Dir}}{{end}}{{end}}", "./cmd/minutiae")
		if err != nil {
			return "", err
		}
		for line := range strings.Lines(text) {
			f := strings.Split(strings.TrimSpace(line), "\t")
			if len(f) != 3 {
				continue // a package of the standard library or of the program
			}
			key := f[0] + "\x00" + f[1]
			if mods[key] == nil {
				mods[key] = map[string]bool{}
			}
			mods[key][f[2]] = true
		}
	}
	if len(mods) == 0 {
		return "", errors.New("go list names no module")
	}
	goroot, err := goTool(ctx, root, "", "env", "GOROOT")
	if err != nil {
		return "", err
	}
	goroot = strings.TrimSpace(goroot)
	var b strings.Builder
	b.WriteString(intro)
	s, err := section("The Go standard library", goroot, []string{goroot})
	if err != nil {
		return "", err
	}
	b.WriteString(s)
	for _, key := range slices.Sorted(maps.Keys(mods)) {
		name, dir, _ := strings.Cut(key, "\x00")
		if s, err = section(name, dir, slices.Collect(maps.Keys(mods[key]))); err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	text, err := readText(filepath.Join(root, filepath.FromSlash(unicode)))
	if err != nil {
		return "", err
	}
	b.WriteString(heading("Unicode Character Database 12.1.0") + "\n" + text)
	return b.String(), nil
}

func goTool(ctx context.Context, dir, goos string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // fixed arguments
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0") // the default release
	if goos != "" {
		cmd.Env = append(cmd.Env, "GOOS="+goos, "GOARCH=amd64")
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	text, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w: %s", args[0], err, stderr.String())
	}
	return string(text), nil
}

func heading(name string) string {
	return "\n" + strings.Repeat("=", 80) + "\n" + name + "\n" + strings.Repeat("=", 80) + "\n"
}

// section returns the license files that hold for the packages in dirs, folders of the module in root.
func section(name, root string, dirs []string) (string, error) {
	files, err := licenseFiles(root, dirs)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("%s has no license file", name)
	}
	var b strings.Builder
	b.WriteString(heading(name))
	for _, f := range files {
		text, err := readText(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return "", err
		}
		b.WriteString("\n--- " + f + " ---\n\n" + text)
	}
	return b.String(), nil
}

var licenseName = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents)([-_.].*)?$`)

// licenseFiles lists the license files in dirs and in the folders above them up to root, relative to root.
func licenseFiles(root string, dirs []string) ([]string, error) {
	folders := map[string]bool{".": true}
	for _, d := range dirs {
		rel, err := filepath.Rel(root, d)
		if err != nil {
			return nil, err
		}
		if !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("%s is not in %s", d, root)
		}
		for ; rel != "."; rel = filepath.Dir(rel) {
			folders[rel] = true
		}
	}
	var files []string
	for _, dir := range slices.Sorted(maps.Keys(folders)) {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Type().IsRegular() && licenseName.MatchString(e.Name()) && filepath.Ext(e.Name()) != ".go" {
				files = append(files, filepath.ToSlash(filepath.Join(dir, e.Name())))
			}
		}
	}
	return files, nil
}

// readText reads a text file with line ends of one kind and one at the end.
func readText(name string) (string, error) {
	b, err := os.ReadFile(name) //nolint:gosec // a license file of a module of go.mod
	if err != nil {
		return "", err
	}
	return strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") + "\n", nil
}
