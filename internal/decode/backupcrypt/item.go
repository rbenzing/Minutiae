package backupcrypt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
)

// The reasons a keychain item is refused; ErrClass is the third.
var (
	ErrItem        = errors.New("backupcrypt: the keychain item is damaged")
	ErrItemVersion = errors.New("backupcrypt: unknown version of a keychain item")
)

// Item is one decrypted keychain item. Its content is secret: no formatting verb shows it.
type Item struct {
	Version, Class uint32 // also set when the item cannot be opened, as far as they could be read
	Authenticated  bool   // a check value covers the content; without one (version 0) damage may go unseen
	Plain          []byte
}

// Format writes a fixed text for every verb.
func (Item) Format(s fmt.State, _ rune) { hide(s) }

// MarshalText writes the same text.
func (Item) MarshalText() ([]byte, error) { return []byte(hidden), nil }

const gcmTag = 16

// OpenItem decrypts the v_Data of an item of a backup's keychain: version and class (little-endian; the low four bits
// name the class), the wrapped key, the content. Version 0 is AES-256-CBC with padding only, versions 2 and 3 are
// AES-256-GCM with an empty nonce. On an error Plain is nil.
func (k *Keys) OpenItem(b []byte) (Item, error) {
	if len(b) < 8 {
		return Item{}, fmt.Errorf("%w: it has %d bytes", ErrItem, len(b))
	}
	it := Item{Version: binary.LittleEndian.Uint32(b), Class: binary.LittleEndian.Uint32(b[4:]) & 0xF}
	rest := b[8:]
	switch it.Version {
	case 0:
	case 2, 3:
		if len(rest) < 4 || binary.LittleEndian.Uint32(rest) != wrappedLen {
			return it, fmt.Errorf("%w: its key has not %d bytes", ErrItem, wrappedLen)
		}
		rest = rest[4:]
	default:
		return it, fmt.Errorf("%w: %d", ErrItemVersion, it.Version)
	}
	if len(rest) < wrappedLen {
		return it, fmt.Errorf("%w: it ends inside its key", ErrItem)
	}
	kek, err := k.classKey(it.Class)
	if err != nil {
		return it, err
	}
	key, ok := unwrap(kek, rest[:wrappedLen])
	if !ok {
		return it, fmt.Errorf("%w: its key does not unwrap with the key of class %d", ErrItem, it.Class)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return it, fmt.Errorf("%w: %w", ErrItem, err)
	}
	content := rest[wrappedLen:]
	if it.Version == 0 {
		if it.Plain, ok = openCBC(block, content); !ok {
			return it, fmt.Errorf("%w: its padding is missing or damaged", ErrItem)
		}
		return it, nil
	}
	if it.Plain, err = openEmptyNonce(block, content); err != nil {
		it.Plain = nil
		return it, err
	}
	it.Authenticated = true
	return it, nil
}

func openCBC(block cipher.Block, b []byte) ([]byte, bool) {
	if len(b) == 0 || len(b)%aes.BlockSize != 0 {
		return nil, false
	}
	out := make([]byte, len(b))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(out, b)
	last := [aes.BlockSize]byte(out[len(out)-aes.BlockSize:])
	pad := int(last[aes.BlockSize-1])
	if !wellFormed(last, pad) {
		return nil, false
	}
	return out[:len(out)-pad], true
}

// openEmptyNonce opens AES-GCM under a nonce of no bytes, which crypto/cipher refuses. By SP 800-38D such a nonce makes
// the first counter block J0 all zeros: the content is counter mode from block 1, the tag GHASH(content) ^ E(J0). GHASH
// is taken from the standard library: sealing, under a nonce of 12 zero bytes (J0 is then block 1), the text whose
// ciphertext is this content gives the tag GHASH(content) ^ E(block 1).
func openEmptyNonce(block cipher.Block, b []byte) ([]byte, error) {
	if len(b) < gcmTag {
		return nil, fmt.Errorf("%w: it ends before its check value", ErrItem)
	}
	content, tag := b[:len(b)-gcmTag], b[len(b)-gcmTag:]
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrItem, err)
	}
	counter := func(n byte) (c [aes.BlockSize]byte) { c[aes.BlockSize-1] = n; return c }
	stream := func(from byte) []byte {
		c, out := counter(from), make([]byte, len(content))
		cipher.NewCTR(block, c[:]).XORKeyStream(out, content)
		return out
	}
	sealed := aead.Seal(nil, make([]byte, aead.NonceSize()), stream(2), nil) //nolint:gosec // nothing is encrypted for use: this recomputes a check value whose nonce the format fixes
	got, zero, one := sealed[len(content):], counter(0), counter(1)
	block.Encrypt(zero[:], zero[:])
	block.Encrypt(one[:], one[:])
	for i := range got {
		got[i] ^= zero[i] ^ one[i]
	}
	if !bytes.Equal(got, tag) {
		return nil, fmt.Errorf("%w: its check value does not fit", ErrItem)
	}
	return stream(1), nil
}
