package keychain_test

import (
	"encoding/asn1"
	"errors"
	"strings"
	"testing"
	"time"

	"howett.net/plist"

	"github.com/rbenzing/minutiae/internal/decode/keychain"
)

type budget struct{ left int64 }

func (b *budget) Alloc(n int64) error {
	if n > b.left {
		return errors.New("no memory left")
	}
	b.left -= n
	return nil
}
func (b *budget) Free(n int64) { b.left += n }

func room() *budget { return &budget{left: 1 << 28} }

func bin(t testing.TB, v any) []byte {
	t.Helper()
	b, err := plist.Marshal(v, plist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestReadListsEveryEntry(t *testing.T) {
	ref := append([]byte("genp"), 5, 0, 0, 0, 0, 0, 0, 0)
	got, err := keychain.Read(bin(t, map[string]any{
		"genp": []any{map[string]any{"v_Data": []byte("x"), "v_PersistentRef": ref, "acct": "ann", "zzzz": "SECRET"}, "no dictionary", map[string]any{"acct": "no data"}},
		"inet": []any{map[string]any{"v_Data": "text"}},
		"next": []any{map[string]any{"v_Data": []byte("y")}}, // a table we do not know is listed too
		"cert": "no list",
	}), room())
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, e := range got.Entries {
		text = append(text, e.Table+":"+string(e.Data)+":"+e.Problem)
	}
	want := "genp:x:|genp::it is no dictionary|genp::it has no v_Data|inet::its v_Data is no data|next:y:"
	if s := strings.Join(text, "|"); s != want {
		t.Errorf("entries %s, want %s", s, want)
	}
	if len(got.Problems) != 1 || !strings.Contains(got.Problems[0], `"cert"`) {
		t.Errorf("problems %q, want the table that is no list", got.Problems)
	}
	e := got.Entries[0]
	if string(e.Ref) != string(ref) || len(e.Clear) != 2 || e.Clear[0].Value != "ann" || !e.Clear[1].Withheld || e.Clear[1].Value != "" {
		t.Errorf("entry %+v", e)
	}
}

func TestReadRefusesWhatIsNoKeychain(t *testing.T) {
	for name, b := range map[string][]byte{"garbage": []byte("bplist00 damaged"), "list": bin(t, []any{"x"}), "empty": nil} {
		if _, err := keychain.Read(b, room()); !errors.Is(err, keychain.ErrFile) {
			t.Errorf("%s: %v, want ErrFile", name, err)
		}
	}
	if _, err := keychain.Read(bin(t, map[string]any{"genp": []any{}}), &budget{}); err == nil || errors.Is(err, keychain.ErrFile) {
		t.Errorf("no memory: %v, want the error of the budget and not a damaged file", err)
	}
}

func der(t testing.TB, class, tag int, compound bool, body []byte) []byte {
	t.Helper()
	b, err := asn1.Marshal(asn1.RawValue{Class: class, Tag: tag, IsCompound: compound, Bytes: body})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pair(t testing.TB, name string, tag int, body []byte) []byte {
	return der(t, 0, asn1.TagSequence, true, append(der(t, 0, asn1.TagUTF8String, false, []byte(name)), der(t, 0, tag, false, body)...))
}

func set(t testing.TB, pairs ...[]byte) []byte {
	var all []byte
	for _, p := range pairs {
		all = append(all, p...)
	}
	return der(t, 0, asn1.TagSet, true, all)
}

func find(t *testing.T, as []keychain.Attribute, name string) keychain.Attribute {
	t.Helper()
	for _, a := range as {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no attribute %q in %d", name, len(as))
	return keychain.Attribute{}
}

func TestAttributesOfBothForms(t *testing.T) {
	when := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	forms := map[uint32][]byte{
		2: bin(t, map[string]any{"acct": []byte("ann"), "svce": "mail", "cdat": when, "tomb": 0, "port": 443, "pkhh": []byte{0xFF, 1}, "zzzz": "SECRET-a", "v_Data": []byte("SECRET-b")}),
		3: set(
			t, pair(t, "acct", asn1.TagOctetString, []byte("ann")), pair(t, "svce", asn1.TagUTF8String, []byte("mail")),
			pair(t, "cdat", asn1.TagGeneralizedTime, []byte("20240506070809Z")), pair(t, "tomb", asn1.TagInteger, []byte{0}),
			pair(t, "port", asn1.TagInteger, []byte{1, 0xBB}), pair(t, "pkhh", asn1.TagOctetString, []byte{0xFF, 1}),
			pair(t, "zzzz", asn1.TagUTF8String, []byte("SECRET-a")), pair(t, "v_Data", asn1.TagOctetString, []byte("SECRET-b")),
		),
	}
	for version, plain := range forms {
		as, err := keychain.Attributes(version, plain, room())
		if err != nil {
			t.Fatal(version, err)
		}
		if len(as) != 8 {
			t.Errorf("version %d: %d attributes, want 8", version, len(as))
		}
		for name, want := range map[string][2]string{
			"acct": {"text", "ann"}, "svce": {"text", "mail"}, "cdat": {"", "2024-05-06T07:08:09Z"}, "tomb": {"", "0"}, "port": {"", "443"}, "pkhh": {"hex", "ff01"},
		} {
			if a := find(t, as, name); a.Value != want[1] || a.Encoding != want[0] || a.Withheld {
				t.Errorf("version %d %s: %+v, want %v", version, name, a, want)
			}
		}
		for name, want := range map[string]string{"zzzz": "SECRET-a", "v_Data": "SECRET-b"} {
			a := find(t, as, name)
			if !a.Withheld || a.Value != "" || a.Size == nil || *a.Size != 8 {
				t.Errorf("version %d %s is not withheld with its size: %+v", version, name, a)
			}
			if r := a.Reveal(); r.Value != want || r.Withheld || r.Encoding != "text" {
				t.Errorf("version %d %s revealed: %+v", version, name, r)
			}
		}
	}
}

func TestAttributesOfTheOldForm(t *testing.T) {
	as, err := keychain.Attributes(0, []byte("SECRET-c"), room())
	if err != nil || len(as) != 1 || as[0].Name != "v_Data" || !as[0].Withheld || as[0].Reveal().Value != "SECRET-c" {
		t.Errorf("%+v %v", as, err)
	}
}

// A form that cannot be read whole gives an error and no attribute; a value of an unknown kind is withheld, not dropped.
func TestAttributesRefusesDamage(t *testing.T) {
	good := set(t, pair(t, "acct", asn1.TagUTF8String, []byte("ann")))
	bad := map[string][]byte{
		"empty": nil, "cut": good[:len(good)-1], "more": append(append([]byte{}, good...), 0), "no pairs": der(t, 0, asn1.TagSet, true, []byte{5, 0}),
		"huge length": {0x31, 0x84, 0xFF, 0xFF, 0xFF, 0xF0, 0x30}, "three values": set(t, der(t, 0, asn1.TagSequence, true, append(pair(t, "a", 12, nil)[2:], 5, 0))),
	}
	for name, b := range bad {
		as, err := keychain.Attributes(3, b, room())
		if !errors.Is(err, keychain.ErrContent) || as != nil {
			t.Errorf("%s: %d attributes, %v, want ErrContent", name, len(as), err)
		}
		if err != nil && strings.Contains(err.Error(), "ann") {
			t.Errorf("%s: the error quotes the content", name)
		}
	}
	if _, err := keychain.Attributes(7, good, room()); !errors.Is(err, keychain.ErrContent) {
		t.Errorf("unknown version: %v", err)
	}
	if as, err := keychain.Attributes(3, set(t, pair(t, "acct", 12, []byte("a")), pair(t, "acct", 12, []byte("b"))), room()); !errors.Is(err, keychain.ErrUnread) || as != nil {
		t.Errorf("one name twice: %v, want ErrUnread: which value counts cannot be decided", err)
	}
	as, err := keychain.Attributes(3, set(t, pair(t, "acct", asn1.TagBitString, []byte{0, 1}), pair(t, "cdat", asn1.TagGeneralizedTime, []byte("not a time"))), room())
	if err != nil || len(as) != 2 || !as[0].Withheld || !as[1].Withheld {
		t.Errorf("values of an unknown kind: %+v %v", as, err)
	}
}

func TestDates(t *testing.T) {
	for in, want := range map[string]string{
		"20240506070809Z": "2024-05-06T07:08:09Z", "20240229000000.25Z": "2024-02-29T00:00:00.25Z", "20230229000000Z": "", "20240506246060Z": "",
		"20240506070809": "", "20240506070809.Z": "", "20240506070809.1234567890Z": "", "2024050607080aZ": "", "20240506070809+0100": "",
	} {
		as, err := keychain.Attributes(3, set(t, pair(t, "cdat", asn1.TagGeneralizedTime, []byte(in))), room())
		if err != nil || len(as) != 1 || as[0].Value != want || as[0].Withheld != (want == "") {
			t.Errorf("%s: %+v %v, want %q", in, as, err, want)
		}
	}
}

// A value that is no plain text, number or date is withheld whole and revealed whole.
func TestCompoundValuesAreNeverLost(t *testing.T) {
	plain := bin(t, map[string]any{
		"acct": map[string]any{"a": []any{"SECRET-x", int64(5), []byte{0xFF, 1}, true}, "b": plist.UID(7)},
		"list": []any{1.5, time.Date(2024, 5, 6, 0, 0, 0, 0, time.UTC)}, "ref": plist.UID(9), "v_Data": []byte{},
	})
	as, err := keychain.Attributes(2, plain, room())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]string{
		"acct": {"dictionary", `{"a": ["SECRET-x", 5, <ff01>, true], "b": uid(7)}`}, "list": {"array", "[1.5, 2024-05-06T00:00:00Z]"}, "ref": {"uid", "uid(9)"}, "v_Data": {"data", ""},
	} {
		a := find(t, as, name)
		if !a.Withheld || a.Value != "" || a.Type != want[0] || a.Size == nil || *a.Size != len(want[1]) {
			t.Errorf("%s: %+v", name, a)
		}
		if r := a.Reveal(); r.Value != want[1] || r.Withheld {
			t.Errorf("%s revealed: %+v, want %s", name, r, want[1])
		}
	}
}

// What this program does not read is not called damaged.
func TestLimitsAreNotDamage(t *testing.T) {
	deep := any("x")
	for range 80 {
		deep = []any{deep}
	}
	if _, err := keychain.Attributes(2, bin(t, map[string]any{"a": deep}), room()); !errors.Is(err, keychain.ErrUnread) || errors.Is(err, keychain.ErrContent) {
		t.Errorf("deep item: %v, want ErrUnread", err)
	}
	if _, err := keychain.Read(bin(t, map[string]any{"genp": deep}), room()); !errors.Is(err, keychain.ErrUnread) || errors.Is(err, keychain.ErrFile) {
		t.Errorf("deep file: %v, want ErrUnread", err)
	}
	got, err := keychain.Read(bin(t, map[string]any{"genp": []any{map[string]any{"v_Data": make([]byte, keychain.MaxItem+1)}}}), room())
	if err != nil || !got.Entries[0].Unread || got.Entries[0].Problem == "" {
		t.Errorf("large item: %v %v", got.Entries, err)
	}
}

func FuzzAttributes(f *testing.F) {
	f.Add(uint32(3), set(f, pair(f, "acct", asn1.TagUTF8String, []byte("ann")), pair(f, "v_Data", asn1.TagOctetString, []byte{1})))
	f.Add(uint32(2), bin(f, map[string]any{"acct": "ann", "v_Data": []byte("x")}))
	f.Fuzz(func(t *testing.T, version uint32, b []byte) {
		as, err := keychain.Attributes(version%4, b, room())
		if err != nil && as != nil {
			t.Error("attributes beside an error")
		}
		for _, a := range as {
			if a.Withheld != (a.Value == "" && a.Encoding == "" && a.Withheld) {
				t.Errorf("a withheld attribute shows a value")
			}
		}
	})
}
