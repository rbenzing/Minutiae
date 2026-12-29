package iostelegram_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// The places of the tests (design 9.1): the fixtures are bundled at account-9876543210 of one app group container;
// otherLogical is a path no glob names (parse run --artifact).
const (
	testUUID     = "5D2C1B0A-1111-4222-8333-444455556666"
	agRemoteRoot = "/private/var/mobile/Containers/Shared/AppGroup/"
	agRoot       = "ios:HomeDomain/Containers/Shared/AppGroup/"
	otherRemote  = "/private/var/mobile/Documents/elsewhere/store.sqlite"
	otherLogical = "ios:HomeDomain/Documents/elsewhere/store.sqlite"
)

// appPath is the remote and logical path of the store of an account in the container uuid.
func appPath(uuid, account string) (remote, logical string) {
	tail := uuid + "/telegram-data/account-" + account + "/postbox/db/db_sqlite"
	return agRemoteRoot + tail, agRoot + tail
}

var appRemote, appLogical = appPath(testUUID, "9876543210")

// variantFiles are a committed variant's files; withWAL false drops its -wal (ruling F7: the Probe half of a test
// bundles a variant without its -wal, the Parse half with it).
func variantFiles(t *testing.T, name string, withWAL bool) map[string][]byte {
	t.Helper()
	f := parsertest.LoadFixture(t, "testdata", name)
	files := map[string][]byte{"db": f.Files["db"]}
	if w, ok := f.Files["wal"]; ok && withWAL {
		files["wal"] = w
	}
	return files
}

func bundleOf(h *parsertest.Harness, files map[string][]byte, remote, logical string) parsertest.Bundle {
	return parsertest.Fixture{Name: "tgios", Files: files}.BundleIOS(h, remote, logical)
}

func probeOf(t *testing.T, files map[string][]byte, remote, logical string) parse.Applicability {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	got, err := p.Probe(context.Background(), bundleOf(h, files, remote, logical).Input(h, p, true))
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return got
}

func parseOf(t *testing.T, files map[string][]byte, remote, logical string) parsertest.Result {
	t.Helper()
	h := parsertest.NewHarness(t)
	p := iostelegram.Parser{}
	return h.RunLenient(p, bundleOf(h, files, remote, logical).Input(h, p, false))
}

// countingReader records the furthest byte offset read.
type countingReader struct {
	r   io.ReaderAt
	mu  sync.Mutex
	end int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.mu.Lock()
	c.end = max(c.end, off+int64(n))
	c.mu.Unlock()
	return n, err
}

// walChecksum continues the WAL checksum (big-endian words, magic 0x377f0683) over b.
func walChecksum(b []byte, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(b); i += 8 {
		s0 += binary.BigEndian.Uint32(b[i:]) + s1
		s1 += binary.BigEndian.Uint32(b[i+4:]) + s0
	}
	return s0, s1
}

// buildWAL writes a WAL of pages of pageSize bytes, each frame (page number, image); the last frame commits dbPages.
func buildWAL(pageSize int, dbPages uint32, frames ...walFrame) []byte {
	frames[len(frames)-1].commit = dbPages
	return buildWALFrames(pageSize, frames...)
}

// buildWALFrames writes a WAL whose frames carry their own commit field (the database size in pages; 0 for none).
func buildWALFrames(pageSize int, frames ...walFrame) []byte {
	hdr := make([]byte, 32)
	binary.BigEndian.PutUint32(hdr[0:], 0x377f0683)
	binary.BigEndian.PutUint32(hdr[4:], 3007000)
	binary.BigEndian.PutUint32(hdr[8:], uint32(pageSize))
	binary.BigEndian.PutUint32(hdr[16:], 0x11223344)
	binary.BigEndian.PutUint32(hdr[20:], 0x55667788)
	s0, s1 := walChecksum(hdr[:24], 0, 0)
	binary.BigEndian.PutUint32(hdr[24:], s0)
	binary.BigEndian.PutUint32(hdr[28:], s1)
	out := hdr
	for _, f := range frames {
		fh := make([]byte, 24)
		binary.BigEndian.PutUint32(fh[0:], f.page)
		binary.BigEndian.PutUint32(fh[4:], f.commit)
		copy(fh[8:16], hdr[16:24])
		s0, s1 = walChecksum(fh[:8], s0, s1)
		s0, s1 = walChecksum(f.image, s0, s1)
		binary.BigEndian.PutUint32(fh[16:], s0)
		binary.BigEndian.PutUint32(fh[20:], s1)
		out = append(append(out, fh...), f.image...)
	}
	return out
}

type walFrame struct {
	page   uint32
	image  []byte
	commit uint32
}

// TestTelegramIOSUndecidedIsNotEncrypted (rulings B7, Q4, B6): a header of high entropy that is undecided (H1-H3 and
// P1-P4 hold, P5 fails) is unsupported-schema "header undecided" at the app path, never encrypted; not-applicable
// elsewhere with a reason that names no app; Parse at the app path is ErrHeaderUndecided.
func TestTelegramIOSUndecidedIsNotEncrypted(t *testing.T) {
	files := map[string][]byte{"db": header(t, "mixed-high-entropy")}
	got := probeOf(t, files, appRemote, appLogical)
	if got.Status != parse.UnsupportedSchema || !strings.HasPrefix(got.Reason, "header undecided") {
		t.Errorf("app path: %+v, want unsupported-schema, header undecided", got)
	}
	if got.Reason != "header undecided: the store header is neither plaintext SQLite nor the SQLCipher plaintext-header shape (failed: P5,E2)" {
		t.Errorf("app path reason %q", got.Reason)
	}
	other := probeOf(t, files, otherRemote, otherLogical)
	if other.Status != parse.NotApplicable || strings.Contains(other.Reason, "Telegram") || other.Reason != "not a plaintext SQLite database (header undecided)" {
		t.Errorf("elsewhere: %+v", other)
	}
	res := parseOf(t, files, appRemote, appLogical)
	if !errors.Is(res.Err, iostelegram.ErrHeaderUndecided) || errors.Is(res.Err, iostelegram.ErrEncryptedStore) {
		t.Errorf("Parse: %v, want ErrHeaderUndecided", res.Err)
	}
	if res.Notes["header_verdict"] != "undecided (failed: P5,E2)" || res.Notes["reserved_bytes"] != "64" {
		t.Errorf("notes %v", res.Notes)
	}
}

// TestTelegramIOSParseRefusesNonPlaintext (design 5, P6, B7): four shapes as primaries at the app path. Parse refuses
// each with its error and reads no further than the gate does: 112 bytes when H1 holds, Sniff's window (4096 bytes)
// when it fails; no record and no note but the gate's.
func TestTelegramIOSParseRefusesNonPlaintext(t *testing.T) {
	for _, c := range []struct {
		shape   string
		want    error
		maxRead int64
		probe   parse.Applicability
	}{
		{"cipher", iostelegram.ErrEncryptedStore, 112, parse.Applicability{Status: parse.Encrypted, Reason: "Telegram Postbox store is SQLCipher-encrypted (plaintext header, reserve 80): this program cannot decrypt it"}},
		{"cipher-pagetype", iostelegram.ErrHeaderUndecided, 112, parse.Applicability{Status: parse.UnsupportedSchema, Reason: "header undecided: the store header is neither plaintext SQLite nor the SQLCipher plaintext-header shape (failed: P1,P2,P3,E2)"}},
		{"random", iostelegram.ErrEncryptedStore, 4096, parse.Applicability{Status: parse.Encrypted, Reason: "Telegram Postbox store looks encrypted (no SQLite header, high entropy): this program cannot decrypt it"}},
		{"text", iostelegram.ErrNotSQLite, 4096, parse.Applicability{Status: parse.UnsupportedSchema, Reason: "not a SQLite file at the Telegram path"}},
	} {
		t.Run(c.shape, func(t *testing.T) {
			files := map[string][]byte{"db": header(t, c.shape)}
			if got := probeOf(t, files, appRemote, appLogical); got != c.probe {
				t.Errorf("Probe %+v, want %+v", got, c.probe)
			}
			h := parsertest.NewHarness(t)
			p := iostelegram.Parser{}
			in := bundleOf(h, files, appRemote, appLogical).Input(h, p, false)
			cr := &countingReader{r: in.Primary.R}
			in.Primary.R = cr
			db := in.Artifacts["db"]
			db.R = cr
			in.Artifacts["db"] = db
			res := h.RunLenient(p, in)
			if !errors.Is(res.Err, c.want) {
				t.Errorf("Parse: %v, want %v", res.Err, c.want)
			}
			if cr.end > c.maxRead {
				t.Errorf("read up to byte %d, want at most %d", cr.end, c.maxRead)
			}
			if len(res.Records) != 0 {
				t.Errorf("%d records", len(res.Records))
			}
			for k := range res.Notes {
				if k != "header_verdict" && k != "header_source" && k != "reserved_bytes" {
					t.Errorf("note %s = %q beside the gate's", k, res.Notes[k])
				}
			}
		})
	}
}

// TestTelegramIOSGateReadsWALPageOne (ruling B8, F11): tgios-walonly, a zero-byte main file beside a -wal (this test
// bundles the -wal in its Probe half too: the deferral needs it), defers the header to Parse, which gates the newest
// committed frame of page 1; the same -wal with that frame left uncommitted (the commit frame cut off) has no page-1
// image and is undecided; the main file without the -wal is not a SQLite file.
func TestTelegramIOSGateReadsWALPageOne(t *testing.T) {
	files := variantFiles(t, "tgios-walonly", true)
	want := parse.Applicability{Status: parse.Applicable, Reason: "store header checked at parse time: the main file holds no page 1 and a -wal companion is present"}
	if got := probeOf(t, files, appRemote, appLogical); got != want {
		t.Errorf("Probe %+v", got)
	}
	// ruling T6w: the gate passes the store, then the reader refuses to open the zero-byte main file; that error is
	// the job's, loud and never swallowed, and no record is emitted (the oracle expects none)
	res := parseOf(t, files, appRemote, appLogical)
	if res.Notes["header_source"] != "wal" || res.Notes["header_verdict"] != "plaintext" || res.Notes["reserved_bytes"] != "0" {
		t.Errorf("Parse: notes %v", res.Notes)
	}
	if !errors.Is(res.Err, sqlitedb.ErrNotSQLite) || len(res.Records) != 0 {
		t.Errorf("Parse: %v (%d records), want the reader's sqlitedb.ErrNotSQLite for the empty main file and no record", res.Err, len(res.Records))
	}
	for _, gateErr := range []error{iostelegram.ErrHeaderUndecided, iostelegram.ErrNotSQLite, iostelegram.ErrEncryptedStore} {
		if errors.Is(res.Err, gateErr) {
			t.Errorf("Parse: %v, a gate refusal", res.Err)
		}
	}
	wal := files["wal"]
	const slot = 24 + 4096
	// the base store's pages: plan 4I6b Task 4's t6 and t14 scenario rows and messages; plan 4I6c Task 5 adds t18's page
	// and a sixth t7 page (M60-M64 and the polls with every key)
	const slots = 23
	if len(wal) != 32+slots*slot {
		t.Fatalf("the walonly WAL is %d bytes, want %d slots (page 1 first, the commit last)", len(wal), slots)
	}
	cut := map[string][]byte{"db": files["db"], "wal": wal[:32+(slots-1)*slot]}
	if res := parseOf(t, cut, appRemote, appLogical); !errors.Is(res.Err, iostelegram.ErrHeaderUndecided) {
		t.Errorf("uncommitted page 1: %v, want ErrHeaderUndecided", res.Err)
	}
	noWAL := map[string][]byte{"db": files["db"]}
	if got := probeOf(t, noWAL, appRemote, appLogical); got.Status != parse.UnsupportedSchema || got.Reason != "not a SQLite file at the Telegram path" {
		t.Errorf("no page 1, no -wal: Probe %+v", got)
	}
	if res := parseOf(t, noWAL, appRemote, appLogical); !errors.Is(res.Err, iostelegram.ErrNotSQLite) {
		t.Errorf("no page 1, no -wal: Parse %v, want ErrNotSQLite", res.Err)
	}
}

// TestTelegramIOSWALPageOneIsGatedToo (Review Focus 3, ruling PL4): tgios-main's main file beside a Go-built -wal
// whose committed page-1 frame has byte 72 = 1 (P3 fails: undecided) disagrees with the main file's plaintext page 1:
// the pair is undecided and never parsed, with header_verdict "undecided (main and wal disagree)" and no reserved_bytes
// note, the two images' reserve bytes differing (final review F5: the note never states one image of a pair that
// disagrees). The same -wal with page 1 unchanged gives main+wal, plaintext.
func TestTelegramIOSWALPageOneIsGatedToo(t *testing.T) {
	main := variantFiles(t, "tgios-main", false)["db"]
	page1 := bytes.Clone(main[:4096])
	pages := uint32(len(main) / 4096)
	bad := bytes.Clone(page1)
	bad[72] = 1
	bad[20] = 12 // a reserve the main file's page 1 does not have
	res := parseOf(t, map[string][]byte{"db": main, "wal": buildWAL(4096, pages, walFrame{page: 1, image: bad})}, appRemote, appLogical)
	if !errors.Is(res.Err, iostelegram.ErrHeaderUndecided) {
		t.Errorf("a WAL page 1 that is undecided: %v, want ErrHeaderUndecided", res.Err)
	}
	if res.Notes["header_source"] != "main+wal" || res.Notes["header_verdict"] != "undecided (main and wal disagree)" || len(res.Records) != 0 {
		t.Errorf("notes %v, %d records", res.Notes, len(res.Records))
	}
	if r, ok := res.Notes["reserved_bytes"]; ok {
		t.Errorf("main and wal disagree: reserved_bytes %q, one image's alone", r)
	}
	res = parseOf(t, map[string][]byte{"db": main, "wal": buildWAL(4096, pages, walFrame{page: 1, image: page1})}, appRemote, appLogical)
	if res.Err != nil || res.Notes["header_source"] != "main+wal" || res.Notes["header_verdict"] != "plaintext" {
		t.Errorf("an unchanged WAL page 1: %v, notes %v", res.Err, res.Notes)
	}
}

// TestTelegramIOSProbeAndParseChecks (design 9.2, rulings B1, F7, F8, I1): the four refused variants. Their oracle
// expects no record (F8); their outcomes are asserted here. The Probe half bundles each without its -wal, the Parse
// half with it (F7): with a -wal Probe defers the schema to Parse.
func TestTelegramIOSProbeAndParseChecks(t *testing.T) {
	const deferred = "schema checked at parse time: a -wal or -journal companion is present"
	for _, c := range []struct {
		variant, reason, otherReason string
		parseErr                     error
	}{
		{"tgios-nosig", "no Postbox message table at the Telegram path", "not a Telegram Postbox store", iostelegram.ErrNoMessageTable},
		{"tgios-sigmismatch", "Postbox table t7 differs from the pinned definition: WITHOUT ROWID, the pin creates a rowid table", "", iostelegram.ErrSignatureMismatch},
		{"tgios-v24", "Postbox version 24; only 25 is read", "", iostelegram.ErrUnsupportedVersion},
		{"tgios-noversion", "Postbox version undecided", "", iostelegram.ErrVersionUndecided},
	} {
		t.Run(c.variant, func(t *testing.T) {
			if c.otherReason == "" {
				c.otherReason = c.reason
			}
			probeFiles, parseFiles := variantFiles(t, c.variant, false), variantFiles(t, c.variant, true)
			want := parse.Applicability{Status: parse.UnsupportedSchema, Reason: c.reason}
			if got := probeOf(t, probeFiles, appRemote, appLogical); got != want {
				t.Errorf("Probe at the app path %+v, want %+v", got, want)
			}
			want = parse.Applicability{Status: parse.NotApplicable, Reason: c.otherReason}
			if got := probeOf(t, probeFiles, otherRemote, otherLogical); got != want {
				t.Errorf("Probe elsewhere %+v, want %+v", got, want)
			}
			if _, hasWAL := parseFiles["wal"]; hasWAL {
				want := parse.Applicability{Status: parse.Applicable, Reason: deferred}
				if got := probeOf(t, parseFiles, appRemote, appLogical); got != want {
					t.Errorf("Probe with the -wal %+v, want %+v", got, want)
				}
			}
			res := parseOf(t, parseFiles, appRemote, appLogical)
			if !errors.Is(res.Err, c.parseErr) || len(res.Records) != 0 {
				t.Errorf("Parse at the app path: %v (%d records), want %v", res.Err, len(res.Records), c.parseErr)
			}
			res = parseOf(t, parseFiles, otherRemote, otherLogical)
			if res.Err != nil || res.Notes["not_applicable"] != c.otherReason || len(res.Records) != 0 {
				t.Errorf("Parse elsewhere: %v, not_applicable %q, %d records", res.Err, res.Notes["not_applicable"], len(res.Records))
			}
			if len(res.Warnings) != 1 || res.Warnings[0].Locator != "sqlite:schema" || res.Warnings[0].Reason != "not applicable at parse time: "+c.otherReason {
				t.Errorf("Parse elsewhere warnings %v", res.Warnings)
			}
		})
	}
	// tgios-main is applicable at both places
	for _, pl := range [][2]string{{appRemote, appLogical}, {otherRemote, otherLogical}} {
		if got := probeOf(t, variantFiles(t, "tgios-main", false), pl[0], pl[1]); got.Status != parse.Applicable {
			t.Errorf("tgios-main at %s: %+v", pl[1], got)
		}
	}
}

// TestTelegramIOSGateTakesTheNewestCommittedPageOne (ruling B8, P6, fix round 1 I1): beside tgios-main's plaintext main
// file, a WAL of two committed transactions that both write page 1 is judged by the newer frame only: an older bad
// frame and a newer good one give main+wal plaintext; an older good one and a newer bad one are undecided. A trailing
// page-1 frame with no commit after it is ignored: the last committed frame decides.
func TestTelegramIOSGateTakesTheNewestCommittedPageOne(t *testing.T) {
	main := variantFiles(t, "tgios-main", false)["db"]
	good := bytes.Clone(main[:4096])
	bad := bytes.Clone(good)
	bad[72] = 1 // P3 fails: undecided on its own, and disagreeing with the main file's page 1
	pages := uint32(len(main) / 4096)
	for _, c := range []struct {
		name   string
		frames []walFrame
		want   error
	}{
		{"old bad, new good", []walFrame{{1, bad, pages}, {1, good, pages}}, nil},
		{"old good, new bad", []walFrame{{1, good, pages}, {1, bad, pages}}, iostelegram.ErrHeaderUndecided},
		{"committed good, uncommitted bad", []walFrame{{1, good, pages}, {1, bad, 0}}, nil},
		{"committed bad, uncommitted good", []walFrame{{1, bad, pages}, {1, good, 0}}, iostelegram.ErrHeaderUndecided},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := parseOf(t, map[string][]byte{"db": main, "wal": buildWALFrames(4096, c.frames...)}, appRemote, appLogical)
			if res.Notes["header_source"] != "main+wal" {
				t.Errorf("header_source %q, want main+wal", res.Notes["header_source"])
			}
			switch {
			case c.want == nil && (res.Err != nil || res.Notes["header_verdict"] != "plaintext"):
				t.Errorf("Parse: %v, header_verdict %q, want plaintext", res.Err, res.Notes["header_verdict"])
			case c.want != nil && !errors.Is(res.Err, c.want):
				t.Errorf("Parse: %v, want %v", res.Err, c.want)
			}
		})
	}
}

// TestTelegramIOSUndecidedReasonNamesTheCause (plan 4I6b Task 1, G6): an undecided gate result is worded by its
// cause, never with an empty "(failed: )". Over every header source, with and without failed rules and with and
// without a main/WAL disagreement, Probe's reason, Parse's error and the gate's Probe answer name the failed rules
// when there are some ("(failed: H2,P3)"), else the main/WAL disagreement for a result of both images, else the
// missing page-1 image. A store whose rules fail is still refused with its failed rules by the typed pass
// (TestTelegramIOSTypedPassRunsTheGate).
func TestTelegramIOSUndecidedReasonNamesTheCause(t *testing.T) {
	for _, src := range []string{iostelegram.SourceMain, iostelegram.SourceWAL, iostelegram.SourceMainWAL, ""} {
		for _, failed := range [][]string{nil, {"H2", "P3"}} {
			for _, disagree := range []bool{false, true} {
				reason, perr, probe := iostelegram.UndecidedReasons(src, failed, disagree)
				for _, s := range []string{reason, perr, probe} {
					name := src + "/" + strings.Join(failed, ",") + "/" + map[bool]string{false: "agree", true: "disagree"}[disagree]
					switch {
					case strings.HasSuffix(s, "(failed: )"):
						t.Errorf("%s: %q ends in an empty failed list", name, s)
					case len(failed) > 0 && !strings.Contains(s, "(failed: H2,P3)"):
						t.Errorf("%s: %q does not name the failed rules", name, s)
					case len(failed) == 0 && (src == iostelegram.SourceMainWAL || disagree) && !strings.Contains(s, "disagree"):
						t.Errorf("%s: %q does not name the main/WAL disagreement", name, s)
					case len(failed) == 0 && src == "" && !disagree && !strings.Contains(s, "no page-1 image"):
						t.Errorf("%s: %q does not name the missing page-1 image", name, s)
					}
				}
			}
		}
	}
}
