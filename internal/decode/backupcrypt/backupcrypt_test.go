package backupcrypt_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"howett.net/plist"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
)

type expectFile struct {
	Domain, Path, Special, SHA256 string
	FileID                        string `json:"file_id"`
	Class                         uint32
	Size                          int64
}

type fixture struct {
	files  map[string][]byte
	expect struct {
		Password       string
		ManifestSHA256 string `json:"manifest_sha256"`
		Files          []expectFile
		Keychain       []expectItem
	}
}

type manifestPlist struct {
	BackupKeyBag, ManifestKey []byte
}

func load(t testing.TB) fixture {
	t.Helper()
	z, err := zip.OpenReader("testdata/backup.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	fx := fixture{files: map[string][]byte{}}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if fx.files[f.Name], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
	}
	if err := json.Unmarshal(fx.files["expect.json"], &fx.expect); err != nil {
		t.Fatal(err)
	}
	return fx
}

func (fx fixture) plist(t testing.TB, name string) (m manifestPlist) {
	t.Helper()
	if _, err := plist.Unmarshal(fx.files[name], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func password(t testing.TB, s string) backupcrypt.Password {
	t.Helper()
	p, err := backupcrypt.ParsePassword([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func unlock(t testing.TB, fx fixture, name string) (*backupcrypt.Keys, manifestPlist) {
	t.Helper()
	m := fx.plist(t, name)
	bag, err := backupcrypt.ParseKeyBag(m.BackupKeyBag)
	if err != nil {
		t.Fatal(err)
	}
	k, err := bag.Unlock(context.Background(), password(t, fx.expect.Password))
	if err != nil {
		t.Fatal(err)
	}
	return k, m
}

func decryptFile(t testing.TB, fx fixture, f expectFile) []byte {
	t.Helper()
	// the wrapped key is in the file record, which this package does not read; the generator derives it from the path
	key := sha256.Sum256([]byte("test key file " + f.Path))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	out := bytes.Clone(fx.files[f.FileID[:2]+"/"+f.FileID])
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(out, out)
	out = out[:len(out)-int(out[len(out)-1])]
	if digest(out) != f.SHA256 {
		t.Fatalf("%s: the fixture and its oracle differ", f.Path)
	}
	return out
}

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// The generator has its own cipher (checked against FIPS 197 and RFC 3394) and Python's own key derivation.
func TestManifestDecryptsAsTheOracleSays(t *testing.T) {
	fx := load(t)
	for _, name := range []string{"Manifest.plist", "Manifest-one-round.plist"} {
		keys, m := unlock(t, fx, name)
		fk, err := keys.FileKey(m.ManifestKey)
		if err != nil {
			t.Fatal(name, err)
		}
		if fk.Class() != 3 {
			t.Errorf("%s: class %d, want 3", name, fk.Class())
		}
		var out bytes.Buffer
		// one byte at a time: no result depends on how the reader cuts its blocks
		res, err := fk.Decrypt(context.Background(), iotest.OneByteReader(bytes.NewReader(fx.files["Manifest.db"])), &out)
		if err != nil {
			t.Fatal(name, err)
		}
		want := backupcrypt.Result{Read: int64(len(fx.files["Manifest.db"])), Written: int64(out.Len()), Padding: backupcrypt.PaddingValid}
		if res != want {
			t.Errorf("%s: %+v, want %+v", name, res, want)
		}
		if got := digest(out.Bytes()); got != fx.expect.ManifestSHA256 {
			t.Errorf("%s: SHA-256 %s, the oracle says %s", name, got, fx.expect.ManifestSHA256)
		}
	}
}

func TestWrongPasswordGivesNothing(t *testing.T) {
	fx := load(t)
	bag, err := backupcrypt.ParseKeyBag(fx.plist(t, "Manifest.plist").BackupKeyBag)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"wrong", fx.expect.Password + " ", strings.ToUpper(fx.expect.Password)} {
		k, err := bag.Unlock(context.Background(), password(t, p))
		if k != nil || !errors.Is(err, backupcrypt.ErrPassword) {
			t.Errorf("keys %v, err %v, want ErrPassword", k != nil, err)
		}
		if err != nil && strings.Contains(err.Error(), p) {
			t.Error("the error quotes the password")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := bag.Unlock(ctx, password(t, fx.expect.Password)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestClassBoundToTheDeviceIsNamed(t *testing.T) {
	keys, _ := unlock(t, load(t), "Manifest.plist")
	ps := keys.Problems()
	if want := []backupcrypt.ClassProblem{{Class: 9, Reason: backupcrypt.ReasonDevice}, {Class: 11, Reason: backupcrypt.ReasonDevice}}; fmt.Sprint(ps) != fmt.Sprint(want) {
		t.Fatalf("problems %+v, want classes 9 and 11 bound to the device", ps)
	}
	for _, c := range []struct {
		name string
		key  []byte
		want error
	}{
		{"device class", append([]byte{11, 0, 0, 0}, make([]byte, 40)...), backupcrypt.ErrClass},
		{"unknown class", append([]byte{99, 0, 0, 0}, make([]byte, 40)...), backupcrypt.ErrClass},
		{"damaged key", append([]byte{3, 0, 0, 0}, make([]byte, 40)...), backupcrypt.ErrFileKey},
		{"short", make([]byte, 43), backupcrypt.ErrFileKey},
		{"long", make([]byte, 45), backupcrypt.ErrFileKey},
		{"none", nil, backupcrypt.ErrFileKey},
	} {
		if _, err := keys.FileKey(c.key); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

const tagClass = "CLAS" //nolint:misspell // the tag of the format

func tlv(tag string, v []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte(tag), uint32(len(v))), v...)
}

func num(tag string, v uint32) []byte { return tlv(tag, binary.BigEndian.AppendUint32(nil, v)) }

func TestDamagedKeyBagIsRefused(t *testing.T) {
	good := load(t).plist(t, "Manifest.plist").BackupKeyBag
	head := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	salt, class := tlv("SALT", make([]byte, 20)), head(tlv("UUID", make([]byte, 16)), num(tagClass, 1), num("WRAP", 2), tlv("WPKY", make([]byte, 40)))
	uuid := tlv("UUID", make([]byte, 16))
	cases := map[string][]byte{
		"empty":              nil,
		"cut in a value":     good[:len(good)-1],
		"cut in a header":    append(bytes.Clone(good), "WP"...),
		"length past end":    head(uuid, []byte("SALT\xff\xff\xff\xff")),
		"no salt":            head(uuid, num("ITER", 1), class),
		"no iterations":      head(uuid, salt, class),
		"zero iterations":    head(uuid, salt, num("ITER", 0), class),
		"too many":           head(uuid, salt, num("ITER", backupcrypt.MaxIterations+1), class),
		"too many, first":    head(uuid, salt, num("ITER", 1), num("DPIC", 0xffffffff), tlv("DPSL", make([]byte, 20)), class),
		"half a first round": head(uuid, salt, num("ITER", 1), num("DPIC", 5), class),
		"salt twice":         head(uuid, salt, salt, num("ITER", 1), class),
		"short number":       head(uuid, salt, tlv("ITER", []byte{1}), class),
		"no class":           head(uuid, salt, num("ITER", 1)),
		"over the size":      make([]byte, backupcrypt.MaxKeyBag+1),
		"too many classes":   head(uuid, salt, num("ITER", 1), bytes.Repeat(class, backupcrypt.MaxClasses+1)),
	}
	for name, b := range cases {
		if _, err := backupcrypt.ParseKeyBag(b); !errors.Is(err, backupcrypt.ErrKeyBag) {
			t.Errorf("%s: %v, want ErrKeyBag", name, err)
		}
	}
	if _, err := backupcrypt.ParseKeyBag(head(uuid, tlv("NEWT", []byte("x")), salt, num("ITER", 1), class)); err != nil {
		t.Errorf("an unknown tag: %v, want it ignored", err)
	}
}

// A class that the bag gives twice, or without a key, has no key: which one counts cannot be decided.
func TestUndecidedClassHasNoKey(t *testing.T) {
	fx := load(t)
	bag := fx.plist(t, "Manifest.plist").BackupKeyBag
	i := bytes.Index(bag, num(tagClass, 4)) - 24 // its UUID record
	one := bag[i : i+24+3*12+48]
	noKey := bytes.Join([][]byte{tlv("UUID", make([]byte, 16)), num(tagClass, 5), num("WRAP", 2)}, nil)
	b, err := backupcrypt.ParseKeyBag(bytes.Join([][]byte{bag, one, noKey}, nil))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := b.Unlock(context.Background(), password(t, fx.expect.Password))
	if err != nil {
		t.Fatal(err)
	}
	want := []backupcrypt.ClassProblem{{Class: 4, Reason: backupcrypt.ReasonTwice}, {Class: 5, Reason: backupcrypt.ReasonNoKey}, {Class: 9, Reason: backupcrypt.ReasonDevice}, {Class: 11, Reason: backupcrypt.ReasonDevice}}
	if got := keys.Problems(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("problems %v, want %v", got, want)
	}
}

func TestDecryptStatesWhatIsNotWhole(t *testing.T) {
	fx := load(t)
	keys, m := unlock(t, fx, "Manifest.plist")
	fk, err := keys.FileKey(m.ManifestKey)
	if err != nil {
		t.Fatal(err)
	}
	enc := fx.files["Manifest.db"]
	run := func(in []byte) (backupcrypt.Result, []byte) {
		t.Helper()
		var out bytes.Buffer
		res, err := fk.Decrypt(context.Background(), bytes.NewReader(in), &out)
		if err != nil {
			t.Fatal(err)
		}
		if res.Written != int64(out.Len()) || res.Read != int64(len(in)) {
			t.Errorf("%+v for %d bytes in and %d out", res, len(in), out.Len())
		}
		return res, out.Bytes()
	}
	if res, _ := run(nil); res.Padding != backupcrypt.PaddingEmpty {
		t.Errorf("empty: %+v", res)
	}
	if res, out := run(enc[:15]); res.Padding != backupcrypt.PaddingInvalid || res.Tail != 15 || len(out) != 0 {
		t.Errorf("15 bytes: %+v", res)
	}
	// the end is missing: the blocks that are there are all written, the last one included
	if res, out := run(enc[:4096+7]); res.Padding != backupcrypt.PaddingInvalid || res.Tail != 7 || len(out) != 4096 || !bytes.HasPrefix(out, []byte("SQLite format 3\x00")) {
		t.Errorf("cut: %+v", res)
	}
	if res, out := run(enc[:4096]); res.Padding != backupcrypt.PaddingInvalid || res.Tail != 0 || len(out) != 4096 {
		t.Errorf("cut on a block: %+v", res)
	}
}

func TestDecryptErrors(t *testing.T) {
	fx := load(t)
	keys, m := unlock(t, fx, "Manifest.plist")
	fk, err := keys.FileKey(m.ManifestKey)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	in := func() io.Reader { return bytes.NewReader(fx.files["Manifest.db"]) }
	if _, err := fk.Decrypt(context.Background(), io.MultiReader(io.LimitReader(in(), 100), iotest.ErrReader(boom)), io.Discard); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}
	if _, err := fk.Decrypt(context.Background(), in(), failWriter{boom}); !errors.Is(err, boom) {
		t.Errorf("write error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fk.Decrypt(ctx, in(), io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
	if _, err := (backupcrypt.FileKey{}).Decrypt(context.Background(), in(), io.Discard); err == nil {
		t.Error("the zero key decrypts")
	}
}

type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

func TestParsePassword(t *testing.T) {
	fx := load(t)
	bag, err := backupcrypt.ParseKeyBag(fx.plist(t, "Manifest.plist").BackupKeyBag)
	if err != nil {
		t.Fatal(err)
	}
	for _, end := range []string{"", "\n", "\r\n"} { // the end of a line that an editor adds
		if _, err := bag.Unlock(context.Background(), password(t, fx.expect.Password+end)); err != nil {
			t.Errorf("%q: %v", end, err)
		}
	}
	if _, err := bag.Unlock(context.Background(), password(t, "\xef\xbb\xbf"+fx.expect.Password)); err != nil {
		t.Errorf("with a byte order mark: %v", err)
	}
	for name, b := range map[string][]byte{
		"empty": nil, "only a line end": []byte("\r\n"), "not UTF-8": []byte("secret\xff"), "two lines": []byte("secret\nsecond"),
		"too long": bytes.Repeat([]byte("s"), backupcrypt.MaxPassword+1),
	} {
		_, err := backupcrypt.ParsePassword(b)
		if !errors.Is(err, backupcrypt.ErrPasswordFile) {
			t.Errorf("%s: %v, want ErrPasswordFile", name, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error quotes the file", name)
		}
	}
}

// No formatting verb and no encoder shows a password or a key.
func TestSecretsAreNeverShown(t *testing.T) {
	fx := load(t)
	keys, m := unlock(t, fx, "Manifest.plist")
	bag, _ := backupcrypt.ParseKeyBag(m.BackupKeyBag)
	fk, err := keys.FileKey(m.ManifestKey)
	if err != nil {
		t.Fatal(err)
	}
	item := backupcrypt.Item{Version: 3, Plain: []byte("SECRET")}
	for name, v := range map[string]any{"Password": password(t, fx.expect.Password), "Keys": *keys, "*Keys": keys, "FileKey": fk, "*FileKey": &fk, "KeyBag": *bag, "*KeyBag": bag, "Item": item, "*Item": &item} {
		want := "[secret]"
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			if got := fmt.Sprintf(verb, v); got != want {
				t.Errorf("%s with %s shows %q", name, verb, got)
			}
		}
		if b, err := json.Marshal(v); err != nil || string(b) != `"`+want+`"` {
			t.Errorf("%s as JSON: %s, %v", name, b, err)
		}
	}
}

func FuzzKeyBag(f *testing.F) {
	fx := load(f)
	f.Add(fx.plist(f, "Manifest.plist").BackupKeyBag)
	f.Add(fx.plist(f, "Manifest-one-round.plist").BackupKeyBag)
	f.Fuzz(func(t *testing.T, b []byte) {
		if _, err := backupcrypt.ParseKeyBag(b); err != nil && !errors.Is(err, backupcrypt.ErrKeyBag) {
			t.Errorf("untyped error %v", err)
		}
	})
}

func FuzzDecrypt(f *testing.F) {
	fx := load(f)
	keys, m := unlock(f, fx, "Manifest.plist")
	fk, err := keys.FileKey(m.ManifestKey)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(fx.files["Manifest.db"][:64])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		var out bytes.Buffer
		res, err := fk.Decrypt(context.Background(), bytes.NewReader(b), &out)
		if err != nil {
			t.Fatal(err)
		}
		n := int64(len(b))
		switch lost := n - res.Written - res.Tail; {
		case res.Read != n || res.Written != int64(out.Len()):
			t.Errorf("%+v for %d bytes in, %d out", res, n, out.Len())
		case res.Padding == backupcrypt.PaddingValid && (lost < 1 || lost > 16 || res.Tail != 0):
			t.Errorf("valid padding of %d bytes: %+v", lost, res)
		case res.Padding != backupcrypt.PaddingValid && lost != 0:
			t.Errorf("%d bytes are missing without a word: %+v", lost, res)
		}
	})
}
