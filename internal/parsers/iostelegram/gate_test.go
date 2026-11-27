package iostelegram_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

func header(t *testing.T, name string) []byte {
	t.Helper()
	return gunzip(t, filepath.Join("testdata", "headers", name+".bin.gz"))
}

type gateCase struct {
	verdict  string
	failed   []string
	reserved int
}

func gateOf(t *testing.T, b []byte) gateCase {
	t.Helper()
	v, failed, reserved, _, err := iostelegram.GateVerdict(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return gateCase{v, failed, reserved}
}

func sameGate(a, b gateCase) bool {
	return a.verdict == b.verdict && a.reserved == b.reserved && slices.Equal(a.failed, b.failed)
}

// TestTelegramIOSGateVerdicts (design 5, rulings F13, B7): every header fixture's verdict, failed rules (table order
// H1 H2 H3 P1 P2 P3 P4 P5 E1 E2 E3, stated for undecided only) and byte 20 equal headers.expect.json, the independent
// oracle's, the high-entropy random and text shapes (the entropy hint, asked only when H1 fails) included; then each
// rule is flipped alone from the plaintext image and from the cipher image.
func TestTelegramIOSGateVerdicts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "headers", "headers.expect.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exp map[string]headerVerdict
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatal(err)
	}
	if len(exp) != 11 {
		t.Fatalf("%d header verdicts, want 11", len(exp))
	}
	for name, w := range exp {
		want := gateCase{w.Verdict, w.Failed, -1}
		if w.Reserved != nil {
			want.reserved = *w.Reserved
		}
		if len(want.failed) == 0 {
			want.failed = nil
		}
		if got := gateOf(t, header(t, name)); !sameGate(got, want) {
			t.Errorf("%s: gate %+v, oracle %+v", name, got, want)
		}
	}

	plain, cipher := header(t, "plaintext"), header(t, "cipher")
	mod := func(b []byte, f func(c []byte) []byte) []byte { return f(bytes.Clone(b)) }
	cipherP := []string{"P1", "P2", "P3", "P4"} // ciphertext past byte 32: P1-P4 fail, P5 holds (reserve 80)
	cases := []struct {
		name string
		b    []byte
		want gateCase
	}{
		{"plaintext H1", mod(plain, func(c []byte) []byte { c[0] = 'X'; return c }), gateCase{"not-sqlite", nil, -1}},
		{"plaintext H2", mod(plain, func(c []byte) []byte { c[16], c[17] = 3, 0; return c }), gateCase{"undecided", []string{"H2", "P5", "E1", "E2", "E3"}, 0}},
		{"plaintext H3", mod(plain, func(c []byte) []byte { c[21] = 65; return c }), gateCase{"undecided", []string{"H3", "E1", "E2"}, 0}},
		{"plaintext P1", mod(plain, func(c []byte) []byte { binary.BigEndian.PutUint32(c[44:], 5); return c }), gateCase{"undecided", []string{"P1", "E1", "E2"}, 0}},
		{"plaintext P2", mod(plain, func(c []byte) []byte { binary.BigEndian.PutUint32(c[56:], 4); return c }), gateCase{"undecided", []string{"P2", "E1", "E2"}, 0}},
		{"plaintext P3", mod(plain, func(c []byte) []byte { c[72] = 1; return c }), gateCase{"undecided", []string{"P3", "E1", "E2"}, 0}},
		{"plaintext P4", mod(plain, func(c []byte) []byte { c[100] = 0x02; return c }), gateCase{"undecided", []string{"P4", "E1", "E2"}, 0}},
		{"plaintext P5", mod(plain, func(c []byte) []byte { c[16], c[17], c[20] = 2, 0, 64; return c }), gateCase{"undecided", []string{"P5", "E2"}, 64}},
		{"plaintext short", plain[:111], gateCase{"not-sqlite", nil, -1}},
		{"cipher H2", mod(cipher, func(c []byte) []byte { c[16], c[17] = 3, 0; return c }), gateCase{"undecided", slices.Concat([]string{"H2"}, cipherP, []string{"P5", "E3"}), 80}},
		{"cipher H3", mod(cipher, func(c []byte) []byte { c[22] = 33; return c }), gateCase{"undecided", slices.Concat([]string{"H3"}, cipherP), 80}},
		{"cipher E1", mod(cipher, func(c []byte) []byte { c[20] = 72; return c }), gateCase{"undecided", slices.Concat(cipherP, []string{"E1"}), 72}},
		{"cipher E2", mod(cipher, func(c []byte) []byte { c[100] = 0x0A; return c }), gateCase{"undecided", []string{"P1", "P2", "P3", "P4", "E2"}, 80}},
		{"cipher E3", cipher[:len(cipher)-512], gateCase{"undecided", slices.Concat(cipherP, []string{"E3"}), 80}},
	}
	if got := gateOf(t, cipher); got.verdict != "encrypted" {
		t.Fatalf("cipher: %+v", got)
	}
	for _, c := range cases {
		if got := gateOf(t, c.b); !sameGate(got, c.want) {
			t.Errorf("%s: gate %+v, want %+v", c.name, got, c.want)
		}
	}
	// H1 fails on the cipher image: no header at all, high entropy: the hint
	if got := gateOf(t, mod(cipher, func(c []byte) []byte {
		copy(c, bytes.Repeat([]byte{0xA7}, 32))
		return c
	})); !sameGate(got, gateCase{"encrypted-hint", nil, -1}) {
		t.Errorf("cipher without its header: %+v, want the entropy hint", got)
	}
	// the gate reads 112 bytes: a 111-byte main file holds no page 1
	if _, _, _, page1, _ := iostelegram.GateVerdict(bytes.NewReader(plain[:111]), 111); page1 {
		t.Error("a 111-byte file holds a page 1")
	}
}
