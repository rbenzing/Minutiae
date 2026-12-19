package safetext_test

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/safetext"
)

func TestEscapes(t *testing.T) {
	for _, c := range []struct{ name, in, line, multi string }{
		{"hostile", "a\x1b[2J\u202eb\xff\n\x00\U000e0041", `a\x1b[2J\u202eb\xff\x0a\x00\U000e0041`, `a\x1b[2J\u202eb\xff` + "\n" + `\x00\U000e0041`},
		{"letters that show nothing", "a\u3164b\u115f\u034f", `a\u3164b\u115f\u034f`, `a\u3164b\u115f\u034f`},
		{"printable", "مرحبا 你好 😀 <b>&", "مرحبا 你好 😀 <b>&", "مرحبا 你好 😀 <b>&"},
		{"empty", "", "", ""},
		{"replacement rune is text", "\ufffd", "\ufffd", "\ufffd"},
	} {
		if got := safetext.Line(c.in); got != c.line {
			t.Errorf("%s: Line = %q, want %q", c.name, got, c.line)
		}
		if got := safetext.Multiline(c.in); got != c.multi {
			t.Errorf("%s: Multiline = %q, want %q", c.name, got, c.multi)
		}
	}
}

// Document keeps a joiner only where it shapes text, and tabs; hidden joiners elsewhere stay visible.
func TestDocument(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"a\tb\nc":           "a\tb\nc",
		"👩\u200d👩\u200d👧":   "👩\u200d👩\u200d👧",
		"❤\ufe0f\u200d🔥":    "❤\ufe0f\u200d🔥",
		"می\u200cخواهم":     "می\u200cخواهم",
		"क्\u200dष":         "क्\u200dष",
		"pay\u200dpal":      `pay\u200dpal`,
		"می\u200c":          `می\u200c`,
		"\u200dم":           `\u200dم`,
		"م\u200c\u200cم":    `م\u200c\u200cم`,
		"\x1b\t\u202e\xffx": "\\x1b\t\\u202e\\xffx",
	} {
		if got := safetext.Document(in); got != want {
			t.Errorf("Document(%q) = %q, want %q", in, got, want)
		}
	}
}
