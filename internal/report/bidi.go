package report

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/safetext"
)

// run is a part of a text. Every rune of an LTR one is shown left to right whatever is around it (bdo: without the
// override a browser still turns groups of Arabic digits around). To the text around it such a part has no direction, so
// one that belongs to right-to-left text has AfterRTL and the page adds a mark that keeps it there.
type run struct {
	Text          string
	LTR, AfterRTL bool
}

// A browser reads these words right in right-to-left text: digits, single separators between them and signs of a currency or
// a unit around them. After a letter of the Arabic script, and with Arabic digits, a hyphen or a plus between the digits
// turns them around.
var (
	europeanNumber = regexp.MustCompile(`^` + unit + `*\p{Nd}+(?:[,./:،+−-]\p{Nd}+)*` + unit + `*$`)
	arabicNumber   = regexp.MustCompile(`^` + unit + `*\p{Nd}+(?:[,./:،٫٬]\p{Nd}+)*` + unit + `*$`)
)

const unit = `[\p{Sc}#%‰′″°±٪]`

// code is an escape of safetext.
var code = regexp.MustCompile(`\\(?:x[0-9a-f]{2}|u[0-9a-f]{4}|U[0-9a-f]{8})`)

// The groups of a phone number are groups with one space between them. A date is none of them.
var (
	group = regexp.MustCompile(`^[+*#(]*\p{Nd}[\p{Nd}()+*#-]*$`)
	date  = regexp.MustCompile(`^\p{Nd}{4}-\p{Nd}{1,2}-\p{Nd}{1,2}$`)
)

// A phone number in groups has minPhone to maxPhone digits; other groups are a list of numbers, which is read in the
// direction of the text. A group that starts with 0 after fullPhone digits starts the next number.
const minPhone, fullPhone, maxPhone = 7, 9, 15

// strong is what the last letter on the line was: it decides how a browser reads the digits after it.
type strong int

const (
	none strong = iota
	latin
	hebrew // and the other scripts whose letters leave European digits as they are
	arabic
)

// runs is s, made safe, in parts. Only a text with a right-to-left script has more than one, and only for what a browser
// would show in another order than it is written: a sign before a number (+1555 as 1555+), the groups of a phone number,
// a date with hyphens after Arabic text, a word of digits and Latin letters (5th, whose digits can go to the other side of the
// text before), a code of safetext. All else is left to the browser.
func runs(s string) []run {
	s = safetext.Document(s)
	if !strings.ContainsFunc(s, rightToLeft) {
		return []run{{Text: s}}
	}
	var out []run
	from := 0 // s[:from] is in out
	last := lineStart(s)
	listed := 0 // the groups before this offset are no phone number
	prev := ' ' // the rune before i
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if breaks(r) {
			switch {
			case r == '\n':
				last = lineStart(s[i+n:])
			case unicode.In(r, unicode.Arabic, unicode.Syriac, unicode.Thaana) && unicode.IsLetter(r):
				last = arabic
			case unicode.IsLetter(r):
				last = hebrew
			}
			i, prev = i+n, r
			continue
		}
		end := wordEnd(s, i)
		lo, hi := core(s, i, end, unicode.IsSpace(prev))
		word := s[lo:hi]
		to := 0 // the end of the part that starts at lo, or 0
		if first, _ := utf8.DecodeRuneInString(word); !unicode.IsLetter(first) && strings.ContainsFunc(word, numeral) &&
			(last != latin || strings.ContainsFunc(word, arabicDigit)) {
			if lo >= listed {
				to, listed = phone(s, lo, hi, end)
			}
			if to == 0 && !readRight(word, last) {
				to = hi
				if strings.ContainsFunc(code.ReplaceAllString(word, ""), unicode.IsLetter) {
					to = latinEnd(s, hi, end)
				}
			}
		}
		if to > 0 {
			lo, to = brackets(s, lo, to)
			if lo > from {
				out = append(out, run{Text: s[from:lo]})
			}
			out = append(out, run{Text: s[lo:to], LTR: true, AfterRTL: last == hebrew || last == arabic})
			from, end = to, wordEnd(s, to)
		} else if strings.ContainsFunc(word, unicode.IsLetter) {
			last = latin
		}
		i = end
		prev, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if from < len(s) {
		out = append(out, run{Text: s[from:]})
	}
	return out
}

// lineStart is what a browser takes the start of the line for: one whose first letter is a Latin one is shown left to right.
func lineStart(s string) strong {
	for _, r := range s {
		if r == '\n' {
			break
		}
		if unicode.IsLetter(r) {
			if rightToLeft(r) {
				break
			}
			return latin
		}
	}
	return none
}

// readRight reports whether a browser shows word in the order it is written.
func readRight(word string, last strong) bool {
	if last == arabic || strings.ContainsFunc(word, arabicDigit) {
		return arabicNumber.MatchString(word)
	}
	return europeanNumber.MatchString(word)
}

// breaks reports whether r ends a word: white space or a rune of a right-to-left script that is no part of a number written
// left to right. The digits of some scripts, such as N'Ko, are written right to left, so they are none.
func breaks(r rune) bool {
	number := r >= 0x660 && r <= 0x66c || r >= 0x6f0 && r <= 0x6f9 // Arabic digits with the percent, decimal and thousands sign
	return unicode.IsSpace(r) || rightToLeft(r) && !number
}

// wordEnd is where the word that holds s[i] ends. An Arabic comma between two digits is a part of it.
func wordEnd(s string, i int) int {
	var prev rune
	for j, r := range s[i:] {
		if breaks(r) {
			after, _ := utf8.DecodeRuneInString(s[i+j+utf8.RuneLen(r):])
			if r != '،' || !unicode.IsDigit(prev) || !unicode.IsDigit(after) || breaks(after) {
				return i + j
			}
		}
		prev = r
	}
	return len(s)
}

// numeral is true for a digit and for the backslash a code of safetext starts with.
func numeral(r rune) bool { return unicode.IsDigit(r) || r == '\\' }

// arabicDigit is true for the digits a browser does not read with the Latin text before them.
func arabicDigit(r rune) bool { return r >= 0x660 && r <= 0x669 }

// core is the word s[i:end] without the punctuation of the sentence around it. free says that the word stands after
// white space: then a minus or a point at its start, or after an opening bracket, belongs to the number behind it.
func core(s string, i, end int, free bool) (int, int) {
	edge := func(signs string) func(rune) bool {
		return func(r rune) bool {
			return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.Sc) || strings.ContainsRune(signs, r)
		}
	}
	n := strings.IndexFunc(s[i:end], edge(`+*#@/~_\±`))
	if n < 0 {
		return i, i
	}
	lo, last := i+n, strings.LastIndexFunc(s[i:end], edge(`+*#@/~_\%٪‰′″=°±`))
	_, size := utf8.DecodeRuneInString(s[i+last:])
	first, _ := utf8.DecodeRuneInString(s[lo:])
	sign, width := utf8.DecodeLastRuneInString(s[i:lo])
	if strings.ContainsRune("-−.", sign) && (unicode.IsDigit(first) || unicode.Is(unicode.Sc, first)) {
		if before := s[i : lo-width]; before == "" && free || strings.HasSuffix(before, "(") || strings.HasSuffix(before, "[") {
			lo -= width
		}
	}
	return lo, i + last + size
}

// phone is where the phone number in groups that starts with the word s[lo:hi] ends, or 0 when there is none, and how far
// it looked. end is the end of that word with its punctuation.
func phone(s string, lo, hi, end int) (to, seen int) {
	digits, groups, a, b := 0, 0, lo, hi
	for {
		if strings.HasPrefix(s[b:end], ")") {
			b++
		}
		w := s[a:b]
		if !group.MatchString(w) || date.MatchString(w) {
			break
		}
		if zero, _ := utf8.DecodeRuneInString(strings.TrimLeft(w, "(*#")); groups > 0 &&
			(zero == '+' || digits >= fullPhone && strings.ContainsRune("0٠۰", zero)) {
			break
		}
		for _, r := range w {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		groups, to = groups+1, b
		if b != end || !strings.HasPrefix(s[b:], " ") {
			break
		}
		next := b + 1
		end = wordEnd(s, next)
		a, b = core(s, next, end, true)
		if s[next:a] == "(" {
			a = next
		}
		if a != next || a == b {
			break
		}
	}
	if groups < 2 || digits < minPhone || digits > maxPhone {
		return 0, to
	}
	if w := s[lo:to]; strings.HasSuffix(w, ")") && strings.Count(w, ")") > strings.Count(w, "(") {
		to-- // closes a bracket of the sentence
	}
	return to, to
}

// latinEnd is where the Latin text that starts before s[hi:] ends: a part that holds a Latin word holds those after it.
func latinEnd(s string, hi, end int) int {
	for i := end; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if breaks(r) {
			if !unicode.IsSpace(r) || r == '\n' {
				break
			}
			i += n
			continue
		}
		end = wordEnd(s, i)
		if lo, to := core(s, i, end, true); to > lo {
			hi = to
		}
		i = end
	}
	return hi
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
