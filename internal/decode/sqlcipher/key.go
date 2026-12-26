package sqlcipher

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
)

// ErrBadKey: the key text is not one of the two forms. The error never quotes the text.
var ErrBadKey = errors.New("sqlcipher: the key is neither 64 nor 96 hexadecimal digits")

// MaxKeyFile is the most bytes ParseKey accepts.
const MaxKeyFile = 4096

const (
	keyLen       = 32
	saltLen      = 16
	passHexLen   = 2 * keyLen
	rawKeyHexLen = 2 * (keyLen + saltLen)
)

// Key is a key the examiner supplied. No formatting verb and no encoder shows it.
type Key struct {
	digits string // lower case, 64 or 96 of them
}

// Format writes a fixed text for every verb.
func (Key) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte("[key]")) }

// MarshalText writes the same text, so no encoder shows a key.
func (Key) MarshalText() ([]byte, error) { return []byte("[key]"), nil }

// ParseKey reads a key: 64 hexadecimal digits (a passphrase used as text) or 96 (a raw key and its salt), with an
// optional x'...' around them, white space at both ends and a byte order mark.
func ParseKey(text []byte) (Key, error) {
	if len(text) > MaxKeyFile {
		return Key{}, fmt.Errorf("%w: it is longer than %d bytes", ErrBadKey, MaxKeyFile)
	}
	t := bytes.TrimSpace(bytes.TrimPrefix(text, []byte("\xef\xbb\xbf")))
	if len(t) >= 3 && (t[0] == 'x' || t[0] == 'X') && t[1] == '\'' && t[len(t)-1] == '\'' {
		t = t[2 : len(t)-1]
	}
	if len(t) != passHexLen && len(t) != rawKeyHexLen {
		return Key{}, fmt.Errorf("%w: it has %d characters", ErrBadKey, len(t))
	}
	if _, err := hex.DecodeString(string(t)); err != nil { // its text would quote a character of the key
		return Key{}, fmt.Errorf("%w: it holds another character", ErrBadKey)
	}
	return Key{digits: string(bytes.ToLower(t))}, nil
}
