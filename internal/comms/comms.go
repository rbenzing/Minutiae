package comms

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// ErrTooLarge is returned when a summary would pass one of its bounds: no partial summary is ever returned.
var ErrTooLarge = errors.New("comms: the summary is too large")

// The bounds of a summary (variables only for the tests).
var (
	maxAddresses   = 1_000_000
	maxLinks       = 5_000_000
	maxMemberships = 10_000_000
)

const (
	maxNames = 8 // names kept per address; the rest are counted
)

// MaxMembers is how many members a conversation can have that still gives links.
const MaxMembers = 256

// Options tunes Build; it has no fields yet.
type Options struct{}

// Summary is the communication summary of the selected messages and calls.
type Summary struct {
	Addresses []Address // busiest first (messages + calls), then address bytes
	Links     []Link    // most shared conversations first, then the addresses' bytes
	// Messages and Calls are the records read; MessagesNoParties the messages whose parties are unknown or empty,
	// CallsNoAddress the calls with no address, LargeConversations the conversations with too many members to link.
	Messages, Calls, MessagesNoParties, CallsNoAddress, LargeConversations int64
}

// Address is everything the summary says about one address.
type Address struct {
	Address string // exactly as stored
	Kind    string // its shape (common.AddressKind), never an identity
	// Messages that list it, by its role (from; to, cc or bcc; member: the first of these it has in a message) and by
	// the message's direction.
	Messages, From, To, Member, MessagesIn, MessagesOut, MessagesUnknownDir int64
	// ThreadOnly: the messages that name it only as a member of their thread, not among their parties. They count in
	// its times and its state below, not in Messages.
	ThreadOnly int64
	// Calls with it, by direction; missed calls; and the calls whose duration is not known.
	Calls, CallsIn, CallsOut, CallsUnknownDir, CallsMissed, CallsNoDuration int64
	CallSeconds                                                             float64 // the sum of the known durations
	Channels                                                                []Channel
	// First and Last are the earliest and latest instants (UTC) of its records' main times whose instant is known.
	First, Last *time.Time
	// UnplacedTimes: its records whose main time has no known zone; Untimed: those with no main time; NotLive: those
	// records.Full.State does not call live (counted in every total above as well).
	UnplacedTimes, Untimed, NotLive int64
	Names                           []Name // at most maxNames, most records first
	NamesMore                       int64  // distinct names past maxNames
	LargeConversations              int64  // those of its conversations with too many members to link
}

// Live says whether any record that names a is live.
func (a Address) Live() bool { return a.NotLive < a.Messages+a.ThreadOnly+a.Calls }

// Channel counts the records of one type and channel that name an address: a message's channel, or a call's service
// ("" for a call that records no service).
type Channel struct {
	Record, Channel string
	Count           int64
}

// Name is a name the evidence gives an address, where it comes from ("message": a participant name, "call": a call's
// cached name, "contact": a contact card holding the address), and how many records gave it, of which NotLive are not
// live.
type Name struct {
	Text, Source     string
	Records, NotLive int64
}

// Link joins two addresses that are members of Conversations shared conversations; A sorts before B. NotLive of those
// conversations rest only on records that records.Full.State does not call live.
type Link struct {
	A, B                   string
	Conversations, NotLive int64
}

// tally is an address while the summary is built.
type tally struct {
	Address
	idx      int               // its index in builder.addrs
	channels map[Channel]int64 // Count is 0 in the key
	names    map[Name]*Name    // Records and NotLive are 0 in the key
}

// convKey names a conversation: a thread of one channel in one artifact (thread ids are local to their database), or a
// message without a thread on its own.
type convKey struct {
	artifact, channel, thread string
	record                    int64 // set only for a message without a thread
}

// conv is a conversation while the summary is built: the indices of its member addresses, and whether any of its
// records is live.
type conv struct {
	members map[int]struct{}
	live    bool
}

type builder struct {
	s           Summary
	byAddr      map[string]*tally
	addrs       []*tally
	convs       map[convKey]*conv
	memberships int
}

// Build summarizes the messages and calls f selects (its types narrowed to message and call; none named means both,
// and a filter naming neither gives an empty summary). A full-text condition is records.ErrInvalidFilter. A stored
// payload that does not decode is evidence.ErrIntegrity naming the record: the validator admitted it at ingest.
func Build(ctx context.Context, r *records.Reader, f records.Filter, _ Options) (Summary, error) {
	if f.Text != nil {
		return Summary{}, fmt.Errorf("%w: the communication summary takes no full-text condition", records.ErrInvalidFilter)
	}
	sel := f
	sel.Types = selected(f.Types)
	if len(sel.Types) == 0 {
		return Summary{}, nil
	}
	b := builder{byAddr: map[string]*tally{}, convs: map[convKey]*conv{}}
	if err := r.EachFull(ctx, sel, b.add); err != nil {
		return Summary{}, err
	}
	if len(b.addrs) > 0 {
		// contact cards come from other artifacts and parsers: only the run part of the filter applies to them
		cards := records.Filter{Types: []string{contact.Type}, IncludeSuperseded: f.IncludeSuperseded}
		if err := r.EachFull(ctx, cards, b.addContact); err != nil {
			return Summary{}, err
		}
	}
	links, err := b.links()
	if err != nil {
		return Summary{}, err
	}
	s := b.summary()
	s.Links = links
	return s, nil
}

// addContact gives the display name of a contact card to every address of the summary one of its values equals.
func (b *builder) addContact(f records.Full) error {
	c, err := contact.Decode(f.PayloadV, f.Payload)
	if err != nil {
		return undecodable(f, err)
	}
	if c.DisplayName == "" {
		return nil
	}
	notLive := f.State() != "live"
	var named []*tally
	for _, vs := range [][]contact.Value{c.Phones, c.Emails, c.IMs} {
		for _, v := range vs {
			if t, ok := b.byAddr[v.Value]; ok && !slices.Contains(named, t) {
				named = append(named, t)
			}
		}
	}
	for _, t := range named {
		t.name(c.DisplayName, contact.Type, notLive)
	}
	return nil
}

// join makes the address t a member of the conversation c, within the membership bound.
func (b *builder) join(c *conv, t *tally) error {
	if _, ok := c.members[t.idx]; ok {
		return nil
	}
	if b.memberships >= maxMemberships {
		return fmt.Errorf("%w: more than %d conversation memberships", ErrTooLarge, maxMemberships)
	}
	b.memberships++
	c.members[t.idx] = struct{}{}
	return nil
}

// links counts, for every pair of addresses, the conversations of at most MaxMembers members they share, and how many
// of those have no live record.
func (b *builder) links() ([]Link, error) {
	type shared struct{ all, notLive int64 }
	pairs := map[[2]int]*shared{}
	for _, c := range b.convs {
		if len(c.members) > MaxMembers {
			b.s.LargeConversations++
			for i := range c.members {
				b.addrs[i].LargeConversations++
			}
			continue
		}
		ids := make([]int, 0, len(c.members))
		for i := range c.members {
			ids = append(ids, i)
		}
		slices.Sort(ids)
		for x, i := range ids {
			for _, j := range ids[x+1:] {
				k := [2]int{i, j}
				p := pairs[k]
				if p == nil {
					if len(pairs) >= maxLinks {
						return nil, fmt.Errorf("%w: more than %d links", ErrTooLarge, maxLinks)
					}
					p = &shared{}
					pairs[k] = p
				}
				p.all++
				if !c.live {
					p.notLive++
				}
			}
		}
	}
	out := make([]Link, 0, len(pairs))
	for k, p := range pairs {
		a, z := b.addrs[k[0]].Address.Address, b.addrs[k[1]].Address.Address
		if z < a {
			a, z = z, a
		}
		out = append(out, Link{A: a, B: z, Conversations: p.all, NotLive: p.notLive})
	}
	slices.SortFunc(out, func(x, y Link) int {
		return cmp.Or(cmp.Compare(y.Conversations, x.Conversations), cmp.Compare(x.A, y.A), cmp.Compare(x.B, y.B))
	})
	return out, nil
}

// selected narrows types to message and call, in a fixed order.
func selected(types []string) []string {
	var out []string
	for _, t := range []string{call.Type, message.Type} {
		if len(types) == 0 || slices.Contains(types, t) {
			out = append(out, t)
		}
	}
	return out
}

func undecodable(f records.Full, err error) error {
	return fmt.Errorf("%w: comms: record %d: the stored %s does not decode: %w", evidence.ErrIntegrity, f.ID, f.Type, err)
}

func (b *builder) add(f records.Full) error {
	notLive := f.State() != "live"
	switch f.Type {
	case message.Type:
		m, err := message.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return undecodable(f, err)
		}
		return b.addMessage(f, m, notLive)
	case call.Type:
		c, err := call.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return undecodable(f, err)
		}
		return b.addCall(f, c, notLive)
	}
	return nil
}

// role ranks of a participant: the first a message gives an address counts.
const (
	roleFrom = iota
	roleTo
	roleMember
)

func rankOf(role string) int {
	switch role {
	case message.RoleFrom:
		return roleFrom
	case message.RoleMember:
		return roleMember
	}
	return roleTo
}

func (b *builder) addMessage(f records.Full, m message.Message, notLive bool) error {
	b.s.Messages++
	if m.ParticipantsUnknown || len(m.Participants) == 0 {
		b.s.MessagesNoParties++
	}
	roles := map[string]int{}
	var order []string
	names := map[string][]string{}
	for _, p := range m.Participants {
		if p.Address == "" {
			continue
		}
		rk, seen := roles[p.Address]
		if !seen {
			order = append(order, p.Address)
			rk = rankOf(p.Role)
		}
		roles[p.Address] = min(rk, rankOf(p.Role))
		if p.Name != "" && !slices.Contains(names[p.Address], p.Name) {
			names[p.Address] = append(names[p.Address], p.Name)
		}
	}
	for _, addr := range order {
		t, err := b.tally(addr)
		if err != nil {
			return err
		}
		t.Messages++
		switch roles[addr] {
		case roleFrom:
			t.From++
		case roleTo:
			t.To++
		default:
			t.Member++
		}
		switch m.Direction {
		case message.DirIn:
			t.MessagesIn++
		case message.DirOut:
			t.MessagesOut++
		default:
			t.MessagesUnknownDir++
		}
		t.channels[Channel{Record: message.Type, Channel: m.Channel}]++
		for _, n := range names[addr] {
			t.name(n, message.Type, notLive)
		}
		t.record(f, notLive)
	}
	return b.conversation(f, m, order, notLive)
}

// conversation makes the listed addresses and the thread's members members of the message's conversation. A member
// only the thread names becomes an address of the summary; the message counts as its ThreadOnly, in its times and in
// its state.
func (b *builder) conversation(f records.Full, m message.Message, listed []string, notLive bool) error {
	k := convKey{record: f.ID}
	if m.Thread != nil && m.Thread.ID != "" {
		k = convKey{artifact: f.ArtifactID, channel: m.Channel, thread: m.Thread.ID}
	}
	c := b.convs[k]
	if c == nil {
		c = &conv{members: map[int]struct{}{}}
		b.convs[k] = c
	}
	c.live = c.live || !notLive
	members := listed
	if m.Thread != nil {
		members = append(slices.Clone(listed), m.Thread.Members...)
	}
	seen := make(map[string]struct{}, len(members))
	for i, addr := range members {
		if _, dup := seen[addr]; dup || addr == "" {
			continue
		}
		seen[addr] = struct{}{}
		t, err := b.tally(addr)
		if err != nil {
			return err
		}
		if i >= len(listed) {
			t.ThreadOnly++
			t.record(f, notLive)
		}
		if err := b.join(c, t); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) addCall(f records.Full, c call.Call, notLive bool) error {
	b.s.Calls++
	if c.Address == "" {
		b.s.CallsNoAddress++
		return nil
	}
	t, err := b.tally(c.Address)
	if err != nil {
		return err
	}
	t.Calls++
	switch c.Direction {
	case call.DirIn:
		t.CallsIn++
	case call.DirOut:
		t.CallsOut++
	default:
		t.CallsUnknownDir++
	}
	if c.Outcome == call.OutcomeMissed {
		t.CallsMissed++
	}
	if c.DurationS != nil {
		t.CallSeconds += *c.DurationS
	} else {
		t.CallsNoDuration++
	}
	t.channels[Channel{Record: call.Type, Channel: c.Service}]++
	if c.NameCached != "" {
		t.name(c.NameCached, call.Type, notLive)
	}
	t.record(f, notLive)
	return nil
}

// tally returns the tally of addr, adding it within the address bound.
func (b *builder) tally(addr string) (*tally, error) {
	if t, ok := b.byAddr[addr]; ok {
		return t, nil
	}
	if len(b.byAddr) >= maxAddresses {
		return nil, fmt.Errorf("%w: more than %d addresses", ErrTooLarge, maxAddresses)
	}
	t := &tally{Address: Address{Address: addr, Kind: common.AddressKind(addr)}, idx: len(b.addrs), channels: map[Channel]int64{}, names: map[Name]*Name{}}
	b.byAddr[addr] = t
	b.addrs = append(b.addrs, t)
	return t, nil
}

// record counts the time and the state of one record of t.
func (t *tally) record(f records.Full, notLive bool) {
	if notLive {
		t.NotLive++
	}
	switch {
	case f.TS == nil:
		t.Untimed++
	case f.TS.Basis == records.BasisLocalUnknown:
		t.UnplacedTimes++
	default:
		at := f.TS.T.UTC()
		if t.First == nil || at.Before(*t.First) {
			t.First = &at
		}
		if t.Last == nil || at.After(*t.Last) {
			last := at
			t.Last = &last
		}
	}
}

func (t *tally) name(text, source string, notLive bool) {
	k := Name{Text: text, Source: source}
	n, ok := t.names[k]
	if !ok {
		n = &Name{Text: text, Source: source}
		t.names[k] = n
	}
	n.Records++
	if notLive {
		n.NotLive++
	}
}

func (b *builder) summary() Summary {
	s := b.s
	s.Addresses = make([]Address, 0, len(b.byAddr))
	for _, t := range b.byAddr {
		a := t.Address
		for ch, n := range t.channels {
			ch.Count = n
			a.Channels = append(a.Channels, ch)
		}
		slices.SortFunc(a.Channels, func(x, y Channel) int {
			return cmp.Or(cmp.Compare(y.Count, x.Count), cmp.Compare(x.Record, y.Record), cmp.Compare(x.Channel, y.Channel))
		})
		for _, n := range t.names {
			a.Names = append(a.Names, *n)
		}
		slices.SortFunc(a.Names, func(x, y Name) int {
			return cmp.Or(cmp.Compare(y.Records, x.Records), cmp.Compare(x.Text, y.Text), cmp.Compare(x.Source, y.Source))
		})
		if len(a.Names) > maxNames {
			a.NamesMore = int64(len(a.Names) - maxNames)
			a.Names = a.Names[:maxNames]
		}
		s.Addresses = append(s.Addresses, a)
	}
	slices.SortFunc(s.Addresses, func(x, y Address) int {
		return cmp.Or(cmp.Compare(y.Messages+y.Calls, x.Messages+x.Calls), cmp.Compare(x.Address, y.Address))
	})
	return s
}

// NamesText is the names of a as one text, each shown through show: "Ann (message, 2); Old Ann (contact, 1, 1 not
// live); 3 more".
func (a Address) NamesText(show func(string) string) string {
	var parts []string
	for _, n := range a.Names {
		s := fmt.Sprintf("%s (%s, %d", show(n.Text), n.Source, n.Records)
		if n.NotLive > 0 {
			s += fmt.Sprintf(", %d not live", n.NotLive)
		}
		parts = append(parts, s+")")
	}
	if a.NamesMore > 0 {
		parts = append(parts, fmt.Sprintf("%d more", a.NamesMore))
	}
	return strings.Join(parts, "; ")
}

// ChannelsText is the channels of a as one text, each shown through show: "message:sms=12; call:whatsapp=3; call (no
// service)=1".
func (a Address) ChannelsText(show func(string) string) string {
	parts := make([]string, 0, len(a.Channels))
	for _, ch := range a.Channels {
		if ch.Channel == "" {
			parts = append(parts, fmt.Sprintf("%s (no service)=%d", ch.Record, ch.Count))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s:%s=%d", ch.Record, show(ch.Channel), ch.Count))
	}
	return strings.Join(parts, "; ")
}

// maxShown is how many bytes of an address or a name a page or a line shows; the summary keeps them whole.
const maxShown = 512

// Clip is s as a page or a line shows it: whole up to maxShown bytes, else cut on a rune boundary and followed by its
// length, "… (600 bytes)". Tables and JSON keep the whole text.
func Clip(s string) string {
	if len(s) <= maxShown {
		return s
	}
	cut := maxShown
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return fmt.Sprintf("%s … (%d bytes)", s[:cut], len(s))
}
