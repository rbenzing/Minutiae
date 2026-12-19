// Package safetext makes text from a device, a filesystem or a container safe to show: every rune that is not
// printable and every invalid byte becomes a visible escape, so it can neither act (terminal sequences) nor mislead
// (bidirectional and invisible characters), and nothing is dropped silently.
package safetext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Line makes s safe as one line: every rune that is not printable (control characters, escape sequences, bidi and
// other format characters, newlines included), every letter that shows nothing (such as the Hangul fillers) and every
// invalid UTF-8 byte is replaced by a \xNN, \uNNNN or \UNNNNNNNN escape.
func Line(s string) string { return escape(s, false) }

// Multiline is Line but keeps newlines.
func Multiline(s string) string { return escape(s, true) }

func escape(s string, keepNewline bool) string {
	clean := func(r rune) bool {
		return (keepNewline && r == '\n') || unicode.IsPrint(r) && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
	}
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !clean(r) }) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case clean(r):
			b.WriteString(s[i : i+n])
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
		i += n
	}
	return b.String()
}

// Document is Multiline for a document with real text shaping: it also keeps tabs, and a zero-width joiner or
// non-joiner between two runes it shapes (letters without case such as Arabic and Indic ones, marks and emoji). Anywhere
// else a joiner is hidden text and is escaped like every other invisible character.
func Document(s string) string {
	var b strings.Builder
	from := 0
	var prev rune
	for i, r := range s {
		if r == '\t' || (r == '\u200c' || r == '\u200d') && shapes(prev) && shapes(next(s[i+3:])) {
			b.WriteString(Multiline(s[from:i]))
			b.WriteRune(r)
			from = i + utf8.RuneLen(r)
		}
		prev = r
	}
	if from == 0 {
		return Multiline(s)
	}
	b.WriteString(Multiline(s[from:]))
	return b.String()
}

func next(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// shapes is false for utf8.RuneError too: it stands for an invalid byte and for the end of the text.
func shapes(r rune) bool {
	return r != utf8.RuneError && unicode.In(r, unicode.Lo, unicode.M, unicode.So, unicode.Sk)
}
