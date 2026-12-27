package backupcrypt

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // the format of the backup; not a choice of this program
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// The reasons a key bag, a password or a key is refused.
var (
	ErrKeyBag   = errors.New("backupcrypt: unusable key bag")
	ErrPassword = errors.New("backupcrypt: the password does not fit this backup, or its key bag is damaged")
	ErrClass    = errors.New("backupcrypt: the key of the protection class is not available")
	ErrFileKey  = errors.New("backupcrypt: the key of the file is damaged")
)

// The bounds of a key bag. Apple states 10,000,000 iterations for a backup.
const (
	MaxKeyBag     = 1 << 20
	MaxClasses    = 64
	MaxIterations = 100_000_000
)

// The reasons a protection class has no key.
const (
	ReasonDevice  = "its key is bound to the device"
	ReasonNoKey   = "the key bag holds no key for it"
	ReasonTwice   = "the key bag lists it more than once"
	ReasonDamaged = "its key does not unwrap with the password that opens others"
)

const (
	keyLen       = 32
	wrappedLen   = keyLen + 8
	fileKeyLen   = 4 + wrappedLen
	wrapDevice   = 1 // WRAP bit: bound to a key inside the device
	wrapPassword = 2 // WRAP bit: wrapped with the key of the password
)

type classKey struct {
	class, wrap       uint32
	hasClass, hasWrap bool
	wrapped           []byte
}

// KeyBag is the parsed BackupKeyBag of a Manifest.plist: the parameters of the key derivation and the wrapped keys of the
// protection classes.
type KeyBag struct {
	salt, firstSalt   []byte
	rounds, firstIter uint32 // firstIter is 0 when the bag has no first round
	classes           []classKey
}

// Format writes a fixed text for every verb: the bag is what a password is guessed against.
func (KeyBag) Format(s fmt.State, _ rune) { hide(s) }

// MarshalText writes the same text.
func (KeyBag) MarshalText() ([]byte, error) { return []byte(hidden), nil }

func badBag(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrKeyBag, fmt.Sprintf(format, a...))
}

// ParseKeyBag reads a key bag: records of a four-byte tag, a big-endian length and a value. The first UUID is that of the
// bag, each later one starts a class. A tag that is not known is ignored.
func ParseKeyBag(b []byte) (*KeyBag, error) {
	if len(b) > MaxKeyBag {
		return nil, badBag("it has %d bytes, the limit is %d", len(b), MaxKeyBag)
	}
	bag := &KeyBag{}
	seen := map[string]bool{}
	uuids := 0
	for off := 0; off < len(b); {
		if len(b)-off < 8 {
			return nil, badBag("the record at offset %d is cut", off)
		}
		tag, n := string(b[off:off+4]), binary.BigEndian.Uint32(b[off+4:])
		if uint64(n) > uint64(len(b)-off-8) {
			return nil, badBag("the record at offset %d is cut", off)
		}
		v := bytes.Clone(b[off+8 : off+8+int(n)])
		off += 8 + int(n)
		if tag == "UUID" {
			if uuids++; uuids > 1 {
				if len(bag.classes) == MaxClasses {
					return nil, badBag("more than %d classes", MaxClasses)
				}
				bag.classes = append(bag.classes, classKey{})
				clear(seen)
			}
			continue
		}
		if err := bag.set(tag, v, seen); err != nil {
			return nil, err
		}
	}
	switch {
	case len(bag.salt) == 0 || bag.rounds == 0:
		return nil, badBag("it has no salt or no iteration count")
	case (len(bag.firstSalt) == 0) != (bag.firstIter == 0):
		return nil, badBag("it has half of the parameters of the first round")
	case bag.rounds > MaxIterations || bag.firstIter > MaxIterations:
		return nil, badBag("it asks for more than %d iterations", MaxIterations)
	case len(bag.classes) == 0:
		return nil, badBag("it has no class")
	}
	return bag, nil
}

// set takes one record of the header, or of the class that is being read.
func (b *KeyBag) set(tag string, v []byte, seen map[string]bool) error {
	var num *uint32
	var data *[]byte
	var has *bool
	if len(b.classes) == 0 {
		switch tag {
		case "SALT":
			data = &b.salt
		case "ITER":
			num = &b.rounds
		case "DPSL":
			data = &b.firstSalt
		case "DPIC":
			num = &b.firstIter
		}
	} else {
		c := &b.classes[len(b.classes)-1]
		switch tag {
		case "CLAS": //nolint:misspell // the tag of the format
			num, has = &c.class, &c.hasClass
		case "WRAP":
			num, has = &c.wrap, &c.hasWrap
		case "WPKY":
			data = &c.wrapped
		}
	}
	if num == nil && data == nil {
		return nil
	}
	if seen[tag] { // printed only when it is one of the known tags
		return badBag("%s is given twice", tag)
	}
	seen[tag] = true
	if data != nil {
		*data = v
		return nil
	}
	if len(v) != 4 {
		return badBag("%s has %d bytes", tag, len(v))
	}
	*num = binary.BigEndian.Uint32(v)
	if has != nil {
		*has = true
	}
	return nil
}

// ClassProblem is a protection class whose files cannot be decrypted, and why.
type ClassProblem struct {
	Class  uint32
	Reason string
}

// Keys are the unlocked keys of the protection classes of one backup. No formatting verb and no encoder shows them.
type Keys struct {
	byClass  map[uint32][]byte
	problems map[uint32]string
}

// Format writes a fixed text for every verb.
func (Keys) Format(s fmt.State, _ rune) { hide(s) }

// MarshalText writes the same text.
func (Keys) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// Problems are the classes of the bag that have no key, in the order of their numbers.
func (k *Keys) Problems() []ClassProblem {
	out := make([]ClassProblem, 0, len(k.problems))
	for c, why := range k.problems {
		out = append(out, ClassProblem{Class: c, Reason: why})
	}
	slices.SortFunc(out, func(a, b ClassProblem) int { return int(int64(a.Class) - int64(b.Class)) })
	return out
}

// Unlock derives the key of the password and unwraps the keys of the classes with it. One key that unwraps proves the
// password, because each carries a check value; if none does the error is ErrPassword. The derivation takes seconds and
// looks at ctx only between its two rounds.
func (b *KeyBag) Unlock(ctx context.Context, p Password) (*Keys, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	secret := p.text
	if b.firstIter > 0 {
		k, err := pbkdf2.Key(sha256.New, secret, b.firstSalt, int(b.firstIter), keyLen)
		if err != nil {
			return nil, fmt.Errorf("backupcrypt: first round of the key derivation: %w", err)
		}
		secret = string(k)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	kek, err := pbkdf2.Key(sha1.New, secret, b.salt, int(b.rounds), keyLen)
	if err != nil {
		return nil, fmt.Errorf("backupcrypt: key derivation: %w", err)
	}
	keys := &Keys{byClass: map[uint32][]byte{}, problems: map[uint32]string{}}
	opened := false
	seen := map[uint32]bool{}
	for _, c := range b.classes {
		if !c.hasClass {
			continue // it names no class, so no file can need it
		}
		var key []byte
		var why string
		switch {
		case len(c.wrapped) == 0 || !c.hasWrap:
			why = ReasonNoKey
		case c.wrap&wrapDevice != 0:
			why = ReasonDevice
		case c.wrap&wrapPassword == 0:
			why = ReasonNoKey
		default:
			var ok bool
			if key, ok = unwrap(kek, c.wrapped); !ok {
				why = ReasonDamaged
			}
			opened = opened || ok
		}
		if seen[c.class] {
			key, why = nil, ReasonTwice
			delete(keys.byClass, c.class)
		}
		seen[c.class] = true
		if key != nil {
			keys.byClass[c.class] = key
		} else {
			keys.problems[c.class] = why
		}
	}
	if !opened {
		return nil, ErrPassword
	}
	return keys, nil
}

// unwrap is the AES key unwrap of RFC 3394 for a 32-byte key. ok says that the check value fits.
func unwrap(kek, wrapped []byte) (key []byte, ok bool) {
	if len(wrapped) != wrappedLen {
		return nil, false
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, false
	}
	const n = keyLen / 8
	a := binary.BigEndian.Uint64(wrapped)
	r := bytes.Clone(wrapped[8:])
	var buf [aes.BlockSize]byte
	for j := 5; j >= 0; j-- {
		for i := n; i >= 1; i-- {
			binary.BigEndian.PutUint64(buf[:8], a^uint64(n*j+i))
			copy(buf[8:], r[8*(i-1):8*i])
			block.Decrypt(buf[:], buf[:])
			a = binary.BigEndian.Uint64(buf[:8])
			copy(r[8*(i-1):], buf[8:])
		}
	}
	if a != 0xa6a6a6a6a6a6a6a6 {
		return nil, false
	}
	return r, true
}
