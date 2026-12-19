package cli

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/safetext"
)

// escapeText makes s safe to print on a terminal: every rune that is not
// printable (control characters, escape sequences, bidi and other format
// characters) and every invalid UTF-8 byte is replaced by a \xNN, \uNNNN or
// \UNNNNNNNN escape. Newlines are escaped too, so the result is always one
// line and filesystem- or container-supplied text can never forge a separate
// warning/status line. Use it for single-line warnings and notes that may
// carry such text; printable (image.go) quotes single names instead.
func escapeText(s string) string { return safetext.Line(s) }

// escapeMultiline is escapeText but keeps newlines, so the multi-line error
// printed by Run stays readable. Use it only for that top-level error.
func escapeMultiline(s string) string { return safetext.Multiline(s) }

// The highlight markers of a snippet. Text that holds them is escaped, so a marker on the terminal
// always comes from a real match.
const (
	markOpen  = "\u27e6"
	markClose = "\u27e7"
)

// escapeMarkers escapes the highlight markers of text.
func escapeMarkers(s string) string {
	s = strings.ReplaceAll(s, markOpen, `\u27e6`)
	return strings.ReplaceAll(s, markClose, `\u27e7`)
}

// escapeSnippet renders a snippet as one safe line: every span goes through escapeText (and its
// markers through escapeMarkers), matches are wrapped in U+27E6 and U+27E7, and "..." marks a cut end.
func escapeSnippet(sn *records.Snippet) string {
	if sn == nil {
		return ""
	}
	var b strings.Builder
	if sn.LeadingCut {
		b.WriteString("...")
	}
	for _, sp := range sn.Spans {
		t := escapeMarkers(escapeText(sp.Text))
		if sp.Match {
			t = markOpen + t + markClose
		}
		b.WriteString(t)
	}
	if sn.TrailingCut {
		b.WriteString("...")
	}
	return b.String()
}
