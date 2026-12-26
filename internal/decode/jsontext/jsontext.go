// Package jsontext reads one JSON value (RFC 8259) for a parser. It is stricter than encoding/json, which a parser may
// not import: a repeated key is refused, because which value counts is not known; a whole number keeps all its digits;
// a text that had to be altered is reported; and the depth is bounded. It is a pure package without imports of the project.
package jsontext

import (
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// The reasons a value is refused.
var (
	ErrSyntax      = errors.New("jsontext: not a JSON value")
	ErrDepth       = errors.New("jsontext: nested too deep")
	ErrRepeatedKey = errors.New("jsontext: an object repeats a key")
)

// Cost bounds the memory a value takes for each byte of its text; the caller charges len(b)*Cost to its budget.
const Cost = 64

// Number is a number that is no int64, as written.
type Number string

// Read reads the one value in b: map[string]any, []any, string, int64, Number, bool or nil. depth bounds the arrays and
// objects inside each other. altered says that a text held bytes that are no UTF-8 or half a surrogate pair, which are
// U+FFFD in the value.
func Read(b []byte, depth int) (v any, altered bool, err error) {
	r := reader{b: b}
	v, err = r.value(depth)
	if r.space(); err == nil && len(r.b) > 0 {
		err = ErrSyntax
	}
	if err != nil {
		return nil, false, err
	}
	return v, r.altered, nil
}

type reader struct {
	b       []byte
	altered bool
}

func (r *reader) space() {
	for len(r.b) > 0 && (r.b[0] == ' ' || r.b[0] == '\t' || r.b[0] == '\n' || r.b[0] == '\r') {
		r.b = r.b[1:]
	}
}

// take removes c, with the space before it, when it is next.
func (r *reader) take(c byte) bool {
	r.space()
	if len(r.b) == 0 || r.b[0] != c {
		return false
	}
	r.b = r.b[1:]
	return true
}

func (r *reader) word(w string, v any) (any, error) {
	if len(r.b) < len(w) || string(r.b[:len(w)]) != w {
		return nil, ErrSyntax
	}
	r.b = r.b[len(w):]
	return v, nil
}

func (r *reader) value(depth int) (any, error) {
	r.space()
	if len(r.b) == 0 {
		return nil, ErrSyntax
	}
	switch r.b[0] {
	case '{', '[':
		if depth <= 0 {
			return nil, ErrDepth
		}
		if r.b[0] == '{' {
			return r.object(depth - 1)
		}
		return r.array(depth - 1)
	case '"':
		return r.text()
	case 't':
		return r.word("true", true)
	case 'f':
		return r.word("false", false)
	case 'n':
		return r.word("null", nil)
	}
	return r.number()
}

func (r *reader) array(depth int) (any, error) {
	r.b = r.b[1:]
	list := []any{}
	if r.take(']') {
		return list, nil
	}
	for {
		v, err := r.value(depth)
		if err != nil {
			return nil, err
		}
		if list = append(list, v); r.take(']') {
			return list, nil
		}
		if !r.take(',') {
			return nil, ErrSyntax
		}
	}
}

func (r *reader) object(depth int) (any, error) {
	r.b = r.b[1:]
	m := map[string]any{}
	if r.take('}') {
		return m, nil
	}
	for {
		r.space()
		k, err := r.text()
		if err != nil {
			return nil, err
		}
		if !r.take(':') {
			return nil, ErrSyntax
		}
		key, _ := k.(string)
		if _, twice := m[key]; twice {
			return nil, ErrRepeatedKey
		}
		if m[key], err = r.value(depth); err != nil {
			return nil, err
		}
		if r.take('}') {
			return m, nil
		}
		if !r.take(',') {
			return nil, ErrSyntax
		}
	}
}

func (r *reader) digits(at int) int {
	for at < len(r.b) && r.b[at] >= '0' && r.b[at] <= '9' {
		at++
	}
	return at
}

func (r *reader) number() (any, error) {
	n := 0
	if r.b[0] == '-' {
		n = 1
	}
	whole := r.digits(n)
	if whole == n || r.b[n] == '0' && whole > n+1 {
		return nil, ErrSyntax
	}
	n = whole
	if n < len(r.b) && r.b[n] == '.' {
		end := r.digits(n + 1)
		if end == n+1 {
			return nil, ErrSyntax
		}
		n = end
	}
	if n < len(r.b) && (r.b[n] == 'e' || r.b[n] == 'E') {
		n++
		if n < len(r.b) && (r.b[n] == '+' || r.b[n] == '-') {
			n++
		}
		end := r.digits(n)
		if end == n {
			return nil, ErrSyntax
		}
		n = end
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	if n == whole {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v, nil
		}
	}
	return Number(s), nil
}

func (r *reader) text() (any, error) {
	if len(r.b) == 0 || r.b[0] != '"' {
		return nil, ErrSyntax
	}
	r.b = r.b[1:]
	var out []byte
	for len(r.b) > 0 {
		c := r.b[0]
		switch {
		case c == '"':
			r.b = r.b[1:]
			return string(out), nil
		case c < ' ':
			return nil, ErrSyntax
		case c == '\\':
			ch, ok := r.escape()
			if !ok {
				return nil, ErrSyntax
			}
			out = utf8.AppendRune(out, ch)
		default:
			ch, n := utf8.DecodeRune(r.b)
			r.altered = r.altered || ch == utf8.RuneError && n == 1
			out = utf8.AppendRune(out, ch)
			r.b = r.b[n:]
		}
	}
	return nil, ErrSyntax
}

func (r *reader) escape() (rune, bool) {
	if len(r.b) < 2 {
		return 0, false
	}
	c := r.b[1]
	if c == 'u' {
		ch, ok := r.unit()
		if !ok {
			return 0, false
		}
		r.b = r.b[6:]
		if !utf16.IsSurrogate(ch) {
			return ch, true
		}
		if low, ok := r.unit(); ok {
			if pair := utf16.DecodeRune(ch, low); pair != utf8.RuneError {
				r.b = r.b[6:]
				return pair, true
			}
		}
		r.altered = true
		return utf8.RuneError, true
	}
	r.b = r.b[2:]
	switch c {
	case '"', '\\', '/':
		return rune(c), true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	}
	return 0, false
}

// unit is the UTF-16 unit of the escape that is next, which stays in place.
func (r *reader) unit() (rune, bool) {
	if len(r.b) < 6 || r.b[0] != '\\' || r.b[1] != 'u' {
		return 0, false
	}
	var v rune
	for _, c := range r.b[2:6] {
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, false
		}
		v = v<<4 | rune(c)
	}
	return v, true
}
