package snapchat

import (
	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// app is the channel of the records and the prefix of addresses.
const app = "snapchat"

const (
	stateUndecodable = "undecodable"    // the content is not in the form of the application
	statePartly      = "partly-decoded" // what was read is there, something else could not be read
	stateNotRead     = "not-read"       // the content is there and this parser does not know its form
	stateNoText      = "no-text"        // a text message without its text
	stateNoThread    = "no-thread-row"  // the conversation of a message is not in the database
)

func newBase(m parse.MapContext, row parse.Row) (chat.Base, error) {
	place, err := rowrun.Where(m, row)
	return chat.Base{App: app, Place: place, Row: row, Raw: map[string]any{"source_table": row.Table()}, Unknown: map[string]any{}}, err
}

func cellsOf(m parse.MapContext, row parse.Row, specs []parse.ColumnSpec, raw, unknown map[string]any, prefix string) rowcell.Cells {
	return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, row.Table(), rowcell.Names(specs)...), Raw: raw, Unknown: unknown, Prefix: prefix}
}

// joined are the cells of a joined row; what cannot be read is listed in unknown under the name of the table.
func joined(m parse.MapContext, row parse.Row, unknown map[string]any, cols ...string) rowcell.Cells {
	return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, row.Table(), cols...), Raw: map[string]any{}, Unknown: unknown, Prefix: row.Table() + "."}
}

// list collects the entries of a list in raw: as many as a record holds, and how many there are.
type list struct {
	out         []any
	held, total int
}

func (l *list) add(v any) {
	l.total++
	if v == "" { // an entry that could not be read is only counted
		return
	}
	d, _ := v.(map[string]any)
	s, _ := v.(string)
	if l.held += rowcell.TextLen(d) + len(s); l.held > rowcell.MaxListText || len(l.out) == rowcell.MaxList {
		l.held = rowcell.MaxListText + 1 // nothing after the first that is left out
		return
	}
	l.out = append(l.out, v)
}

func (l *list) put(raw map[string]any, key string) {
	if l.total > 0 {
		raw[key] = l.out
	}
	if l.total > len(l.out) {
		raw[key+"_total"] = int64(l.total)
	}
}

// direction is the one of a message from the account sender.
func direction(sender, owner string) string {
	switch {
	case sender == "" || owner == "":
		return message.DirUnknown
	case sender == owner:
		return message.DirOut
	}
	return message.DirIn
}

// status is what the state the app keeps of a message says in the direction it has.
func status(direction, state string) string {
	switch {
	case state == "FAILED":
		return message.StatusFailed
	case state == "PREPARING" || state == "SENDING":
		return message.StatusQueued
	case state == "COMMITTED" && direction == message.DirOut:
		return message.StatusSent
	case state == "COMMITTED" && direction == message.DirIn:
		return message.StatusReceived
	}
	return ""
}

func named(kind string, t *records.Time) []records.NamedTime {
	if t == nil {
		return nil
	}
	return []records.NamedTime{{Kind: kind, Time: *t}}
}
