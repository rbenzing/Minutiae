package keyed_test

import (
	"encoding/base64"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
)

// thing is an NSKeyedArchiver archive written by Python's plistlib.
const thing = "" +
	"YnBsaXN0MDDUAQIDBAUGSEtZJGFyY2hpdmVyWCRvYmplY3RzVCR0b3BYJHZlcnNpb25fEA9OU0tleWVkQXJjaGl2ZXKvEBQHCB0hJCcoDywuND" +
	"U2OD9AQUNFRlUkbnVsbNoJCgsMDQ4PEBESExQVFhcYGRobHFYkY2xhc3NSYXRTYmFkVWJ5dGVzVGxpc3RTbWFwUW5UbmFtZVV3aG9sZVN5ZXOA" +
	"E4ACgBFCeHmACYANEAeABoAECdIJHh8gV05TLnRpbWWAAyNBwusRBsAAANEiI1okY2xhc3NuYW1lVk5TRGF0ZdIJHiUmgAUQBdEiI9IJKSorWU" +
	"5TLnN0cmluZ4AIgAfRIi1fEA9OU011dGFibGVTdHJpbmfSCS8wMVpOUy5vYmplY3RzgAyiMjOACoALUWFRYtEiN1dOU0FycmF50wk5Lzo7PVdO" +
	"Uy5rZXlzgBChPIAOoT6AD1FrUXbRIkJcTlNEaWN0aW9uYXJ50QlEgBLRIiPRIkdZQXBwLlRoaW5n0UlKVHJvb3SAARIAAYagAAgAEQAbACQAKQ" +
	"AyAEQAWwBhAHYAfQCAAIQAigCPAJMAlQCaAKAApACmAKgAqgCtAK8AsQCzALUAtwC4AL0AxQDHANAA0wDeAOUA6gDsAO4A8QD2AQABAgEEAQcB" +
	"GQEeASkBKwEuATABMgE0ATYBOQFBAUgBUAFSAVQBVgFYAVoBXAFeAWEBbgFxAXMBdgF5AYMBhgGLAY0AAAAAAAACAQAAAAAAAABMAAAAAAAAAA" +
	"AAAAAAAAABkg=="

type budget struct {
	left, held int64
}

func (b *budget) Alloc(n int64) error {
	if n > b.left {
		return plist.ErrNoBudget
	}
	b.left -= n
	b.held += n
	return nil
}

func (b *budget) Free(n int64) { b.left += n; b.held -= n }

func TestReadFollowsPathsAndGivesTheBudgetBack(t *testing.T) {
	blob, err := base64.StdEncoding.DecodeString(thing)
	if err != nil {
		t.Fatal(err)
	}
	b := &budget{left: 1 << 20}
	state := keyed.Read(blob, b, func(a *keyed.Archive, root any) bool {
		o, ok := a.Object(root, "Thing")
		if !ok {
			t.Fatalf("root is %v", root)
		}
		if at, ok := a.Date(o.F["at"]); !ok || at != 634790413.5 {
			t.Errorf("at = %v, %v", at, ok)
		}
		if at, ok := a.Date(o.F["whole"]); !ok || at != 5 {
			t.Errorf("a whole number of seconds = %v, %v", at, ok)
		}
		if _, ok := a.Date(o.F["none"]); ok || a.Damaged {
			t.Error("a missing date is not damage and no date")
		}
		keys, vals := a.Pairs(must(a.Object(o.F["map"], "NSDictionary")))
		if a.Text(o.F["name"]) != "n" || len(a.Items(o.F["list"])) != 2 || !a.Flag(o.F["yes"]) || string(a.Data(o.F["bytes"])) != "xy" ||
			len(keys) != 1 || a.Text(vals[0]) != "v" || a.Damaged {
			t.Errorf("values differ, damaged %v", a.Damaged)
		}
		return true
	})
	if state != "" || b.held != 0 {
		t.Errorf("state %q, %d bytes kept", state, b.held)
	}
}

func must(o keyed.Object, _ bool) keyed.Object { return o }

func TestReadStatesWhatWentWrong(t *testing.T) {
	blob, _ := base64.StdEncoding.DecodeString(thing)
	for _, tc := range []struct {
		name, want string
		blob       []byte
		left       int64
		f          func(a *keyed.Archive, root any) bool
	}{
		{"no archive", keyed.StateUndecodable, []byte("junk"), 1 << 20, nil},
		{"no memory", keyed.StateBudget, blob, 10, nil},
		{"another class", keyed.StateOtherClass, blob, 1 << 20, func(*keyed.Archive, any) bool { return false }},
		{"a date without a time", keyed.StateDamaged, blob, 1 << 20, func(a *keyed.Archive, root any) bool {
			_, ok := a.Date(must(a.Object(root, "Thing")).F["bad"])
			return !ok
		}},
	} {
		if got := keyed.Read(tc.blob, &budget{left: tc.left}, tc.f); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
