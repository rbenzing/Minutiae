package backupcrypt

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"
)

// ErrPasswordFile: the text is not a usable password. The error never quotes the text.
var ErrPasswordFile = errors.New("backupcrypt: unusable password file")

// MaxPassword is the most bytes ParsePassword accepts.
const MaxPassword = 4096

const hidden = "[secret]"

func hide(s fmt.State) { _, _ = s.Write([]byte(hidden)) }

// Password is a backup password the examiner supplied. No formatting verb and no encoder shows it.
type Password struct{ text string }

// Format writes a fixed text for every verb.
func (Password) Format(s fmt.State, _ rune) { hide(s) }

// MarshalText writes the same text.
func (Password) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// ParsePassword reads a password from the content of a file: one line of UTF-8. The byte order mark and the end of the
// line that an editor or a shell adds are not part of it; every other character is, spaces included.
func ParsePassword(text []byte) (Password, error) {
	if len(text) > MaxPassword {
		return Password{}, fmt.Errorf("%w: it is longer than %d bytes", ErrPasswordFile, MaxPassword)
	}
	t := bytes.TrimPrefix(text, []byte("\xef\xbb\xbf"))
	if b, ok := bytes.CutSuffix(t, []byte("\n")); ok {
		t = bytes.TrimSuffix(b, []byte("\r"))
	}
	switch {
	case len(t) == 0:
		return Password{}, fmt.Errorf("%w: it is empty", ErrPasswordFile)
	case !utf8.Valid(t):
		return Password{}, fmt.Errorf("%w: it is not UTF-8 text", ErrPasswordFile)
	case bytes.ContainsAny(t, "\r\n"):
		return Password{}, fmt.Errorf("%w: it has more than one line", ErrPasswordFile)
	}
	return Password{text: string(t)}, nil
}
