package report

import (
	"regexp"
	"strings"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// run is a part of a text; an LTR one is shown left to right whatever is around it.
type run struct {
	Text string
	LTR  bool
}

// ordered matches what must keep its order to be read right: a number with the signs and spaces of a phone number, a date
// or a time, and a code of safetext.
var ordered = regexp.MustCompile(`\\(?:x[0-9a-f]{2}|u[0-9a-f]{4}|U[0-9a-f]{8})|[+*#(]*\p{Nd}(?:[\p{Nd} ()./:+*#-]*[\p{Nd})*#])?`)

// runs is s, made safe, in parts. Only a text with a right-to-left script has more than one: there a browser would put
// the plus sign of a phone number at its end and turn its groups around.
func runs(s string) []run {
	s = safetext.Document(s)
	if !strings.ContainsFunc(s, rightToLeft) {
		return []run{{Text: s}}
	}
	var out []run
	from := 0
	for _, m := range ordered.FindAllStringIndex(s, -1) {
		if m[0] > from {
			out = append(out, run{Text: s[from:m[0]]})
		}
		out = append(out, run{Text: s[m[0]:m[1]], LTR: true})
		from = m[1]
	}
	if from < len(s) {
		out = append(out, run{Text: s[from:]})
	}
	return out
}

// rightToLeft reports whether r is in a block the Unicode bidirectional algorithm reserves for right-to-left scripts.
func rightToLeft(r rune) bool {
	return r >= 0x590 && r < 0x900 || r >= 0xfb1d && r < 0xfe00 || r >= 0xfe70 && r < 0xff00 || r >= 0x10800 && r < 0x11000 || r >= 0x1e800 && r < 0x1f000
}
