package messenger

import (
	"maps"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// app is the channel of the records and the prefix of addresses: the accounts are those of Facebook.
const app = "facebook"

const (
	stateNotRead  = "not-read"      // the content is there and this parser does not know its form
	stateNoThread = "no-thread-row" // the conversation is not in the database
	statePerson   = "no-account-row"
	stateNoTarget = "no-message-row" // the message of a reaction is not in the database
)

const (
	maxField = 4 << 10 // bytes of a title, name or type of an attachment
	maxFiles = 64      // attachments, and links, that are read of one message; further ones are counted
)

// conversation is what the database says of a conversation, and of the account the database belongs to.
type conversation struct {
	Thread    chat.Thread
	Owner     string
	State     string
	Undecided []string // the tables whose join has no answer
	Unknown   map[string]any
	Raw       map[string]any
}

func (cv conversation) state(base *chat.Base) {
	base.Owner = cv.Owner
	rowcell.PutText(base.Raw, "thread_state", cv.State)
	for _, t := range cv.Undecided {
		rowcell.UndecidedJoin(base.Raw, t)
	}
	maps.Copy(base.Unknown, cv.Unknown)
	maps.Copy(base.Raw, cv.Raw)
}

// from states who wrote: a person who is no present member shows that the members are not all there were.
func (cv *conversation) from(p chat.Person) *chat.Person {
	p = p.Clean()
	if p.ID != "" && p.ID != cv.Owner {
		known := false
		for _, q := range cv.Thread.People {
			known = known || q.ID == p.ID
		}
		cv.Thread.Known = cv.Thread.Known && known
	}
	return &p
}

// members puts the people into the thread: known says that the list was read whole.
func (cv *conversation) members(people chat.Roster, own, known bool) {
	cv.Thread.People, cv.Thread.Total = people.People, people.Total+people.Unnamed
	cv.Thread.Known = own && known && people.Unnamed == 0 && people.Total > 0
}

// content is what a message holds beside its text.
type content struct {
	files  []message.Attachment
	places []message.Location
	cards  chat.List
	calls  bool // the line of a call
	media  bool
	other  bool // a card of a kind that is not read
}

// file adds a picture or another file, which lies on the server.
func (ct *content) file(raw map[string]any, ref, name, mime []byte, size *int64) {
	a := message.Attachment{Name: chat.Short(raw, "attachments", name, maxField), Mime: chat.Short(raw, "attachments", mime, 255), Size: size}
	if id, ok := rowcell.Ident(ref); ok {
		a.SourceRef = id
	}
	if a.Size != nil && *a.Size < 0 {
		a.Size = nil
	}
	ct.media, ct.files = true, append(ct.files, a)
}

func (ct *content) place(kind string, lat, lon any, address string) {
	l := message.NewLocation(kind, lat, lon)
	l.Address = address
	ct.places = append(ct.places, l)
}

// fill states the content in the message. special says that the row has a kind of its own.
func (ct *content) fill(m *chat.Message, special bool) {
	m.Attachments, m.Locations = ct.files, ct.places
	ct.cards.Put(m.Raw, "attachment_details")
	if len(ct.files) > 0 {
		m.Raw["media_state"] = "on-server" // the names are the server's, not those of files on the phone
	}
	switch {
	case special:
	case ct.calls:
		m.Kind = message.KindSystem
		m.Raw["item_type"] = "call"
	case ct.media || len(ct.places) > 0:
		m.Kind = message.KindMedia
	case len(m.Text) > 0:
		m.Kind = message.KindText
	}
	if ct.other || !special && m.Kind == message.KindUnknown {
		m.Raw["content_state"] = stateNotRead
	}
}

// pair reads "<latitude>,<longitude>"; a part that is no number is no position.
func pair(s string) (lat, lon any) {
	a, b, ok := strings.Cut(s, ",")
	if !ok {
		return nil, nil
	}
	return degrees(a), degrees(b)
}

// isPosition says that both parts are numbers a place on earth has.
func isPosition(p position) bool {
	lat, ok := p.lat.(float64)
	lon, ok2 := p.lon.(float64)
	return ok && ok2 && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

// onMap is the position a link to a map shows. An address, or a search for two words, is none.
func onMap(link string) (position, bool) {
	_, host, _ := strings.Cut(link, "://")
	if !strings.HasPrefix(host, "maps.") {
		return position{}, false
	}
	lat, lon := pair(query(link, "q"))
	at := position{lat, lon}
	return at, isPosition(at)
}

func degrees(s string) any {
	if len(s) > 64 {
		return s[:64]
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return s
	}
	return v
}

// query is the value of key in the address link, without its escapes.
func query(link, key string) string {
	_, rest, ok := strings.Cut(link, "?")
	for ok && rest != "" {
		var part string
		part, rest, _ = strings.Cut(rest, "&")
		if v, found := strings.CutPrefix(part, key+"="); found {
			return unescape(v)
		}
	}
	return ""
}

func unescape(s string) string {
	hex := func(c byte) int { return strings.IndexByte("0123456789abcdef", c|0x20) }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && hex(s[i+1]) >= 0 && hex(s[i+2]) >= 0 {
			b.WriteByte(byte(hex(s[i+1])<<4 | hex(s[i+2]))) //nolint:gosec // two digits
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
