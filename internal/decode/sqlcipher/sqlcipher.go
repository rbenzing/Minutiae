// Package sqlcipher decrypts an SQLCipher database and its write-ahead log, page for page, with a key the caller has.
// Every page and log frame keeps its offset, so deleted rows and old frames stay where they were. It reads an
// io.ReaderAt, writes an io.Writer and knows nothing of a case.
package sqlcipher

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // the format of the database; not a choice of this program
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"

	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The reasons a file is refused.
var (
	ErrKeyMismatch  = errors.New("sqlcipher: the key does not fit this database, or its first page is damaged")
	ErrNotEncrypted = errors.New("sqlcipher: the database is not encrypted")
	ErrTooSmall     = errors.New("sqlcipher: the file is smaller than one page")
	ErrLogMismatch  = errors.New("sqlcipher: the write-ahead log does not belong to this database and key, or is damaged throughout")
)

const (
	// PageSize is the page size of both profiles.
	PageSize = 4096
	// MaxFailedRuns is the most runs of failed pages a Stats lists.
	MaxFailedRuns = 4096

	dbMagic      = "SQLite format 3\x00"
	macSaltMask  = 0x3a
	macKeyRounds = 2
	walHeader    = 32
	frameHeader  = 24
	walMagic     = 0x377f0682 // the lowest bit says big-endian checksums
)

// profile is one set of the library's settings.
type profile struct {
	name    string
	newMAC  func() hash.Hash
	reserve int // bytes at the end of a page: IV, MAC, padding
	plain   int // bytes at the start of page 1 that are stored plain
}

// PageRun is a run of consecutive pages, or of log frames, counted from 1.
type PageRun struct {
	First int64 `json:"first"`
	Count int64 `json:"count"`
}

// Stats counts what a decryption did. Failed pages were written as zeros; FailedRuns lists at most MaxFailedRuns runs
// of them. TailBytes is the length of an incomplete last page, which counts as failed.
type Stats struct {
	Pages, Zero, Failed int64
	TailBytes           int64
	FailedRuns          []PageRun
	RunsCut             bool
	// BadHeader: the bytes of page 1 that are stored plain, which no MAC covers, are not those of such a database. They
	// are copied as they are.
	BadHeader bool
}

func (s *Stats) fail(n int64) {
	s.Failed++
	if k := len(s.FailedRuns); k > 0 && s.FailedRuns[k-1].First+s.FailedRuns[k-1].Count == n {
		s.FailedRuns[k-1].Count++
		return
	}
	if len(s.FailedRuns) == MaxFailedRuns {
		s.RunsCut = true
		return
	}
	s.FailedRuns = append(s.FailedRuns, PageRun{First: n, Count: 1})
}

// DB is an encrypted database whose first page the key opened.
type DB struct {
	r     io.ReaderAt
	size  int64
	p     profile
	block cipher.Block
	mac   hash.Hash
	// badHeader: see Stats.BadHeader.
	badHeader bool
}

// Profile names the settings the database was written with.
func (d *DB) Profile() string { return d.p.name }

// Open checks the key against page 1. The length of the key selects the profile and the page's MAC decides.
func Open(r io.ReaderAt, size int64, k Key) (*DB, error) {
	if size < PageSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooSmall, size)
	}
	page := make([]byte, PageSize)
	if err := readFull(r, page, 0); err != nil {
		return nil, err
	}
	d := &DB{r: r, size: size}
	var key, salt []byte
	var err error
	switch len(k.digits) {
	case passHexLen:
		d.p = profile{name: "passphrase-v3", newMAC: sha1.New, reserve: 48}
		salt = page[:saltLen]
		key, err = pbkdf2.Key(sha1.New, k.digits, salt, 1, keyLen)
	case rawKeyHexLen:
		d.p = profile{name: "rawkey-v4", newMAC: sha512.New, reserve: 80, plain: 32}
		var raw []byte
		raw, err = hex.DecodeString(k.digits)
		if err == nil {
			key, salt = raw[:keyLen], raw[keyLen:]
		}
	default:
		return nil, ErrBadKey
	}
	if err != nil {
		return nil, ErrBadKey
	}
	macSalt := make([]byte, saltLen)
	for i, b := range salt {
		macSalt[i] = b ^ macSaltMask
	}
	macKey, err := pbkdf2.Key(d.p.newMAC, string(key), macSalt, macKeyRounds, keyLen)
	if err != nil {
		return nil, fmt.Errorf("sqlcipher: derive the MAC key: %w", err)
	}
	if d.block, err = aes.NewCipher(key); err != nil {
		return nil, fmt.Errorf("sqlcipher: %w", err)
	}
	d.mac = hmac.New(d.p.newMAC, macKey)
	if !d.macFits(page, 1) {
		if isPlain(page) {
			return nil, ErrNotEncrypted
		}
		return nil, ErrKeyMismatch
	}
	d.badHeader = d.p.plain > 0 && !d.plainHeaderFits(page)
	return d, nil
}

// isPlain reports whether page 1 is that of a database without encryption. The magic alone does not say so: rawkey-v4
// stores it plain. What decides are the fields behind the plain bytes, which ciphertext does not produce: the text
// encoding and the 20 bytes the format reserves as zeros.
func isPlain(page []byte) bool {
	return string(page[:len(dbMagic)]) == dbMagic && (page[100] == 0x05 || page[100] == 0x0d) &&
		binary.BigEndian.Uint32(page[56:]) <= 3 && isZero(page[72:92])
}

// plainHeaderFits checks the fixed values among the plain bytes of page 1: the magic, the page size, the reserve and
// the payload fractions. The other plain bytes cannot be checked.
func (d *DB) plainHeaderFits(page []byte) bool {
	return string(page[:len(dbMagic)]) == dbMagic && binary.BigEndian.Uint16(page[16:]) == PageSize &&
		int(page[20]) == d.p.reserve && page[21] == 64 && page[22] == 32 && page[23] == 32
}

// start is where the ciphertext of a page begins.
func (d *DB) start(pgno uint32) int {
	if pgno == 1 {
		return max(saltLen, d.p.plain)
	}
	return 0
}

func (d *DB) macFits(page []byte, pgno uint32) bool {
	d.mac.Reset()
	body := PageSize - d.p.reserve
	d.mac.Write(page[d.start(pgno) : body+aes.BlockSize]) // the ciphertext and the IV
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], pgno)
	d.mac.Write(n[:])
	sum := d.mac.Sum(nil)
	at := body + aes.BlockSize
	return hmac.Equal(sum, page[at:at+len(sum)])
}

type pageState uint8

const (
	pageRead pageState = iota
	pageZero
	pageFailed
)

// open decrypts page in place. A page that fails its MAC becomes zeros. The reserve keeps its stored bytes.
func (d *DB) open(page []byte, pgno uint32) pageState {
	if !d.macFits(page, pgno) {
		if isZero(page) {
			return pageZero // the library writes and accepts such pages
		}
		clear(page)
		return pageFailed
	}
	body := PageSize - d.p.reserve
	ct := page[d.start(pgno):body]
	cipher.NewCBCDecrypter(d.block, page[body:body+aes.BlockSize]).CryptBlocks(ct, ct)
	if pgno == 1 && d.p.plain == 0 {
		copy(page, dbMagic) // the salt was stored in its place
	}
	return pageRead
}

func isZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// count books one page or frame n.
func (s *Stats) count(st pageState, n int64) {
	s.Pages++
	switch st {
	case pageRead:
	case pageZero:
		s.Zero++
	case pageFailed:
		s.fail(n)
	}
}

// DecryptMain writes the whole database decrypted, the size of the input.
func (d *DB) DecryptMain(ctx context.Context, w io.Writer) (Stats, error) {
	s := Stats{BadHeader: d.badHeader}
	page := make([]byte, PageSize)
	pages := d.size / PageSize
	if pages > math.MaxUint32 {
		pages = math.MaxUint32
	}
	for n := int64(1); n <= pages; n++ {
		if err := ctx.Err(); err != nil {
			return s, err
		}
		if err := readFull(d.r, page, (n-1)*PageSize); err != nil {
			return s, err
		}
		s.count(d.open(page, uint32(n)), n)
		if _, err := w.Write(page); err != nil {
			return s, err
		}
	}
	if rest := d.size - pages*PageSize; rest >= PageSize {
		return s, fmt.Errorf("sqlcipher: the database has more than %d pages", int64(math.MaxUint32))
	} else if rest > 0 {
		s.TailBytes = rest
		s.fail(pages + 1)
		if _, err := w.Write(make([]byte, rest)); err != nil {
			return s, err
		}
	}
	return s, nil
}

// DecryptWAL writes the write-ahead log decrypted, the size of the input. A frame that was linked to the one before it
// is linked in the output; any other keeps its stored checksum, so every frame keeps its state. A frame whose page
// fails its MAC keeps its stored checksum too, so no reader applies it. Nothing is written for a log in which no frame
// fits the key (ErrLogMismatch).
func (d *DB) DecryptWAL(ctx context.Context, r io.ReaderAt, size int64, w io.Writer) (Stats, error) {
	var s Stats
	if size == 0 {
		return s, nil
	}
	if size < walHeader {
		return s, fmt.Errorf("%w: %d bytes", ErrLogMismatch, size)
	}
	var hdr [walHeader]byte
	if err := readFull(r, hdr[:], 0); err != nil {
		return s, err
	}
	magic := binary.BigEndian.Uint32(hdr[:])
	if magic&^1 != walMagic {
		return s, fmt.Errorf("%w: it has no log header", ErrLogMismatch)
	}
	if ps := binary.BigEndian.Uint32(hdr[8:]); ps != PageSize {
		return s, fmt.Errorf("%w: its page size is %d", ErrLogMismatch, ps)
	}
	const slot = frameHeader + PageSize
	frames := (size - walHeader) / slot
	buf := make([]byte, slot)
	if err := d.anyFrameFits(ctx, r, frames, buf); err != nil {
		return s, err
	}
	if _, err := w.Write(hdr[:]); err != nil {
		return s, err
	}
	big := magic&1 == 1
	in1, in2 := binary.BigEndian.Uint32(hdr[24:]), binary.BigEndian.Uint32(hdr[28:])
	out1, out2 := in1, in2
	for n := range frames {
		if err := ctx.Err(); err != nil {
			return s, err
		}
		if err := readFull(r, buf, walHeader+n*slot); err != nil {
			return s, err
		}
		c1, c2 := frameSum(buf, big, in1, in2)
		in1, in2 = binary.BigEndian.Uint32(buf[16:]), binary.BigEndian.Uint32(buf[20:])
		linked := c1 == in1 && c2 == in2
		st := d.open(buf[frameHeader:], binary.BigEndian.Uint32(buf))
		s.count(st, n+1)
		if linked && st != pageFailed {
			c1, c2 = frameSum(buf, big, out1, out2)
			binary.BigEndian.PutUint32(buf[16:], c1)
			binary.BigEndian.PutUint32(buf[20:], c2)
		}
		out1, out2 = binary.BigEndian.Uint32(buf[16:]), binary.BigEndian.Uint32(buf[20:])
		if _, err := w.Write(buf); err != nil {
			return s, err
		}
	}
	if s.TailBytes = size - walHeader - frames*slot; s.TailBytes > 0 {
		s.fail(frames + 1)
		if _, err := w.Write(make([]byte, s.TailBytes)); err != nil {
			return s, err
		}
	}
	return s, nil
}

// anyFrameFits returns ErrLogMismatch when the log has frames and none passes its MAC.
func (d *DB) anyFrameFits(ctx context.Context, r io.ReaderAt, frames int64, buf []byte) error {
	for n := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := readFull(r, buf, walHeader+n*int64(len(buf))); err != nil {
			return err
		}
		if d.macFits(buf[frameHeader:], binary.BigEndian.Uint32(buf)) {
			return nil
		}
	}
	if frames > 0 {
		return fmt.Errorf("%w: none of its %d frames fits the key", ErrLogMismatch, frames)
	}
	return nil
}

func frameSum(frame []byte, big bool, s1, s2 uint32) (uint32, uint32) {
	s1, s2 = sqlitefile.WALChecksum(frame[:8], big, s1, s2)
	return sqlitefile.WALChecksum(frame[frameHeader:], big, s1, s2)
}

// readFull reads len(p) bytes at off; a file that ends before them is io.ErrUnexpectedEOF.
func readFull(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("sqlcipher: read %d bytes at %d: %w", len(p), off, err)
}
