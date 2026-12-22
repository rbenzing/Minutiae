package report

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/records"
)

// buildComms makes the communication summary (a variable so a test can make it fail).
var buildComms = comms.Build

var (
	addressCols = []string{
		"address", "kind", "messages (from, to, member)", "thread only", "calls (in, out, missed)", "first", "last", "not live", "names",
	}
	addressTableCols = []string{
		"address", "kind", "messages", "from", "to", "member", "thread only", "in", "out", "unknown direction", "calls", "calls in",
		"calls out", "calls unknown direction", "missed", "call seconds", "calls without duration", "channels", "first", "last",
		"times of unknown zone", "untimed", "not live", "names", "more names",
	}
	linkCols      = []string{"address a", "address b", "conversations", "not live"}
	linkTableCols = linkCols
)

// addressItem is one address as a communication page shows it.
type addressItem struct {
	Address, Kind, Messages, Calls, First, Last, Names string
	ThreadOnly, NotLive                                int64
}

// linkItem is one link as a communication page shows it.
type linkItem struct {
	A, B                   string
	Conversations, NotLive int64
}

func keep(s string) string { return s }

func instantText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return records.Time{T: *t}.Display()
}

func n64(n int64) string { return strconv.FormatInt(n, 10) }

// writeComms writes the communication summary of the report's records: its addresses and its links, each as pages and a
// table. A summary past its bounds is not made, and the overview says so; it does not fail the report.
func (w *writer) writeComms(ctx context.Context, ov *overview) error {
	s, err := buildComms(ctx, w.r, w.o.Filter, comms.Options{})
	if errors.Is(err, comms.ErrTooLarge) {
		ov.CommsNote = "The communication summary was not made: " + strings.TrimPrefix(err.Error(), "comms: ") + "."
		return nil
	}
	if err != nil {
		return err
	}
	ov.CommsTotals = []field{
		{"Messages read", n64(s.Messages)},
		{"Calls read", n64(s.Calls)},
		{"Messages with no known parties", n64(s.MessagesNoParties)},
		{"Calls with no address", n64(s.CallsNoAddress)},
		{"Conversations too large to link (more than 256 members)", n64(s.LargeConversations)},
	}
	addrs, err := writeEntries(w, "Addresses", "", "comms", "addresses", "address", "csv/comms-addresses.csv", addressCols, addressTableCols, s.Addresses,
		func(a comms.Address) (any, []string) {
			// a page clips long text (comms.Clip); the table keeps it whole
			it := addressItem{
				Address: comms.Clip(a.Address), Kind: a.Kind, ThreadOnly: a.ThreadOnly, NotLive: a.NotLive, Names: a.NamesText(comms.Clip),
				Messages: n64(a.Messages) + " (" + n64(a.From) + ", " + n64(a.To) + ", " + n64(a.Member) + ")",
				Calls:    n64(a.Calls) + " (" + n64(a.CallsIn) + ", " + n64(a.CallsOut) + ", " + n64(a.CallsMissed) + ")",
				First:    instantText(a.First), Last: instantText(a.Last),
			}
			return it, []string{
				a.Address, a.Kind, n64(a.Messages), n64(a.From), n64(a.To), n64(a.Member), n64(a.ThreadOnly), n64(a.MessagesIn),
				n64(a.MessagesOut), n64(a.MessagesUnknownDir), n64(a.Calls), n64(a.CallsIn), n64(a.CallsOut), n64(a.CallsUnknownDir),
				n64(a.CallsMissed), strconv.FormatFloat(a.CallSeconds, 'f', -1, 64), n64(a.CallsNoDuration), a.ChannelsText(keep),
				it.First, it.Last, n64(a.UnplacedTimes), n64(a.Untimed), n64(a.NotLive), a.NamesText(keep), n64(a.NamesMore),
			}
		})
	if err != nil {
		return err
	}
	links, err := writeEntries(w, "Links", "", "comms", "links", "link", "csv/comms-links.csv", linkCols, linkTableCols, s.Links,
		func(l comms.Link) (any, []string) {
			it := linkItem{A: comms.Clip(l.A), B: comms.Clip(l.B), Conversations: l.Conversations, NotLive: l.NotLive}
			return it, []string{l.A, l.B, n64(l.Conversations), n64(l.NotLive)}
		})
	if err != nil {
		return err
	}
	ov.Comms = []listed{addrs, links}
	return nil
}

// writeEntries writes items as numbered pages of the entry template in folder dir and as one table; show gives each item's page entry
// and table row.
func writeEntries[T any](w *writer, title, note, dir, name, entry, table string, cols, tableCols []string, items []T, show func(T) (any, []string)) (l listed, err error) {
	l = listed{Title: title, Count: int64(len(items)), Table: table}
	csv, err := newTable(w.f, table, tableCols)
	if err != nil {
		return l, err
	}
	defer func() { err = errors.Join(err, csv.Close()) }()
	head := w.head(title, name)
	head.Total, head.Cols, head.Note = int64(len(items)), cols, note
	p := newPages(w.f, dir+"/"+name, entry, head)
	defer func() { err = errors.Join(err, p.end()) }()
	l.Page = p.first()
	for _, it := range items {
		entryItem, row := show(it)
		if err := p.add(entryItem); err != nil {
			return l, err
		}
		if err := csv.add(row); err != nil {
			return l, err
		}
	}
	return l, p.Close()
}
