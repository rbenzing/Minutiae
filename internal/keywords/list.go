// Package keywords searches a case's records for an examiner's list of terms (plan 6C): each line of the
// list is one literal term, the whole list is answered in one snapshot of the full-text index, and every
// term gets its exact hit count and its listed hits with their state. It reads through records.Reader
// and writes nothing.
package keywords

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/records"
)

// MaxListBytes is the largest list file read; a larger one is refused, never cut.
const MaxListBytes = 1 << 20

// maxNamed is the most bad lines an ErrBadList names; the rest are counted.
const maxNamed = 20

// ErrBadList: the list cannot be searched as a whole (a bad line, no term, too many terms, too large).
// Nothing was searched.
var ErrBadList = errors.New("keywords: bad list")

// Entry is one term of a list and the 1-based line it is on.
type Entry struct {
	Line int
	Text string
}

// List is a parsed keyword list and the identity of the file it came from.
type List struct {
	Name      string // the file name as given
	Size      int64  // bytes read
	SHA256    string // of the bytes read, lower-case hex
	Lines     int    // lines in the file
	Substring bool   // every term is a substring term (the trigram index), else a word or phrase
	Terms     []Entry
}

// Records gives the terms as records.Term, in list order.
func (l List) Records() []records.Term {
	out := make([]records.Term, len(l.Terms))
	for i, e := range l.Terms {
		out[i] = records.Term{Text: e.Text, Substring: l.Substring}
	}
	return out
}

// ParseList reads a keyword list: UTF-8 (a leading byte order mark is dropped), one term per line,
// "\n" or "\r\n" line ends, each line trimmed of white space, empty lines skipped (they keep their
// number). There is no comment syntax. Every line that cannot be searched is named with its line
// number and reason, and the whole list is refused (ErrBadList). A read error is returned as is.
func ParseList(name string, r io.Reader, substring bool) (List, error) {
	h := sha256.New()
	data, err := io.ReadAll(io.TeeReader(io.LimitReader(r, MaxListBytes+1), h))
	if err != nil {
		return List{}, fmt.Errorf("keywords: read %s: %w", name, err)
	}
	if len(data) > MaxListBytes {
		return List{}, fmt.Errorf("%w: the list is larger than %d bytes", ErrBadList, MaxListBytes)
	}
	l := List{Name: name, Size: int64(len(data)), SHA256: hex.EncodeToString(h.Sum(nil)), Substring: substring}
	text := bytes.TrimPrefix(data, []byte("\ufeff"))
	lines := strings.Split(string(text), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1] // the end of the last line, not a line of its own
	}
	l.Lines = len(lines)
	var bad []string
	for i, line := range lines {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" {
			continue
		}
		if why := lineProblem(t, substring); why != "" {
			bad = append(bad, fmt.Sprintf("line %d: %s", i+1, why))
			continue
		}
		l.Terms = append(l.Terms, Entry{Line: i + 1, Text: t})
	}
	switch {
	case len(bad) > 0:
		return List{}, badLines(bad)
	case len(l.Terms) == 0:
		return List{}, fmt.Errorf("%w: the list holds no term", ErrBadList)
	case len(l.Terms) > records.MaxTerms:
		return List{}, fmt.Errorf("%w: the list holds %d terms, more than %d", ErrBadList, len(l.Terms), records.MaxTerms)
	}
	return l, nil
}

// lineProblem says why a trimmed line cannot be searched, or "" when it can.
func lineProblem(t string, substring bool) string {
	if !utf8.ValidString(t) {
		return "not UTF-8"
	}
	for _, c := range t {
		if c != '\t' && unicode.IsControl(c) {
			return fmt.Sprintf("a control character (U+%04X)", c)
		}
	}
	if _, err := records.CompileTerms([]records.Term{{Text: t, Substring: substring}}); err != nil {
		return strings.TrimPrefix(err.Error(), "term 1: ")
	}
	return ""
}

func badLines(bad []string) error {
	shown := bad[:min(len(bad), maxNamed)]
	msg := strings.Join(shown, "; ")
	if more := len(bad) - len(shown); more > 0 {
		msg += fmt.Sprintf("; and %d more", more)
	}
	return fmt.Errorf("%w: %s (fix or remove these lines; a term the index cannot hold can be searched alone with records search --scan)",
		ErrBadList, msg)
}
