// Package backupcrypt decrypts the files of an encrypted iOS backup with the password the caller has: the key bag of
// Manifest.plist gives the keys of the protection classes, these unwrap the key of each file. It works on bytes and
// streams and knows nothing of a case, a database or a property list.
//
// The keys carry a check value, so a wrong password is always noticed. The content of a file carries none: only the
// padding of its last block can show damage.
package backupcrypt

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// FileKey is the key of one file. No formatting verb and no encoder shows it.
type FileKey struct {
	class uint32
	key   []byte
}

// Format writes a fixed text for every verb.
func (FileKey) Format(s fmt.State, _ rune) { hide(s) }

// MarshalText writes the same text.
func (FileKey) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// Class is the protection class the key was wrapped with.
func (f FileKey) Class() uint32 { return f.class }

// FileKey unwraps the key of a file, or of Manifest.db: the protection class (little-endian) and the wrapped key.
func (k *Keys) FileKey(b []byte) (FileKey, error) {
	if len(b) != fileKeyLen {
		return FileKey{}, fmt.Errorf("%w: it has %d bytes, not %d", ErrFileKey, len(b), fileKeyLen)
	}
	class := binary.LittleEndian.Uint32(b)
	kek, err := k.classKey(class)
	if err != nil {
		return FileKey{}, err
	}
	key, ok := unwrap(kek, b[4:])
	if !ok {
		return FileKey{}, fmt.Errorf("%w: it does not unwrap with the key of class %d", ErrFileKey, class)
	}
	return FileKey{class: class, key: key}, nil
}

// classKey is the key of a protection class, or ErrClass with the reason there is none.
func (k *Keys) classKey(class uint32) ([]byte, error) {
	if key, ok := k.byClass[class]; ok {
		return key, nil
	}
	why := k.problems[class]
	if why == "" {
		why = ReasonNoKey
	}
	return nil, fmt.Errorf("%w: class %d: %s", ErrClass, class, why)
}

// Padding is what the end of the decrypted data shows.
type Padding string

// The padding states.
const (
	PaddingValid   Padding = "valid"   // well formed and removed
	PaddingInvalid Padding = "invalid" // the end is missing or damaged; every whole block is written
	PaddingEmpty   Padding = "empty"   // the input has no byte
)

// Result says what Decrypt read and wrote.
type Result struct {
	Read, Written int64
	Tail          int64 // bytes after the last whole block: they cannot be decrypted and are not written
	Padding       Padding
}

// Decrypt writes the decrypted content of r (AES-256-CBC with a zero IV) to w. The padding is removed when it is well
// formed; otherwise nothing is removed and the result says so. It never looks at a declared size.
func (f FileKey) Decrypt(ctx context.Context, r io.Reader, w io.Writer) (Result, error) {
	var res Result
	block, err := aes.NewCipher(f.key)
	if err != nil {
		return res, fmt.Errorf("%w: %w", ErrFileKey, err)
	}
	cbc := cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize))
	buf := make([]byte, 256<<10)
	var last [aes.BlockSize]byte // the last decrypted block, held back until the end is known
	held := false
	write := func(b []byte) error {
		n, err := w.Write(b)
		res.Written += int64(n)
		if err == nil && n < len(b) {
			err = io.ErrShortWrite
		}
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		n, rerr := io.ReadFull(r, buf)
		res.Read += int64(n)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return res, rerr
		}
		if whole := n - n%aes.BlockSize; whole > 0 {
			if held {
				if err := write(last[:]); err != nil {
					return res, err
				}
			}
			cbc.CryptBlocks(buf[:whole], buf[:whole])
			copy(last[:], buf[whole-aes.BlockSize:whole])
			held = true
			if err := write(buf[:whole-aes.BlockSize]); err != nil {
				return res, err
			}
		}
		if rerr != nil {
			res.Tail = int64(n % aes.BlockSize)
			break
		}
	}
	if res.Read == 0 {
		res.Padding = PaddingEmpty
		return res, nil
	}
	end := last[:]
	res.Padding = PaddingInvalid
	if pad := int(last[aes.BlockSize-1]); held && res.Tail == 0 && wellFormed(last, pad) {
		end, res.Padding = last[:aes.BlockSize-pad], PaddingValid
	}
	if !held {
		return res, nil
	}
	return res, write(end)
}

// wellFormed says whether a block ends in pad bytes of the value pad, 1 to 16.
func wellFormed(b [aes.BlockSize]byte, pad int) bool {
	if pad < 1 || pad > aes.BlockSize {
		return false
	}
	for _, v := range b[aes.BlockSize-pad:] {
		if int(v) != pad {
			return false
		}
	}
	return true
}
