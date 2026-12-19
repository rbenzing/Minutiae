package report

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
// with the same names, at the top or below "raw": <name>_truncated with <name>_total or <name>_total_bytes,
// truncated_fields, body_flags and text_flags. Data that is not a JSON object has no marks (its state says it is not readable).
func alterations(payload []byte) []string {
	var p map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if dec.Decode(&p) != nil {
		return nil
	}
	a := altered{cut: map[string]string{}, flagged: map[string]bool{}}
	a.walk("", p)
	var out []string
	for _, name := range slices.Sorted(maps.Keys(a.cut)) {
		out = append(out, name+" cut"+a.cut[name])
	}
	for _, name := range slices.Sorted(maps.Keys(a.flagged)) {
		if _, cut := a.cut[name]; !cut {
			out = append(out, name+" altered or cut")
		}
	}
	if more := len(out) - maxAlterations; more > 0 {
		out = append(out[:maxAlterations], fmt.Sprintf("%d more: see the stored data", more))
	}
	return out
}

// altered collects the marks: the cut values with what is known of their whole size, and those flagged without saying
// whether they were cut.
type altered struct {
	cut     map[string]string
	flagged map[string]bool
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

// add notes a cut value. One value can be marked twice, with and without its size, and a map has no order: the size wins.
func (a altered) add(name, size string) {
	a.cut[name] = max(a.cut[name], size)
}

func (a altered) mark(path, key string, v any, in map[string]any) {
	bytesTotal := func(name string) string { return fmt.Sprintf(": %v bytes in the source", in[name+"_total_bytes"]) }
	if name, ok := strings.CutSuffix(key, "_total_bytes"); ok && name != "" {
		a.add(path+name, bytesTotal(name))
		return
	}
	if name, ok := strings.CutSuffix(key, "_truncated"); ok && name != "" && v == true {
		size := ""
		if in[name+"_total_bytes"] != nil {
			size = bytesTotal(name)
		} else if n := in[name+"_total"]; n != nil {
			size = fmt.Sprintf(": %v in the source", n)
		}
		a.add(path+name, size)
		return
	}
	switch key {
	case "truncated_fields":
		for _, name := range names(v) {
			a.add(path+name, "")
		}
	case "text_flags":
		for _, name := range names(v) {
			a.flagged[path+name] = true
		}
	case "body_flags":
		if slices.ContainsFunc(names(v), func(f string) bool { return f != common.FlagTruncated }) {
			a.flagged[path+"body"] = true
		}
	}
}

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
