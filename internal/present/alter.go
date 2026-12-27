package present

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// maxAlterations is how many cut or altered values are named next to one record; the rest are counted.
const maxAlterations = 50

// alterations names every value of a stored payload that the parser cut or altered. The parsers of all types mark that
// with the same names, at the top or below "raw": <name>_truncated or <name>_cut with <name>_total or <name>_total_bytes,
// truncated_fields, <name>_flags with the flags of common.CleanText, and text_flags, which names the values that have such
// flags but not which. Data that is not a JSON object has no marks (its state says it is not readable).
func alterations(payload []byte) []string {
	var p map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if dec.Decode(&p) != nil {
		return nil
	}
	a := altered{}
	a.walk("", p)
	var out []string
	for _, name := range slices.Sorted(maps.Keys(a)) {
		out = append(out, name+a[name].String())
	}
	if more := len(out) - maxAlterations; more > 0 {
		out = append(out[:maxAlterations], fmt.Sprintf("%d more: see the stored data", more))
	}
	return out
}

// altered is what the marks say of each value.
type altered map[string]change

type change struct {
	cut, altered bool
	flagged      bool   // text_flags names it: cut, altered or both
	size         string // what is known of the whole size of a cut value
}

func (c change) String() string {
	switch {
	case c.cut && c.altered:
		return " cut and altered" + c.size
	case c.cut && c.flagged:
		return " cut, perhaps also altered" + c.size
	case c.cut:
		return " cut" + c.size
	case c.altered:
		return " altered"
	}
	return " altered or cut"
}

func (a altered) walk(path string, v any) {
	switch v := v.(type) {
	case []any:
		for i, x := range v {
			a.walk(path+"["+strconv.Itoa(i)+"]", x)
		}
	case map[string]any:
		if path != "" {
			path += "."
		}
		for k, x := range v {
			a.mark(path, k, x, v)
			if path == "" && k == "raw" {
				a.walk("", x)
				continue
			}
			a.walk(path+k, x)
		}
	}
}

func (a altered) mark(path, key string, v any, in map[string]any) {
	// one value can have several marks, and a map has no order: what each says is added to the others
	note := func(name string, f func(c *change)) {
		c := a[path+name]
		f(&c)
		a[path+name] = c
	}
	cut := func(name string) {
		note(name, func(c *change) {
			c.cut = true
			if n := in[name+"_total_bytes"]; n != nil {
				c.size = fmt.Sprintf(": %v bytes in the source", n)
			} else if n := in[name+"_total"]; n != nil {
				c.size = fmt.Sprintf(": %v in the source", n)
			}
		})
	}
	for _, end := range []string{"_truncated", "_cut", "_total_bytes"} {
		if name, ok := strings.CutSuffix(key, end); ok && name != "" && (v == true || end == "_total_bytes") {
			cut(name)
			return
		}
	}
	switch key {
	case "truncated_fields":
		for _, name := range names(v) {
			note(name, func(c *change) { c.cut = true })
		}
		return
	case "text_flags":
		for _, name := range names(v) {
			note(name, func(c *change) { c.flagged = true })
		}
		return
	}
	name, ok := strings.CutSuffix(key, "_flags")
	flags := names(v)
	if !ok || name == "" || slices.ContainsFunc(flags, func(f string) bool { return !slices.Contains(cleanFlags, f) }) {
		return // no flags of a text: a field of this name can hold others
	}
	for _, f := range flags {
		if f == common.FlagTruncated {
			cut(name)
		} else {
			note(name, func(c *change) { c.altered = true })
		}
	}
}

// cleanFlags are the flags of common.CleanText.
var cleanFlags = []string{common.FlagInvalidUTF8, common.FlagNUL, common.FlagTruncated}

// names is a list of names as the parsers store it: an array or one comma-joined string.
func names(v any) []string {
	switch v := v.(type) {
	case string:
		return strings.Split(v, ",")
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
