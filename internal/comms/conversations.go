package comms

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Conversation is the messages of one thread: a thread that one parser found in one artifact, as thread ids are local to
// their database. What the recovery pass of that parser found there is in it too: each such record says that it is not
// live. Its messages can have several channels: a phone keeps the texts and the pictures sent to a person in one thread.
// With an empty Thread it is the messages of one channel, parser and artifact that name no thread, which are no
// conversation.
type Conversation struct {
	Artifact, Parser, Thread string   // Parser is without the suffix of its recovery pass
	Channels                 []string // of its messages, in the order they are first met
	Titles                   []string // the distinct titles its messages give it, at most maxNames
	TitlesCut                bool     // there are more titles
	Members                  []Member // everyone its messages name, in the order they are first named
	Records                  []int64  // the ids of its messages, in the order of records.Reader.List
	NotLive                  int64    // those records.Full.State does not call live
	// First and Last are the earliest and latest instants of its messages whose instant is known; Unplaced and Untimed
	// count the messages with a time of unknown zone and with none.
	First, Last       *time.Time
	Unplaced, Untimed int64
}

// Member is an address that messages of a conversation name, and the first name one of them gives it. A name without an
// address is a member of its own.
type Member struct{ Address, Name string }

// talkKey names a Conversation. The channel is set only for messages that name no thread.
type talkKey struct{ artifact, parser, thread, channel string }

func talkOf(f records.Full, m message.Message) talkKey {
	k := talkKey{artifact: f.ArtifactID, parser: strings.TrimSuffix(f.Parser.Name, ".recover")}
	if m.Thread == nil || m.Thread.ID == "" {
		k.channel = m.Channel
	} else {
		k.thread = m.Thread.ID
	}
	return k
}

// Conversations are the conversations of the messages f selects, the one with the latest message first. Its errors are
// those of Build; past the bound of memberships it is ErrTooLarge, never a part of them.
func Conversations(ctx context.Context, r *records.Reader, f records.Filter) ([]Conversation, error) {
	if f.Text != nil {
		return nil, fmt.Errorf("%w: conversations take no full-text condition", records.ErrInvalidFilter)
	}
	f.Types = []string{message.Type}
	byKey := map[talkKey]*Conversation{}
	people := map[talkKey]map[string]int{} // address, or name without one, to its place in Members
	var order []talkKey
	memberships := 0
	err := r.EachFull(ctx, f, func(f records.Full) error {
		m, err := message.Decode(f.PayloadV, f.Payload)
		if err != nil {
			return undecodable(f, err)
		}
		k := talkOf(f, m)
		c := byKey[k]
		if c == nil {
			c = &Conversation{Artifact: k.artifact, Parser: k.parser, Thread: k.thread}
			byKey[k], people[k] = c, map[string]int{}
			order = append(order, k)
		}
		c.Records = append(c.Records, f.ID)
		if !slices.Contains(c.Channels, m.Channel) {
			c.Channels = append(c.Channels, m.Channel)
		}
		if f.State() != "live" {
			c.NotLive++
		}
		c.at(f.TS)
		named := make([]Member, 0, len(m.Participants))
		for _, p := range m.Participants {
			named = append(named, Member{p.Address, p.Name})
		}
		if m.Thread != nil {
			if x := m.Thread.Title; x != "" && !slices.Contains(c.Titles, x) {
				if c.TitlesCut = len(c.Titles) == maxNames; !c.TitlesCut {
					c.Titles = append(c.Titles, x)
				}
			}
			for _, a := range m.Thread.Members {
				named = append(named, Member{Address: a})
			}
		}
		for _, x := range named {
			id := "a" + x.Address
			if x.Address == "" {
				id = "n" + x.Name
			}
			if x == (Member{}) {
				continue
			}
			if i, ok := people[k][id]; ok {
				c.Members[i].Name = cmp.Or(c.Members[i].Name, x.Name)
				continue
			}
			if memberships++; memberships > maxMemberships {
				return fmt.Errorf("%w: more than %d conversation memberships", ErrTooLarge, maxMemberships)
			}
			people[k][id] = len(c.Members)
			c.Members = append(c.Members, x)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Conversation, len(order))
	for i, k := range order {
		out[i] = *byKey[k]
	}
	slices.SortStableFunc(out, func(a, b Conversation) int {
		switch {
		case a.Last == nil && b.Last == nil:
			return 0
		case a.Last == nil:
			return 1
		case b.Last == nil:
			return -1
		}
		return b.Last.Compare(*a.Last)
	})
	return out, nil
}

// at counts the time of one message.
func (c *Conversation) at(t *records.Time) {
	switch {
	case t == nil:
		c.Untimed++
	case t.Basis == records.BasisLocalUnknown:
		c.Unplaced++
	default:
		x := t.T.UTC()
		if c.First == nil || x.Before(*c.First) {
			c.First = &x
		}
		if c.Last == nil || x.After(*c.Last) {
			last := x
			c.Last = &last
		}
	}
}
