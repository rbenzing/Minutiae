package report

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// run is a part of a text; every rune of an LTR one is shown left to right whatever is around it. The page overrides the
// direction (bdo) there: without that a browser still turns groups of Arabic digits around.
type run struct {
	Text string
	LTR  bool
}

// phone matches two or more groups of digits with one space between them, as a phone number is written.
var phone = regexp.MustCompile(`^[+*#(]*\p{Nd}[\p{Nd}()+*#-]*(?: [+*#(]*\p{Nd}[\p{Nd}()+*#-]*)+`)

// A phone number has at least minPhone digits (a shorter row of groups is a list of numbers) and at most maxPhone.
const minPhone, maxPhone = 7, 15

// runs is s, made safe, in parts. Only a text with a right-to-left script has more than one: there a browser would put
// the plus sign of a phone number at its end and turn the groups of a date around. So each word that holds a digit or a
// code of safetext is an LTR part, as a whole: a part says nothing about its direction to the text around it, so a sign
// left outside (the comma of 1,234) would go astray. A word after Latin text on the same line is no part of its own: the
// browser already reads it left to right with that text.
func runs(s string) []run {
	s = safetext.Document(s)
	if !strings.ContainsFunc(s, rightToLeft) {
		return []run{{Text: s}}
	}
	var out []run
	from := 0       // s[:from] is in out
	latin := false  // the last letter before i on this line is a left-to-right one
	single := 0     // the groups before this offset are no phone number
	prev := rune(0) // the rune before i
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if breaks(r) {
			if !unicode.IsSpace(r) || r == '\n' {
				latin = false
			}
			i, prev = i+n, r
			continue
		}
		end := wordEnd(s, i)
		lo, hi := core(s, i, end, unicode.IsSpace(prev) || prev == 0)
		word := s[lo:hi]
		first, _ := utf8.DecodeRuneInString(word)
		switch {
		case !unicode.IsLetter(first) && strings.ContainsFunc(word, numeral) && (!latin || strings.ContainsFunc(word, arabicDigit)):
			if lo >= single {
				if m := phone.FindString(s[lo:]); m != "" {
					if to := phoneEnd(s, lo, lo+len(m)); to > 0 {
						hi, end = to, wordEnd(s, to-1)
					} else {
						single = lo + len(m)
					}
				}
			}
			lo, hi = brackets(s, lo, hi)
			if lo > from {
				out = append(out, run{Text: s[from:lo]})
			}
			out = append(out, run{Text: s[lo:hi], LTR: true})
			from = hi
		case strings.ContainsFunc(word, unicode.IsLetter):
			latin = true
		}
		i = end
		prev, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if from < len(s) {
		out = append(out, run{Text: s[from:]})
	}
	return out
}

// breaks reports whether r ends a word: white space or a rune of a right-to-left script that is no part of a number written
// left to right. The digits of some scripts, such as N'Ko, are written right to left, so they are none.
func breaks(r rune) bool {
	number := r >= 0x660 && r <= 0x66c || r >= 0x6f0 && r <= 0x6f9 // Arabic digits with the percent, decimal and thousands sign
	return unicode.IsSpace(r) || rightToLeft(r) && !number
}

func wordEnd(s string, i int) int {
	if n := strings.IndexFunc(s[i:], breaks); n >= 0 {
		return i + n
	}
	return len(s)
}

// numeral is true for a digit and for the backslash a code of safetext starts with.
func numeral(r rune) bool { return unicode.IsDigit(r) || r == '\\' }

// arabicDigit is true for the digits a browser does not read with the Latin text before them.
func arabicDigit(r rune) bool { return r >= 0x660 && r <= 0x669 }

// core is the word s[i:end] without the punctuation of the sentence around it. free says that the word stands after
// white space, so a minus or a point before its first digit belongs to the number.
func core(s string, i, end int, free bool) (int, int) {
	edge := func(signs string) func(rune) bool {
		return func(r rune) bool {
			return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.Sc) || strings.ContainsRune(signs, r)
		}
	}
	n := strings.IndexFunc(s[i:end], edge(`+*#@/~_\`))
	if n < 0 {
		return i, i
	}
	lo, last := i+n, strings.LastIndexFunc(s[i:end], edge(`+*#@/~_\%٪=°`))
	_, size := utf8.DecodeRuneInString(s[i+last:])
	if first, _ := utf8.DecodeRuneInString(s[lo:]); free && unicode.IsDigit(first) && (s[i:lo] == "-" || s[i:lo] == "−" || s[i:lo] == ".") {
		lo = i
	}
	return lo, i + last + size
}

// phoneEnd is where the phone number in s[lo:hi], a match of phone, ends, or 0 when it is none.
func phoneEnd(s string, lo, hi int) int {
	digits := 0
	for _, r := range s[lo:hi] {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	group := lo + strings.LastIndexByte(s[lo:hi], ' ') + 1
	_, end := core(s, group, wordEnd(s, group), false)
	if digits < minPhone || digits > maxPhone || end > hi {
		return 0
	}
	return end
}

// brackets widens s[lo:hi] by the bracket next to it whose partner is inside.
func brackets(s string, lo, hi int) (int, int) {
	open, shut := strings.Count(s[lo:hi], "("), strings.Count(s[lo:hi], ")")
	if open > shut && strings.HasPrefix(s[hi:], ")") {
		hi++
	}
	if shut > open && strings.HasSuffix(s[:lo], "(") {
		lo--
	}
	return lo, hi
}

// rightToLeft reports whether r is in a block the Unicode bidirectional algorithm reserves for right-to-left scripts.
func rightToLeft(r rune) bool {
	return r >= 0x590 && r < 0x900 || r >= 0xfb1d && r < 0xfe00 || r >= 0xfe70 && r < 0xff00 || r >= 0x10800 && r < 0x11000 || r >= 0x1e800 && r < 0x1f000
}
