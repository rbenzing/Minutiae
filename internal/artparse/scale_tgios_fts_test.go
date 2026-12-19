//go:build scale

package artparse_test

// The text-index phases of the iOS Telegram scale test (plan 4I6d Task 13, design 6.10): tgios-fts-gen writes a Postbox
// store whose ft41 indexes 100,000 secret-chat messages, as the app writes it (one transaction per change, 10% of the
// messages removed and 5% edited), and tgios-fts-recover runs the typed recovery of ios.telegram over it with MemBudget
// 1 GiB, the residue run measured apart.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/resrun"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
	"github.com/rbenzing/minutiae/internal/records"
)

const (
	tgiosIndexed = 100_000                                                                                    // indexed messages of tgios-fts-gen
	tgiosFTSDDL  = "CREATE VIRTUAL TABLE IF NOT EXISTS ft41 USING fts5(collectionId, itemId, contents, tags)" // facts.tsv ddl.fts
	tgiosSecret  = 4_000_002                                                                                  // the first secret chat's id (namespace 3)
	tgiosChats   = 100                                                                                        // secret chats, the messages in turn
	tgiosLag     = 500                                                                                        // a message is removed or edited this many messages after it was written
)

// tgiosText is message i of the indexed store: its place and its words. Of the messages, i%10 == 0 is removed and
// i%20 == 5 edited.
func tgiosText(pool []byte, i int) (tgiosMsg, string) {
	m := tgiosMsg{peer: tgiosPeer(3, int64(tgiosSecret+i%tgiosChats)), id: int32(i/tgiosChats + 1), ts: int32(tgiosBase + i), incoming: i%4 != 0}
	off := (i * 97) % (len(pool) - 100)
	return m, strings.Join(strings.Fields(fmt.Sprintf("m%d %s", i, pool[off:off+20+i%60])), " ")
}

func tgiosItem(m tgiosMsg) string { return fmt.Sprintf("p%da0b%d", uint64(m.peer), m.id) }

// genTelegramIOSText writes the indexed store through the engine: every message is one transaction (its t7, t4 and ft41
// rows), and tgiosLag messages later its removal (t4, then ft41, then t7, each under the app's secure_delete setting) or
// its edit (the ft41 row removed and added again, the t7 value set in place) is another. The ft41 row to remove is named
// by the rowid the engine gave it: the app names it by itemId, a scan of the whole table that writes the same index
// entries. The journal and the syncs are off, for the build only.
func genTelegramIOSText(path string, messages int) (g tgiosGen, err error) {
	db, err := openGen(path)
	if err != nil {
		return g, err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			var st os.FileInfo
			if st, err = os.Stat(path); err == nil {
				g.Bytes = st.Size()
			}
		}
	}()
	rowids, pool, secure := make([]int64, messages), bodyPool(), false
	var failed error
	exec := func(q string, args ...any) int64 {
		if failed != nil {
			return 0
		}
		r, err := db.Exec(q, args...)
		if err != nil {
			failed = fmt.Errorf("%s: %w", q, err)
			return 0
		}
		id, _ := r.LastInsertId()
		return id
	}
	remove := func(on bool, q string, key any) { // the pragma is set only when it differs (facts.tsv secure.pragma)
		if on != secure {
			secure = on
			exec(fmt.Sprintf("PRAGMA secure_delete=%t", on))
		}
		exec(q, key)
	}
	for _, s := range []string{
		fmt.Sprintf(tgiosDDLInt64, 0), fmt.Sprintf(tgiosDDLInt64, 2), fmt.Sprintf(tgiosDDLCompact, 4),
		fmt.Sprintf(tgiosDDLBinary, 7), fmt.Sprintf(tgiosDDLCompact, 16), tgiosFTSDDL,
	} {
		exec(s)
	}
	exec("INSERT INTO t0 (key, value) VALUES (1, ?)", binary.LittleEndian.AppendUint32(nil, 25))
	index := func(i int, m tgiosMsg, text string) {
		rowids[i] = exec("INSERT INTO ft41 (collectionId, itemId, contents, tags) VALUES (?, ?, ?, 't1')", fmt.Sprintf("p%d", uint64(m.peer)), tgiosItem(m), text)
	}
	removed, edited := 0, 0
	for i := range messages + tgiosLag {
		if i < messages {
			m, text := tgiosText(pool, i)
			k := tgiosKey(m)
			exec("BEGIN")
			exec("INSERT INTO t7 (key, value) VALUES (?, ?)", k, tgiosEntry(i*10+9, m, 0, []byte(text))) // i%10 == 9: no media
			exec("INSERT INTO t4 (key, value) VALUES (?, ?)", tgiosIndexKey(m), binary.LittleEndian.AppendUint32([]byte{0}, uint32(m.ts)))
			index(i, m, text)
			exec("COMMIT")
		}
		j := i - tgiosLag
		if j < 0 || j%10 != 0 && j%20 != 5 {
			continue
		}
		m, text := tgiosText(pool, j)
		exec("BEGIN")
		if j%10 == 0 {
			removed++
			remove(false, "DELETE FROM t4 WHERE key=?", tgiosIndexKey(m))
			remove(true, "DELETE FROM ft41 WHERE rowid=?", rowids[j])
			remove(true, "DELETE FROM t7 WHERE key=?", tgiosKey(m))
		} else {
			edited++
			remove(true, "DELETE FROM ft41 WHERE rowid=?", rowids[j])
			index(j, m, text+" edited")
			exec("UPDATE t7 SET value=? WHERE key=?", tgiosEntry(j*10+9, m, 0, []byte(text+" edited")), tgiosKey(m))
		}
		exec("COMMIT")
		if failed != nil {
			break
		}
	}
	g.Rows = map[string]int64{"messages": int64(messages), "t7": int64(messages - removed), "removed": int64(removed), "edited": int64(edited)}
	return g, failed
}

// tgiosIndexKey is the 16-byte t4 key of m: peer int64, namespace, id int32, big-endian.
func tgiosIndexKey(m tgiosMsg) []byte {
	return binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint64(nil, uint64(m.peer)), 0), uint32(m.id))
}

// runGenTelegramIOSText is the tgios-fts-gen phase, on a store of messages indexed messages.
func runGenTelegramIOSText(t *testing.T, e scaleEnv, messages int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(e.dir, "input"), 0o750); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	g, err := genTelegramIOSText(genPath(e, "tgios-fts.db"), messages)
	if err != nil {
		t.Fatalf("gen tgios-fts.db: %v", err)
	}
	b, _ := json.MarshalIndent(g, "", "  ")
	if err := os.WriteFile(genPath(e, "tgios-fts-gen.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	writeResult(t, e, phaseResult{Phase: "tgios-fts-gen", Outcome: "generated", InputBytes: g.Bytes, Rows: g.Rows["t7"], TableRows: g.Rows, WallSeconds: time.Since(start).Seconds()})
}

// tgiosTextWriter counts the text-index records of the run and checks each against the store's own rule: the message of
// its itemId was removed or edited and gives one record at most, its item and message states follow from which, and the
// words of a version that shows no gap are the first words of the text that was written.
type tgiosTextWriter struct {
	countWriter
	texts             map[string]string // itemId -> the first text of a removed or edited message
	edited            map[string]bool
	seen              map[string]bool // itemIds that gave a record
	residue, whole    int64
	undecided, budget int64
	bad               []string
	warned            []string // the job's warnings, logged
}

func (w *tgiosTextWriter) Warn(ctx context.Context, locator, reason string) error {
	w.warned = append(w.warned, locator+": "+reason)
	return w.countWriter.Warn(ctx, locator, reason)
}

func (w *tgiosTextWriter) Add(ctx context.Context, r records.Record) error {
	raw, _ := r.Payload["raw"].(map[string]any)
	for k, v := range raw {
		if s, _ := v.(string); strings.HasSuffix(k, "state") {
			if s == "undecided" {
				w.undecided++
			}
			if s == "budget" {
				w.budget++
			}
		}
	}
	if raw["body_form"] == "fts5-index-tokens" {
		w.residue++
		peer, _ := tgiosInt(raw["peer_packed"])
		id, _ := tgiosInt(raw["id"])
		item := tgiosItem(tgiosMsg{peer: peer, id: int32(id)})
		text, ok := w.texts[item]
		state := "absent"
		if w.edited[item] {
			state = "present"
		}
		whole := raw["token_coverage"] == "no-gap-seen"
		if whole {
			w.whole++
		}
		again := w.seen[item]
		w.seen[item] = true
		if !ok || again || raw["live_item_state"] != state || raw["live_message_state"] != state || whole && !strings.HasPrefix(text+" ", r.Body+" ") {
			if len(w.bad) < 5 {
				w.bad = append(w.bad, fmt.Sprintf("%s: live_item_state %v, live_message_state %v, seen before %t, Body %q; written %q", item, raw["live_item_state"], raw["live_message_state"], again, r.Body, text))
			}
		}
	}
	return w.countWriter.Add(ctx, r)
}

// residuePeaks are what the residue run held at most, sampled: the budget's charge and the live heap, which is what the last
// finished collection kept, so a peak between two collections is not seen; before is the live
// heap after a forced collection when the run began (the input held in memory, which MemInputMax bounds and the budget does
// not charge, and the test's own texts).
type residuePeaks struct{ used, live, before int64 }

// sampleResidue samples b and the live heap every 5 ms until the returned stop is called.
func sampleResidue(b *parse.BudgetView) (stop func() residuePeaks) {
	var p residuePeaks
	var wg sync.WaitGroup
	done := make(chan struct{})
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	sample := func() {
		metrics.Read(s)
		p.used, p.live = max(p.used, b.Used()), max(p.live, int64(s[0].Value.Uint64())) //nolint:gosec // G115: a heap size
	}
	runtime.GC()
	sample()
	p.before = p.live
	wg.Go(func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			sample()
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	})
	return func() residuePeaks { close(done); wg.Wait(); return p }
}

// telegramIOSTextRecoverRun is the body of tgios-fts-recover on whatever store tgios-fts-gen.json describes
// (TestScaleParseSmoke runs it on a small one). It fails unless the job is complete, the index was read whole with no
// warning about it, residue records were given and each agrees with the store's own rule (tgiosTextWriter), and no state
// is undecided or budget. The peak live heap against the peak charge is logged and never asserted (design 6.10).
func telegramIOSTextRecoverRun(t *testing.T, e scaleEnv) {
	t.Helper()
	b, err := os.ReadFile(genPath(e, "tgios-fts-gen.json")) //nolint:gosec // the operator's work directory
	if err != nil {
		t.Fatalf("run the tgios-fts-gen phase first: %v", err)
	}
	var g tgiosGen
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	w := &tgiosTextWriter{texts: map[string]string{}, edited: map[string]bool{}, seen: map[string]bool{}}
	pool := bodyPool()
	for i := range int(g.Rows["messages"]) {
		if i%10 == 0 || i%20 == 5 {
			m, text := tgiosText(pool, i)
			w.texts[tgiosItem(m)], w.edited[tgiosItem(m)] = text, i%10 != 0
		}
	}
	c := newScaleCase(t, filepath.Join(e.dir, "cases"), "TGIOSFTS")
	captureExtract(t, c, tgiosRemotePath, genPath(e, "tgios-fts.db"))
	reg, err := artparse.Register(iostelegram.Parser{}, parsertest.FakeHash(iostelegram.Name))
	if err != nil {
		t.Fatal(err)
	}
	if reg, err = reg.WithRecoveryHash(parsertest.FakeHash(iostelegram.Name + ".recover")); err != nil {
		t.Fatal(err)
	}
	lim := parse.DefaultLimits()
	lim.MemBudget = tgiosBudget
	opt := artparse.Options{Limits: lim}
	artparse.WithNewWriter(&opt, func(*evidence.Case, records.Parser, records.WriterOptions) (artparse.IngestWriter, error) {
		return w, nil
	})
	var residueWall time.Duration
	var peaks residuePeaks
	var heldBefore int64
	artparse.WithResidueRunner(&opt, func(ctx context.Context, in *parse.Input, out parse.RecoveryEmitter, rs []parse.ResidueMapping) (resrun.Report, error) {
		heldBefore = in.Budget.Used()
		stop, start := sampleResidue(in.Budget), time.Now()
		rep, err := resrun.Run(ctx, in, out, rs)
		residueWall, peaks = time.Since(start), stop()
		return rep, err
	})
	h, err := artparse.New(c, []artparse.Registered{reg}, opt)
	if err != nil {
		t.Fatal(err)
	}
	debug.FreeOSMemory() // hand back the garbage of the setup before the measured run
	prev := debug.SetMemoryLimit(min(debug.SetMemoryLimit(-1), 2*lim.MemBudget))
	defer debug.SetMemoryLimit(prev)
	start := time.Now()
	sum, err := h.RecoverTyped(context.Background(), artparse.RecoverOptions{})
	wall := time.Since(start)
	if err != nil {
		t.Fatalf("RecoverTyped: %v", err)
	}
	rss, ok := peakRSS()
	res := phaseResult{Phase: "tgios-fts-recover", MemBudget: tgiosBudget, InputBytes: g.Bytes, Rows: g.Rows["t7"], PeakRSSLimit: tgiosSizeCap - g.Bytes, TableRows: g.Rows}
	fillResult(&res, sum, wall, rss, ok)
	res.Streamed = streamedOf(t, c)
	writeResult(t, e, res)
	if len(sum.Jobs) != 1 {
		t.Fatalf("%d jobs, want 1", len(sum.Jobs))
	}
	job := sum.Jobs[0]
	t.Logf("tgios-fts-recover: residue run %s of %s; peak charge %d bytes (%d held before it), peak live heap %d bytes, %d of them before it (the rest %.2f x the charge); %d residue records, %d of them with no gap seen; %d unmapped rows and versions; warnings %q; notes %v",
		residueWall.Round(time.Millisecond), wall.Round(time.Millisecond), peaks.used, heldBefore, peaks.live, peaks.before, float64(peaks.live-peaks.before)/float64(max(peaks.used, 1)),
		w.residue, w.whole, job.Unmapped, w.warned, job.Notes)
	if res.Outcome != artparse.OutcomeComplete {
		t.Errorf("outcome %s (%s), want complete", res.Outcome, res.Reason)
	}
	if got := job.Notes["ft41_residue_state"]; got != "read" {
		t.Errorf("ft41_residue_state %q, want read", got)
	}
	if w.residue == 0 || w.residue > int64(len(w.texts)) {
		t.Errorf("%d residue records, want some and at most one for each of the %d removed or edited messages", w.residue, len(w.texts))
	}
	if len(w.bad) != 0 {
		t.Errorf("residue records that differ from what was written: %q", w.bad)
	}
	if w.undecided != 0 || w.budget != 0 {
		t.Errorf("%d states undecided, %d budget, want none", w.undecided, w.budget)
	}
	checkRSS(t, res)
}
