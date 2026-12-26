package iossignal

import (
	"strconv"
	"unicode/utf8"
)

// The members of a group are JSON inside the archive (encoding/json is not importable by a parser).

const (
	maxJSONDepth = 8
	jsonCost     = 64 // bytes a value can take for each byte of its text
)

// jsonOther is a number that is no int64: it is JSON, but nothing read here is one.
type jsonOther struct{}

// readJSON reads one JSON value: map[string]any, []any, string, int64, bool, nil or jsonOther. ok is false for anything
// else, for a repeated key and for a value nested deeper than maxJSONDepth.
func readJSON(b []byte) (v any, ok bool) {
	r := jsonReader{b}
	v, ok = r.value(0)
	r.space()
	return v, ok && len(r.b) == 0
}

type jsonReader struct{ b []byte }

func (r *jsonReader) space() {
	for len(r.b) > 0 && (r.b[0] == ' ' || r.b[0] == '\t' || r.b[0] == '\n' || r.b[0] == '\r') {
		r.b = r.b[1:]
	}
}

// take removes c, with the space before it, when it is next.
func (r *jsonReader) take(c byte) bool {
	r.space()
	if len(r.b) == 0 || r.b[0] != c {
		return false
	}
	r.b = r.b[1:]
	return true
}

func (r *jsonReader) word(w string) bool {
	if len(r.b) < len(w) || string(r.b[:len(w)]) != w {
		return false
	}
	r.b = r.b[len(w):]
	return true
}

func (r *jsonReader) value(depth int) (any, bool) {
	r.space()
	if len(r.b) == 0 || depth > maxJSONDepth {
		return nil, false
	}
	switch r.b[0] {
	case '{':
		return r.object(depth)
	case '[':
		r.b = r.b[1:]
		list := []any{}
		if r.take(']') {
			return list, true
		}
		for {
			v, ok := r.value(depth + 1)
			if !ok {
				return nil, false
			}
			if list = append(list, v); r.take(']') {
				return list, true
			}
			if !r.take(',') {
				return nil, false
			}
		}
	case '"':
		return r.text()
	case 't':
		return true, r.word("true")
	case 'f':
		return false, r.word("false")
	case 'n':
		return nil, r.word("null")
	}
	return r.number()
}

func (r *jsonReader) object(depth int) (any, bool) {
	r.b = r.b[1:]
	m := map[string]any{}
	if r.take('}') {
		return m, true
	}
	for {
		r.space()
		k, ok := r.text()
		if !ok || !r.take(':') {
			return nil, false
		}
		if _, twice := m[k]; twice {
			return nil, false
		}
		if m[k], ok = r.value(depth + 1); !ok {
			return nil, false
		}
		if r.take('}') {
			return m, true
		}
		if !r.take(',') {
			return nil, false
		}
	}
}

func (r *jsonReader) number() (any, bool) {
	n := 0
	for n < len(r.b) && (r.b[n] >= '0' && r.b[n] <= '9' || r.b[n] == '-' || r.b[n] == '+' || r.b[n] == '.' || r.b[n] == 'e' || r.b[n] == 'E') {
		n++
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v, true
	}
	_, err := strconv.ParseFloat(s, 64)
	return jsonOther{}, err == nil
}

func (r *jsonReader) text() (string, bool) {
	if len(r.b) == 0 || r.b[0] != '"' {
		return "", false
	}
	r.b = r.b[1:]
	var out []byte
	for len(r.b) > 0 {
		c := r.b[0]
		r.b = r.b[1:]
		switch {
		case c == '"':
			return string(out), utf8.Valid(out)
		case c < ' ':
			return "", false
		case c != '\\':
			out = append(out, c)
			continue
		}
		if len(r.b) == 0 {
			return "", false
		}
		c = r.b[0]
		r.b = r.b[1:]
		switch c {
		case '"', '\\', '/':
			out = append(out, c)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u': // a character pair is not needed: every text read here is an id or a number
			if len(r.b) < 4 {
				return "", false
			}
			n, err := strconv.ParseUint(string(r.b[:4]), 16, 16)
			if err != nil || !utf8.ValidRune(rune(n)) {
				return "", false
			}
			out = utf8.AppendRune(out, rune(n))
			r.b = r.b[4:]
		default:
			return "", false
		}
	}
	return "", false
}
