package present

import (
	"embed"
	"html/template"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// The templates hold no script and no outside reference, and print a value only through the functions below or the
// escaping of html/template.
//
//go:embed templates/*.html
var templateFiles embed.FS

// Style is the style sheet of a page.
//
//go:embed templates/style.css
var Style string

// Templates are the templates of a value ("value", "inline", "json"), of a record ("record", an Item) and of the style
// sheet ("style"), with their functions. A user adds its own pages to the set it gets.
func Templates() *template.Template {
	return template.Must(template.New("").Funcs(template.FuncMap{
		"text":  safetext.Document, // a value in a title, which holds no markup
		"runs":  runs,              // every other value that can come from a device, through the template "value"
		"json":  jsonParts,
		"count": Count,
		"css":   func() template.CSS { return template.CSS(Style) }, //nolint:gosec // our own file, compiled in
	}).ParseFS(templateFiles, "templates/*.html"))
}

// jsonPart is a piece of a stored payload.
type jsonPart struct {
	Text string
	Own  bool // the inside of a string with right-to-left text: it is a text of its own, so it cannot move what is around it
}

// jsonParts cuts a payload at its strings with right-to-left text. Joined, the pieces are the payload; a payload that is no
// JSON is cut too, at what looks like a string.
func jsonParts(s string) []jsonPart {
	var out []jsonPart
	from, open := 0, -1 // s[:from] is in out; open is where the inside of the open string starts
	inside := func(end int) {
		if strings.ContainsFunc(s[open:end], rightToLeft) {
			out = append(out, jsonPart{Text: s[from:open]}, jsonPart{Text: s[open:end], Own: true})
			from = end
		}
	}
	for i := 0; i < len(s); i++ {
		switch {
		case open < 0 && s[i] == '"':
			open = i + 1
		case open >= 0 && s[i] == '\\':
			i++
		case open >= 0 && s[i] == '"':
			inside(i)
			open = -1
		}
	}
	if open >= 0 {
		inside(len(s))
	}
	return append(out, jsonPart{Text: s[from:]})
}

// Count prints n with thousands separators.
func Count(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
