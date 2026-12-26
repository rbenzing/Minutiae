package instagram

import (
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/decode/ts"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// app is the channel of the records and the prefix of addresses.
const app = "instagram"

// The names of the item types in raw.item_type; Android stores them, iOS has numbers of its own.
const (
	typeText   = "text"
	typeMedia  = "media"
	typeCall   = "video_call_event"
	typeAction = "action_log"
)

const (
	stateNotRead    = "not-read" // the content is there and this parser does not know its form
	stateNoText     = "no-text"  // a text message or a notice without its text
	statePartly     = keyed.StateDamaged
	stateUnreadable = "unreadable"    // the text or archive of the item cannot be decoded
	stateNoThread   = "no-thread-row" // the conversation of a message is not in the database
)

// item is a decoded message, whichever phone it was on.
type item struct {
	Sender     string
	Type       string
	Text       string
	Media      *media
	Call       *event
	Reactions  []reaction // the first of them
	Reacted    int
	Quote      *quote
	ContentOff bool // the type is not one this parser reads
}

// media is a picture: the app keeps its address on the server, not the file.
type media struct {
	ID, Kind, URL string
	Width, Height int64 // of the original, 0 when not stated
}

type event struct {
	ID, Event, Kind, Description string
	AudioOnly, DidJoin           *bool
	EndTime                      int64 // Unix seconds, 0 for none
}

type reaction struct {
	User, Emoji string
	At          *records.Time
	Invalid     bool // the time is none
}

type quote struct{ ID, Sender, Text string }

// micros reads a time in microseconds since 1970: the stored value is in raw, with its status when it is not a time.
func micros(raw map[string]any, key string, v int64) *records.Time {
	raw[key] = v
	t, ok := ts.UnixMicros(v)
	if !ok || v < 100_000_000_000_000 { // before 1973-03-03: a value in another unit, or none
		st := ts.Classify(ts.KindUnixMicros, v)
		if st == ts.StatusValid {
			st = ts.StatusInvalid
		}
		raw[key+"_status"] = st.String()
		return nil
	}
	return &records.Time{T: t}
}

// cocoa reads an NSDate, which counts seconds since 2001 with fractions: to the microsecond, the unit the server uses.
func cocoa(sec float64) (*records.Time, bool) {
	if ts.ClassifyFloat(ts.KindCocoaSeconds, sec) != ts.StatusValid {
		return nil, false
	}
	t, ok := ts.UnixMicros(int64(math.Round(sec*1e6)) + 978_307_200_000_000)
	return &records.Time{T: t}, ok
}

// build turns the item of a row into its record. base holds what the columns say.
func (it item) build(base chat.Base, guid string, th chat.Thread) records.Record {
	raw := base.Raw
	rowcell.PutText(raw, "item_type", rowcell.CleanField(raw, "item_type", []byte(it.Type)))
	from := th.Sender(it.Sender)
	if it.Call != nil {
		return it.Call.build(base, guid, from, th)
	}
	m := chat.Message{Base: base, Kind: message.KindUnknown, GUID: guid, From: from, Thread: th, Text: []byte(it.Text)}
	switch it.Type {
	case typeText:
		m.Kind = message.KindText
	case typeMedia:
		m.Kind = message.KindMedia
	case typeAction:
		m.Kind = message.KindSystem
	}
	switch {
	case it.ContentOff:
		raw["content_state"] = stateNotRead
	case raw[chat.RawState] == nil && it.Text == "" && (it.Type == typeText || it.Type == typeAction):
		raw["content_state"] = stateNoText
	}
	if md := it.Media; md != nil {
		d := map[string]any{}
		rowcell.PutText(d, "id", rowcell.CleanField(raw, "media", []byte(md.ID)))
		rowcell.PutText(d, "type", rowcell.CleanField(raw, "media", []byte(md.Kind)))
		if md.Width > 0 && md.Height > 0 {
			d["width"], d["height"] = md.Width, md.Height
		}
		if url := rowcell.CleanField(raw, "media", []byte(md.URL)); url != "" {
			d["state"] = "on-server" // the address names no file of the phone
			m.Attachments = []message.Attachment{{SourceRef: url}}
		}
		raw["media"] = d
	}
	if it.Reacted > 0 {
		list, held := []any{}, 0
		for _, r := range it.Reactions {
			d := map[string]any{}
			rowcell.PutText(d, "user_id", rowcell.CleanField(raw, "reactions", []byte(r.User)))
			rowcell.PutText(d, "emoji", rowcell.CleanField(raw, "reactions", []byte(r.Emoji)))
			if held += rowcell.TextLen(d); held > rowcell.MaxListText {
				break
			}
			if r.At != nil {
				d["time"] = r.At.T.Format("2006-01-02T15:04:05.999999Z")
			}
			if r.Invalid {
				d["time_status"] = ts.StatusInvalid.String()
			}
			list = append(list, d)
		}
		raw["reactions"], raw["reactions_total"] = list, int64(it.Reacted)
	}
	if q := it.Quote; q != nil {
		d := map[string]any{}
		rowcell.PutText(d, "guid", rowcell.CleanField(raw, "quote", []byte(q.ID)))
		rowcell.PutText(d, "sender_id", rowcell.CleanField(raw, "quote", []byte(q.Sender)))
		rowcell.PutText(d, "text", rowcell.CleanField(raw, "quote", []byte(q.Text)))
		raw["quote"] = d
		m.TargetGUID, _ = rowcell.Ident([]byte(q.ID))
	}
	return m.Record()
}

// build is the record of one event of a call. Who took part is known of the local user only: an incoming call they
// joined was answered.
func (ev event) build(base chat.Base, guid string, from *chat.Person, th chat.Thread) records.Record {
	raw := base.Raw
	rowcell.PutText(raw, "guid", cleanID(guid))
	rowcell.PutText(raw, "description", rowcell.CleanField(raw, "description", []byte(ev.Description)))
	c := chat.Call{Base: base, ID: ev.ID, Event: ev.Event, Kind: ev.Kind, Outcome: call.OutcomeUnknown, From: from, Thread: th}
	if ev.AudioOnly != nil {
		raw["audio_only"] = *ev.AudioOnly
	}
	if ev.DidJoin != nil {
		raw["did_join"] = *ev.DidJoin
	}
	if ev.EndTime != 0 {
		raw["call_end_time"] = ev.EndTime
	}
	if in := rowrun.Seconds(ev.EndTime); ev.Event == chat.EventEnd && ev.EndTime != 0 && in.Valid() {
		c.Time = &records.Time{T: in.T}
	}
	return c.Record()
}

func cleanID(s string) string {
	id, _ := rowcell.Ident([]byte(s))
	return id
}

// conversation is a decoded thread row.
type conversation struct {
	Thread    chat.Thread
	Owner     string
	People    chat.Roster    // everyone the row names: the members, who left, who invited
	State     string         // why it is not all known
	Unknown   map[string]any // the columns of the row that could not be read
	Undecided bool           // the join has no answer
	NoRow     bool
}

// named collects the people of a conversation.
type named struct{ members, all chat.Roster }

// finish puts what was read into cv. ok says that every part had its form.
func (n named) finish(cv *conversation, listed, ok bool) {
	cv.Thread.People, cv.Thread.Total, cv.Thread.Known = n.members.People, n.members.Total+n.members.Unnamed, listed && n.members.Unnamed == 0
	cv.People = n.all
	if cv.State == "" && (!listed || !ok || n.all.Unnamed > 0) {
		cv.State = statePartly
	}
}

// contacts are the records of the people of a thread row.
func (cv conversation) contacts(m parse.MapContext, row parse.Row) ([]records.Record, error) {
	var out []records.Record
	for _, p := range cv.People.People {
		base, err := newBase(m, row, tblThreads)
		if err != nil {
			return nil, err
		}
		base.Owner = cv.Owner
		cv.state(base)
		if cv.People.Total > len(cv.People.People) {
			base.Raw["people_total"] = int64(cv.People.Total)
		}
		if cv.People.Unnamed > 0 {
			base.Raw["unnamed_people"] = int64(cv.People.Unnamed)
		}
		if rec, ok := chat.Contact(base, p); ok {
			out = append(out, rec)
		}
	}
	switch {
	case len(out) > 0:
		return out, nil
	case cv.State != "":
		return nil, rowrun.Unmappable("the thread cannot be read (%s)", cv.State)
	}
	return nil, rowrun.Unmappable("the thread names nobody")
}

// state states in the record what is not known of the conversation.
func (cv conversation) state(base chat.Base) {
	raw := base.Raw
	maps.Copy(base.Unknown, cv.Unknown)
	switch {
	case cv.Undecided:
		rowcell.UndecidedJoin(raw, tblThreads)
	case cv.NoRow:
		raw["thread_state"] = stateNoThread
	case cv.State != "":
		raw["thread_state"] = cv.State
	}
}

const (
	tblMessages = "messages"
	tblThreads  = "threads"

	maxMemo      = 1024    // conversations kept between rows
	maxMemoBytes = 8 << 20 // and about what they hold
)

// memo keeps the conversations that were read, for the job whose input is in.
type memo struct {
	in      *parse.Input
	threads map[string]conversation
	bytes   int
}

func (e *memo) of(m parse.MapContext) *memo {
	if e.threads == nil || e.in != m.Input() {
		e.in, e.threads, e.bytes = m.Input(), map[string]conversation{}, 0
	}
	return e
}

// keep returns cv with what the records of its messages need, and remembers it.
func (e *memo) keep(key string, cv conversation) conversation {
	cv.Thread, cv.People = cv.Thread.Clean(), chat.Roster{}
	n := len(key) + len(cv.Owner) + cv.Thread.Size()
	if len(e.threads) >= maxMemo || e.bytes+n > maxMemoBytes {
		e.threads, e.bytes = map[string]conversation{}, 0
	}
	e.threads[key] = cv
	e.bytes += n
	return cv
}

func newBase(m parse.MapContext, row parse.Row, table string) (chat.Base, error) {
	place, err := rowrun.Where(m, row)
	return chat.Base{App: app, Place: place, Row: row, Raw: map[string]any{"source_table": table}, Unknown: map[string]any{}}, err
}

func digits(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

// lost says that one of the columns holds something that could not be read: a join by it has no answer.
func lost(unknown map[string]any, cols ...string) bool {
	for _, c := range cols {
		if unknown[c] != nil {
			return true
		}
	}
	return false
}

// putInterop keeps the number of the person in Facebook's messaging, which ties the two apps together.
func putInterop(p *chat.Person, id string) {
	if digits(id) {
		p.Raw = map[string]any{"interop_messaging_user_fbid": strings.Clone(id)}
	}
}
