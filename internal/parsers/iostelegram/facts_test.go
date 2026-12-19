package iostelegram_test

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

// factRows are the (pin, value) pairs of every facts.tsv row of key.
func factRows(t *testing.T, key string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for i, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		cols := strings.Split(line, "\t")
		if i == 0 || len(cols) < 3 {
			continue
		}
		if cols[0] == key {
			out[cols[2]] = cols[1]
		}
	}
	return out
}

// TestTelegramIOSFactsMatchTheCode (plan P12, ruling F4; plan 4I6b Task 7: the entity date and reaction time units and
// the entity offset unit; Task 8: the map live period unit; Task 9: the webpage units and content forms; Task 10: t14's
// compaction and key type, ruling F8; ruling F2; plan 4I6c Task 8: t4's compaction and its supersession basis, design
// 4.1, 6.3.2; Task 10: the poll kind labels, the publicity values poll.public and poll.anonymous and the three poll
// units, design 6.6, ruling T6a; plan 4I6d Task 10: the stored definition of the text index, P15): each facts.go constant equals its facts.tsv value at every pin that states it; the six compactions, the
// t14 key type, the t4 supersession basis and the version are stated at all six pins.
func TestTelegramIOSFactsMatchTheCode(t *testing.T) {
	compact := func(b bool) string {
		if b {
			return "without-rowid"
		}
		return "rowid"
	}
	for key, c := range map[string]struct {
		got  string
		pins int
	}{
		"postbox.version":            {strconv.Itoa(iostelegram.PostboxVersionRead), 6},
		"table.compact.t0":           {compact(iostelegram.CompactT0), 6},
		"table.compact.t2":           {compact(iostelegram.CompactT2), 6},
		"table.compact.t7":           {compact(iostelegram.CompactT7), 6},
		"table.compact.t16":          {compact(iostelegram.CompactT16), 6},
		"unit.key_timestamp":         {iostelegram.UnitKeyTimestamp, 1},
		"unit.edit_date":             {iostelegram.UnitEditDate, 1},
		"unit.call_duration":         {iostelegram.UnitCallDuration, 1},
		"unit.autoremove_timeout":    {iostelegram.UnitAutoremoveTimeout, 1},
		"unit.autoremove_countdown":  {iostelegram.UnitAutoremoveCountdown, 1},
		"unit.forward_date":          {iostelegram.UnitForwardDate, 1},
		"fileattr.kind.filename":     {strconv.Itoa(iostelegram.FileAttrKindFileName), 1},
		"action.raw.phone_call":      {strconv.Itoa(iostelegram.ActionRawPhoneCall), 1},
		"unit.entity_date":           {iostelegram.UnitEntityDate, 1},
		"unit.reaction_time":         {iostelegram.UnitReactionTime, 1},
		"entity.offset_unit":         {iostelegram.EntityOffsetUnit, 1},
		"unit.map_live_period":       {iostelegram.UnitMapLivePeriod, 1},
		"unit.webpage_duration":      {iostelegram.UnitWebpageDuration, 1},
		"unit.webpage_pending_date":  {iostelegram.UnitWebpagePendingDate, 1},
		"webpage.content.0":          {iostelegram.WebpageContent0, 1},
		"webpage.content.1":          {iostelegram.WebpageContent1, 1},
		"table.compact.t14":          {compact(iostelegram.CompactT14), 6},
		"table.keytype.t14":          {iostelegram.KeyTypeT14, 6},
		"table.compact.t18":          {compact(iostelegram.CompactT18), 6},
		"table.keytype.t18":          {iostelegram.KeyTypeT18, 6},
		"table.compact.t4":           {compact(iostelegram.CompactT4), 6},
		"t4.supersession":            {iostelegram.T4Supersession, 6},
		"ddl.fts.stored":             {"CREATE VIRTUAL TABLE ft<id> USING " + iostelegram.FTSModule, 1},
		"fts5.version":               {strconv.Itoa(iostelegram.FTSVersion), 1},
		"fts5.version.securedelete":  {strconv.Itoa(iostelegram.FTSVersionSecureDelete), 1},
		"fts.namespaces":             {iostelegram.FTSNamespaces, 1},
		"poll.kind.0":                {iostelegram.PollKind0, 1},
		"poll.kind.1":                {iostelegram.PollKind1, 1},
		"poll.public":                {strconv.Itoa(iostelegram.PollPublic), 1},
		"poll.anonymous":             {strconv.Itoa(iostelegram.PollAnonymous), 1},
		"unit.poll_deadline":         {iostelegram.UnitPollDeadline, 1},
		"unit.poll_deadline_timeout": {iostelegram.UnitPollDeadlineTimeout, 1},
		"unit.poll_option_date":      {iostelegram.UnitPollOptionDate, 1},
	} {
		rows := factRows(t, key)
		if len(rows) != c.pins {
			t.Errorf("facts.tsv states %s at %d pins, want %d", key, len(rows), c.pins)
		}
		for pin, v := range rows {
			if v != c.got {
				t.Errorf("%s@%s: facts.tsv says %q, facts.go %q", key, pin, v, c.got)
			}
		}
	}
}

// TestTelegramIOSNamespaceLabelsMatchTheFacts (design 4.4, rulings T5p, T7 namespaces): every message and peer
// namespace facts.tsv names at the pin is labelled with its value, and a namespace it names not has no label.
func TestTelegramIOSNamespaceLabelsMatchTheFacts(t *testing.T) {
	for _, c := range []struct {
		prefix string
		label  func(int32) string
	}{{"namespace.message.", iostelegram.NamespaceLabel}, {"namespace.peer.", iostelegram.PeerNamespaceLabel}} {
		for ns := int32(-1); ns <= 16; ns++ {
			rows := factRows(t, c.prefix+strconv.Itoa(int(ns)))
			want := rows["24638bc"]
			if got := c.label(ns); got != want {
				t.Errorf("%s%d: label %q, facts.tsv %q", c.prefix, ns, got, want)
			}
		}
	}
	if iostelegram.NamespaceLabel(7) != "ephemeral-local" || iostelegram.NamespaceLabel(8) != "ephemeral-anchored" || iostelegram.PeerNamespaceLabel(7) != "empty" {
		t.Error("the namespace 7 and 8 labels differ from the ruling")
	}
}

// TestTelegramIOSCallAndUserLabelsMatchTheFacts (design 10.3, 10.4, plan P12): every phone-call discard reason and
// every TelegramUser flag bit facts.tsv names at the pin is labelled with its value, and one it names not has no label.
func TestTelegramIOSCallAndUserLabelsMatchTheFacts(t *testing.T) {
	named := 0
	for n := -1; n <= 40; n++ {
		if want := factRows(t, "call.reason."+strconv.Itoa(n))["24638bc"]; iostelegram.CallReasonLabel(int64(n)) != want {
			t.Errorf("call.reason.%d: label %q, facts.tsv %q", n, iostelegram.CallReasonLabel(int64(n)), want)
		} else if want != "" {
			named++
		}
		if n < 0 || n > 31 {
			continue
		}
		if want := factRows(t, "user.flag."+strconv.Itoa(n))["24638bc"]; iostelegram.UserFlagLabel(n) != want {
			t.Errorf("user.flag.%d: label %q, facts.tsv %q", n, iostelegram.UserFlagLabel(n), want)
		} else if want != "" {
			named++
		}
	}
	if named != 13 {
		t.Errorf("%d labels named, facts.tsv names 4 reasons and 9 flags", named)
	}
}

// TestTelegramIOSImageFlagLabelsMatchTheFacts (design 4.9, 6.5; plan 4I6b Task 8, rulings F2, T5a): every
// TelegramMediaImage flag bit facts.tsv names at the pin is labelled with its value, one it names not has no label,
// and the labels of a flags value are the labelled set bits, comma-joined in bit order.
func TestTelegramIOSImageFlagLabelsMatchTheFacts(t *testing.T) {
	var all []string
	for bit := 0; bit < 32; bit++ {
		want := factRows(t, "image.flag."+strconv.Itoa(bit))["24638bc"]
		if got := iostelegram.ImageFlagLabel(bit); got != want {
			t.Errorf("image.flag.%d: label %q, facts.tsv %q", bit, got, want)
		}
		if want != "" {
			all = append(all, want)
		}
	}
	if len(all) != 2 {
		t.Errorf("%d image flags labelled, facts.tsv names 2", len(all))
	}
	if got := iostelegram.ImageFlagLabels(-1); got != strings.Join(all, ",") {
		t.Errorf("labels of every bit %q, want %q", got, strings.Join(all, ","))
	}
	if got := iostelegram.ImageFlagLabels(1 << 30); got != "" {
		t.Errorf("labels of an unnamed bit %q, want none", got)
	}
}
