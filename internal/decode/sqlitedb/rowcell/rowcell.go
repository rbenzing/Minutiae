// Package rowcell reads the cells and joins of application tables for the parsers: a value that cannot be read is listed
// as unknown and a join that cannot be decided says so, never an absence.
package rowcell

import (
	"errors"
	"maps"
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The limits of what one record holds.
const (
	MaxText = 256 << 10 // bytes of text kept; the rest is flagged
	MaxList = 1000      // entries of a list in one record; the total is stated
	MaxAddr = 1024      // the message contract's limit for an address

	MaxListText = 2 << 20 // bytes of text in a list of one record; the entries left out are counted
)

// JoinState is the answer of a join: never "no rows" for what is really unknown.
type JoinState int

// The states of a join.
const (
	Joined    JoinState = iota // decided; there may be no row
	Undecided                  // an undecidable key, a lossy index, an unreadable table
)

// joinFailure turns the errors that say "this join is unknown" into a state. A table this version lacks holds no row:
// the tables that must exist are checked before the first row. Every other error is fatal.
func joinFailure(err error) (JoinState, error) {
	var us *sqlitedb.UnsupportedSchemaError
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return Joined, nil
	case errors.As(err, &us), errors.Is(err, sqlitedb.ErrKeyUndecidable):
		return Undecided, nil
	}
	return Joined, err
}

// GetRow is the row of table with the rowid id, nil when there is none.
func GetRow(m parse.MapContext, table string, id int64) (parse.Row, JoinState, error) {
	r, found, err := m.Get(table, id)
	if err != nil {
		st, ferr := joinFailure(err)
		return nil, st, ferr
	}
	if !found {
		return nil, Joined, nil
	}
	return r, Joined, nil
}

// MatchInt returns the rows of table whose column col equals id, in rowid order.
func MatchInt(m parse.MapContext, table, col string, id int64) ([]parse.Row, JoinState, error) {
	rows, short, err := rowrun.Match(m, table, col, id)
	if err != nil {
		st, ferr := joinFailure(err)
		return nil, st, ferr
	}
	if short {
		return nil, Undecided, nil
	}
	return rows, Joined, nil
}

// undecidedHits is what *sqlitedb.Context offers beside parse.MapContext.
type undecidedHits interface {
	UndecidedHits(table, col string) int64
}

// MatchText is MatchInt for a TEXT key.
func MatchText(m parse.MapContext, table, col string, key []byte) ([]parse.Row, JoinState, error) {
	return MatchKey(m, table, col, sqlitedb.LiteralTextKey(key))
}

// MatchKey is MatchInt for any key.
func MatchKey(m parse.MapContext, table, col string, key parse.JoinKey) ([]parse.Row, JoinState, error) {
	j, _ := m.(undecidedHits)
	hits := func() int64 {
		if j == nil {
			return 0
		}
		return j.UndecidedHits(table, col)
	}
	before := hits()
	rows, err := m.Match(table, col, key)
	if err != nil {
		st, ferr := joinFailure(err)
		return nil, st, ferr
	}
	if hits() > before {
		return nil, Undecided, nil
	}
	return rows, Joined, nil
}

// Cells reads the cells of one row. A cell of another class or an unreadable one is listed in unknown, never read as
// absent.
type Cells struct {
	Row     parse.Row
	Cols    rowrun.Cols
	Raw     map[string]any
	Unknown map[string]any
	Prefix  string // "" for the mapped table, "<table>." for a joined row
}

// Int is an integer; ok is false for none.
func (c Cells) Int(name string) (int64, bool) {
	v, k := rowrun.IntCell(c.Row, c.Cols.At(name))
	rowrun.Flag(c.Unknown, c.Row, c.Prefix+name, c.Cols.At(name), k)
	return v, k == rowrun.CellValue
}

// Bytes is the text as stored.
func (c Cells) Bytes(name string) []byte {
	v, k := rowrun.TextCell(c.Row, c.Cols.At(name))
	rowrun.Flag(c.Unknown, c.Row, c.Prefix+name, c.Cols.At(name), k)
	if k != rowrun.CellValue {
		return nil
	}
	return v
}

// Text is a cleaned text; an altered or cut one is listed in raw.text_flags under field.
func (c Cells) Text(name string) string { return c.TextAs(name, c.Prefix+name) }

// TextAs is Text with another name in raw.text_flags.
func (c Cells) TextAs(name, field string) string { return CleanField(c.Raw, field, c.Bytes(name)) }

// StateTooLong is the state of an identifier over the contract's limit.
const StateTooLong = "too-long"

// Ident is the text of an identifier. One over the contract's limit is not returned: a cut one would name another thing.
func Ident(b []byte) (id string, ok bool) {
	id = common.CleanText(b, MaxText).Text
	if len(b) > MaxAddr || len(id) > MaxAddr {
		return "", false
	}
	return id, true
}

// IDText is Ident of a column; raw states one that is too long under key.
func (c Cells) IDText(name, key string) string {
	b := c.Bytes(name)
	id, ok := Ident(b)
	if !ok {
		c.Raw[key+"_state"], c.Raw[key+"_len"] = StateTooLong, int64(len(b))
	}
	return id
}

// Blob is a BLOB as stored.
func (c Cells) Blob(name string) []byte {
	col := c.Cols.At(name)
	if col < 0 || c.Row.IsNull(col) {
		return nil
	}
	b, ok := c.Row.Blob(col)
	if !ok {
		k := rowrun.CellUnknown
		if st := rowrun.StateOf(c.Row, col); st == sqlitedb.StatePresent || st == sqlitedb.StateDefaulted {
			k = rowrun.CellOther
		}
		rowrun.Flag(c.Unknown, c.Row, c.Prefix+name, col, k)
	}
	return b
}

// Kept copies integers into raw as stored, unless they hold the idle value of these columns (0 or -1).
func (c Cells) Kept(names ...string) {
	for _, n := range names {
		if v, ok := c.Int(n); ok && v != 0 && v != -1 {
			c.Raw[n] = v
		}
	}
}

// Time reads a time in milliseconds: the stored value is in raw, with its status when it is not a time.
func (c Cells) Time(name string) *records.Time {
	v, ok := c.Int(name)
	if !ok {
		return nil
	}
	in := rowrun.MillisFrom1973(v)
	in.Record(c.Raw, name)
	if !in.Valid() {
		return nil
	}
	return &records.Time{T: in.T}
}

// CleanField is b as text that can stand in a record; raw.text_flags lists field when it was altered or cut.
func CleanField(raw map[string]any, field string, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	cl := common.CleanText(b, MaxText)
	if len(cl.Flags) > 0 {
		ListIn(raw, "text_flags", field)
	}
	return cl.Text
}

// ListIn adds v to the sorted list raw[key], once.
func ListIn(raw map[string]any, key, v string) {
	cur, _ := raw[key].([]any)
	i, found := slices.BinarySearchFunc(cur, v, func(e any, t string) int {
		s, _ := e.(string)
		switch {
		case s < t:
			return -1
		case s > t:
			return 1
		}
		return 0
	})
	if !found {
		raw[key] = slices.Insert(cur, i, any(v))
	}
}

// Compare orders two integers.
func Compare(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// TextLen is the bytes of text directly in m.
func TextLen(m map[string]any) (n int) {
	for _, v := range m {
		s, _ := v.(string)
		n += len(s)
	}
	return n
}

// Merge adds what a kept answer states to the raw object and the unknown columns of a record.
func Merge(raw, unknown, d, u map[string]any) {
	for k, v := range d {
		if list, ok := v.([]any); ok && (k == "text_flags" || k == "join_undecided") {
			for _, e := range list {
				s, _ := e.(string)
				ListIn(raw, k, s)
			}
			continue
		}
		raw[k] = v
	}
	maps.Copy(unknown, u)
}

// UndecidedJoin states in raw.join_undecided that a join with table has no answer.
func UndecidedJoin(raw map[string]any, table string) { ListIn(raw, "join_undecided", table) }

// PutText sets key unless v is empty.
func PutText(m map[string]any, key, v string) {
	if v != "" {
		m[key] = v
	}
}

// SetBody puts a cleaned body into the typed message.
func SetBody(msg *message.Message, c common.Cleaned) {
	msg.BodyFlags = c.Flags
	if c.Truncated {
		t, n := true, int64(c.TotalBytes)
		msg.BodyTruncated, msg.BodyTotalBytes = &t, &n
	}
	msg.BodyRawB64, msg.BodyRawSHA256 = c.RawB64, c.RawSHA256
	if c.RawB64 != "" || c.RawSHA256 != "" {
		n := int64(c.RawLen)
		msg.BodyRawLen = &n
	}
	msg.TextSource = message.TextSourceText
}

// Names are the names of columns.
func Names(specs []parse.ColumnSpec) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.Name
	}
	return out
}

// Column is one column of a mapping.
func Column(name, affinity string, required bool) parse.ColumnSpec {
	return parse.ColumnSpec{Name: name, Affinity: affinity, Required: required}
}

// Columns are columns of one affinity.
func Columns(affinity string, required bool, list ...string) []parse.ColumnSpec {
	out := make([]parse.ColumnSpec, len(list))
	for i, n := range list {
		out[i] = Column(n, affinity, required)
	}
	return out
}
