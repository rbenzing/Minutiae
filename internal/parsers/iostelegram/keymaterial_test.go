package iostelegram_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// The fixtures' key material (plan scenario K1-K8; tools/fixtures/telegram_ios.py), restated here from the plan's rule,
// never read from the generator: the pattern "TGIOS-KEYMATERIAL-<n>" then a 32-byte 0xA5 run (a key: K1 t1, K2 t13,
// K3 M10, K6 and K7 in U2, K8 t0 key 2); a secret file key's IV, the pattern, "-IV", then 16 bytes of 0xA5; a file
// reference, the pattern then 20 bytes of 0xA5 (K5 in M15); and three int64 credentials, the little-endian int64 of
// the 8 bytes "TGIOS-K4" (TelegramSecretChat.h), "TGIOS-K5" (the access hash of M15's resource) and "TGIOS-AH" (U2's
// access hash).
func keyMaterial() (patterns map[string][]byte, ints map[string]int64) {
	patterns, ints = map[string][]byte{}, map[string]int64{}
	a5 := func(n int) []byte { return bytes.Repeat([]byte{0xa5}, n) }
	patterns["key-run"] = a5(32)
	for n := 1; n <= 15; n++ { // K9-K14: plan 4I6b media key material (K14: the t6 Direct image of MR8); K15: plan 4I6c's poll images
		p := []byte("TGIOS-KEYMATERIAL-" + strconv.Itoa(n))
		patterns["key:"+strconv.Itoa(n)] = append(append([]byte{}, p...), a5(32)...)
		patterns["iv:"+strconv.Itoa(n)] = append(append(append([]byte{}, p...), "-IV"...), a5(16)...)
		patterns["fileref:"+strconv.Itoa(n)] = append(append([]byte{}, p...), a5(20)...)
	}
	for _, s := range []string{"TGIOS-K4", "TGIOS-K5", "TGIOS-AH"} {
		ints["i64:"+s] = int64(binary.LittleEndian.Uint64([]byte(s))) //nolint:gosec // G115: the bits
	}
	// K12 of plan 4I6c (design 6.6): an opaque poll option or voter id is the pattern then one byte, and the poll's ph
	// the int64 of the pattern's last 8 bytes
	k12 := []byte("TGIOS-KEYMATERIAL-12")
	patterns["opaque:12"] = k12
	ints["i64:K12-ph"] = int64(binary.LittleEndian.Uint64(k12[len(k12)-8:])) //nolint:gosec // G115: the bits
	return patterns, ints
}

// encodedForms are the forms a byte pattern could take in an output: raw, lower and upper hex, and standard and URL
// base64 at each of the three byte alignments, cut to whole 3-byte groups (so it is found inside the encoding of any
// longer value that holds it). Restated from androidtelegram/keymaterial_test.go.
func encodedForms(p []byte) []string {
	h := hex.EncodeToString(p)
	out := []string{string(p), h, strings.ToUpper(h)}
	for a := 0; a < 3 && a < len(p); a++ {
		q := p[a:]
		q = q[:len(q)/3*3]
		if len(q) == 0 {
			continue
		}
		out = append(out, base64.RawStdEncoding.EncodeToString(q), base64.RawURLEncoding.EncodeToString(q))
	}
	return out
}

// int64Forms are the forms an int64 credential could take in an output (4I4b R7): signed and unsigned decimal, hex of
// either case with and without 0x, and every encoded form of its 8 little-endian bytes.
func int64Forms(v int64) []string {
	u := uint64(v) //nolint:gosec // G115: the bits
	h := strconv.FormatUint(u, 16)
	out := []string{strconv.FormatInt(v, 10), strconv.FormatUint(u, 10), h, strings.ToUpper(h), "0x" + h, "0x" + strings.ToUpper(h)}
	return append(out, encodedForms(binary.LittleEndian.AppendUint64(nil, u))...)
}

// kmNeedles are every form of every pattern and of each of its 8-byte windows, and of every int64, by label.
func kmNeedles(ps map[string][]byte, ints map[string]int64) map[string][]string {
	out := map[string][]string{}
	for name, v := range ints {
		out[name] = int64Forms(v)
	}
	for name, p := range ps {
		out[name] = append(out[name], encodedForms(p)...)
		for i := 0; i+8 <= len(p); i++ {
			out[name] = append(out[name], encodedForms(p[i:i+8])...)
		}
	}
	return out
}

// kmFinder finds any of many needles (each at least 8 bytes) in a text in one pass, by their first 8 bytes.
type kmFinder map[string][][2]string

func newKMFinder(ns map[string][]string) kmFinder {
	f := kmFinder{}
	for label, forms := range ns {
		for _, s := range forms {
			if len(s) < 8 {
				panic("needle shorter than 8 bytes: " + s)
			}
			f[s[:8]] = append(f[s[:8]], [2]string{label, s})
		}
	}
	return f
}

// find is the first needle found in s: its label and form.
func (f kmFinder) find(s string) (string, string, bool) {
	for i := 0; i+8 <= len(s); i++ {
		for _, n := range f[s[i:i+8]] {
			if strings.HasPrefix(s[i:], n[1]) {
				return n[0], n[1], true
			}
		}
	}
	return "", "", false
}

// labels are the labels of every needle found in s.
func (f kmFinder) labels(s string) map[string]bool {
	out := map[string]bool{}
	for i := 0; i+8 <= len(s); i++ {
		for _, n := range f[s[i:i+8]] {
			if strings.HasPrefix(s[i:], n[1]) {
				out[n[0]] = true
			}
		}
	}
	return out
}

// sealedClasses are the classes design 12 seals.
var sealedClasses = []string{
	"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey",
	"SecretChatIncomingEncryptedOperation", "SecretChatIncomingDecryptedOperation", "SecretChatOutgoingOperation",
	"AuthorizedAccountState", "UnauthorizedAccountState",
}

// rootPrefix is the framing of a stored value's root (design 4.5, postbox ReadRoot): key length 1, key "_", type Object.
var rootPrefix = []byte{1, '_', byte(postbox.TObject)}

// maxItemSpan bounds how far before a sealed object an enclosing length-prefixed range is looked for.
const maxItemSpan = 1 << 16

// sealedDigests are the lower-case hex SHA-256 of every sealed object found in b (ruling B12: no digest of a sealed
// object alone may reach an output; fix round 1 I3): at every place where a sealed class's hash is followed by a length
// that fits, the digest of its body, of the whole object (hash, length, body), of its root framing when the root prefix
// precedes it (a value cell or a Bytes value that is the sealed root), and of every length-prefixed root range that
// encloses it (a t7 attribute or media item, or an encode-codable Bytes value, holding a sealed object), by class.
func sealedDigests(b []byte) (digests map[string]string, found map[string]int, framed int) {
	digests, found = map[string]string{}, map[string]int{}
	add := func(name string, r []byte) {
		sum := sha256.Sum256(r)
		digests[hex.EncodeToString(sum[:])] = name
	}
	for _, name := range sealedClasses {
		h := binary.LittleEndian.AppendUint32(nil, postbox.TypeHash(name))
		for off := 0; ; {
			i := bytes.Index(b[off:], h)
			if i < 0 {
				break
			}
			at := off + i
			off = at + 1
			if at+8 > len(b) {
				continue
			}
			n := int(int32(binary.LittleEndian.Uint32(b[at+4:]))) //nolint:gosec // G115: the wire int32
			if n < 0 || at+8+n > len(b) {
				continue
			}
			end := at + 8 + n
			add(name, b[at+8:end])
			add(name, b[at:end])
			if at >= 3 && bytes.Equal(b[at-3:at], rootPrefix) {
				add(name, b[at-3:end])
				framed++
			}
			// every root range [s, s+m) preceded by its 4-byte length m that holds the object whole
			for s := at - 3; s >= 4 && s > at-maxItemSpan; s-- {
				if !bytes.Equal(b[s:s+3], rootPrefix) {
					continue
				}
				m := int(int32(binary.LittleEndian.Uint32(b[s-4:]))) //nolint:gosec // G115: the wire int32
				if m >= end-s && s+m <= len(b) {
					add(name, b[s:s+m])
					framed++
				}
			}
			found[name]++
		}
	}
	return digests, found, framed
}

// outputTexts are the texts of a run: its canonical JSON (records with payload, raw, Summary, Body and locator, notes,
// warnings) and every string value and raw key as stored (JSON replaces invalid UTF-8, so raw bytes are searched in
// the values too).
func outputTexts(t *testing.T, res parsertest.Result) []string {
	t.Helper()
	all, err := json.Marshal(struct {
		R any
		N map[string]string
		W any
	}{res.Records, res.Notes, res.Warnings})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{string(all)}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case []byte:
			out = append(out, string(x))
		case map[string]any:
			for k, e := range x {
				out = append(out, k)
				walk(e)
			}
		case []map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case []string:
			out = append(out, x...)
		}
	}
	for _, r := range res.Records {
		out = append(out, r.Summary, r.Body, r.Locator, r.SourcePath)
		walk(r.Payload)
	}
	for k, v := range res.Notes {
		out = append(out, k, v)
	}
	for _, w := range res.Warnings {
		out = append(out, w.Locator, w.Reason)
	}
	return out
}

// rawKeys are every key of every object under v.
func rawKeys(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			out[k] = true
			rawKeys(e, out)
		}
	case []map[string]any:
		for _, e := range x {
			rawKeys(e, out)
		}
	case []any:
		for _, e := range x {
			rawKeys(e, out)
		}
	}
}

// TestTelegramIOSKeyMaterialNeverEmitted (design 12, plan "Key material", rulings B11, B12, C4; the
// androidtelegram TestTelegramKeyMaterialNeverEmitted pattern, extended to int64 values, 4I4b R7): Parse of tgios-main,
// whose files hold K1-K5 (and K6-K8) in every form the facts pin (root SecretChatState in the table of secret-chat
// states, the account state at t0 key 2, the field objects SecretChatKeychain and SecretFileEncryptionKey, the array
// elements SecretChatKey, the encode-codable roots of TelegramMediaFile and TelegramMediaImage), emits none of them in
// any record (payload, raw, Summary, Body, locator), note or warning: no pattern raw, in hex of either case or in
// standard or URL base64, whole or in any 8-byte window; no int64 credential in decimal, hex or encoded bytes; no
// output string is the SHA-256 of any sealed object's bytes (a digest of a whole t7 entry is allowed, B12); an access
// hash appears only as access_hash_present. The files must hold every K1-K5 pattern and every sealed form, so the test
// is not vacuous. Plan 4I6b Task 6: K14, the representation resource of MR8's t6 Direct image (resolved through M37's
// ref), is held by the files of both passes and emitted by neither. Plan 4I6b Task 7: the raw-key check reaches the
// entries of the site-typed lists (entities, reactions). Plan 4I6b Task 8: K9 (M40's representation and video
// resources, th Bytes, prf, rf, em), K10 (M40's itd) and K13 (M44's dice gos and goa) are held and never emitted, the
// raw-key check reaches the media detail keys, and th is never read (ruling A3): the string literal "th" appears in no
// non-test file of the package (go/ast walk). Plan 4I6b Task 9: K11 (M47's webpage image resource, ipd and ip) and K12
// (M48's and M49's poll and option ids and the quiz's ca; poll detail is 4I6c's, ruling T2a) are held and never
// emitted, and the raw-key check reaches the webpage detail keys. Plan 4I6c Task 8: the typed pass over
// tgios-indextrace (its t4 rows now mapped) emits no pattern either, and K16, IT9's three t4 tail bytes (A5 16 A5),
// lies in its files inside IT9's 8-byte t4 value and in no typed output: neither the value in any encoded form nor
// the tail in hex; the trace states only raw.tail_len 3 (design 2: a tail's bytes are never read). Plan 4I6c Task 10
// (design 6.6): K12 in the quiz's ca, the poll's ph (an int64) and the opaque option and voter ids, and K15 in the
// images under am, an option's md and the quiz's solmd, are held and never emitted; the raw-key check reaches the poll
// keys and rows; and no non-test file holds the string literal of a key the poll detail never reads (ca, ph, sub,
// cnt, rd, sa, hr). Plan 4I6c Task 11 (design 4.6, 6.7): K15 in CU1's t18 root (the photo of its CachedUserData) is held
// and never emitted, and the raw-key check reaches the about keys.
func TestTelegramIOSKeyMaterialNeverEmitted(t *testing.T) {
	thNeverRead(t)
	ps, ints := keyMaterial()
	f := newKMFinder(kmNeedles(ps, ints))
	// a window of a key is found in any form (its label may be another pattern that shares the window)
	for _, form := range encodedForms(ps["key:3"][15:23]) {
		if _, _, ok := f.find("x" + form + "y"); !ok {
			t.Fatalf("the finder misses the window form %q", form)
		}
	}
	// each int64 form is found (a base64 form of its bytes may be found under a pattern that shares its prefix)
	for _, form := range int64Forms(ints["i64:TGIOS-K4"]) {
		if _, _, ok := f.find("x" + form + "y"); !ok {
			t.Fatalf("the finder misses the int64 form %q", form)
		}
	}
	files := variantFiles(t, "tgios-main", true)
	all := string(files["db"]) + string(files["wal"])
	held := f.labels(all)
	for _, want := range []string{"key:1", "key:2", "key:3", "fileref:5", "key:6", "key:7", "key:8", "key:9", "key:10", "key:11", "key:12", "key:13", "key:14", "key:15", "opaque:12", "iv:6", "iv:7", "i64:TGIOS-K4", "i64:TGIOS-K5", "i64:TGIOS-AH", "i64:K12-ph"} {
		if !held[want] {
			t.Errorf("tgios-main's files hold no %s: the check proves nothing for it", want)
		}
	}
	digests, found, framed := sealedDigests([]byte(all))
	if framed < 3 {
		t.Errorf("%d root-framed sealed ranges found: the framing digests prove nothing", framed)
	}
	for _, name := range []string{"SecretChatState", "SecretChatKeychain", "SecretChatKey", "SecretFileEncryptionKey", "AuthorizedAccountState"} {
		if found[name] == 0 {
			t.Errorf("tgios-main's files hold no %s object: the sealed-digest check proves nothing for it", name)
		}
	}

	res := runVariant(t, "tgios-main")
	if len(res.Records) == 0 {
		t.Fatal("no record: the check proves nothing")
	}
	for _, s := range outputTexts(t, res) {
		if name, form, ok := f.find(s); ok {
			t.Errorf("the output holds %s (form %q)", name, form)
		}
		for d, name := range digests {
			if strings.Contains(strings.ToLower(s), d) {
				t.Errorf("the output holds the SHA-256 of a sealed %s object", name)
			}
		}
	}
	// plan 4I6c Task 11 (design 4.6, 6.7): CU1's t18 root holds K15 (its photo) beside a; the contact states a and the
	// output, checked above, holds no pattern: only a is materialised
	var cu1 []byte
	if err := openVariant(t, "tgios-main").QueryRow("select value from t18 where key = 1000002").Scan(&cu1); err != nil {
		t.Fatal(err)
	}
	if !f.labels(string(cu1))["key:15"] {
		t.Error("CU1's t18 root holds no key:15: the check proves nothing for the cached user data")
	}
	if got := rawOf(contactsOf(t, res)[1000002])["about"]; got != "Fixture about text" {
		t.Errorf("CU1's contact about = %v, want its text beside the unread photo key", got)
	}
	keys := map[string]bool{}
	for _, r := range res.Records {
		rawKeys(r.Payload, keys)
	}
	// plan 4I6b Task 7: the entries of the site-typed lists (entities, reactions) are walked by the raw-key check
	// plan 4I6b Task 8: and the media detail keys (image, map, contact, dice, story); Task 9: and the webpage detail keys
	rawWant := []string{
		"entities", "reactions_recent", "pending_reactions", "element_hash_state", "mention", "custom_emoji_id",
		"image_id", "resource_present", "latitude", "vcard_sha256", "emoji", "story_id",
		"webpage_id", "content_state", "description", "has_image",
		"poll_id", "poll_options", "poll_recent_voters", "voters", "added_by", "attached_media_present", "media_present",
		"about", "about_state", "about_class", "about_hash", "about_value_flags",
	}
	for _, k := range rawWant {
		if !keys[k] {
			t.Errorf("no record holds the raw key %q: the raw-key check proves nothing for the site-typed lists", k)
		}
	}
	for k := range keys {
		if strings.Contains(k, "access_hash") && k != "access_hash_present" && k != "access_hash_state" {
			t.Errorf("raw key %q names an access hash other than as access_hash_present", k)
		}
		for _, bad := range []string{"file_reference", "fingerprint", "key_hash", "encryption_key"} {
			if strings.Contains(k, bad) {
				t.Errorf("raw key %q names key material", k)
			}
		}
	}

	// the typed half (ios.telegram.recover, plan Task 10): the typed pass over tgios-deleted, and over a Go-built store
	// whose WAL frames alone hold M10 (its SecretFileEncryptionKey) and the rows of the two key-material tables (K1,
	// K2), emits no pattern, credential or sealed digest in any record, unmapped reason, note, warning or fact
	wal := secretRowsInWAL(t)
	indexFiles := variantFiles(t, "tgios-indextrace", true)
	for name, files := range map[string]map[string][]byte{
		"tgios-deleted": variantFiles(t, "tgios-deleted", true), "secret rows in WAL": wal, "tgios-indextrace": indexFiles,
	} {
		e, err := typedRunFiles(t, files)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(e.recs) == 0 {
			t.Fatalf("%s: no recovered record: the check proves nothing", name)
		}
		digests, _, _ := sealedDigests(append(append([]byte{}, files["db"]...), files["wal"]...))
		if name == "tgios-deleted" && !f.labels(string(files["db"]) + string(files["wal"]))["key:14"] {
			t.Errorf("%s's files hold no key:14 (MR8's t6 image): the typed check proves nothing for it", name)
		}
		texts := typedTexts(t, e)
		if name == "tgios-indextrace" {
			k16Never(t, files, e, texts)
		}
		for _, s := range texts {
			if label, form, ok := f.find(s); ok {
				t.Errorf("%s: the typed output holds %s (form %q)", name, label, form)
			}
			for d, cls := range digests {
				if strings.Contains(strings.ToLower(s), d) {
					t.Errorf("%s: the typed output holds the SHA-256 of a sealed %s object", name, cls)
				}
			}
		}
	}
	// and the residue run (plan 4I6d Task 11) over tgios-main, whose files hold the patterns beside a text index
	for _, s := range typedTexts(t, residueRun(t, variantFiles(t, "tgios-main", true))) {
		if label, form, ok := f.find(s); ok {
			t.Errorf("tgios-main: the residue output holds %s (form %q)", label, form)
		}
	}
	held = f.labels(string(wal["wal"]))
	for _, want := range []string{"key:1", "key:2", "key:3"} {
		if !held[want] {
			t.Errorf("the WAL-only store's WAL holds no %s: the typed check proves nothing for it", want)
		}
	}
}

// typedTexts are the texts of a typed pass: its records' and notes' output texts, its warnings, unmapped rows and
// reasons, and every fact's locator and notes.
func typedTexts(t *testing.T, e *typedEmitter) []string {
	t.Helper()
	texts := outputTexts(t, parsertest.Result{Records: e.recs, Notes: e.notes})
	texts = append(append(append(texts, e.warnings...), e.unmapped...), e.reasons...)
	for _, f := range e.facts {
		texts = append(texts, f.Locator, strings.Join(f.Notes, ","))
	}
	return texts
}

// k16Never is plan 4I6c Task 8's K16 check over tgios-indextrace's typed pass: the files hold IT9's t4 value (flags
// 0xFE, a 4-byte timestamp, then K16 = A5 16 A5), no text holds that value in any encoded form or K16 in hex of either
// case, and a trace states raw.tail_len 3 (IT9 was mapped, so the check is not vacuous).
func k16Never(t *testing.T, files map[string][]byte, e *typedEmitter, texts []string) {
	t.Helper()
	k16 := []byte{0xa5, 0x16, 0xa5}
	var it9 []byte
	for _, b := range [][]byte{files["db"], files["wal"]} {
		for off := 0; ; {
			i := bytes.Index(b[off:], k16)
			if i < 0 {
				break
			}
			if at := off + i; at >= 5 && b[at-5] == 0xfe {
				it9 = b[at-5 : at+3]
			}
			off += i + 1
		}
	}
	if it9 == nil {
		t.Fatal("tgios-indextrace's files hold no IT9 t4 value ending in K16: the K16 check proves nothing")
	}
	h := hex.EncodeToString(k16)
	needles := append(encodedForms(it9), h, strings.ToUpper(h))
	for _, s := range texts {
		for _, n := range needles {
			if strings.Contains(s, n) {
				t.Errorf("tgios-indextrace: the typed output holds K16 (form %q)", n)
			}
		}
	}
	tail := false
	for i, r := range e.recs {
		if n, ok := asInt(rawOf(r)["tail_len"]); ok && e.facts[i].Table == "t4" && n == 3 {
			tail = true
		}
	}
	if !tail {
		t.Error("tgios-indextrace: no trace states raw.tail_len 3 (IT9): the K16 check proves nothing")
	}
}

// thNeverRead fails when a non-test file of the package holds the string literal "th" (ruling A3: the thumbnail
// hint of TelegramMediaImageRepresentation, written twice with two types, is never asked for) or of a TelegramMediaPoll
// key the poll detail never reads (plan 4I6c Task 10, design 6.6: ca, ph, sub, cnt, rd, sa, hr).
func thNeverRead(t *testing.T) {
	t.Helper()
	neverRead := []string{"th", "ca", "ph", "sub", "cnt", "rd", "sa", "hr"}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		n++
		ast.Inspect(f, func(nd ast.Node) bool {
			if lit, ok := nd.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && slices.Contains(neverRead, s) {
					t.Errorf("%s holds the string literal %q (ruling A3, design 6.6: %v are never read)", name, s, neverRead)
				}
			}
			return true
		})
	}
	if n < 12 {
		t.Errorf("%d non-test files scanned", n)
	}
}

// TestTelegramIOSNeverNamesTheKeyFile (design 12, rulings B9, F3): no non-test Go file of the package or of its decoder
// names the store's key file (its suffix is built here from parts, so that this file does not name it either; ruling
// F3 lets a test file name it).
func TestTelegramIOSNeverNamesTheKeyFile(t *testing.T) {
	keyFile := "." + "temp" + "key"
	n := 0
	for _, dir := range []string{".", filepath.Join("..", "..", "decode", "postbox")} {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			n++
			if bytes.Contains(bytes.ToLower(src), []byte(keyFile)) {
				t.Errorf("%s names the key file", name)
			}
		}
	}
	if n < 12 {
		t.Errorf("%d non-test files scanned", n)
	}
}
