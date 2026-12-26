package artparse_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers"
	"github.com/rbenzing/minutiae/internal/records"
)

// Audit volume on hostile inputs (4H, 4h-R12). Every registered parser runs through the real host over
// four deterministic mutations of its largest committed fixture database. The mutations are pure
// functions of the file's bytes and the page size read from its header. No mutation may panic a job,
// lose a warning, reach the per-ingest warning cap or write an audit line over hostileLineBound bytes.

// hostileLineBound is the largest audit line (bytes, newline included) a run may write (4h-R12).
const hostileLineBound = 16 << 10

type hostileMutation struct {
	name  string
	apply func(db []byte, pageSize int) []byte
}

func hostileMutations() []hostileMutation {
	return []hostileMutation{
		{"zero-middle-page", func(b []byte, ps int) []byte {
			n := len(b) / ps
			if n < 2 { // a one-page file: everything after the 100-byte file header
				clear(b[100:min(ps, len(b))])
				return b
			}
			clear(b[(n/2)*ps : (n/2+1)*ps])
			return b
		}},
		{"root-cell-count-max", func(b []byte, _ int) []byte {
			// the root page of the schema (page 1): its b-tree header starts at byte 100, the cell count is bytes 3-4 of it
			binary.BigEndian.PutUint16(b[103:], 0xFFFF)
			return b
		}},
		{"cell-pointer-past-page", func(b []byte, ps int) []byte {
			// the table leaf after page 1 that holds the most cells (the first of equals): it is the page of the fixture's
			// main table, which a parser reads, where the first page that holds a cell can be a bookkeeping table such as
			// sqlite_sequence that no parser reads. Its first cell pointer points at the page size, past the last byte of
			// the page.
			best, bestCells := 0, 0
			for p := 1; p < len(b)/ps; p++ {
				if b[p*ps] != 0x0d {
					continue
				}
				if n := int(binary.BigEndian.Uint16(b[p*ps+3:])); n > bestCells {
					best, bestCells = p, n
				}
			}
			if bestCells > 0 {
				binary.BigEndian.PutUint16(b[best*ps+8:], uint16(min(ps, 0xFFFF)))
				return b
			}
			binary.BigEndian.PutUint16(b[100+8:], uint16(min(ps, 0xFFFF))) // no table leaf holds a cell: page 1
			return b
		}},
		{"truncate-60-percent", func(b []byte, _ int) []byte { return b[:len(b)*6/10] }},
	}
}

func hostilePageSize(t *testing.T, b []byte) int {
	t.Helper()
	if len(b) < 108 || !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) {
		t.Fatal("the fixture is not a SQLite database")
	}
	ps := int(binary.BigEndian.Uint16(b[16:]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		t.Fatalf("page size %d", ps)
	}
	return ps
}

// largestFixture returns the name and decompressed bytes of the largest <prefix>*.db.gz of dir (a parser's
// images database is not its primary).
func largestFixture(t *testing.T, dir, prefix string) (string, []byte) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "testdata", prefix+"*.db.gz"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures in %s: %v", dir, err)
	}
	var bestName string
	var best []byte
	for _, p := range paths {
		base := filepath.Base(p)
		if strings.Contains(base, ".images.") {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(zr)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > len(best) || (len(b) == len(best) && base < bestName) {
			bestName, best = base, b
		}
	}
	return bestName, best
}

// hostilePath is a device path the parser's first primary glob matches, and the acquisition type that
// makes the device's platform known.
func hostilePath(t *testing.T, m parse.Meta) (remote, acqType string) {
	t.Helper()
	if p, ok := hostileLivePaths[m.Name]; ok {
		return p, "logical"
	}
	g := m.Inputs[0].Globs[0]
	switch {
	case strings.HasPrefix(g, "android:"):
		g = strings.NewReplacer("**", "data/data/pkg", "*", "x").Replace(strings.TrimPrefix(g, "android:"))
		return "/" + strings.TrimPrefix(g, "/"), "logical"
	case strings.HasPrefix(g, "ios:*/"):
		return "/" + strings.TrimPrefix(g, "ios:*/"), "ios.backup"
	}
	t.Fatalf("%s: glob %q", m.Name, g)
	return "", ""
}

// hostileRegistry is the registry as internal/cli registers it.
func hostileRegistry(t *testing.T) []artparse.Registered {
	t.Helper()
	var out []artparse.Registered
	for _, p := range parsers.All() {
		hash, ok := parsers.HashOf(p)
		if !ok {
			t.Fatalf("no hash for %T", p)
		}
		r, err := artparse.Register(p, hash)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Meta().Claims) > 0 {
			rh, ok := parsers.RecoveryHashOf(p)
			if !ok {
				t.Fatalf("%s: no recovery hash", r.Meta().Name)
			}
			if r, err = r.WithRecoveryHash(rh); err != nil {
				t.Fatal(err)
			}
		}
		out = append(out, r)
	}
	return out
}

// hostileDirs maps a parser name to its package directory under internal/parsers, with ":<prefix>" of its fixtures when
// the package holds two parsers.
var hostileDirs = map[string]string{
	"android.mmssms": "androidmms", "android.calllog": "androidcalllog", "android.contacts": "androidcontacts",
	"ios.sms": "iossms", "ios.calls": "ioscalls", "ios.addressbook": "iosaddressbook",
	"chromium.history": "chromium", "safari.history": "safari",
	"android.whatsapp.msgstore": "androidwhatsapp", "android.whatsapp.contacts": "androidwacontacts",
	"ios.whatsapp.chats": "ioswhatsapp", "ios.whatsapp.calls": "ioswacalls", "ios.whatsapp.contacts": "ioswacontacts",
	"android.calendar": "androidcalendar", "ios.calendar": "ioscalendar",
	"android.telegram":       "androidtelegram",
	"android.googlemessages": "androidgooglemessages",
	"ios.telegram":           "iostelegram",
	"android.gallery":        "androidgallery",
	"ios.photos":             "iosphotos",
	"android.signal":         "androidsignal",
	"ios.signal":             "iossignal",
	"android.instagram":      "instagram:android-",
	"ios.instagram":          "instagram:ios-",
	"snapchat.messages":      "snapchat:arroyo-",
	"android.snapchat":       "snapchat:main-",
	"ios.snapchat":           "snapchat:profiles",
	"messenger.messages":     "messenger:msys-",
	"android.messenger":      "messenger:threads",
}

// hostileBackupFiles are the parsers whose primary glob no generic device path matches (the iOS WhatsApp databases live in an
// app-group domain of a backup): their fixture goes into a one-file backup as (domain, relative path).
var hostileBackupFiles = map[string][2]string{
	"ios.whatsapp.chats":    {"AppDomainGroup-group.net.whatsapp.WhatsApp.shared", "ChatStorage.sqlite"},
	"ios.whatsapp.calls":    {"AppDomainGroup-group.net.whatsapp.WhatsApp.shared", "CallHistory.sqlite"},
	"ios.whatsapp.contacts": {"AppDomainGroup-group.net.whatsapp.WhatsApp.shared", "ContactsV2.sqlite"},
	"ios.calendar":          {"HomeDomain", "Library/Calendar/Calendar.sqlitedb"},
	"ios.telegram":          {"HomeDomain", "Containers/Shared/AppGroup/00000000-0000-4000-8000-000000000000/telegram-data/account-1000000000/postbox/db/db_sqlite"},
	"ios.photos":            {"CameraRollDomain", "Media/PhotoData/Photos.sqlite"},
	"ios.signal":            {"HomeDomain", "Containers/Shared/AppGroup/00000000-0000-4000-8000-000000000000/grdb/signal.sqlite"},
	"ios.instagram":         {"HomeDomain", "Containers/Data/Application/1A2B0000-0000-4000-8000-000000000001/Library/Application Support/DirectSQLiteDatabase/1001.db"},
	"ios.snapchat":          {"HomeDomain", "Containers/Data/Application/1A2B0000-0000-4000-8000-000000000001/Documents/user_scoped/0a1b2c3d/DocObjects/primary.docobjects"},
}

// hostileLivePaths are device paths for parsers that parse only the app's live database (R7): the generic
// "data/data/pkg" path is a non-live copy to them, so the mutated fixture would never be parsed.
var hostileLivePaths = map[string]string{
	"android.whatsapp.msgstore": "/data/data/com.whatsapp/databases/msgstore.db",
	"android.whatsapp.contacts": "/data/data/com.whatsapp/databases/wa.db",
}

// hostileVolume is what one job wrote and what the log proves about its warnings.
type hostileVolume struct {
	longest    int // the longest line of the whole log
	bytes      int // bytes of the entries from parse.job.start to parse.job.end
	entries    int // those entries
	jobWarn    int // parse.job.end warnings
	jobSupp    int // parse.job.end warnings_suppressed
	tallyWarn  int // analysis.warning entries naming the ingest (not the suppression notes)
	tallySupp  int // what the suppression note says the cap kept out
	noteCounts int // suppression notes (at most one)
}

func hostileCount(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case int:
		return x
	}
	return 0
}

// measureHostileJob reads the case's audit log file and reports what the job between its parse.job.start
// and parse.job.end appended; the line lengths are those of the file itself.
func measureHostileJob(t *testing.T, c *evidence.Case, ingestID string) hostileVolume {
	t.Helper()
	entries, err := c.ReadAudit()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != len(entries) {
		t.Fatalf("%d lines, %d entries", len(lines), len(entries))
	}
	var v hostileVolume
	inJob := false
	for i, e := range entries {
		v.longest = max(v.longest, len(lines[i]))
		switch e.Action {
		case artparse.ActionParseJobStart:
			inJob = true
		case artparse.ActionParseJobEnd:
			end := decodeEntry[artparse.JobEnd](t, e)
			v.jobWarn, v.jobSupp = end.Warnings, end.WarningsSuppressed
			v.entries++
			v.bytes += len(lines[i])
			inJob = false
			continue
		case evidence.ActionAnalysisWarning:
			if e.Details[evidence.WarnKeyIngest] != ingestID {
				break
			}
			switch {
			case e.Details[evidence.WarnKeySuppressionBegan] == true:
			case e.Details[evidence.WarnKeySuppression] == true:
				v.noteCounts++
				v.tallySupp += hostileCount(e.Details[evidence.WarnKeySuppressedWarnings]) + hostileCount(e.Details[evidence.WarnKeySuppressedRejects])
			default:
				v.tallyWarn++
			}
		}
		if inJob {
			v.entries++
			v.bytes += len(lines[i])
		}
	}
	return v
}

func TestHostileAuditVolumeIsBounded(t *testing.T) {
	if testing.Short() {
		t.Skipf("%d jobs over real databases (%d parsers, %d mutations): about 20 s on an idle machine, about 50 s loaded (4h-R12)",
			len(hostileRegistry(t))*len(hostileMutations()), len(hostileRegistry(t)), len(hostileMutations()))
	}
	type maxima struct{ warnings, longest, bytes int }
	maxOf := map[string]*maxima{}
	var order []string
	for _, reg := range hostileRegistry(t) {
		meta := reg.Meta()
		if meta.Name == "media.files" {
			continue // it reads no database: TestHostileBatchVolumeIsBounded
		}
		dir, ok := hostileDirs[meta.Name]
		if !ok {
			t.Fatalf("parser %s has no fixture directory in hostileDirs", meta.Name)
		}
		dir, prefix, _ := strings.Cut(dir, ":")
		fixName, fixture := largestFixture(t, filepath.Join("..", "parsers", dir), prefix)
		backupFile, inBackup := hostileBackupFiles[meta.Name]
		var remote, acqType string
		if !inBackup {
			remote, acqType = hostilePath(t, meta)
		}
		maxOf[meta.Name] = &maxima{}
		order = append(order, meta.Name)
		for _, mut := range hostileMutations() {
			t.Run(meta.Name+"/"+mut.name, func(t *testing.T) {
				data := mut.apply(bytes.Clone(fixture), hostilePageSize(t, fixture))
				if bytes.Equal(data, fixture) {
					t.Fatalf("mutation %s leaves %s unchanged", mut.name, fixName)
				}
				var c *evidence.Case
				if inBackup {
					bc := newBackupCase(t)
					bc.add(bspec{files: []bfile{{domain: backupFile[0], rel: backupFile[1], data: string(data)}}})
					c = bc.c
				} else {
					c = newCase(t)
					acquireStart(t, c, "D1", "A1", acqType)
					putFile(t, c, "D1", "A1", remote, string(data))
				}
				h, err := artparse.New(c, hostileRegistry(t), artparse.Options{Limits: parse.DefaultLimits()})
				if err != nil {
					t.Fatal(err)
				}
				sum, err := h.Run(context.Background(), artparse.RunOptions{Selection: artparse.Selection{Parsers: []artparse.ParserRef{{Name: meta.Name}}}})
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
				if len(sum.Jobs) != 1 || sum.Jobs[0].Parser != meta.Name {
					t.Fatalf("jobs %+v, want exactly one of %s", sum.Jobs, meta.Name)
				}
				j := sum.Jobs[0]
				if j.Panic != nil || j.Abandoned || j.TimedOut || j.Integrity {
					t.Fatalf("outcome %s reason %q: panic %v abandoned %v timed out %v integrity %v", j.Outcome, j.Reason, j.Panic, j.Abandoned, j.TimedOut, j.Integrity)
				}
				if lim := parse.DefaultLimits().MaxRejected; j.Rejected > lim {
					t.Errorf("rejected %d over MaxRejected %d", j.Rejected, lim)
				}
				v := measureHostileJob(t, c, j.IngestID)
				if v.tallyWarn != v.jobWarn {
					t.Errorf("the log holds %d analysis.warning entries for the ingest, parse.job.end says %d", v.tallyWarn, v.jobWarn)
				}
				if v.tallySupp != v.jobSupp || j.WarningsSuppressed != v.jobSupp {
					t.Errorf("the log proves %d suppressed entries, parse.job.end says %d, the summary %d", v.tallySupp, v.jobSupp, j.WarningsSuppressed)
				}
				total := v.tallyWarn + v.tallySupp
				if total >= records.MaxWarningsPerIngest {
					t.Errorf("%d warnings (%d written, %d suppressed) reach the per-ingest cap %d: one mutation must not (4h-R12: STOP, NEEDS_CONTEXT)", total, v.tallyWarn, v.tallySupp, records.MaxWarningsPerIngest)
				}
				if v.longest > hostileLineBound {
					t.Errorf("longest audit line %d bytes, bound %d", v.longest, hostileLineBound)
				}
				m := maxOf[meta.Name]
				m.warnings, m.longest, m.bytes = max(m.warnings, total), max(m.longest, v.longest), max(m.bytes, v.bytes)
				t.Logf("%s: outcome %s, warnings %d (suppressed %d), rejected %d, longest line %d, bytes %d in %d entries", mut.name, j.Outcome, total, v.tallySupp, j.Rejected, v.longest, v.bytes, v.entries)
			})
		}
	}
	for _, name := range order {
		m := maxOf[name]
		t.Logf("%-18s max warnings/job %d, longest line %d, max bytes/job %d", name, m.warnings, m.longest, m.bytes)
	}
}

// The parser of photo files reads no database, and many files in one job: a whole batch of cut photos gives one warning for
// each, and no audit line over the bound. The entries that list what the job reads grow with the files, by a fixed part of each.
func TestHostileBatchVolumeIsBounded(t *testing.T) {
	c := newCase(t)
	acquireStart(t, c, "D1", "A1", "logical")
	for i := range parse.MaxBatch {
		putFile(t, c, "D1", "A1", fmt.Sprintf("/data/media/0/Android/media/com.example.messenger/Messenger/Media/Messenger Images/IMG-20260101-%04d.jpg", i), "\xff\xd8\xff\xe1\xff\xffExif\x00\x00II*\x00")
	}
	h, err := artparse.New(c, hostileRegistry(t), artparse.Options{Limits: parse.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := h.Run(context.Background(), artparse.RunOptions{Selection: artparse.Selection{Parsers: []artparse.ParserRef{{Name: "media.files"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Jobs) != 1 || sum.Jobs[0].Outcome != artparse.OutcomeComplete || sum.Jobs[0].Files != parse.MaxBatch {
		t.Fatalf("jobs %+v, want one complete job of %d files", sum.Jobs, parse.MaxBatch)
	}
	v := measureHostileJob(t, c, sum.Jobs[0].IngestID)
	if v.tallyWarn != parse.MaxBatch || v.jobWarn != v.tallyWarn || v.tallySupp != 0 {
		t.Errorf("%d warnings in the log, %d in parse.job.end, %d suppressed; want %d for %d damaged files", v.tallyWarn, v.jobWarn, v.tallySupp, parse.MaxBatch, parse.MaxBatch)
	}
	raw, err := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := c.ReadAudit()
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		bound := hostileLineBound
		if a := entries[i].Action; a == artparse.ActionParseJobStart {
			bound = parse.MaxBatch * 512
		}
		if len(line) > bound {
			t.Errorf("audit line %d (%s) has %d bytes, bound %d", i, entries[i].Action, len(line), bound)
		}
	}
}

// TestHostileWarnFloodHitsTheHostCapAndIsCounted is the host-level proof of the warning cap: a parser that
// warns 10,500 times (some locators and reasons oversized) is run through the real host and records writer.
// The log holds exactly records.MaxWarningsPerIngest warning entries and one suppression note that counts
// the 500 beyond them; parse.job.end states both numbers; no line passes the 16 KiB bound and the job's
// bytes stay under the bound derived from the cleaned field sizes (path 4096, reason 1024, 512 of framing).
func TestHostileWarnFloodHitsTheHostCapAndIsCounted(t *testing.T) {
	if testing.Short() {
		t.Skip("10,500 fsynced audit appends: about 2 minutes (4h-R12)")
	}
	const total = records.MaxWarningsPerIngest + 500
	f := newRx(t, "hv")
	p := &rxParser{name: "hv", after: func(ctx context.Context, _ *parse.Input, out parse.Emitter) error {
		for i := 0; i < total; i++ {
			loc, why := "row "+strconv.Itoa(i), "bad cell"
			if i%100 == 0 {
				loc, why = strings.Repeat("L", 50_000), strings.Repeat("R", 50_000)
			}
			if err := out.Warn(ctx, loc, why); err != nil {
				return err
			}
		}
		return nil
	}}
	sum := f.run(f.host(nil, p), artparse.Selection{})
	if len(sum.Jobs) != 1 {
		t.Fatalf("jobs %+v", sum.Jobs)
	}
	j := sum.Jobs[0]
	v := measureHostileJob(t, f.c, j.IngestID)
	if v.tallyWarn != records.MaxWarningsPerIngest || v.noteCounts != 1 || v.tallySupp != total-records.MaxWarningsPerIngest {
		t.Errorf("log: %d warning entries, %d notes, %d suppressed; want %d, 1, %d (outcome %s %q)", v.tallyWarn, v.noteCounts, v.tallySupp, records.MaxWarningsPerIngest, total-records.MaxWarningsPerIngest, j.Outcome, j.Reason)
	}
	if v.jobWarn != v.tallyWarn || v.jobSupp != v.tallySupp || j.Warnings != v.jobWarn || j.WarningsSuppressed != v.jobSupp {
		t.Errorf("parse.job.end warnings %d suppressed %d, summary %d/%d, log %d/%d", v.jobWarn, v.jobSupp, j.Warnings, j.WarningsSuppressed, v.tallyWarn, v.tallySupp)
	}
	if v.longest > hostileLineBound {
		t.Errorf("longest audit line %d bytes, bound %d", v.longest, hostileLineBound)
	}
	if bound := (records.MaxWarningsPerIngest + 20) * (4096 + 1024 + 512); v.bytes > bound {
		t.Errorf("job appended %d bytes, derived bound %d", v.bytes, bound)
	}
	t.Logf("%d warnings written, %d counted, longest line %d, job bytes %d", v.tallyWarn, v.tallySupp, v.longest, v.bytes)
}
