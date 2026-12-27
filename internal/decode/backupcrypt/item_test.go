package backupcrypt_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"howett.net/plist"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
)

type keychainItem struct {
	Data []byte `plist:"v_Data"`
}

type expectItem struct {
	Table, Label, State string
	Version, Class      uint32
}

// keychainItems are the items of the fixture by label, with what each must come to.
func keychainItems(t testing.TB, fx fixture) (map[string][]byte, []expectItem) {
	t.Helper()
	for _, f := range fx.expect.Files {
		if f.Domain != "KeychainDomain" {
			continue
		}
		var tables map[string][]keychainItem
		if _, err := plist.Unmarshal(decryptFile(t, fx, f), &tables); err != nil {
			t.Fatal(err)
		}
		out, next := map[string][]byte{}, map[string]int{}
		for _, x := range fx.expect.Keychain {
			out[x.Label] = tables[x.Table][next[x.Table]].Data
			next[x.Table]++
		}
		return out, fx.expect.Keychain
	}
	t.Fatal("the fixture has no keychain")
	return nil, nil
}

func TestOpenItem(t *testing.T) {
	fx := load(t)
	keys, _ := unlock(t, fx, "Manifest.plist")
	items, want := keychainItems(t, fx)
	for _, x := range want {
		it, err := keys.OpenItem(items[x.Label])
		if x.Label != "short" && (it.Version != x.Version || it.Class != x.Class) {
			t.Errorf("%s: version %d class %d, want %d and %d", x.Label, it.Version, it.Class, x.Version, x.Class)
		}
		var wantErr error
		switch x.State {
		case "damaged":
			wantErr = backupcrypt.ErrItem
		case "unsupported":
			wantErr = backupcrypt.ErrItemVersion
		case "unavailable":
			wantErr = backupcrypt.ErrClass
		}
		if !errors.Is(err, wantErr) || (err == nil) != (wantErr == nil) {
			t.Errorf("%s: error %v, want %v", x.Label, err, wantErr)
		}
		if (err == nil) != bytes.Contains(it.Plain, []byte("SECRET-")) || it.Authenticated != (x.State == "read") {
			t.Errorf("%s: %d plain bytes, authenticated %v, state %s", x.Label, len(it.Plain), it.Authenticated, x.State)
		}
	}
}

// Every changed bit of an authenticated item is noticed, wherever it is after the version.
func TestOpenItemNoticesEveryChangedByte(t *testing.T) {
	fx := load(t)
	keys, _ := unlock(t, fx, "Manifest.plist")
	items, _ := keychainItems(t, fx)
	good := items["wifi"]
	for i := 4; i < len(good); i++ {
		if i > 4 && i < 8 {
			continue // the upper bits of the class are flags, only the low four name it
		}
		b := bytes.Clone(good)
		b[i] ^= 1
		if it, err := keys.OpenItem(b); err == nil || it.Plain != nil {
			t.Errorf("a change of byte %d is not noticed", i)
		}
	}
	for n := range good {
		if it, err := keys.OpenItem(good[:n]); !errors.Is(err, backupcrypt.ErrItem) && !errors.Is(err, backupcrypt.ErrItemVersion) || it.Plain != nil {
			t.Fatalf("cut to %d bytes: %v", n, err)
		}
	}
	huge := bytes.Clone(good)
	binary.LittleEndian.PutUint32(huge[8:], 0xFFFFFFF0)
	if _, err := keys.OpenItem(huge); !errors.Is(err, backupcrypt.ErrItem) {
		t.Errorf("a key length beyond the item: %v", err)
	}
}

func FuzzOpenItem(f *testing.F) {
	fx := load(f)
	keys, _ := unlock(f, fx, "Manifest.plist")
	items, _ := keychainItems(f, fx)
	for _, l := range []string{"wifi", "old", "device", "new"} {
		f.Add(items[l])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		it, err := keys.OpenItem(b)
		if err != nil && (it.Plain != nil || !errors.Is(err, backupcrypt.ErrItem) && !errors.Is(err, backupcrypt.ErrItemVersion) && !errors.Is(err, backupcrypt.ErrClass)) {
			t.Errorf("%d plain bytes with error %v", len(it.Plain), err)
		}
		if len(it.Plain) > len(b) {
			t.Errorf("%d bytes from %d", len(it.Plain), len(b))
		}
	})
}
