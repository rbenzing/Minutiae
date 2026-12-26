package iossignal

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

const (
	maxText    = 256 << 10 // bytes of text kept; the rest is flagged
	maxList    = 1000      // entries of a list in one record; the total is stated
	maxAddr    = 1024      // the message contract's limit for an address
	maxMembers = 64        // members of a group, or values of a shared contact, listed in one record

	maxSame     = 64      // rows found by a key that should name one row; with more the join is undecided
	maxListText = 2 << 20 // bytes of text in a list of one record; the entries left out are counted
)

// joinState is the answer of a join: never "no rows" for what is really unknown.
type joinState int

const (
	joined    joinState = iota // decided; there may be no row
	undecided                  // an undecidable key, a lossy index, an unreadable table
)

// joinFailure turns the errors that say "this join is unknown" into a state. A table this version lacks holds no row:
// the tables that must exist are checked before the first row. Every other error is fatal.
func joinFailure(err error) (joinState, error) {
	var us *sqlitedb.UnsupportedSchemaError
	switch {
	case errors.Is(err, sqlitedb.ErrNoSuchTable):
		return joined, nil
	case errors.As(err, &us), errors.Is(err, sqlitedb.ErrKeyUndecidable):
		return undecided, nil
	}
	return joined, err
}

// getRow is the row of table with the rowid id, nil when there is none.
func getRow(m parse.MapContext, table string, id int64) (parse.Row, joinState, error) {
	r, found, err := m.Get(table, id)
	if err != nil {
		st, ferr := joinFailure(err)
		return nil, st, ferr
	}
	if !found {
		return nil, joined, nil
	}
	return r, joined, nil
}

// matchInt returns the rows of table whose column col equals id, in rowid order.
func matchInt(m parse.MapContext, table, col string, id int64) ([]parse.Row, joinState, error) {
	rows, short, err := rowrun.Match(m, table, col, id)
	if err != nil {
		st, ferr := joinFailure(err)
		return nil, st, ferr
	}
	if short {
		return nil, undecided, nil
	}
	return rows, joined, nil
}

// undecidedHits is what *sqlitedb.Context offers beside parse.MapContext.
type undecidedHits interface {
	UndecidedHits(table, col string) int64
}

// matchText is matchInt for a TEXT key, matchKey for any.
func matchText(m parse.MapContext, table, col string, key []byte) ([]parse.Row, joinState, error) {
	return matchKey(m, table, col, sqlitedb.LiteralTextKey(key))
}

func matchKey(m parse.MapContext, table, col string, key parse.JoinKey) ([]parse.Row, joinState, error) {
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
		return nil, undecided, nil
	}
	return rows, joined, nil
}

// cells reads the cells of one row. A cell of another class or an unreadable one is listed in unknown, never read as
// absent.
type cells struct {
	row     parse.Row
	cols    rowrun.Cols
	raw     map[string]any
	unknown map[string]any
	prefix  string // "" for the mapped table, "<table>." for a joined row
}

func (c cells) int(name string) (int64, bool) {
	v, k := rowrun.IntCell(c.row, c.cols.At(name))
	rowrun.Flag(c.unknown, c.row, c.prefix+name, c.cols.At(name), k)
	return v, k == rowrun.CellValue
}

func (c cells) bytes(name string) []byte {
	v, k := rowrun.TextCell(c.row, c.cols.At(name))
	rowrun.Flag(c.unknown, c.row, c.prefix+name, c.cols.At(name), k)
	if k != rowrun.CellValue {
		return nil
	}
	return v
}

// text is a cleaned text; an altered or cut one is listed in raw.text_flags under field.
func (c cells) text(name string) string { return c.textAs(name, c.prefix+name) }

func (c cells) textAs(name, field string) string { return cleanField(c.raw, field, c.bytes(name)) }

const stateTooLong = "too-long"

// ident is the text of an identifier. One over the contract's limit is not returned: a cut one would name another thing.
func ident(b []byte) (id string, ok bool) {
	id = common.CleanText(b, maxText).Text
	if len(b) > maxAddr || len(id) > maxAddr {
		return "", false
	}
	return id, true
}

// idText is ident of a column; raw states one that is too long under key.
func (c cells) idText(name, key string) string {
	b := c.bytes(name)
	id, ok := ident(b)
	if !ok {
		c.raw[key+"_state"], c.raw[key+"_len"] = stateTooLong, int64(len(b))
	}
	return id
}

func (c cells) blob(name string) []byte {
	col := c.cols.At(name)
	if col < 0 || c.row.IsNull(col) {
		return nil
	}
	b, ok := c.row.Blob(col)
	if !ok {
		k := rowrun.CellUnknown
		if st := rowrun.StateOf(c.row, col); st == sqlitedb.StatePresent || st == sqlitedb.StateDefaulted {
			k = rowrun.CellOther
		}
		rowrun.Flag(c.unknown, c.row, c.prefix+name, col, k)
	}
	return b
}

// kept copies integers into raw as stored, unless they hold the idle value of these columns (0 or -1).
func (c cells) kept(names ...string) {
	for _, n := range names {
		if v, ok := c.int(n); ok && v != 0 && v != -1 {
			c.raw[n] = v
		}
	}
}

// time reads a time in milliseconds: the stored value is in raw, with its status when it is not a time.
func (c cells) time(name string) *records.Time {
	v, ok := c.int(name)
	if !ok {
		return nil
	}
	in := rowrun.MillisFrom1973(v)
	in.Record(c.raw, name)
	if !in.Valid() {
		return nil
	}
	return &records.Time{T: in.T}
}

func cleanField(raw map[string]any, field string, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	cl := common.CleanText(b, maxText)
	if len(cl.Flags) > 0 {
		listIn(raw, "text_flags", field)
	}
	return cl.Text
}

// listIn adds v to the sorted list raw[key], once.
func listIn(raw map[string]any, key, v string) {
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

func compare(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// textLen is the bytes of text directly in m.
func textLen(m map[string]any) (n int) {
	for _, v := range m {
		s, _ := v.(string)
		n += len(s)
	}
	return n
}

// merge adds what a kept answer states to the raw object and the unknown columns of a record.
func merge(raw, unknown, d, u map[string]any) {
	for k, v := range d {
		if list, ok := v.([]any); ok && (k == "text_flags" || k == "join_undecided") {
			for _, e := range list {
				s, _ := e.(string)
				listIn(raw, k, s)
			}
			continue
		}
		raw[k] = v
	}
	maps.Copy(unknown, u)
}

func undecidedJoin(raw map[string]any, table string) { listIn(raw, "join_undecided", table) }

func putText(m map[string]any, key, v string) {
	if v != "" {
		m[key] = v
	}
}

// setBody puts a cleaned body into the typed message.
func setBody(msg *message.Message, c common.Cleaned) {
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

func names(specs []parse.ColumnSpec) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.Name
	}
	return out
}

func column(name, affinity string, required bool) parse.ColumnSpec {
	return parse.ColumnSpec{Name: name, Affinity: affinity, Required: required}
}

func columns(affinity string, required bool, list ...string) []parse.ColumnSpec {
	out := make([]parse.ColumnSpec, len(list))
	for i, n := range list {
		out[i] = column(n, affinity, required)
	}
	return out
}
