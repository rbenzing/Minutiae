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

// TestTelegramIOSFactsMatchTheCode (plan P12, ruling F4): each facts.go constant equals its facts.tsv value at every
// pin that states it; the four compactions and the version are stated at all six pins.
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
		"postbox.version":           {strconv.Itoa(iostelegram.PostboxVersionRead), 6},
		"table.compact.t0":          {compact(iostelegram.CompactT0), 6},
		"table.compact.t2":          {compact(iostelegram.CompactT2), 6},
		"table.compact.t7":          {compact(iostelegram.CompactT7), 6},
		"table.compact.t16":         {compact(iostelegram.CompactT16), 6},
		"unit.key_timestamp":        {iostelegram.UnitKeyTimestamp, 1},
		"unit.edit_date":            {iostelegram.UnitEditDate, 1},
		"unit.call_duration":        {iostelegram.UnitCallDuration, 1},
		"unit.autoremove_timeout":   {iostelegram.UnitAutoremoveTimeout, 1},
		"unit.autoremove_countdown": {iostelegram.UnitAutoremoveCountdown, 1},
		"unit.forward_date":         {iostelegram.UnitForwardDate, 1},
		"fileattr.kind.filename":    {strconv.Itoa(iostelegram.FileAttrKindFileName), 1},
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
