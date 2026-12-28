package ask

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const twoRecords = `{"total":2,"shown":2,"records":[
 {"id":12,"type":"call","time":"2026-03-03T18:04:05Z","seconds":1325,"people":["Dana Reyes +12025550111"]},
 {"id":15,"type":"message","time":"2026-04-09T07:30:00Z","text":"bring 700 euros, see [12] and 4,500.50"}]}`

func checked(text string) verdict {
	k := newKnown()
	k.result([]byte(twoRecords))
	return k.check(text, map[int64]bool{12: true, 15: true})
}

func TestCitations(t *testing.T) {
	for _, x := range []struct {
		in, out string
		cited   []int64
		struck  int
	}{
		{"a [12].", "a [12].", []int64{12}, 0},
		{"a [15] b [12] c [15]", "a [15] b [12] c [15]", []int64{15, 12}, 0},
		{"a [12, 15]", "a [12] [15]", []int64{12, 15}, 0},
		{"a [12; 99]", "a [12] " + struck, []int64{12}, 1},
		{"a [record 12] b [#15] c [id: 15]", "a [12] b [15] c [15]", []int64{12, 15}, 0},
		{"a [0] b [99999999999999999999999]", "a " + struck + " b " + struck, nil, 2},
		{`Lee wrote "see [12]" there`, `Lee wrote "see [12]" there`, nil, 0},
		{`Lee wrote "see [98]" there`, `Lee wrote "see ` + struck + `" there`, nil, 1},
		{"a [text] b []", "a [text] b []", nil, 0},
	} {
		v := checked(x.in)
		if v.text != x.out || !slices.Equal(v.cited, x.cited) || v.struck != x.struck || len(v.unchecked) != 0 {
			t.Errorf("%q: %+v", x.in, v)
		}
	}
}

func TestDatesAndCitedNumbersAreNotMarked(t *testing.T) {
	for _, text := range []string{
		"A call of 1325 seconds on 2026-03-03 at 18:04 [12].", "On 3 March 2026 at 6:04 PM [12].", "On March 3rd [12], at 18:04:05 UTC.", "In March 2026 [12].",
		"+1 (202) 555-0111 called [12].", "He asked for 700 or 4500.5 euros [15] on April 9, 2026.", "There are 2 records.", "1. Dana [12]\n2. Lee [15]\n3. both", "2026-03-03T18:04:05Z [12]", "Record 12 is a call.",
	} {
		if v := checked(text); len(v.unchecked) != 0 || v.text != text {
			t.Errorf("%q: %q", text, v.unchecked)
		}
	}
}

func TestNumberNotFromATool(t *testing.T) {
	for _, x := range []struct{ text, marked string }{
		{"There are 3 records.", "3"},
		{"There are three records.", "three"},
		{"A call of 22 minutes [12].", "22"},
		{"On 2026-03-04 [12].", "2026-03-04"},
		{"On 4 March 2026 [12].", "4 March 2026"},
		{"At 6:04 AM [12].", "6:04 AM"},
		{"Dana had +12025550112 [12].", "+12025550112"},
		{"He asked for 700 euros [12].", "700"}, // record 15 says so, and it is not cited
		{"There are ３ records.", "３"},
		{"5) calls [12]", "5"},
		{"Record 99 is a call.", "99"},
		{"There were 12 calls [12].", "12"}, // the id of a record is no count
	} {
		v := checked(x.text)
		if !slices.Equal(v.unchecked, []string{x.marked}) || !strings.Contains(v.text, x.marked+" "+unchecked) {
			t.Errorf("%q: %q in %q", x.text, v.unchecked, v.text)
		}
	}
}

func FuzzCheck(f *testing.F) {
	for _, s := range []string{"a [12] 3 calls", `"x [99]" 2026-03-03 6:04 PM`, "[12, 15; 99]", "3 March 2026 +1 (202) 555-0111", "\xff[12\xff]３"} {
		f.Add(s, s)
	}
	f.Fuzz(func(t *testing.T, text, result string) {
		k := newKnown()
		k.result([]byte(result))
		k.result([]byte(twoRecords))
		v := k.check(text, map[int64]bool{12: true, 15: true})
		for _, id := range v.cited {
			if id != 12 && id != 15 || !strings.Contains(v.text, fmt.Sprintf("[%d]", id)) {
				t.Errorf("%d is cited in %q", id, v.text)
			}
		}
		if utf8.ValidString(text) && !utf8.ValidString(v.text) {
			t.Errorf("%q", v.text)
		}
		if again := citation.FindAllStringSubmatch(v.text, -1); len(again) > 0 {
			for _, m := range again {
				if ids := m[1]; ids != "12" && ids != "15" && !strings.Contains(text, `"`) && !strings.Contains(text, "“") {
					t.Errorf("a false citation stays: %q", v.text)
				}
			}
		}
	})
}
