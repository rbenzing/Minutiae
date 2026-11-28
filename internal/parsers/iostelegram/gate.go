package iostelegram

import (
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// The plaintext / encrypted / undecided gate (design 5, plan P6, rulings B6-B8, PL1, PL4, Q4). It judges the first
// gateBytes bytes of a page-1 image (every rule lies in bytes 0-100) and the main file's size (E3), from structure
// only: plaintext needs the rules P1-P4, which lie past the 32 bytes SQLCipher keeps in the clear, so ciphertext
// passes them with a probability below 2^-200; anything that is neither shape is undecided and never parsed. The
// entropy hint (sqlitefile.Sniff) is asked only when H1 fails. No sqlitedb.Open, census.Take or rowrun.Probe runs on
// a store the gate did not call plaintext.

// verdict is the gate's answer.
type verdict string

const (
	vPlaintext     verdict = "plaintext"
	vEncrypted     verdict = "encrypted"      // the SQLCipher plaintext-header shape: H1-H3, E1-E3
	vEncryptedHint verdict = "encrypted-hint" // no SQLite header, high entropy (sqlitefile.SniffLooksEncrypted)
	vNotSQLite     verdict = "not-sqlite"     // H1 fails, or fewer than gateBytes bytes of page 1 exist
	vUndecided     verdict = "undecided"      // anything else, a pair of images that disagree, no image at all
)

// The values of the note header_source: which page-1 image the verdict comes from.
const (
	sourceMain    = "main"
	sourceWAL     = "wal"
	sourceMainWAL = "main+wal"
)

const (
	gateBytes   = 112 // the bytes of page 1 the gate reads (ruling PL4)
	sqliteMagic = "SQLite format 3\x00"
	maxPageSize = 65536
)

// ruleNames are the eleven rules of design 5 in table order, the order of gateResult.Failed.
func ruleNames() [11]string {
	return [11]string{"H1", "H2", "H3", "P1", "P2", "P3", "P4", "P5", "E1", "E2", "E3"}
}

// gateResult is one verdict: the rules that failed (stated for undecided only, in table order), byte 20 (-1 when the
// rules did not run: H1 failed or the image was short), the page size of bytes 16-17 (0 when H2 fails or the rules did
// not run) and the image it came from (sourceMain, sourceWAL, sourceMainWAL, or "" when there was none). Disagree is
// set for a main/WAL pair whose verdicts differ: the verdict is undecided, and Reserved is -1, as no one image's byte
// 20 speaks for the pair (final review F5).
type gateResult struct {
	Verdict  verdict
	Failed   []string
	Reserved int
	PageSize int
	Source   string
	Disagree bool
}

// headerPageSize decodes bytes 16-17: a power of two 512..32768, or 1 for 65536; 0 for anything else.
func headerPageSize(v uint16) int {
	if v == 1 {
		return maxPageSize
	}
	if v >= 512 && v <= 32768 && v&(v-1) == 0 {
		return int(v)
	}
	return 0
}

// isPageType says b is a b-tree page type byte.
func isPageType(b byte) bool { return b == 0x02 || b == 0x05 || b == 0x0A || b == 0x0D }

// judgePage1 is the pure verdict of one page-1 image p (its first gateBytes bytes are read) beside a main file of
// fileSize bytes (design 5): plaintext iff H1-H3 and P1-P5 hold; encrypted iff H1-H3 and E1-E3 hold; not-sqlite when H1
// fails or p is shorter than gateBytes; else undecided, with the failed rules. A ciphertext byte 100 that happens to be
// a page type makes an encrypted store undecided, never plaintext.
func judgePage1(p []byte, fileSize int64) gateResult {
	g := gateResult{Reserved: -1}
	if len(p) < gateBytes || string(p[:len(sqliteMagic)]) != sqliteMagic {
		g.Verdict = vNotSQLite
		return g
	}
	p = p[:gateBytes]
	ps := headerPageSize(binary.BigEndian.Uint16(p[16:]))
	res := int(p[20])
	g.Reserved, g.PageSize = res, ps
	p3 := true
	for _, b := range p[72:92] {
		p3 = p3 && b == 0
	}
	schema, enc := binary.BigEndian.Uint32(p[44:]), binary.BigEndian.Uint32(p[56:])
	ok := [11]bool{
		true,    // H1 magic (checked above)
		ps != 0, // H2 page size
		p[21] == 64 && p[22] == 32 && p[23] == 32, // H3 payload fractions
		schema >= 1 && schema <= 4,                // P1 schema format
		enc >= 1 && enc <= 3,                      // P2 text encoding
		p3,                                        // P3 reserved for expansion
		p[100] == 0x0D || p[100] == 0x05,          // P4 page-1 b-tree type
		ps != 0 && res <= ps-480,                  // P5 usable size
		res >= 16 && res%16 == 0,                  // E1 SQLCipher reserve
		!p3 && !isPageType(p[100]),                // E2 not a page
		ps != 0 && fileSize%int64(ps) == 0,        // E3 file shape
	}
	all := func(idx ...int) bool {
		for _, i := range idx {
			if !ok[i] {
				return false
			}
		}
		return true
	}
	switch {
	case all(0, 1, 2, 3, 4, 5, 6, 7):
		g.Verdict = vPlaintext
	case all(0, 1, 2, 8, 9, 10):
		g.Verdict = vEncrypted
	default:
		g.Verdict = vUndecided
		names := ruleNames()
		for i, held := range ok {
			if !held {
				g.Failed = append(g.Failed, names[i])
			}
		}
	}
	return g
}

// readAt reads exactly len(buf) bytes at off.
func readAt(r io.ReaderAt, buf []byte, off int64) error {
	n, err := r.ReadAt(buf, off)
	if n == len(buf) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// gateMain gates the main file alone (Probe, and the main image of gateLive). page1 says the file holds gateBytes
// bytes; without them the verdict is not-sqlite and nothing but the size is looked at. It reads at most gateBytes
// bytes, and the Sniff window (sqlitefile.Sniff, at most 4096 bytes) only when H1 fails.
func gateMain(r io.ReaderAt, size int64) (g gateResult, page1 bool, err error) {
	if r == nil {
		return gateResult{}, false, errors.New(Name + ": the primary artifact has no reader")
	}
	if size < gateBytes {
		return gateResult{Verdict: vNotSQLite, Reserved: -1, Source: sourceMain}, false, nil
	}
	buf := make([]byte, gateBytes)
	if err := readAt(r, buf, 0); err != nil {
		return gateResult{}, false, err
	}
	g = judgePage1(buf, size)
	g.Source = sourceMain
	if string(buf[:len(sqliteMagic)]) != sqliteMagic { // H1 fails: the entropy hint is asked, and only then (B7)
		s, err := sqlitefile.Sniff(r, size)
		if err != nil {
			return gateResult{}, false, err
		}
		if s.Kind == sqlitefile.SniffLooksEncrypted {
			g.Verdict = vEncryptedHint
		}
	}
	return g, true, nil
}

// gateLive gates the live view (Parse and the typed pass, P6, B8, PL4): the main file's page 1 when it holds gateBytes
// bytes and, with a -wal, the newest committed frame of page 1 that sqlitefile.ScanWAL finds (the database page size
// from bytes 16-17 when H2 holds, else 0). One image gives its verdict; two give their common verdict, or undecided
// when they disagree; a -wal with no committed page 1 beside a main file without one is undecided, and a main file
// without page 1 and no -wal is not-sqlite (F11). The -shm is never read.
func gateLive(ctx context.Context, in *parse.Input) (gateResult, error) {
	if err := ctx.Err(); err != nil {
		return gateResult{}, err
	}
	mg, page1, err := gateMain(in.Primary.R, in.Primary.Size)
	if err != nil {
		return gateResult{}, err
	}
	a, hasWAL := in.Artifacts["wal"]
	if !hasWAL {
		return mg, nil
	}
	if a.R == nil {
		return gateResult{}, errors.New(Name + ": the wal artifact has no reader")
	}
	img, found, err := walPageOne(a.R, a.Size, mg.PageSize, in.Budget)
	if err != nil {
		return gateResult{}, err
	}
	switch {
	case page1 && found:
		wg := judgePage1(img, in.Primary.Size)
		if wg.Verdict == mg.Verdict {
			mg.Source = sourceMainWAL
			return mg, nil
		}
		return gateResult{Verdict: vUndecided, Reserved: -1, PageSize: mg.PageSize, Source: sourceMainWAL, Disagree: true}, nil
	case page1:
		return mg, nil
	case found:
		wg := judgePage1(img, in.Primary.Size)
		wg.Source = sourceWAL
		return wg, nil
	}
	return gateResult{Verdict: vUndecided, Reserved: -1}, nil
}

// walPageOne returns the first gateBytes bytes of the newest committed frame of page 1 in the WAL, and whether one
// exists. The scan's memory is charged to the budget and given back before it returns.
func walPageOne(r io.ReaderAt, size int64, dbPageSize int, b *parse.BudgetView) ([]byte, bool, error) {
	if b == nil {
		return nil, false, errors.New(Name + ": no budget")
	}
	m := &meter{b: b}
	defer m.release()
	scan, err := sqlitefile.ScanWAL(r, size, dbPageSize, sqlitefile.Options{Budget: m})
	if err != nil {
		return nil, false, err
	}
	var off int64 = -1
	for _, f := range scan.Frames { // slot order: the last committed frame of page 1 is the newest
		if f.Page == 1 && f.State == sqlitefile.FrameCommitted {
			off = f.Offset + 24
		}
	}
	if off < 0 || scan.Info.PageSize < gateBytes {
		return nil, false, nil
	}
	img := make([]byte, gateBytes)
	if err := readAt(r, img, off); err != nil {
		return nil, false, err
	}
	return img, true, nil
}

// meter is a budget that charges the host's view and remembers what is still held, so a call whose charge the library
// keeps on success is given back as soon as its facts are copied out (restated from ioswhatsapp).
type meter struct {
	b   *parse.BudgetView
	net int64
}

func (m *meter) Alloc(n int64) error {
	if err := m.b.Alloc(n); err != nil {
		return err
	}
	m.net += n
	return nil
}

func (m *meter) Free(n int64) {
	m.net -= n
	m.b.Free(n)
}

func (m *meter) release() { m.b.Free(m.net); m.net = 0 }
