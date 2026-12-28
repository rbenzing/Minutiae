package ask

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	struck    = "[citation removed]"
	unchecked = "(not checked)"
	minPhone  = 7 // digits from which numbers are compared as phone numbers, by their ends
)

const (
	aMonth = `(Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|June?|July?|Aug(?:ust)?|Sep(?:t(?:ember)?)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?)\b\.?`
	aDay   = `(\d{1,2})(?:st|nd|rd|th)?\b`
	aYear  = `(?:,? ((?:19|20)\d\d)\b)?`
)

var (
	citation   = regexp.MustCompile(`\[\s*(?i:(?:records?|ids?)\s*:?\s*)?(#?\d+(?:\s*(?:[,;]|and)\s*#?\d+)*)\s*\]`)
	digits     = regexp.MustCompile(`\d+`)
	oneRecord  = regexp.MustCompile(`\[(\d+)\]`) // a citation as cite writes it
	quotation  = regexp.MustCompile(`"[^"\n]*"|“[^”\n]*”`)
	listNumber = regexp.MustCompile(`(?m)^[ \t]*(\d+)[.)][ \t]`)
	recordName = regexp.MustCompile(`(?i)\b(?:record|id)\s+#?(\d+)\b`)

	// what can be compared, the longest forms first; the numbers are those of the groups
	figure = regexp.MustCompile(
		`(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?(?:Z\b|[+-]\d{2}:\d{2})?)?` + // 1-6
			`|\b` + aDay + `(?: of)? ` + aMonth + aYear + // 7-9
			`|\b` + aMonth + ` ` + aDay + aYear + // 10-12
			`|\b` + aMonth + ` ((?:19|20)\d\d)\b` + // 13-14
			`|\b(\d{1,2}):(\d{2})(?::(\d{2}))?(?:\s?([AaPp])\.?[Mm]\b)?` + // 15-18
			`|(\+?\(?\d[\d().\- ]{5,}\d)` + // 19
			`|(\p{Nd}+(?:[.,]\p{Nd}+)*)` + // 20
			`|\b((?i:two|three|four|five|six|seven|eight|nine|ten|eleven|twelve))\b`) // 21
	months  = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	inWords = []string{"two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}
)

// fact is a number, day or time of a text: what must be known for it to be right, and what else it tells.
type fact struct {
	from, to int
	needs    []string
	tells    []string
}

func factsIn(s string) []fact {
	var out []fact
	for _, m := range figure.FindAllStringSubmatchIndex(s, -1) {
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		f := fact{from: m[0], to: m[1]}
		switch {
		case g(1) != "":
			f.date(g(1), g(2), g(3))
			f.clock(g(4), g(5), g(6), "")
		case g(8) != "":
			f.date(g(9), monthOf(g(8)), g(7))
		case g(10) != "":
			f.date(g(12), monthOf(g(10)), g(11))
		case g(13) != "":
			f.needs = []string{"month " + g(14) + "-" + monthOf(g(13))}
		case g(15) != "":
			f.clock(g(15), g(16), g(17), g(18))
		case g(19) != "":
			d := strings.Join(digits.FindAllString(g(19), -1), "")
			if len(d) < minPhone {
				f.needs = []string{number(g(19))}
				break
			}
			f.needs = []string{"phone " + d}
		case g(20) != "":
			f.needs = []string{number(g(20))}
		default:
			f.needs = []string{number(strconv.Itoa(slices.Index(inWords, strings.ToLower(g(21))) + 2))}
		}
		out = append(out, f)
	}
	return out
}

func monthOf(name string) string {
	return fmt.Sprintf("%02d", slices.Index(months, name[:3])+1)
}

func (f *fact) date(year, month, day string) {
	day = fmt.Sprintf("%02s", day)
	f.tells = append(f.tells, "day "+month+"-"+day)
	if year == "" {
		f.needs = append(f.needs, "day "+month+"-"+day)
		return
	}
	f.needs = append(f.needs, "date "+year+"-"+month+"-"+day)
	f.tells = append(f.tells, "month "+year+"-"+month, number(year))
}

func (f *fact) clock(hour, minute, second, half string) {
	if hour == "" {
		return
	}
	h, _ := strconv.Atoi(hour)
	if half != "" {
		if h %= 12; strings.EqualFold(half, "p") {
			h += 12
		}
	}
	short := fmt.Sprintf("time %02d:%s", h, minute)
	f.tells = append(f.tells, short)
	if second != "" {
		short += ":" + second
	}
	f.needs = append(f.needs, short)
}

// number brings a number to one form: 4,500.50 is 4500.5.
func number(s string) string {
	parts := strings.Split(s, ",")
	grouped := len(parts) > 1
	for i, p := range parts[1:] {
		whole, _, _ := strings.Cut(p, ".")
		grouped = grouped && len(whole) == 3 && (whole == p || i == len(parts)-2)
	}
	if grouped {
		s = strings.Join(parts, "")
	}
	if strings.Count(s, ".") == 1 {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	}
	return "number " + s
}

// known is what the tools told: of the search itself, and of each record.
type known struct {
	facts   map[string]bool
	phones  []string
	records map[int64][]string
}

func newKnown() *known { return &known{facts: map[string]bool{}, records: map[int64][]string{}} }

func (k *known) add(s string) {
	for _, f := range factsIn(s) {
		for _, x := range slices.Concat(f.needs, f.tells) {
			k.facts[x] = true
			if d, ok := strings.CutPrefix(x, "phone "); ok {
				k.phones = append(k.phones, d)
			}
		}
	}
}

func (k *known) has(f fact) bool {
	for _, x := range f.needs {
		if k.facts[x] {
			continue
		}
		d, ok := strings.CutPrefix(x, "phone ")
		// with or without the code of the country
		if !ok || !slices.ContainsFunc(k.phones, func(p string) bool { return strings.HasSuffix(p, d) || strings.HasSuffix(d, p) }) {
			return false
		}
	}
	return true
}

// notFacts are numbers of a result that say nothing of the case, or could pass for something else: a local time for UTC.
var notFacts = map[string]bool{"id": true, "searched": true, "contact_id": true, "shown": true, "groups_not_shown": true, "people_not_shown": true, "person_is_more": true, "local_time": true}

// result takes what a tool told. A record counts only once it is cited.
func (k *known) result(raw []byte) {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&m) != nil {
		return
	}
	if k.record(m) {
		return
	}
	list, _ := m["records"].([]any)
	delete(m, "records")
	for _, r := range list {
		if r, ok := r.(map[string]any); ok {
			k.record(r)
		}
	}
	for _, name := range []string{"first", "last", "longest_call"} {
		if r, ok := m[name].(map[string]any); ok && k.record(r) {
			delete(m, name)
		}
	}
	for _, s := range values(m, nil) {
		k.add(s)
	}
}

func (k *known) record(m map[string]any) bool {
	n, ok := m["id"].(json.Number)
	id, err := strconv.ParseInt(string(n), 10, 64)
	if !ok || err != nil {
		return false
	}
	k.records[id] = values(m, k.records[id])
	return true
}

// period takes the days the model asked for: they are of its search, and the result holds for them.
func (k *known) period(arguments []byte) {
	var a struct{ From, To string }
	if json.Unmarshal(arguments, &a) == nil {
		k.add(a.From)
		k.add(a.To)
	}
}

func values(v any, out []string) []string {
	switch v := v.(type) {
	case map[string]any:
		for name, x := range v {
			if !notFacts[name] {
				out = values(x, out)
			}
		}
	case []any:
		for _, x := range v {
			out = values(x, out)
		}
	case json.Number:
		out = append(out, string(v))
	case string:
		out = append(out, v)
	}
	return out
}

type verdict struct {
	text      string
	cited     []int64
	struck    int
	unchecked []string
	numbers   map[string]bool // of the text, all of them
}

// check takes citations of records that were not given out of the text and marks the numbers and dates whose origin is not
// known. It does not tell whether a sentence follows from the record it cites.
func (k *known) check(text string, given map[int64]bool) verdict {
	v := verdict{numbers: map[string]bool{}}
	v.cite(text, given)
	for _, id := range v.cited {
		for _, s := range k.records[id] {
			k.add(s)
		}
	}
	// what is no fact is blanked, so that places stay the same
	plain := []byte(v.text)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			plain[i] = 0
		}
	}
	for _, m := range citation.FindAllStringIndex(v.text, -1) {
		blank(m[0], m[1])
	}
	for _, m := range recordName.FindAllStringSubmatchIndex(v.text, -1) {
		if id, err := strconv.ParseInt(v.text[m[2]:m[3]], 10, 64); err == nil && given[id] {
			blank(m[2], m[3])
		}
	}
	next := 1
	for _, m := range listNumber.FindAllStringSubmatchIndex(v.text, -1) {
		n := v.text[m[2]:m[3]]
		if n == "1" {
			next = 1
		}
		if n == strconv.Itoa(next) {
			blank(m[2], m[3]+1)
			next++
		}
	}
	var b strings.Builder
	at := 0
	for _, f := range factsIn(string(plain)) {
		for _, x := range f.needs {
			v.numbers[x] = true
		}
		if k.has(f) {
			continue
		}
		b.WriteString(v.text[at:f.to] + " " + unchecked)
		at = f.to
		if raw := v.text[f.from:f.to]; !slices.Contains(v.unchecked, raw) {
			v.unchecked = append(v.unchecked, raw)
		}
	}
	b.WriteString(v.text[at:])
	v.text = b.String()
	return v
}

// cite reads the citations. Inside a quotation they are words of somebody else: they count for nothing, and a false one goes.
func (v *verdict) cite(text string, given map[int64]bool) {
	quoted := quotation.FindAllStringIndex(text, -1)
	var b strings.Builder
	at := 0
	for _, m := range citation.FindAllStringSubmatchIndex(text, -1) {
		b.WriteString(text[at:m[0]])
		at = m[1]
		in := slices.ContainsFunc(quoted, func(q []int) bool { return q[0] < m[0] && m[1] < q[1] })
		for i, n := range digits.FindAllString(text[m[2]:m[3]], -1) {
			if i > 0 {
				b.WriteString(" ")
			}
			id, err := strconv.ParseInt(n, 10, 64)
			if err != nil || !given[id] {
				b.WriteString(struck)
				v.struck++
				continue
			}
			fmt.Fprintf(&b, "[%d]", id)
			if !in && !slices.Contains(v.cited, id) {
				v.cited = append(v.cited, id)
			}
		}
	}
	b.WriteString(text[at:])
	v.text = cmp.Or(b.String(), text)
}
