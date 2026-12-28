package gui

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	shownMembers = 12 // people of a conversation that its row and its page name
	noThread     = "Messages that name no conversation"
)

// talks are the conversations of the case.
func (s *Server) talks(ctx context.Context) ([]comms.Conversation, error) {
	return s.conversations.get(ctx, func(ctx context.Context) ([]comms.Conversation, error) {
		return comms.Conversations(ctx, s.r, records.Filter{})
	})
}

// part is page no of n things, size a page, and the addresses of the pages around it.
type part struct {
	From, To   int
	Prev, Next string
}

func pageOf(r *http.Request, n, size int) (part, error) {
	v := r.URL.Query()
	no := 1
	if p := v.Get("page"); p != "" {
		x, err := strconv.Atoi(p)
		if err != nil || x < 1 {
			return part{}, failure{http.StatusBadRequest, "The address names no page of the list."}
		}
		no = x
	}
	pages := max(1, (n+size-1)/size)
	if no > pages {
		return part{}, failure{http.StatusNotFound, fmt.Sprintf("The list has %d page(s).", pages)}
	}
	out := part{From: (no - 1) * size, To: min(no*size, n)}
	f := form{Path: r.URL.Path, values: v}
	if no > 1 {
		out.Prev = f.with("page", strconv.Itoa(no-1))
	}
	if no < pages {
		out.Next = f.with("page", strconv.Itoa(no+1))
	}
	return out, nil
}

// talk is one conversation as the pages show it.
type talk struct {
	No                                                    int
	Title, People, Channel, Artifact, Thread, First, Last string
	Messages, NotLive, NoPlace                            int64
	Who                                                   []who // People, one by one
}

// who is a person of a conversation, with an address that the page can lead to or none.
type who struct{ Text, Address string }

func talkOf(no int, c comms.Conversation) talk {
	out := talk{
		No: no, Title: strings.Join(c.Titles, "; "), Channel: strings.Join(c.Channels, ", "), Artifact: c.Artifact, Thread: c.Thread,
		Messages: int64(len(c.Records)), NotLive: c.NotLive, NoPlace: c.Unplaced + c.Untimed, First: "no time", Last: "no time",
	}
	if c.TitlesCut {
		out.Title += "; and more"
	}
	if c.Thread == "" {
		out.Title = noThread
	}
	if c.First != nil && c.Last != nil {
		out.First, out.Last = records.Time{T: *c.First}.Display(), records.Time{T: *c.Last}.Display()
	}
	var names []string
	for i, m := range c.Members {
		if i == shownMembers {
			more := present.Count(int64(len(c.Members)-shownMembers)) + " more"
			names, out.Who = append(names, more), append(out.Who, who{Text: more})
			break
		}
		x := who{person(m.Name, m.Address), m.Address}
		if len(x.Address) > maxLinkText {
			x.Address = ""
		}
		names, out.Who = append(names, x.Text), append(out.Who, x)
	}
	out.People = strings.Join(names, "\n")
	return out
}

// person is a name with its address, as far as they are known.
func person(name, address string) string {
	switch {
	case name == "":
		return comms.Clip(address)
	case address == "":
		return comms.Clip(name)
	}
	return comms.Clip(name) + " (" + comms.Clip(address) + ")"
}

func (s *Server) conversationList(r *http.Request) (view, error) {
	all, err := s.talks(r.Context())
	if err != nil {
		return view{}, err
	}
	p, err := pageOf(r, len(all), pageSize)
	if err != nil {
		return view{}, err
	}
	d := struct {
		part
		Count string
		Talks []talk
	}{part: p, Count: number(int64(len(all)), "row")}
	for i, c := range all[p.From:p.To] {
		d.Talks = append(d.Talks, talkOf(p.From+i+1, c))
	}
	return view{Title: "Conversations", Name: "conversations", Data: d}, nil
}

// said is one message of a conversation. Side is in, out, or "" when its direction is not known.
type said struct {
	line
	Side, From, Subject, Body string
	Channel                   string // only in a conversation of several
	Notes                     []string
	Files                     []shown
}

// placeText is a position sent in a message. It says nothing of where a device was.
func placeText(l message.Location) string {
	at := l.State
	if l.Latitude != nil && l.Longitude != nil {
		at = fmt.Sprintf("%v, %v", *l.Latitude, *l.Longitude)
	}
	out := "position (" + l.Kind + "): " + at
	for _, x := range []string{l.Name, l.Address} {
		if x != "" {
			out += ", " + x
		}
	}
	return out
}

func (s *Server) conversation(r *http.Request) (view, error) {
	no, err := strconv.Atoi(r.URL.Query().Get("no"))
	if err != nil {
		return view{}, failure{http.StatusBadRequest, "The address names no conversation."}
	}
	all, err := s.talks(r.Context())
	if err != nil {
		return view{}, err
	}
	if no < 1 || no > len(all) {
		return view{}, failure{http.StatusNotFound, "The case has no conversation with this number."}
	}
	c := all[no-1]
	p, err := pageOf(r, len(c.Records), pageSize)
	if err != nil {
		return view{}, err
	}
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	byID := index(man)
	d := struct {
		part
		Talk  talk
		Said  []said
		Drawn bool
	}{part: p, Talk: talkOf(no, c)}
	rows := make([]records.Row, 0, pageSize)
	for _, id := range c.Records[p.From:p.To] {
		rows = append(rows, records.Row{ID: id})
	}
	err = s.r.EachOf(r.Context(), rows, func(f records.Full) error {
		m, err := message.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return fmt.Errorf("%w: record %d: the stored message does not decode: %w", evidence.ErrIntegrity, f.ID, err)
		}
		it := present.ItemOf(f)
		x := said{line: line{ID: f.ID, Time: when(f.TS), State: it.State, Summary: f.Summary}, Subject: m.Subject, Body: f.Body, From: sender(m)}
		if len(c.Channels) > 1 {
			x.Channel = m.Channel
		}
		for _, l := range m.Locations {
			x.Notes = append(x.Notes, placeText(l))
		}
		if len(it.Altered) > 0 {
			x.Notes = append(x.Notes, "Not as it was in the source: "+strings.Join(it.Altered, "; "))
		}
		switch m.Direction {
		case message.DirIn:
			x.Side = "in"
		case message.DirOut:
			x.Side = "out"
		}
		for _, n := range filesOf(f.Payload) {
			v := s.look(r, n, byID)
			v.Small = true
			x.Files = append(x.Files, v)
		}
		d.Drawn = d.Drawn || anyShown(x.Files)
		d.Said = append(d.Said, x)
		return nil
	})
	if err != nil {
		return view{}, err
	}
	return view{Title: "Conversation", Name: "conversation", Data: d}, nil
}

// sender is who a message says it is from. The owner of the device is not worked out: an outgoing message without a
// sender says that it was sent from the device.
func sender(m message.Message) string {
	var out []string
	for _, p := range m.Participants {
		if x := person(p.Name, p.Address); p.Role == message.RoleFrom && x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	switch {
	case len(out) > 0:
		return strings.Join(out, ", ")
	case m.Direction == message.DirOut:
		return "sent from the device"
	}
	return "sender unknown"
}
