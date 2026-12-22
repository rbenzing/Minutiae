package hashsets

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"  //nolint:gosec // the size of a hash the manifest stores
	"crypto/sha1" //nolint:gosec // the size of a hash reference sets hold
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxLine is the longest line of a list, in bytes; a longer one is refused, never cut.
const maxLine = 64 << 10

// maxNamed is the most bad lines an ErrBadSet names; the rest are counted.
const maxNamed = 20

// ctxEvery is how many lines are read between two looks at the context.
const ctxEvery = 4096

// ErrBadSet: the list cannot be compared as a whole (a line that is no entry, no entry at all, only SHA-1).
var ErrBadSet = errors.New("hashsets: bad hash set")

// entry is one line of a list. Its slices are valid until the next line is read.
type entry struct {
	line              int64
	sha256            [sha256.Size]byte
	md5               [md5.Size]byte
	hasSHA256, hasMD5 bool // neither: the entry holds only a SHA-1
	name              []byte
}

const badQuote = "a quote that is not closed, or text after a closing quote"

// columns are the fields of a CSV list by their index; -1 is a column the list does not have. n is how many the header has.
type columns struct{ sha256, md5, sha1, name, n int }

type counter int64

func (c *counter) Write(p []byte) (int, error) { *c += counter(len(p)); return len(p), nil }

// readList gives every entry of a list to visit and fills the identity and the counts of s. The list is read as a stream:
// nothing of it is kept.
func readList(ctx context.Context, r io.Reader, s *Set, visit func(entry)) error {
	h := sha256.New()
	var size counter
	br := bufio.NewReaderSize(io.TeeReader(r, io.MultiWriter(h, &size)), maxLine)
	var (
		cols   *columns // nil: digest lines
		begun  bool     // the first line that is neither blank nor a comment was read
		fields [][]byte
		bad    []string
		badN   int
	)
	refuse := func(why string) {
		if badN++; badN <= maxNamed {
			bad = append(bad, fmt.Sprintf("line %d: %s", s.Lines, why))
		}
	}
	for {
		if s.Lines%ctxEvery == 0 && ctx.Err() != nil {
			return fmt.Errorf("hashsets: %s: %w", s.Name, ctx.Err())
		}
		line, err := br.ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("hashsets: read %s: %w", s.Name, err)
		}
		last := errors.Is(err, io.EOF)
		if last && len(line) == 0 {
			break
		}
		s.Lines++
		if errors.Is(err, bufio.ErrBufferFull) {
			refuse(fmt.Sprintf("longer than %d bytes; the rest of the list was not read", maxLine))
			break
		}
		if s.Lines == 1 {
			if bytes.HasPrefix(line, []byte("\xff\xfe")) || bytes.HasPrefix(line, []byte("\xfe\xff")) {
				return fmt.Errorf("%w: %s: the list is UTF-16; save it as UTF-8 or ASCII", ErrBadSet, s.Name)
			}
			line = bytes.TrimPrefix(line, []byte("\ufeff"))
		}
		line = bytes.TrimSpace(line)
		if bytes.IndexByte(line, '\r') >= 0 { // it may end a line, and what follows may be an entry
			refuse("a carriage return inside the line; save the list with LF or CRLF line ends")
			continue
		}
		switch {
		case len(line) == 0 || cols == nil && line[0] == '#':
		case !begun:
			begun = true
			if _, why := digestLine(line); why != "" {
				var whole bool
				fields, whole = splitCSV(bytes.Clone(line), fields[:0])
				if cols, err = header(fields); err != nil {
					return fmt.Errorf("%w: %s: line %d: %w", ErrBadSet, s.Name, s.Lines, err)
				}
				if cols != nil {
					if !whole {
						refuse(badQuote)
					}
					break
				}
			}
			fallthrough
		default:
			var e entry
			var why string
			if cols == nil {
				e, why = digestLine(line)
			} else {
				var whole bool
				if fields, whole = splitCSV(line, fields[:0]); whole {
					e, why = cols.entry(fields)
				} else {
					why = badQuote
				}
			}
			if why != "" {
				refuse(why)
				break
			}
			e.line = s.Lines
			s.Entries++
			switch {
			case e.hasSHA256:
				s.WithSHA256++
			case e.hasMD5:
				s.MD5Only++
			default:
				s.SHA1Only++
			}
			visit(e)
		}
		if last {
			break
		}
	}
	switch {
	case badN > 0:
		msg := strings.Join(bad, "; ")
		if badN > len(bad) {
			msg += fmt.Sprintf("; and %d more", badN-len(bad))
		}
		return fmt.Errorf("%w: %s: %s", ErrBadSet, s.Name, msg)
	case s.Entries == 0:
		return fmt.Errorf("%w: %s: the list holds no entry", ErrBadSet, s.Name)
	case s.SHA1Only == s.Entries:
		return fmt.Errorf("%w: %s: the list holds only SHA-1, and a case holds SHA-256 and MD5: nothing can be compared", ErrBadSet, s.Name)
	}
	s.Size, s.SHA256 = int64(size), hex.EncodeToString(h.Sum(nil))
	return nil
}

// header reads fields as the first line of a CSV list, or gives nil when no field names a hash.
func header(fields [][]byte) (*columns, error) {
	c := columns{-1, -1, -1, -1, len(fields)}
	for i, f := range fields {
		var at *int
		switch strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(string(f))) {
		case "sha256":
			at = &c.sha256
		case "md5":
			at = &c.md5
		case "sha1":
			at = &c.sha1
		case "filename", "name":
			at = &c.name
		default:
			continue
		}
		if *at >= 0 {
			return nil, fmt.Errorf("the header names the column %q twice", f)
		}
		*at = i
	}
	if c.sha256 < 0 && c.md5 < 0 && c.sha1 < 0 {
		return nil, nil //nolint:nilnil // no header is no error
	}
	return &c, nil
}

// entry reads one row of a CSV list; why says why it is none.
func (c *columns) entry(fields [][]byte) (e entry, why string) {
	// A row of another shape is damaged: a hash may be missing, or have moved to a cell nobody reads.
	if len(fields) <= max(c.sha256, c.md5, c.sha1) {
		return e, "the row ends before the last hash column"
	}
	for _, f := range fields[min(c.n, len(fields)):] {
		if len(bytes.TrimSpace(f)) > 0 {
			return e, "more cells than the header has; a name with a comma needs quotes"
		}
	}
	cell := func(i int) []byte {
		if i < 0 || i >= len(fields) {
			return nil
		}
		return bytes.TrimSpace(fields[i])
	}
	some := false
	for _, x := range []struct {
		at   int
		name string
		dst  []byte
		has  *bool
	}{
		{c.sha256, "SHA-256", e.sha256[:], &e.hasSHA256},
		{c.md5, "MD5", e.md5[:], &e.hasMD5},
		{c.sha1, "SHA-1", make([]byte, sha1.Size), new(bool)},
	} {
		v := cell(x.at)
		if len(v) == 0 {
			continue
		}
		if !decode(x.dst, v) {
			return e, "the cell of the " + x.name + " column is not one"
		}
		*x.has, some = true, true
	}
	if !some {
		return e, "no hash"
	}
	e.name = cell(c.name)
	return e, ""
}

// digestLine reads a digest and, after white space, an optional name, as the usual checksum programs write them.
func digestLine(line []byte) (e entry, why string) {
	line = bytes.TrimPrefix(line, []byte(`\`)) // the mark of a name with escapes
	digest := line
	if i := bytes.IndexAny(line, " \t"); i >= 0 {
		digest = line[:i]
		e.name = bytes.TrimPrefix(bytes.TrimLeft(line[i:], " \t"), []byte("*"))
	}
	ok := false
	switch len(digest) {
	case hex.EncodedLen(sha256.Size):
		ok = decode(e.sha256[:], digest)
		e.hasSHA256 = ok
	case hex.EncodedLen(md5.Size):
		ok = decode(e.md5[:], digest)
		e.hasMD5 = ok
	case hex.EncodedLen(sha1.Size):
		var d [sha1.Size]byte
		ok = decode(d[:], digest)
	}
	if !ok {
		return e, "does not start with an MD5, SHA-1 or SHA-256 in hex"
	}
	return e, ""
}

// decode reads src, hex digits of either case, into dst and says whether it was exactly that.
func decode(dst, src []byte) bool {
	if len(src) != hex.EncodedLen(len(dst)) {
		return false
	}
	_, err := hex.Decode(dst, src)
	return err == nil
}

// splitCSV appends the fields of one CSV line to out; it edits line. A quote inside a quoted field is written twice. whole is
// false when a quote is never closed or more than white space follows a closing one: a field may then hold others.
func splitCSV(line []byte, out [][]byte) (fields [][]byte, whole bool) {
	whole = true
	for {
		if len(line) == 0 || line[0] != '"' {
			i := bytes.IndexByte(line, ',')
			if i < 0 {
				return append(out, line), whole
			}
			out, line = append(out, line[:i]), line[i+1:]
			continue
		}
		end, n := 1, 1 // line[1:n] is the field with each doubled quote made one
		for end < len(line) {
			if line[end] == '"' {
				if end+1 >= len(line) || line[end+1] != '"' {
					break
				}
				end++
			}
			line[n] = line[end]
			end, n = end+1, n+1
		}
		out = append(out, line[1:n])
		if end == len(line) {
			return out, false
		}
		rest := line[end+1:]
		i := bytes.IndexByte(rest, ',')
		if i < 0 {
			return out, whole && len(bytes.TrimSpace(rest)) == 0
		}
		whole = whole && len(bytes.TrimSpace(rest[:i])) == 0
		line = rest[i+1:]
	}
}
