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
	Type     string `json:"type"`               // text, data, integer, real, boolean, date, null or other
	Encoding string `json:"encoding,omitempty"` // of Value for text and data: text or hex
	Value    string `json:"value"`
	Size     int    `json:"size,omitempty"` // bytes of a text or data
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

func attribute(name, kind, encoding, value string, size int) Attribute {
	a := Attribute{Name: name, Type: kind, Size: size, value: value, encoding: encoding}
	if shown[name] && kind != "other" {
		return a.Reveal()
	}
	a.Withheld = true
	return a
}

// bytesAttribute shows bytes as text when they are printable text and as hexadecimal digits otherwise.
func bytesAttribute(name, kind string, b []byte) Attribute {
	if utf8.Valid(b) && !slices.ContainsFunc([]rune(string(b)), func(r rune) bool { return !unicode.IsPrint(r) }) {
		return attribute(name, kind, "text", string(b), len(b))
	}
	return attribute(name, kind, "hex", hex.EncodeToString(b), len(b))
}

// Entry is one entry of a table, still encrypted.
type Entry struct {
	Table   string
	Data    []byte      // the encrypted item
	Ref     []byte      // v_PersistentRef
	Clear   []Attribute // what the file states beside the encrypted item
	Problem string      // why there is no Data
}

// File is the content of a keychain-backup.plist.
type File struct {
	Entries  []Entry
	Problems []string // tables that are no list
}

// Read lists every entry of every table, in the order of the table names. An error of the budget is returned as it is.
func Read(b []byte, budget plist.Budget) (File, error) {
	if len(b) > MaxFile {
		return File{}, fmt.Errorf("%w: it has %d bytes, the limit is %d", ErrFile, len(b), MaxFile)
	}
	v, err := plist.Decode(b, budget)
	if errors.Is(err, plist.ErrNoBudget) {
		return File{}, err
	}
	if err != nil {
		return File{}, fmt.Errorf("%w: it is damaged or no property list", ErrFile)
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
			return File{}, fmt.Errorf("%w: it has more than %d entries", ErrFile, MaxEntries)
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
			e.Problem = fmt.Sprintf("it has %d bytes, the limit is %d", len(b), MaxItem)
		case name == Secret:
			e.Problem = "its v_Data is no data"
		case name == "v_PersistentRef" && isData:
			e.Ref = b
		case len(e.Clear) < MaxAttributes:
			e.Clear = append(e.Clear, plistAttribute(name, m[name]))
		default:
			e.Problem = fmt.Sprintf("it has more than %d attributes", MaxAttributes)
		}
	}
	if e.Problem != "" {
		e.Data = nil
	} else if e.Data == nil {
		e.Problem = "it has no v_Data"
	}
	return e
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
	case int64:
		return attribute(name, "integer", "", strconv.FormatInt(x, 10), 0)
	case uint64:
		return attribute(name, "integer", "", strconv.FormatUint(x, 10), 0)
	case float64:
		return attribute(name, "real", "", strconv.FormatFloat(x, 'g', -1, 64), 0)
	case bool:
		return attribute(name, "boolean", "", strconv.FormatBool(x), 0)
	case time.Time:
		return attribute(name, "date", "", x.UTC().Format(time.RFC3339Nano), 0)
	case plist.RawString:
		return attribute(name, "other", "hex", hex.EncodeToString(x.Bytes), len(x.Bytes))
	}
	return attribute(name, "other", "", "a value of the kind "+fmt.Sprintf("%T", v), 0)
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
		if err != nil || !ok {
			return nil, fmt.Errorf("%w: it is no property list of a dictionary", ErrContent)
		}
		if len(m) > MaxAttributes {
			return nil, fmt.Errorf("%w: it has more than %d attributes", ErrContent, MaxAttributes)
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
			return nil, fmt.Errorf("%w: it has two attributes of one name", ErrContent)
		case len(out) >= MaxAttributes:
			return nil, fmt.Errorf("%w: it has more than %d attributes", ErrContent, MaxAttributes)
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
		return attribute(name, "null", "", "", 0)
	case isUniversal(v, false, asn1.TagInteger):
		var n int64
		if _, err := asn1.Unmarshal(v.FullBytes, &n); err == nil {
			return attribute(name, "integer", "", strconv.FormatInt(n, 10), 0)
		}
	case isUniversal(v, false, asn1.TagBoolean):
		var x bool
		if _, err := asn1.Unmarshal(v.FullBytes, &x); err == nil {
			return attribute(name, "boolean", "", strconv.FormatBool(x), 0)
		}
	case isUniversal(v, false, asn1.TagGeneralizedTime):
		if x, ok := generalizedTime(string(v.Bytes)); ok {
			return attribute(name, "date", "", x.Format(time.RFC3339Nano), 0)
		}
	}
	return attribute(name, "other", "hex", hex.EncodeToString(v.FullBytes), len(v.FullBytes))
}
