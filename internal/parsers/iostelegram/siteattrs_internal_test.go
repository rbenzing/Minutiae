package iostelegram

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// TestTelegramIOSSiteAttrsKeepTheFirstBadState (plan 4I6b Task 7 fix round 1, M1; the oracle's _attr_lists): every
// decoded copy of a class is built; the first state a build gives bars the value even when two earlier copies differ,
// and two digests that differ are conflict only when no build was barred; a copy not decoded is undecided.
func TestTelegramIOSSiteAttrsKeepTheFirstBadState(t *testing.T) {
	const class = "C"
	copies := func(states ...string) []item {
		var out []item
		for _, st := range states {
			out = append(out, item{Class: class, State: st})
		}
		return out
	}
	for _, c := range []struct {
		name    string
		attrs   []item
		builds  [][2]string // digest, bad of each decoded copy in order
		want    string
		builtN  int
		wantVal string
	}{
		{"differ then undecided", copies(stateDecoded, stateDecoded, stateDecoded), [][2]string{{"a", ""}, {"b", ""}, {"", fieldUndecided}}, fieldUndecided, 3, ""},
		{"undecided then conflict", copies(stateDecoded, stateDecoded, stateDecoded), [][2]string{{"a", ""}, {"", fieldUndecided}, {"", fieldConflict}}, fieldUndecided, 3, ""},
		{"differ", copies(stateDecoded, stateDecoded, stateDecoded), [][2]string{{"a", ""}, {"a", ""}, {"b", ""}}, fieldConflict, 3, ""},
		{"agree", copies(stateDecoded, stateDecoded), [][2]string{{"a", ""}, {"a", ""}}, "", 2, "a"},
		{"one not decoded", copies(stateDecoded, "truncated", stateDecoded), [][2]string{{"a", ""}, {"a", ""}}, fieldUndecided, 2, ""},
	} {
		n := 0
		var wholes []bool
		v, st, ok, err := siteAttrs(c.attrs, class, func(_ postbox.Object, whole bool) (string, string, string, error) {
			b := c.builds[n]
			n++
			wholes = append(wholes, whole)
			return b[0], b[0], b[1], nil
		})
		if err != nil || !ok || st != c.want || n != c.builtN || v != c.wantVal {
			t.Errorf("%s: value %q, state %q, %d built; want %q, %q, %d", c.name, v, st, n, c.wantVal, c.want, c.builtN)
		}
		if c.name == "agree" && (!wholes[0] || !wholes[1]) {
			t.Errorf("agree: whole %v, want every element read to compare", wholes)
		}
	}
	if _, st, ok, err := siteAttrs(copies(), class, func(postbox.Object, bool) (string, string, string, error) { return "", "", "", nil }); ok || st != "" || err != nil {
		t.Errorf("no copy: ok %v, state %q, error %v", ok, st, err)
	}
}

// TestTelegramIOSMergeFlagNames (plan 4I6b Task 8): a resolved medium's entry states the union of the trailing bytes
// of its t6 entry and the flags its detail keys saw, once each, in the vocabulary's order.
func TestTelegramIOSMergeFlagNames(t *testing.T) {
	for _, c := range [][3]string{
		{"trailing-bytes", "nil-and-value", "trailing-bytes,nil-and-value"},
		{"duplicate-key", "trailing-bytes,duplicate-key", "trailing-bytes,duplicate-key"},
		{"mixed-type-key", "mixed-type-key", "mixed-type-key"},
	} {
		if got := mergeFlagNames(c[0], c[1]); got != c[2] {
			t.Errorf("mergeFlagNames(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
