package androidsignal

import (
	"encoding/base64"
	"testing"
)

func TestUnbase64AgreesWithTheStandardDecoder(t *testing.T) {
	for _, s := range []string{"", "QQ==", "QUI=", "QUJD", "QUJDRA==", "Q", "QQ", "QQ=", "====", "Q===", "QQ==QUJD", "QU=D", "QU\nD", "Q-_D", "////", "++++"} {
		want, err := base64.StdEncoding.DecodeString(s)
		got, ok := unbase64([]byte(s))
		if s == "QU\nD" {
			err = base64.CorruptInputError(2) // the standard decoder skips line breaks; a stored value has none
		}
		if ok != (err == nil) || ok && string(got) != string(want) {
			t.Errorf("unbase64(%q) = %q, %v; the standard decoder says %q, %v", s, got, ok, want, err)
		}
	}
}

func TestReadFieldsRefusesWhatIsNoMessage(t *testing.T) {
	for name, b := range map[string][]byte{
		"field number 0": {0x00, 0x01}, "a length past the end": {0x0A, 0x05, 'a'}, "a huge length": {0x0A, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01},
		"a varint without an end": {0x08, 0x80}, "a varint of eleven bytes": {0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}, "a fixed value": {0x09, 1, 2, 3, 4, 5, 6, 7, 8},
	} {
		if fs, ok := readFields(b); ok {
			t.Errorf("%s: read as %v", name, fs)
		}
	}
	fs, ok := readFields([]byte{0x08, 0x96, 0x01, 0x12, 0x02, 'h', 'i', 0x18, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01})
	if !ok || len(fs) != 3 || fs[0].Int != 150 || string(fs[1].Data) != "hi" || fs[2].Int != 1<<64-1 {
		t.Errorf("fields %v, %v", fs, ok)
	}
}

func FuzzEncodedBody(f *testing.F) {
	f.Add([]byte("CgNlcmE="))
	f.Add([]byte("!!"))
	f.Fuzz(func(_ *testing.T, b []byte) {
		fs, _ := encodedBody(b)
		profileFacts(fs)
		firstText(fs, "k")
		groupCall(b)
	})
}
