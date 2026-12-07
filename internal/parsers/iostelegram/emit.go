package iostelegram

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
)

// The caps of the counts (plan "Notes, warnings, reasons", P13).
const (
	maxClassNote    = 1000 // the classes_seen note, in bytes
	maxClassesShown = 64   // the classes named in classes_seen; the rest are other:<n>
	maxClassesKept  = 4096 // the distinct classes counted one by one; past it an item counts as other (hostile input)
)

// counters are the work counters and the item counts of one Parse (P13, Q14: work counters only in Stage A). The
// mapping counts every item, past the 64-item list cap too, so the counts are never those of the capped payload.
type counters struct {
	entryDecodes  int64            // t7 entries handed to the decoder
	peerGets      int64            // t2 Gets of the peer join: one per distinct peer
	mediaGets     int64            // t6 lookups of the media refs: one per distinct MediaKey while the cache holds it
	embedGets     int64            // t7 lookups of an embedding message: one per distinct embedding index while cached
	readStateGets int64            // t14 Gets of the read states: one per distinct peer of the messages
	aboutGets     int64            // t18 Gets of the about text: one per canonical user contact (none when t18 is absent or differs)
	items         map[string]int64 // item state -> items
	classes       map[string]int64 // class name, or unknown:0x<hash>, -> items
	classOverflow int64            // items not counted by class: maxClassesKept was reached
	peers         map[string]int64 // t2 row read state (decoded, the stop's word, a value cell's state) -> rows
	contactKeyBad int64            // t16 keys that are not 8-byte BLOBs (keySet.malformed)
}

func newCounters() counters {
	return counters{items: map[string]int64{}, classes: map[string]int64{}, peers: map[string]int64{}}
}

// countItem counts one item's state and class.
func (c *counters) countItem(it item) {
	c.items[it.State]++
	if !it.HasHash {
		return
	}
	name := it.Class
	if name == "" {
		name = fmt.Sprintf("unknown:0x%08x", it.Hash)
	}
	if _, seen := c.classes[name]; !seen && len(c.classes) >= maxClassesKept {
		c.classOverflow++
		return
	}
	c.classes[name]++
}

// The no-name warning of a contact (design 10.4, the 4I R2 shape): one per record up to maxNoNameWarnings, then one
// summary of the rest.
const (
	reasonNoName      = "t2 user row has no name, phone or username"
	maxNoNameWarnings = 1000
)

// countingEmitter is the emitter of Parse (P13, as 4I4-P9): it hands every record on, counts raw.entry_state of each
// t7 record and warns at its locator about each of the first maxNoNameWarnings contacts that name nobody (noNameUser);
// finish states the counts in notes and the counted warnings.
type countingEmitter struct {
	parse.Emitter
	stats   *counters
	entries map[string]int64
	noName  int64 // contacts that name nobody
}

func newCountingEmitter(out parse.Emitter, stats *counters) *countingEmitter {
	return &countingEmitter{Emitter: out, stats: stats, entries: map[string]int64{}}
}

// Emit counts the record's entry state, hands it on, then warns about a contact that names nobody.
func (c *countingEmitter) Emit(ctx context.Context, r records.Record) error {
	if raw, ok := r.Payload["raw"].(map[string]any); ok {
		if st, ok := raw["entry_state"].(string); ok {
			c.entries[st]++
		}
	}
	if err := c.Emitter.Emit(ctx, r); err != nil {
		return err
	}
	if !noNameUser(r) {
		return nil
	}
	c.noName++
	if c.noName > maxNoNameWarnings {
		return nil
	}
	return c.Warn(ctx, r.Locator, reasonNoName)
}

// countsText is "<state>:<n>,…" of the non-zero counts in the order of states, skipping the states in skip; total is
// their sum.
func countsText(counts map[string]int64, states []string, skip ...string) (text string, total int64) {
	var parts []string
	for _, s := range states {
		if n := counts[s]; n > 0 && !slices.Contains(skip, s) {
			parts = append(parts, s+":"+strconv.FormatInt(n, 10))
			total += n
		}
	}
	return strings.Join(parts, ","), total
}

// classesText is classes_seen: "<class>:<n>,…" by count, then name, at most maxClassesShown, then other:<n> for the
// rest (and the items past maxClassesKept). It stays within maxClassNote bytes without losing a count (design 14:
// never a silent cut): from the first class whose part would not fit beside the other:<n> part (room is kept for the
// largest n it can take), that class and every one after it are counted in other.
func (c *counters) classesText() string {
	names := make([]string, 0, len(c.classes))
	total := c.classOverflow
	for n, k := range c.classes {
		names = append(names, n)
		total += k
	}
	slices.SortFunc(names, func(a, b string) int {
		if c.classes[a] != c.classes[b] {
			if c.classes[a] > c.classes[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	reserve := len(",other:") + len(strconv.FormatInt(total, 10))
	var parts []string
	size, other, full := 0, c.classOverflow, false
	for i, n := range names {
		part := n + ":" + strconv.FormatInt(c.classes[n], 10)
		add := len(part)
		if i > 0 {
			add++
		}
		if full = full || i >= maxClassesShown || size+add+reserve > maxClassNote; full {
			other += c.classes[n]
			continue
		}
		parts, size = append(parts, part), size+add
	}
	if other > 0 {
		parts = append(parts, "other:"+strconv.FormatInt(other, 10))
	}
	return strings.Join(parts, ",")
}

// finish states the counts (plan "Notes, warnings, reasons"): the notes entry_states, object_states and classes_seen;
// the summary of the contacts that name nobody past maxNoNameWarnings; one counted warning for the entries not
// decoded, one for the items neither decoded nor sealed, one for the t2 rows not decoded and one for the t16 keys
// that are not 8-byte BLOBs.
func (c *countingEmitter) finish(ctx context.Context) error {
	if rest := c.noName - maxNoNameWarnings; rest > 0 {
		reason := reasonNoName + ": " + strconv.FormatInt(c.noName, 10) + " records, " + strconv.FormatInt(rest, 10) + " not warned one by one"
		if err := c.Warn(ctx, "sqlite:table="+tablePeers, reason); err != nil {
			return err
		}
	}
	es, _ := countsText(c.entries, entryStates())
	c.Note("entry_states", es) // at most seven states: far below the note cap
	if ost, _ := countsText(c.stats.items, itemStates()); ost != "" {
		c.Note("object_states", ost)
	}
	if cs := c.stats.classesText(); cs != "" {
		c.Note("classes_seen", cs)
	}
	if text, n := countsText(c.entries, entryStates(), stateDecoded); n > 0 {
		reason := "telegram-ios-entry-undecoded: " + tableMessages + ": " + strconv.FormatInt(n, 10) + " records (" + text + ")"
		if err := c.Warn(ctx, "sqlite:table="+tableMessages, reason); err != nil {
			return err
		}
	}
	if text, n := countsText(c.stats.items, itemStates(), stateDecoded, itemSealed); n > 0 {
		reason := "telegram-ios-object-undecoded: " + strconv.FormatInt(n, 10) + " items (" + text + ")"
		if err := c.Warn(ctx, "sqlite:table="+tableMessages, reason); err != nil {
			return err
		}
	}
	if text, n := countsText(c.stats.peers, entryStates(), stateDecoded); n > 0 {
		reason := "telegram-ios-peer-undecoded: " + tablePeers + ": " + strconv.FormatInt(n, 10) + " rows (" + text + ")"
		if err := c.Warn(ctx, "sqlite:table="+tablePeers, reason); err != nil {
			return err
		}
	}
	if n := c.stats.contactKeyBad; n > 0 {
		reason := "telegram-ios-contact-key-malformed: " + tableContacts + ": " + strconv.FormatInt(n, 10) + " keys are not 8-byte BLOBs and name no peer"
		if err := c.Warn(ctx, "sqlite:table="+tableContacts, reason); err != nil {
			return err
		}
	}
	return nil
}
