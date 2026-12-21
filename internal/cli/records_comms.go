package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/comms"
	"github.com/rbenzing/minutiae/internal/records"
)

type commsNameJSON struct {
	Text    string `json:"text"`
	Source  string `json:"source"`
	Records int64  `json:"records"`
	NotLive int64  `json:"not_live"`
}

type commsChannelJSON struct {
	Record  string  `json:"record"`
	Channel *string `json:"channel"` // null: a call that records no service
	Count   int64   `json:"count"`
}

type commsAddressJSON struct {
	Address            string             `json:"address"`
	Kind               string             `json:"kind"`
	Messages           int64              `json:"messages"`
	From               int64              `json:"from"`
	To                 int64              `json:"to"`
	Member             int64              `json:"member"`
	MessagesIn         int64              `json:"messages_in"`
	MessagesOut        int64              `json:"messages_out"`
	MessagesUnknownDir int64              `json:"messages_unknown_direction"`
	Calls              int64              `json:"calls"`
	CallsIn            int64              `json:"calls_in"`
	CallsOut           int64              `json:"calls_out"`
	CallsUnknownDir    int64              `json:"calls_unknown_direction"`
	CallsMissed        int64              `json:"calls_missed"`
	CallSeconds        float64            `json:"call_seconds"`
	CallsNoDuration    int64              `json:"calls_without_duration"`
	Channels           []commsChannelJSON `json:"channels"`
	First              *timeJSON          `json:"first"`
	Last               *timeJSON          `json:"last"`
	UnplacedTimes      int64              `json:"times_of_unknown_zone"`
	Untimed            int64              `json:"untimed"`
	NotLive            int64              `json:"not_live"`
	Names              []commsNameJSON    `json:"names"`
	NamesMore          int64              `json:"names_more"`
}

type commsLinkJSON struct {
	A             string `json:"a"`
	B             string `json:"b"`
	Conversations int64  `json:"conversations"`
}

type commsTotalsJSON struct {
	Addresses          int64 `json:"addresses"`
	Links              int64 `json:"links"`
	Messages           int64 `json:"messages"`
	Calls              int64 `json:"calls"`
	MessagesNoParties  int64 `json:"messages_without_parties"`
	CallsNoAddress     int64 `json:"calls_without_address"`
	LargeConversations int64 `json:"conversations_too_large_to_link"`
}

func utcTime(t *time.Time) *records.Time {
	if t == nil {
		return nil
	}
	return &records.Time{T: *t, Basis: records.BasisUTC}
}

func commsAddressOf(a comms.Address) commsAddressJSON {
	out := commsAddressJSON{
		Address: a.Address, Kind: a.Kind, Messages: a.Messages, From: a.From, To: a.To, Member: a.Member,
		MessagesIn: a.MessagesIn, MessagesOut: a.MessagesOut, MessagesUnknownDir: a.MessagesUnknownDir,
		Calls: a.Calls, CallsIn: a.CallsIn, CallsOut: a.CallsOut, CallsUnknownDir: a.CallsUnknownDir,
		CallsMissed: a.CallsMissed, CallSeconds: a.CallSeconds, CallsNoDuration: a.CallsNoDuration,
		First: recTimeJSON(utcTime(a.First)), Last: recTimeJSON(utcTime(a.Last)),
		UnplacedTimes: a.UnplacedTimes, Untimed: a.Untimed, NotLive: a.NotLive, NamesMore: a.NamesMore,
		Channels: make([]commsChannelJSON, 0, len(a.Channels)), Names: make([]commsNameJSON, 0, len(a.Names)),
	}
	for _, ch := range a.Channels {
		c := commsChannelJSON{Record: ch.Record, Count: ch.Count}
		if ch.Channel != "" {
			c.Channel = &ch.Channel
		}
		out.Channels = append(out.Channels, c)
	}
	for _, n := range a.Names {
		out.Names = append(out.Names, commsNameJSON(n))
	}
	return out
}

// commsNamesText is the names of an address as one text: "Ann (message, 2); Old Ann (contact, 1, 1 not live)".
func commsNamesText(a comms.Address) string {
	var parts []string
	for _, n := range a.Names {
		s := fmt.Sprintf("%s (%s, %d", printable(n.Text), n.Source, n.Records)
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

func commsAddressLine(a comms.Address) string {
	when := "no placed time"
	if a.First != nil {
		when = utcTime(a.First).Display() + ".." + utcTime(a.Last).Display()
	}
	parts := []string{
		printable(a.Address), a.Kind,
		fmt.Sprintf("messages %d (from %d, to %d, member %d)", a.Messages, a.From, a.To, a.Member),
		fmt.Sprintf("calls %d (in %d, out %d, missed %d)", a.Calls, a.CallsIn, a.CallsOut, a.CallsMissed),
		when,
	}
	if a.NotLive > 0 {
		parts = append(parts, fmt.Sprintf("not live %d", a.NotLive))
	}
	if names := commsNamesText(a); names != "" {
		parts = append(parts, names)
	}
	return strings.Join(parts, "  ")
}

// firstN is at most n of the items (0: all) and how many are left out.
func firstN[T any](items []T, n int) ([]T, int) {
	if n == 0 || len(items) <= n {
		return items, 0
	}
	return items[:n], len(items) - n
}

func newRecordsCommsCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "comms",
		Short: "Summarize who the selected messages and calls are with, and who shares conversations",
		Long: "For every address the selected messages and calls name: how many messages list it (by its role) and\n" +
			"how many calls are with it, through which apps, its first and last time, the names the evidence gives it\n" +
			"(from messages, calls and contact cards holding exactly that address) and how many of its records are\n" +
			"not live. --links lists instead the pairs of addresses that share conversations. An address is shown\n" +
			"exactly as stored: two spellings of a number, or one person in two apps, are two addresses, and the\n" +
			"device owner is not detected. --from and --to select records by their main time.",
		Args: exactArgs(0),
	}
	casePath := caseFlag(cmd)
	sel := recordFilterFlags(cmd)
	links := cmd.Flags().Bool("links", false, "list the links between addresses instead of the addresses")
	limit := cmd.Flags().Int("limit", 100, "addresses or links to list (0: all)")
	verify := recordsVerifyFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		f, err := sel()
		if err != nil {
			return err
		}
		if *limit < 0 {
			return usageErrorf("--limit must be 0 or more, got %d", *limit)
		}
		c, r, err := openRecords(*casePath)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if err := recordsPreamble(cmd.Context(), d, c, *verify); err != nil {
			return err
		}
		s, err := comms.Build(cmd.Context(), r, f, comms.Options{})
		if err != nil {
			return err
		}
		addrs, moreAddrs := firstN(s.Addresses, *limit)
		lks, moreLinks := firstN(s.Links, *limit)
		if opts.json {
			out := struct {
				Addresses []commsAddressJSON `json:"addresses"`
				Links     []commsLinkJSON    `json:"links"`
				Totals    commsTotalsJSON    `json:"totals"`
			}{
				Addresses: make([]commsAddressJSON, 0, len(addrs)), Links: make([]commsLinkJSON, 0, len(lks)),
				Totals: commsTotalsJSON{
					Addresses: int64(len(s.Addresses)), Links: int64(len(s.Links)), Messages: s.Messages, Calls: s.Calls,
					MessagesNoParties: s.MessagesNoParties, CallsNoAddress: s.CallsNoAddress, LargeConversations: s.LargeConversations,
				},
			}
			for _, a := range addrs {
				out.Addresses = append(out.Addresses, commsAddressOf(a))
			}
			for _, l := range lks {
				out.Links = append(out.Links, commsLinkJSON(l))
			}
			return writeJSON(d.Out, out)
		}
		if *links {
			for _, l := range lks {
				fmt.Fprintf(d.Out, "%s  %s  conversations %d\n", printable(l.A), printable(l.B), l.Conversations)
			}
			if moreLinks > 0 {
				fmt.Fprintf(d.Out, "# more links: %d\n", moreLinks)
			}
		} else {
			for _, a := range addrs {
				fmt.Fprintln(d.Out, commsAddressLine(a))
			}
			if moreAddrs > 0 {
				fmt.Fprintf(d.Out, "# more addresses: %d\n", moreAddrs)
			}
		}
		for _, l := range []struct {
			label string
			n     int64
		}{
			{"addresses", int64(len(s.Addresses))},
			{"links", int64(len(s.Links))},
			{"messages", s.Messages},
			{"calls", s.Calls},
			{"messages with no known parties", s.MessagesNoParties},
			{"calls with no address", s.CallsNoAddress},
			{"conversations too large to link", s.LargeConversations},
		} {
			fmt.Fprintf(d.Out, "# %s: %s\n", l.label, strconv.FormatInt(l.n, 10))
		}
		return nil
	}
	return cmd
}
