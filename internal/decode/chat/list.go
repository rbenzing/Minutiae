package chat

import "github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"

// maxListBytes bounds the text of a List: JSON writes a control byte as six, so a record with several of the largest lists
// must stay far below its own limit.
const maxListBytes = 256 << 10

// Short is b as a text of at most limit bytes; raw.text_flags lists field when it was altered or cut.
func Short(raw map[string]any, field string, b []byte, limit int) string {
	if len(b) > limit {
		b = b[:limit]
		rowcell.ListIn(raw, "text_flags", field)
	}
	return rowcell.CleanField(raw, field, b)
}

// List collects the entries of a list in raw: as many as a record holds, and how many there are.
type List struct {
	Total int
	out   []any
	held  int
}

// Full says that a further entry is only counted.
func (l *List) Full() bool { return l.held > maxListBytes || len(l.out) == rowcell.MaxList }

// Add adds v, a text or an object. An entry that could not be read, "", is only counted.
func (l *List) Add(v any) {
	l.Total++
	if v == "" {
		return
	}
	d, _ := v.(map[string]any)
	s, _ := v.(string)
	if l.held += rowcell.TextLen(d) + len(s); l.Full() {
		l.held = maxListBytes + 1 // nothing after the first that is left out
		return
	}
	l.out = append(l.out, v)
}

// Put states the list under key, and its length when some are left out.
func (l *List) Put(raw map[string]any, key string) {
	if l.Total > 0 {
		raw[key] = l.out
	}
	if l.Total > len(l.out) {
		raw[key+"_total"] = int64(l.Total)
	}
}
