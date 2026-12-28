package gui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/draw"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
)

// maxLinkText is the longest address that a link of the window names; the lists reach the others by number.
const maxLinkText = 1024

// people is the communication summary, with the place of each address in it.
type people struct {
	comms.Summary
	no map[string]int
}

func (s *Server) people(ctx context.Context) (*people, error) {
	p, err := s.contacts.get(ctx, func(ctx context.Context) (*people, error) {
		sum, err := comms.Build(ctx, s.r, records.Filter{}, comms.Options{})
		if err != nil {
			return nil, err
		}
		out := people{Summary: sum, no: make(map[string]int, len(sum.Addresses))}
		for i, a := range sum.Addresses {
			out.no[a.Address] = i
		}
		return &out, nil
	})
	if errors.Is(err, comms.ErrTooLarge) {
		return nil, failure{http.StatusInternalServerError, "The communication summary was not made, as it is too large: " + err.Error() + ". minutiae records comms can make one of a part, such as a period."}
	}
	return p, err
}

// contact is an address as a list shows it.
type contact struct {
	No                                                                      int
	Address, Shape, Names, Messages, Calls, Channels, First, Last, Unplaced string
	NotLive                                                                 int64
}

func contactOf(no int, a comms.Address) contact {
	at := "no time"
	out := contact{
		No: no, Address: comms.Clip(a.Address), Shape: a.Kind, Names: a.NamesText(comms.Clip), Channels: a.ChannelsText(comms.Clip), First: at, Last: at, NotLive: a.NotLive,
		Messages: present.Count(a.Messages), Calls: present.Count(a.Calls),
	}
	if a.Messages > 0 {
		out.Messages += fmt.Sprintf(" (sender of %s, receiver of %s, member in %s)", present.Count(a.From), present.Count(a.To), present.Count(a.Member))
	}
	if a.ThreadOnly > 0 {
		out.Messages += "; in the thread of " + present.Count(a.ThreadOnly) + " more"
	}
	if a.Calls > 0 {
		out.Calls += fmt.Sprintf(" (%s in, %s out, %s missed)", present.Count(a.CallsIn), present.Count(a.CallsOut), present.Count(a.CallsMissed))
	}
	if a.First != nil && a.Last != nil {
		out.First, out.Last = records.Time{T: *a.First}.Display(), records.Time{T: *a.Last}.Display()
	}
	if n := a.UnplacedTimes + a.Untimed; n > 0 {
		out.Unplaced = number(n, "record") + " without a time, or with one of unknown zone"
	}
	return out
}

func (s *Server) peopleList(r *http.Request) (view, error) {
	all, err := s.people(r.Context())
	if err != nil {
		return view{}, err
	}
	p, err := pageOf(r, len(all.Addresses), pageSize)
	if err != nil {
		return view{}, err
	}
	d := struct {
		part
		Totals []present.Field
		People []contact
	}{part: p, Totals: []present.Field{
		{Name: "Addresses", Value: present.Count(int64(len(all.Addresses)))},
		{Name: "Messages", Value: present.Count(all.Messages) + ", " + present.Count(all.MessagesNoParties) + " of them name nobody and are not in the list"},
		{Name: "Calls", Value: present.Count(all.Calls) + ", " + present.Count(all.CallsNoAddress) + " of them have no address and are not in the list"},
	}}
	if n := all.LargeConversations; n > 0 {
		d.Totals = append(d.Totals, present.Field{Name: "Left out of the links", Value: large(n)})
	}
	for i, a := range all.Addresses[p.From:p.To] {
		d.People = append(d.People, contactOf(p.From+i+1, a))
	}
	return view{Title: "People", Name: "people", Data: d}, nil
}

// spot is an address in a drawing.
type spot struct {
	draw.Spot
	No    int
	Name  string // as the drawing shows it
	NameX float64
	Room  float64 // the width its name has
	Gone  bool    // no record that names it is live
}

// tie is a link in a drawing.
type tie struct {
	From, By, To draw.Spot // a curve from From to To, drawn towards By
	Class        string
	A, B, Shared string
}

type drawing struct {
	Spots  []spot
	Ties   []tie
	Middle bool // the address of the page is in the middle
	Gone   bool // and no record that names it is live
}

// name is what the drawings and the lists call an address: the first of its names that a live record gives, else one that
// is marked, and the address.
func (p *people) name(no int) string {
	a := p.Addresses[no]
	name, mark := "", ""
	if len(a.Names) > 0 {
		i := max(0, slices.IndexFunc(a.Names, func(n comms.Name) bool { return n.NotLive < n.Records }))
		name = a.Names[i].Text
		if a.Names[i].NotLive == a.Names[i].Records {
			mark = " [name not live]"
		}
	}
	if !a.Live() {
		mark = " [not live]"
	}
	return person(name, a.Address) + mark
}

// ring puts the addresses nos around the drawing.
func (p *people) ring(nos []int) []spot {
	const gap = 16
	out := make([]spot, len(nos))
	for i, at := range draw.Around(len(nos)) {
		x := spot{Spot: at, No: nos[i] + 1, Name: p.name(nos[i]), NameX: at.X + gap, Room: draw.RingWidth - at.X - gap, Gone: !p.Addresses[nos[i]].Live()}
		if at.Left {
			x.NameX, x.Room = 0, at.X-gap
		}
		out[i] = x
	}
	return out
}

func (p *people) tie(l comms.Link, from, by, to draw.Spot) tie {
	class := "link w1"
	switch {
	case l.Conversations >= 20:
		class = "link w4"
	case l.Conversations >= 5:
		class = "link w3"
	case l.Conversations >= 2:
		class = "link w2"
	}
	if l.NotLive == l.Conversations {
		class += " gone"
	}
	return tie{from, by, to, class, p.name(p.no[l.A]), p.name(p.no[l.B]), shared(l)}
}

func shared(l comms.Link) string {
	out := number(l.Conversations, "conversation")
	if l.NotLive > 0 {
		out += ", " + present.Count(l.NotLive) + " only from records that are not live"
	}
	return out
}

// linked is a row of a list of links. A is empty where the page is that of A.
type linked struct {
	A, B, Shared string
	NoA, NoB     int
}

func (s *Server) graph(r *http.Request) (view, error) {
	all, err := s.people(r.Context())
	if err != nil {
		return view{}, err
	}
	p, err := pageOf(r, len(all.Links), pageSize)
	if err != nil {
		return view{}, err
	}
	d := struct {
		part
		drawing
		Count string
		Notes []string
		Links []linked
	}{part: p, Count: number(int64(len(all.Links)), "link")}
	// the addresses of the heaviest links, until the drawing is full
	var nos []int
	place, inLinks := map[int]int{}, map[string]struct{}{}
	for _, l := range all.Links {
		inLinks[l.A], inLinks[l.B] = struct{}{}, struct{}{}
		var add []int
		for _, a := range []string{l.A, l.B} {
			if _, have := place[all.no[a]]; !have {
				add = append(add, all.no[a])
			}
		}
		if len(nos)+len(add) > draw.MaxSpots {
			continue
		}
		for _, no := range add {
			place[no] = len(nos)
			nos = append(nos, no)
		}
	}
	var links []draw.Link
	var drawn []comms.Link
	for _, l := range all.Links {
		a, okA := place[all.no[l.A]]
		b, okB := place[all.no[l.B]]
		if okA && okB {
			links, drawn = append(links, draw.Link{A: a, B: b, Weight: l.Conversations}), append(drawn, l)
		}
	}
	order := draw.Order(len(nos), links)
	ordered := make([]int, len(nos))
	for i, x := range order {
		ordered[i] = nos[x]
		place[nos[x]] = i
	}
	d.Spots = all.ring(ordered)
	for _, l := range drawn {
		a, b := d.Spots[place[all.no[l.A]]], d.Spots[place[all.no[l.B]]]
		d.Ties = append(d.Ties, all.tie(l, a.Spot, draw.Bend(a.Spot, b.Spot), b.Spot))
	}
	if n := len(inLinks) - len(nos); n > 0 {
		d.Notes = append(d.Notes, "The drawing shows the addresses of the links with the most conversations. Not drawn: "+present.Count(int64(n))+" more "+plural(n, "address", "addresses")+" with links, and "+
			present.Count(int64(len(all.Links)-len(drawn)))+" more links. The list below has every link.")
	}
	if n := len(all.Addresses) - len(inLinks); n > 0 {
		d.Notes = append(d.Notes, present.Count(int64(n))+" "+plural(n, "address", "addresses")+" without a link: only in the list of people.")
	}
	if all.LargeConversations > 0 {
		d.Notes = append(d.Notes, "Left out: "+large(all.LargeConversations)+". Who is in one has no line for it.")
	}
	for _, l := range all.Links[p.From:p.To] {
		d.Links = append(d.Links, linked{all.name(all.no[l.A]), all.name(all.no[l.B]), shared(l), all.no[l.A] + 1, all.no[l.B] + 1})
	}
	return view{Title: "Who shares conversations with whom", Name: "graph", Data: d}, nil
}

// large is n conversations too large to link.
func large(n int64) string {
	return number(n, "conversation") + " of more than " + strconv.Itoa(comms.MaxMembers) + " addresses"
}

func plural(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return more
}

// personLists are the lists of the page of one address.
var personLists = []choice{{Value: "people", Label: "People"}, {Value: "conversations", Label: "Conversations"}, {Value: "calls", Label: "Calls"}}

func (s *Server) person(r *http.Request) (view, error) {
	all, err := s.people(r.Context())
	if err != nil {
		return view{}, err
	}
	v := r.URL.Query()
	var no int
	switch {
	case v.Has("no") == v.Has("address"):
		return view{}, failure{http.StatusBadRequest, "The address names no person, or two."}
	case v.Has("no"):
		n, err := strconv.Atoi(v.Get("no"))
		if err != nil {
			return view{}, failure{http.StatusBadRequest, "The address names no person."}
		}
		if n < 1 || n > len(all.Addresses) {
			return view{}, failure{http.StatusNotFound, "The list of people has no such number."}
		}
		no = n - 1
	default:
		n, ok := all.no[v.Get("address")]
		if !ok {
			return view{}, failure{http.StatusNotFound, "No message or call of the case names this address."}
		}
		no = n
	}
	which, lists, err := pick(v, "list", "List", personLists)
	if err != nil {
		return view{}, failure{http.StatusBadRequest, err.Error()}
	}
	a := all.Addresses[no]
	d := struct {
		part
		drawing
		Contact contact
		Lists   []tab
		List    string
		Count   string
		Notes   []string
		Links   []linked
		Talks   []talk
		Lines   []line
	}{Contact: contactOf(no+1, a), List: which}
	for _, l := range lists {
		d.Lists = append(d.Lists, tab{fmt.Sprintf("/person?no=%d&list=%s", no+1, l.Value), l.Label, l.On})
	}
	switch which {
	case "conversations":
		err = s.talksOf(r, a.Address, &d.part, &d.Count, &d.Talks)
	case "calls":
		d.Count = number(a.Calls, "call")
		if d.part, err = pageOf(r, int(a.Calls), pageSize); err == nil {
			d.Lines, err = s.callsOf(r.Context(), a.Address, d.part)
		}
	default:
		links := slices.DeleteFunc(slices.Clone(all.Links), func(l comms.Link) bool { return l.A != a.Address && l.B != a.Address })
		other := func(l comms.Link) int { return all.no[l.A] + all.no[l.B] - no }
		d.Count = number(int64(len(links)), "link")
		if d.part, err = pageOf(r, len(links), pageSize); err != nil {
			break
		}
		for _, l := range links[d.From:d.To] {
			d.Links = append(d.Links, linked{B: all.name(other(l)), Shared: shared(l), NoB: other(l) + 1})
		}
		if a.LargeConversations > 0 {
			d.Notes = append(d.Notes, "It is in "+large(a.LargeConversations)+": the links to those are left out here and in the drawing.")
		}
		if n := len(links) - draw.MaxSpots; n > 0 {
			d.Notes = append(d.Notes, "The drawing shows the "+strconv.Itoa(draw.MaxSpots)+" with the most shared conversations. "+present.Count(int64(n))+" more are only in the list.")
			links = links[:draw.MaxSpots]
		}
		nos := make([]int, len(links))
		for i, l := range links {
			nos[i] = other(l)
		}
		d.Middle, d.Gone, d.Spots = true, !a.Live(), all.ring(nos)
		middle := draw.Spot{X: draw.RingWidth / 2, Y: draw.RingHeight / 2}
		for i, l := range links {
			d.Ties = append(d.Ties, all.tie(l, middle, middle, d.Spots[i].Spot))
		}
	}
	if err != nil {
		return view{}, err
	}
	return view{Title: d.Contact.Address, Name: "person", Data: d}, nil
}

// talksOf are the conversations whose messages name address.
func (s *Server) talksOf(r *http.Request, address string, p *part, count *string, out *[]talk) error {
	all, err := s.talks(r.Context())
	if err != nil {
		return err
	}
	var found []int
	for i, c := range all {
		if slices.ContainsFunc(c.Members, func(m comms.Member) bool { return m.Address == address }) {
			found = append(found, i)
		}
	}
	*count = number(int64(len(found)), "row")
	if *p, err = pageOf(r, len(found), pageSize); err != nil {
		return err
	}
	for _, i := range found[p.From:p.To] {
		*out = append(*out, talkOf(i+1, all[i]))
	}
	return nil
}

// callsOf are the calls with address that stand on the page p.
func (s *Server) callsOf(ctx context.Context, address string, p part) ([]line, error) {
	var out []line
	n := 0
	err := s.r.EachFull(ctx, records.Filter{Types: []string{call.Type}}, func(f records.Full) error {
		c, err := call.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return fmt.Errorf("%w: record %d: the stored call does not decode: %w", evidence.ErrIntegrity, f.ID, err)
		}
		if c.Address != address {
			return nil
		}
		if n >= p.From && n < p.To {
			out = append(out, line{ID: f.ID, Time: when(f.TS), Type: f.Type, State: f.State(), Summary: f.Summary})
		}
		n++
		return nil
	})
	return out, err
}
