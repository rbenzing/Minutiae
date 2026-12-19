package iostelegram

import (
	"crypto/sha256"
	"encoding/binary"
	"runtime"
	"runtime/metrics"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
)

// The live-heap checks of the three structures the 1,000,000-message scale run keeps for the whole live pass (plan
// 4I6c Task 12, design 6.8, ruling Q15): each is filled through the production path, and the live heap it holds
// (runtime/metrics /gc/heap/live:bytes after runtime.GC(), before and after) must stay within chargeLiveFactor times
// what it charged the budget, the TestPostboxBudgetCoversLiveHeap form of decode/postbox.

// chargeLiveFactor is the documented gap between a charge and the live heap it stands for (decode/postbox's
// liveFactor, docs/limitations/parsers.md).
const chargeLiveFactor = 1.25

// chargeCtx answers the lookups of the charge checks: a t6 Match by its 12-byte key gives a Direct M19 file of that
// MediaId (MR1 of tgios-main: application/zip, 4,096 bytes, archive.zip) or, with refs, a Reference to message id of
// one user dialog; a t7 Match by its 20-byte key gives that message, which embeds the file whose MediaId the
// Reference names. Every value is built anew per lookup, as a database row is.
type chargeCtx struct {
	in   *parse.Input
	refs bool
}

const chargePeer = int64(1000002) // user 1000002, namespace 0: its address needs no t2 join

func (c *chargeCtx) Input() *parse.Input { return c.in }
func (*chargeCtx) Note(string, string)   {}
func (*chargeCtx) Column(_, col string) int {
	switch col {
	case "key":
		return 0
	case "value":
		return 1
	}
	return -1
}

func (*chargeCtx) Get(string, int64) (parse.Row, bool, error) { return nil, false, nil }

func (c *chargeCtx) Match(table, _ string, k parse.JoinKey) ([]parse.Row, error) {
	key := []byte(k.S)
	if table == tableMedia {
		id := int64(binary.BigEndian.Uint64(key[4:])) //nolint:gosec // G115: the test's own ids
		if c.refs {                                   // a Reference: peer int64, namespace, id, timestamp int32, little-endian
			v := binary.LittleEndian.AppendUint64([]byte{1}, uint64(chargePeer))
			v = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(v, 0), uint32(id)) //nolint:gosec // G115: the test's own ids
			return []parse.Row{fuzzRow{key: key, value: binary.LittleEndian.AppendUint32(v, 1_700_000_000)}}, nil
		}
		f := chargeFile(id)
		v := append(binary.LittleEndian.AppendUint32([]byte{0}, uint32(len(f))), f...) //nolint:gosec // G115: a short value
		return []parse.Row{fuzzRow{key: key, value: binary.LittleEndian.AppendUint32(v, 2)}}, nil
	}
	id := int64(binary.BigEndian.Uint32(key[16:]))
	return []parse.Row{fuzzRow{key: key, value: chargeEntry(chargeFile(id))}}, nil
}

// chargeField is one Postbox field: key length, key, type, value.
func chargeField(key string, ty postbox.Type, v []byte) []byte {
	return append(append([]byte{byte(len(key))}, key...), append([]byte{byte(ty)}, v...)...)
}

// chargeObj is an object of class: its hash, its body length, its body.
func chargeObj(class string, body []byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, postbox.TypeHash(class))
	return append(binary.LittleEndian.AppendUint32(out, uint32(len(body))), body...) //nolint:gosec // G115: a short body
}

func chargeLen(b []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(b))), b...) //nolint:gosec // G115: a short value
}

// chargeFile is M19's medium as a root: a TelegramMediaFile of MediaId (0, id), application/zip, 4,096 bytes, one
// file-name attribute archive.zip.
func chargeFile(id int64) []byte {
	mid := binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint32(nil, 0), uint64(id)) //nolint:gosec // G115: the test's own ids
	attr := chargeObj(classFileAttr, append(chargeField("t", postbox.TInt32, make([]byte, 4)), chargeField("fn", postbox.TString, chargeLen([]byte("archive.zip")))...))
	body := chargeField("i", postbox.TBytes, chargeLen(mid))
	body = append(body, chargeField("mt", postbox.TString, chargeLen([]byte("application/zip")))...)
	body = append(body, chargeField("s64", postbox.TInt64, binary.LittleEndian.AppendUint64(nil, 4096))...)
	body = append(body, chargeField("at", postbox.TObjectArray, append(binary.LittleEndian.AppendUint32(nil, 1), attr...))...)
	return append([]byte{1, '_', byte(postbox.TObject)}, chargeObj(classFile, body)...)
}

// chargeEntry is a t7 entry (design 4.7 of plan 4I6) of one embedded medium: type 0, stable id and version, no data
// flags, flags, tags, no forward, no author, a short text, no attributes, the medium, no refs.
func chargeEntry(medium []byte) []byte {
	b := []byte{0}
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = append(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 4)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = append(b, 0, 0)
	b = append(b, chargeLen([]byte("embedding message"))...)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = append(b, chargeLen(medium)...)
	return binary.LittleEndian.AppendUint32(b, 0)
}

// liveHeap is the live heap after a full collection (runtime/metrics /gc/heap/live:bytes).
func liveHeap() int64 {
	runtime.GC()
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64()) //nolint:gosec // G115: a heap size
}

// chargeEnv is a live env over chargeCtx with the scale run's media cap and an unlimited budget for the decodes.
func chargeEnv(refs bool) (*env, *chargeCtx, detailCtx) {
	m := &chargeCtx{in: &parse.Input{Budget: parse.NewBudget(1 << 40).View()}, refs: refs}
	e := newEnv("", openBudget{}, defaultMediaCap)
	dc := detailCtx{tab: newTypeTable(), s: newSiteTable(), raw: map[string]any{}, label: "media", b: budgetOf(m)}
	dc.j = joins{m: m, tab: dc.tab, e: e}
	return e, m, dc
}

// checkCharge fails when live exceeds chargeLiveFactor times charged.
func checkCharge(t *testing.T, what string, entries int, live, charged int64) {
	t.Helper()
	t.Logf("%s: %d entries, live %d bytes (%d per entry), charged %d (%d per entry), live/charge %.2f", what, entries, live,
		live/int64(entries), charged, charged/int64(entries), float64(live)/float64(charged))
	if float64(live) > chargeLiveFactor*float64(charged) {
		t.Errorf("%s: live heap %d bytes > %.2f x charge %d (%.2fx): the charge undercounts what the cache holds", what, live,
			chargeLiveFactor, charged, float64(live)/float64(charged))
	}
}

// TestTelegramIOSMediaCacheChargeCoversLiveHeap (plan 4I6c Task 12, design 6.8, ruling Q15): the media cache filled
// to its cap (100,000 entries) through resolveRef with Direct t6 rows of M19's file (each resolved-direct, its file
// detail and attachment kept) holds at most chargeLiveFactor times what it charged the budget. (PASSES ON ARRIVAL at
// 0.52: mutated by dropping detailCost from resolveRef's charge, it fails at 1.90; halving the whole charge still passes.)
func TestTelegramIOSMediaCacheChargeCoversLiveHeap(t *testing.T) {
	e, m, dc := chargeEnv(false)
	defer e.release()
	before := liveHeap()
	for i := range defaultMediaCap {
		ref := postbox.MediaRef{ID: int64(i) + 1}
		o, err := resolveRef(m, e, ref, postbox.MessageKey{}, false, dc)
		if err != nil || o.state != refResolvedDirect || o.att == nil {
			t.Fatalf("ref %d: %s, attachment %v, error %v; want resolved-direct with an attachment", i, o.state, o.att, err)
		}
	}
	live := liveHeap() - before
	if len(e.media.m) != defaultMediaCap || len(e.embeds.m) != 0 {
		t.Fatalf("%d media entries, %d embeddings; want %d and none", len(e.media.m), len(e.embeds.m), defaultMediaCap)
	}
	checkCharge(t, "media cache", defaultMediaCap, live, e.media.charged)
	runtime.KeepAlive(e)
}

// TestTelegramIOSEmbedCacheChargeCoversLiveHeap (plan 4I6c Task 12, design 6.8, ruling Q15): the embedding cache
// filled to its cap (100,000 entries) through resolveRef with Reference t6 rows, each to its own embedding message
// that embeds M19's file (each resolved-embedded), holds at most chargeLiveFactor times what it charged. The media
// cache the References fill on the way is dropped before the measure, so only the embeddings are counted. (PASSES ON
// ARRIVAL at 0.58: mutated by dropping detailCost from lookupEmbedding's charge, it fails at 1.31; halving the whole
// charge still passes.)
func TestTelegramIOSEmbedCacheChargeCoversLiveHeap(t *testing.T) {
	e, m, dc := chargeEnv(true)
	defer e.release()
	before := liveHeap()
	for i := range defaultMediaCap {
		ref := postbox.MediaRef{ID: int64(i) + 1}
		o, err := resolveRef(m, e, ref, postbox.MessageKey{}, false, dc)
		if err != nil || o.state != refResolvedEmbedded || o.att == nil {
			t.Fatalf("ref %d: %s, attachment %v, error %v; want resolved-embedded with an attachment", i, o.state, o.att, err)
		}
	}
	if len(e.embeds.m) != defaultMediaCap {
		t.Fatalf("%d embeddings, want %d", len(e.embeds.m), defaultMediaCap)
	}
	e.media.release()
	live := liveHeap() - before
	checkCharge(t, "embedding cache", defaultMediaCap, live, e.embeds.charged)
	runtime.KeepAlive(e)
}

// TestTelegramIOSRefSetChargeCoversLiveHeap (plan 4I6c Task 12, design 6.8, ruling Q15): the set of named t6 keys
// (behind t6_unreferenced, B2) of 1,000,000 distinct 12-byte keys, added as resolveRefs adds them, holds at most
// chargeLiveFactor times what it charged. (PASSES ON ARRIVAL at 1.12: mutated by halving refKeyCost, it fails at 2.24.)
// The margin is thin: the measured live heap over the charge is 1.12 against the bound of 1.25 (chargeLiveFactor), so
// a change of the key size or of the map's layout can break it without any bug in the charge.
func TestTelegramIOSRefSetChargeCoversLiveHeap(t *testing.T) {
	const n = 1_000_000
	s := newRefSet(openBudget{})
	defer s.release()
	before := liveHeap()
	for i := range n {
		s.add(string(postbox.MediaKey(postbox.MediaRef{ID: int64(i) + 1})))
	}
	live := liveHeap() - before
	if len(s.m) != n || s.undecided {
		t.Fatalf("%d keys (undecided %v), want %d", len(s.m), s.undecided, n)
	}
	checkCharge(t, "named-key set", n, live, s.charged)
	runtime.KeepAlive(s)
}

// TestTelegramIOSLiveTextsCharge (plan 4I6d Task 11 review): the digests of the live texts stay within chargeLiveFactor of
// their charge at every size, one digest charges once, a refused budget keeps nothing it did not charge, and Release frees
// it all.
func TestTelegramIOSLiveTextsCharge(t *testing.T) {
	heap := func() int64 {
		runtime.GC()
		s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
		metrics.Read(s)
		return int64(s[0].Value.Uint64()) //nolint:gosec // G115: a heap size
	}
	for _, n := range []int{100_000, 115_000, 150_000, 200_000} {
		b := parse.NewBudget(1 << 30).View()
		before := heap()
		s := &textSet{b: b}
		for i := range n {
			for range 2 {
				if err := s.add(sha256.Sum256(binary.AppendUvarint(nil, uint64(i)))); err != nil { //nolint:gosec // G115: a loop index
					t.Fatal(err)
				}
			}
		}
		live := heap() - before
		if got := b.Used(); got != int64(n)*textCost || s.charged != got {
			t.Errorf("%d digests charge %d, the set holds %d; want %d", n, got, s.charged, int64(n)*textCost)
		}
		if float64(live) > chargeLiveFactor*float64(s.charged) {
			t.Errorf("%d digests: live heap %d bytes > %.2f x charge %d", n, live, chargeLiveFactor, s.charged)
		}
		t.Logf("%d digests: live %d bytes, charged %d", n, live, s.charged)
		s.Release()
		if b.Used() != 0 || len(s.seen) != 0 {
			t.Errorf("after Release the budget holds %d bytes, the set %d digests", b.Used(), len(s.seen))
		}
	}
	s := &textSet{b: parse.NewBudget(textCost).View()}
	if err := s.add([32]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := s.add([32]byte{2}); !budgetRefused(err) || len(s.seen) != 1 || s.charged != textCost {
		t.Errorf("past the budget: %v, %d digests, %d charged; want a refusal and the first digest", err, len(s.seen), s.charged)
	}
}
