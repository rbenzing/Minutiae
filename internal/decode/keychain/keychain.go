// Package keychain reads the keychain-backup.plist of an iOS backup and the content of its decrypted items. It holds no
// key and decrypts nothing. Attributes that may be secret are withheld until the caller reveals them.
package keychain

import (
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/decode/plist"
)

// The reasons a file or the content of an item is refused.
var (
	ErrFile    = errors.New("keychain: unreadable keychain-backup.plist")
	ErrContent = errors.New("keychain: unreadable content of an item")
	// ErrUnread: the data may be sound, but this program does not read it.
	ErrUnread = errors.New("keychain: not read")
)

// The bounds of a file and of one item.
const (
	MaxFile       = 64 << 20
	MaxEntries    = 200_000
	MaxItem       = 4 << 20
	MaxAttributes = 512
)

// Secret is the attribute that holds the password or key of an item.
const Secret = "v_Data"

// shown are the attributes that name an item and hold no secret. Every other one is withheld: an attribute nobody has
// described may hold anything.
var shown = map[string]bool{
	"acct": true, "svce": true, "agrp": true, "pdmn": true, "labl": true, "desc": true, "cdat": true, "mdat": true, "sync": true, "tomb": true,
	"srvr": true, "sdmn": true, "ptcl": true, "port": true, "path": true, "atyp": true, "kcls": true, "klbl": true, "pkhh": true, "type": true,
}

// Attribute is one named value of an item.
type Attribute struct {
	Name     string `json:"name"`
	Type     string `json:"type"`               // text, data, integer, real, boolean, date, null, dictionary, array, uid or other
	Encoding string `json:"encoding,omitempty"` // of Value: text, hex, utf-16be hex, or notation for a compound value (see notation)
	Value    string `json:"value"`
	Size     *int   `json:"size,omitempty"` // bytes of a text or data, or of the notation of a compound value
	Withheld bool   `json:"withheld,omitempty"`

	encoding, value string
}

// Format shows a withheld value to no verb.
func (a Attribute) Format(s fmt.State, _ rune) {
	text := fmt.Sprintf("{%q %s %q withheld=%t}", a.Name, a.Type, a.Value, a.Withheld)
	_, _ = s.Write([]byte(text))
}

// Reveal gives the attribute with its value.
func (a Attribute) Reveal() Attribute {
	a.Value, a.Encoding, a.Withheld = a.value, a.encoding, false
	return a
}

// scalar is an attribute without a size: a number, a date, a truth value.
func scalar(name, kind, value string) Attribute { return attribute(name, kind, "", value, nil) }

// compound is a value whose form says that it is no plain name: it is withheld whatever its name is.
func compound(name, kind, encoding, value string, size int) Attribute {
	return Attribute{Name: name, Type: kind, Size: &size, Withheld: true, value: value, encoding: encoding}
}

func attribute(name, kind, encoding, value string, size *int) Attribute {
	a := Attribute{Name: name, Type: kind, Size: size, value: value, encoding: encoding}
	if shown[name] {
		return a.Reveal()
	}
	a.Withheld = true
	return a
}

// bytesAttribute shows bytes as text when they are printable text and as hexadecimal digits otherwise.
func bytesAttribute(name, kind string, b []byte) Attribute {
	size := len(b)
	if utf8.Valid(b) && !slices.ContainsFunc([]rune(string(b)), func(r rune) bool { return !unicode.IsPrint(r) }) {
		return attribute(name, kind, "text", string(b), &size)
	}
	return attribute(name, kind, "hex", hex.EncodeToString(b), &size)
}

// Entry is one entry of a table, still encrypted.
type Entry struct {
	Table   string
	Data    []byte      // the encrypted item
	Ref     []byte      // v_PersistentRef
	Clear   []Attribute // what the file states beside the encrypted item
	Problem string      // why there is no Data
	Unread  bool        // the Problem is a limit of this program, not damage
}

// File is the content of a keychain-backup.plist.
type File struct {
	Entries  []Entry
	Problems []string // tables that are no list
}

// Read lists every entry of every table, in the order of the table names. An error of the budget is returned as it is.
func Read(b []byte, budget plist.Budget) (File, error) {
	if len(b) > MaxFile {
		return File{}, fmt.Errorf("%w: the file has %d bytes, the limit is %d", ErrUnread, len(b), MaxFile)
	}
	v, err := plist.Decode(b, budget)
	if errors.Is(err, plist.ErrNoBudget) {
		return File{}, err
	}
	if err != nil {
		return File{}, plistError(err, ErrFile)
	}
	tables, ok := v.(map[string]any)
	if !ok {
		return File{}, fmt.Errorf("%w: it is no dictionary", ErrFile)
	}
	var out File
	for _, table := range sortedKeys(tables) {
		list, ok := tables[table].([]any)
		if !ok {
			out.Problems = append(out.Problems, fmt.Sprintf("the table %q is no list", table))
			continue
		}
		if len(out.Entries)+len(list) > MaxEntries {
			return File{}, fmt.Errorf("%w: the file has more than %d entries", ErrUnread, MaxEntries)
		}
		for _, x := range list {
			out.Entries = append(out.Entries, entry(table, x))
		}
	}
	return out, nil
}

func entry(table string, v any) Entry {
	e := Entry{Table: table}
	m, ok := v.(map[string]any)
	if !ok {
		e.Problem = "it is no dictionary"
		return e
	}
	for _, name := range sortedKeys(m) {
		b, isData := m[name].([]byte)
		switch {
		case name == Secret && isData && len(b) <= MaxItem:
			e.Data = b
		case name == Secret && isData:
			e.Problem, e.Unread = fmt.Sprintf("it has %d bytes, the limit is %d", len(b), MaxItem), true
		case name == Secret:
			e.Problem = "its v_Data is no data"
		case name == "v_PersistentRef" && isData:
			e.Ref = b
		case len(e.Clear) < MaxAttributes:
			e.Clear = append(e.Clear, plistAttribute(name, m[name]))
		default:
			e.Problem, e.Unread = fmt.Sprintf("it has more than %d attributes", MaxAttributes), true
		}
	}
	if e.Problem != "" {
		e.Data = nil
	} else if e.Data == nil {
		e.Problem = "it has no v_Data"
	}
	return e
}

// plistError is the error for a property list that did not decode: damage, or ErrUnread when the data may be sound. The
// error of the library may quote the data and is not passed on.
func plistError(err, damage error) error {
	switch {
	case errors.Is(err, plist.ErrLimit):
		return fmt.Errorf("%w: its property list is larger or deeper than this program reads", ErrUnread)
	case errors.Is(err, plist.ErrUnsupported):
		return fmt.Errorf("%w: its property list has a form this program does not read, such as a name given twice", ErrUnread)
	}
	return fmt.Errorf("%w: it is damaged or no property list", damage)
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func plistAttribute(name string, v any) Attribute {
	switch x := v.(type) {
	case string:
		return bytesAttribute(name, "text", []byte(x))
	case []byte:
		return bytesAttribute(name, "data", x)
	case int64, uint64:
		return scalar(name, "integer", notation(x))
	case float64:
		return scalar(name, "real", notation(x))
	case bool:
		return scalar(name, "boolean", notation(x))
	case time.Time, plist.RawDate:
		return scalar(name, "date", notation(x))
	case plist.RawString:
		size, encoding := len(x.Bytes), "hex"
		if x.UTF16 {
			encoding = "utf-16be hex"
		}
		return attribute(name, "text", encoding, hex.EncodeToString(x.Bytes), &size)
	}
	kind, text := "other", notation(v)
	switch v.(type) {
	case map[string]any:
		kind = "dictionary"
	case []any:
		kind = "array"
	case plist.UID:
		kind = "uid"
	}
	return compound(name, kind, "notation", text, len(text))
}

// notation writes a value of a property list whole: {"name": value}, [value], "text", <hexadecimal digits> for data,
// uid(n), and utf16(<digits>), bytes(<digits>) and cocoa_seconds(n) for what is no valid text or date. The decoder has
// bounded the depth.
func notation(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case []byte:
		return "<" + hex.EncodeToString(x) + ">"
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case plist.RawDate:
		return "cocoa_seconds(" + strconv.FormatFloat(x.Seconds, 'g', -1, 64) + ")"
	case plist.RawString:
		if x.UTF16 {
			return "utf16(<" + hex.EncodeToString(x.Bytes) + ">)"
		}
		return "bytes(<" + hex.EncodeToString(x.Bytes) + ">)"
	case plist.UID:
		return "uid(" + strconv.FormatUint(uint64(x), 10) + ")"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = notation(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		parts := make([]string, 0, len(x))
		for _, k := range sortedKeys(x) {
			parts = append(parts, strconv.Quote(k)+": "+notation(x[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprintf("unknown(%T)", v) // the decoder gives no other kind
}

// Attributes reads the decrypted content of an item of the given version, in the order of the names. An error means that
// the content is not whole; it never quotes it. An error of the budget is returned as it is.
func Attributes(version uint32, plain []byte, budget plist.Budget) ([]Attribute, error) {
	switch version {
	case 0:
		return []Attribute{bytesAttribute(Secret, "data", plain)}, nil
	case 2:
		v, err := plist.Decode(plain, budget)
		if errors.Is(err, plist.ErrNoBudget) {
			return nil, err
		}
		m, ok := v.(map[string]any)
		if err != nil {
			return nil, plistError(err, ErrContent)
		}
		if !ok {
			return nil, fmt.Errorf("%w: it is no dictionary", ErrContent)
		}
		if len(m) > MaxAttributes {
			return nil, fmt.Errorf("%w: it has more than %d attributes", ErrUnread, MaxAttributes)
		}
		out := make([]Attribute, 0, len(m))
		for _, name := range sortedKeys(m) {
			out = append(out, plistAttribute(name, m[name]))
		}
		return out, nil
	case 3:
		return derAttributes(plain)
	}
	return nil, fmt.Errorf("%w: unknown version %d", ErrContent, version)
}

// next reads one DER value from b.
func next(b []byte) (v asn1.RawValue, rest []byte, err error) {
	if rest, err = asn1.Unmarshal(b, &v); err != nil {
		return v, nil, fmt.Errorf("%w: its DER is damaged", ErrContent) // the library's error may describe the bytes
	}
	return v, rest, nil
}

func isUniversal(v asn1.RawValue, compound bool, tags ...int) bool {
	return v.Class == asn1.ClassUniversal && v.IsCompound == compound && slices.Contains(tags, v.Tag)
}

func derAttributes(plain []byte) ([]Attribute, error) {
	top, rest, err := next(plain)
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 || !isUniversal(top, true, asn1.TagSet, asn1.TagSequence) {
		return nil, fmt.Errorf("%w: it is not one DER set", ErrContent)
	}
	out := []Attribute{}
	seen := map[string]bool{}
	for b := top.Bytes; len(b) > 0; {
		var p, name, value asn1.RawValue
		if p, b, err = next(b); err != nil {
			return nil, err
		}
		if !isUniversal(p, true, asn1.TagSequence) {
			return nil, fmt.Errorf("%w: an attribute is no pair", ErrContent)
		}
		if name, rest, err = next(p.Bytes); err != nil {
			return nil, err
		}
		if value, rest, err = next(rest); err != nil {
			return nil, err
		}
		key := string(name.Bytes)
		switch {
		case len(rest) > 0 || !isUniversal(name, false, asn1.TagUTF8String, asn1.TagPrintableString, asn1.TagIA5String) || !utf8.ValidString(key):
			return nil, fmt.Errorf("%w: an attribute is no pair of a name and a value", ErrContent)
		case seen[key]:
			return nil, fmt.Errorf("%w: it has two attributes of one name", ErrUnread)
		case len(out) >= MaxAttributes:
			return nil, fmt.Errorf("%w: it has more than %d attributes", ErrUnread, MaxAttributes)
		}
		seen[key] = true
		out = append(out, derAttribute(key, value))
	}
	slices.SortFunc(out, func(a, b Attribute) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out, nil
}

// generalizedTime reads the DER form YYYYMMDDhhmmss[.f]Z with up to nine digits of a fraction. ok is false for any other
// text and for a date that does not exist.
func generalizedTime(s string) (t time.Time, ok bool) {
	body, ok := strings.CutSuffix(s, "Z")
	whole, fraction, dot := strings.Cut(body, ".")
	if !ok || len(whole) != 14 || dot && (fraction == "" || len(fraction) > 9) {
		return t, false
	}
	var n [7]int
	for i, digits := range []string{whole[:4], whole[4:6], whole[6:8], whole[8:10], whole[10:12], whole[12:], (fraction + "000000000")[:9]} {
		for _, c := range []byte(digits) {
			if c < '0' || c > '9' {
				return t, false
			}
			n[i] = n[i]*10 + int(c-'0')
		}
	}
	t = time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], n[6], time.UTC)
	return t, t.Format("20060102150405") == whole // time.Date moves a date that does not exist to another
}

func derAttribute(name string, v asn1.RawValue) Attribute {
	switch {
	case isUniversal(v, false, asn1.TagUTF8String, asn1.TagPrintableString, asn1.TagIA5String) && utf8.Valid(v.Bytes):
		return bytesAttribute(name, "text", v.Bytes)
	case isUniversal(v, false, asn1.TagOctetString):
		return bytesAttribute(name, "data", v.Bytes)
	case isUniversal(v, false, asn1.TagNull):
		return scalar(name, "null", "")
	case isUniversal(v, false, asn1.TagInteger):
		var n int64
		if _, err := asn1.Unmarshal(v.FullBytes, &n); err == nil {
			return scalar(name, "integer", strconv.FormatInt(n, 10))
		}
	case isUniversal(v, false, asn1.TagBoolean):
		var x bool
		if _, err := asn1.Unmarshal(v.FullBytes, &x); err == nil {
			return scalar(name, "boolean", strconv.FormatBool(x))
		}
	case isUniversal(v, false, asn1.TagGeneralizedTime):
		if x, ok := generalizedTime(string(v.Bytes)); ok {
			return scalar(name, "date", x.Format(time.RFC3339Nano))
		}
	}
	return compound(name, "other", "hex", hex.EncodeToString(v.FullBytes), len(v.FullBytes)) // the whole DER value
}
