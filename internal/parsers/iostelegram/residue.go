package iostelegram

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// Residue of the text index (plan 4I6d, design 6.4): the superseded versions the live segments of ft41 still hold. A
// removal or an edit writes newer entries and leaves the older ones in place until a merge drops them, so the tokens of a
// removed text, or of an earlier one, are read from live ft41_data rows. A version is one message record of tokens, not
// of text, with no time, direction or participant, and it claims no deletion: the host stamps what it is.

// residueMethod is resrun.MethodFTS5SegmentResidue, restated so that the live hash does not cover the runner (preflight
// F4; TestTelegramIOSResidueMethodIsTheRunners).
const residueMethod = "fts5-segment-residue"

// The columns of ft41 (facts.tsv ddl.fts.stored).
const (
	ftsCollection = iota
	ftsItem
	ftsContents
	ftsTags
	ftsColumns
)

// The per-version reasons of a residue version that is no record (plan 4I6d "State vocabularies").
const (
	reasonResidueNoItem = "text-index residue: no item identifier in column 1"
	reasonResidueItems  = "text-index residue: the item identifier in column 1 is not unique"
	reasonResidueForm   = "text-index residue: the item identifier in column 1 is not the pinned form"
	reasonResidueEqual  = "text-index residue equal to the live item's indexed text (a tag or re-index change)"
)

// The words of a residue record.
const (
	traceTextIndex     = "text-index"
	bodyTokens         = "fts5-index-tokens" //nolint:gosec // G101: the name of a body form, no credential
	coverageGaps       = "gaps"
	coverageNoGap      = "no-gap-seen"
	collectionMatch    = "match"
	collectionMismatch = "mismatch"
	collectionAbsent   = "absent"
	tagsUnexpected     = "unexpected-term"
	peerNotSeeded      = "not-in-pinned-seed"
	supersedesEarlier  = "earlier-version"
	supersedesUnknown  = "undecided"
	basisItemLive      = "item-live-in-index"
	basisUnindexed     = "live-message-unindexed"
)

// gapMark stands for one run of positions the version holds no word of.
const gapMark = "\u2026"

// Residues are the residue readers of the typed pass: one, of the text index, with its own store check.
func (Parser) Residues() []parse.ResidueMapping {
	return []parse.ResidueMapping{{Name: tableText, Method: residueMethod, Run: residueRun}}
}

func residueRun(ctx context.Context, m parse.MapContext, out parse.ResidueSink) error {
	return resolveResidue(ctx, m, out, fts5.Opts{})
}

// resolveResidue reads the superseded versions of ft41 under o's limits (design 6.4.2): the store check, the residue view
// (residueview.go), the engine's newest-wins rule over every segment, the live entries of the items the versions name,
// then one finding per version in the resolver's order, placed at the version's first entry (ruling T9a). A failure of the
// store or of the index is one warning and the note ft41_residue_state, with no finding (BC5, preflight F8); the limits
// of the decoder are limit-reached, every other failure undecided (preflight F5). A refused budget and a cancelled
// context are returned, fatal to the run.
func resolveResidue(ctx context.Context, m parse.MapContext, out parse.ResidueSink, o fts5.Opts) error {
	sc := newStoreCheck(nil)
	if err := sc.check(m); err != nil {
		var re *rowrun.RowError
		if !errors.As(err, &re) {
			return err
		}
		return undecidedAt(tableMessages, re.Reason).report(ctx, m, out)
	}
	in := m.Input()
	v, stop, err := openResidueView(ctx, in)
	switch {
	case err != nil:
		return err
	case stop != nil:
		return stop.report(ctx, m, out)
	}
	defer v.Release()
	o.Columns, o.Budget = ftsColumns, in.Budget
	pages := dataPages{m: m, col: m.Column(tableTextData, ftsBlock)}
	res, err := fts5.Resolve(ctx, v.st, pages, o)
	if err != nil {
		return segmentsFailed(ctx, m, out, err)
	}
	defer res.Release(in.Budget)
	texts, err := liveTextsOf(ctx, v.st, pages, o, res)
	if err != nil {
		return segmentsFailed(ctx, m, out, err)
	}
	defer texts.Release()
	v.notes(m, res)
	for _, ver := range res.Residue {
		f, err := v.finding(ctx, m, sc, ver, res, texts)
		if err != nil {
			return err
		}
		if err := out.Version(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// segmentsFailed states why the segments gave nothing, at the row of ft41_data it is about where there is one. A failure
// that is no fact about the stored data (a payload over the reader's cap is one; a recovered panic is none) is returned,
// fatal to the run.
func segmentsFailed(ctx context.Context, m parse.MapContext, out parse.ResidueSink, err error) error {
	switch {
	case budgetRefused(err):
		return budgetErr("the segments of the text index", err)
	case ctx.Err() != nil, errors.Is(err, fts5.ErrInternal):
		return err
	}
	var fe *fts5.Error
	var le *leafError
	if !errors.As(err, &fe) && !errors.Is(err, errLeafValue) && !errors.Is(err, sqlitefile.ErrLimit) && !dataDamage(err) {
		return err
	}
	stop := undecidedAt(tableTextData, reasonTextSegments+err.Error())
	if errors.Is(err, fts5.ErrSteps) || errors.Is(err, fts5.ErrLimit) {
		stop.state, stop.reason = residueLimit, reasonTextLimit+err.Error()
	}
	switch {
	case fe != nil:
		stop.locator += ";rowid=" + strconv.FormatInt(fe.Rowid, 10)
	case errors.As(err, &le):
		stop.locator += ";rowid=" + strconv.FormatInt(le.rowid, 10)
	}
	return stop.report(ctx, m, out)
}

// textSet is the digests of the indexed texts of live rows, each charged to b before it is kept.
type textSet struct {
	b       fts5.Budget
	seen    map[[sha256.Size]byte]struct{}
	charged int64
}

// textCost is what one digest charges: a map slot at the load a map has after it grew. rowidCost is one rowid of the
// list asked for.
const (
	textCost  = 96
	rowidCost = 8
)

func (s *textSet) add(sum [sha256.Size]byte) error {
	if _, ok := s.seen[sum]; ok {
		return nil
	}
	if err := s.b.Alloc(textCost); err != nil {
		return err
	}
	s.charged += textCost
	if s.seen == nil {
		s.seen = map[[sha256.Size]byte]struct{}{}
	}
	s.seen[sum] = struct{}{}
	return nil
}

// Release frees the set and its charge.
func (s *textSet) Release() {
	s.b.Free(s.charged)
	s.seen, s.charged = nil, 0
}

// liveTextsOf are the indexed texts of every live row that holds, in column 1, an identifier a superseded version holds
// there, by one more pass over the segments. A text includes its column 1 (textDigest), so a version equals one of them
// only if that row is of the same item. Each row is digested once, so many versions of one item over many live rows cost
// no more than their entries. The entries are freed on return, the set by the caller.
func liveTextsOf(ctx context.Context, st fts5.Structure, pages fts5.Pages, o fts5.Opts, res fts5.Result) (*textSet, error) {
	texts, n := &textSet{b: o.Budget}, 0
	for term, cur := range res.Current {
		if _, ok := parseItemID([]byte(term)); ok {
			n += len(cur)
		}
	}
	if n == 0 {
		return texts, nil
	}
	charge := int64(n) * rowidCost
	if err := o.Budget.Alloc(charge); err != nil {
		return nil, err
	}
	defer o.Budget.Free(charge)
	rowids := make([]int64, 0, n)
	for term, cur := range res.Current {
		if _, ok := parseItemID([]byte(term)); ok {
			rowids = append(rowids, cur...)
		}
	}
	live, err := fts5.CurrentEntries(ctx, st, pages, rowids, o)
	if err != nil {
		return nil, err
	}
	defer fts5.ReleaseEntries(o.Budget, live)
	for _, es := range live {
		if err := texts.add(textDigest(es)); err != nil {
			texts.Release()
			return nil, err
		}
	}
	return texts, nil
}

var errNoCurrent = errors.New("the resolver gave no live answer for an item identifier")

// textDigest is the digest of the words of entries and their places, the tags column left out (a tag change is no change
// of the text, ruling Q5). Entries come in term order with their positions in column and offset order, so equal texts have
// equal digests.
func textDigest(entries []fts5.Entry) [sha256.Size]byte {
	h := sha256.New()
	var b []byte
	for _, e := range entries {
		b = binary.AppendUvarint(b[:0], uint64(len(e.Term)))
		b = append(b, e.Term...)
		words := false
		for _, p := range e.Pos {
			if p.Col == ftsTags {
				continue
			}
			words = true
			b = binary.AppendUvarint(b, uint64(p.Col)+1) //nolint:gosec // G115: a column of the table, never negative
			b = binary.AppendUvarint(b, uint64(p.Off))   //nolint:gosec // G115: a token offset, never negative
		}
		if words {
			h.Write(append(b, 0)) // no column is written 0: the end of the entry
		}
	}
	return [sha256.Size]byte(h.Sum(nil))
}

// versionItem is the item identifier of a version (ruling Q3): its column 1 is exactly one word, at position 0, of the
// pinned form. Otherwise why says which of the three it is: no word, two identifiers (or one twice), another form.
func versionItem(ver fts5.Version) (term []byte, key postbox.IndexKey, why string) {
	words, items, at := 0, 0, -1
	for _, e := range ver.Entries {
		k, isItem := parseItemID(e.Term)
		for _, p := range e.Pos {
			if p.Col != ftsItem {
				continue
			}
			words++
			if isItem {
				items++
				term, key, at = e.Term, k, p.Off
			}
		}
	}
	switch {
	case words == 0:
		return nil, key, reasonResidueNoItem
	case items > 1:
		return nil, key, reasonResidueItems
	case words != 1 || items != 1 || at != 0:
		return nil, key, reasonResidueForm
	}
	return term, key, ""
}

// supersessionOf is what a version says of its message (plan call P7), from whether its item is live in the index and
// whether its message is live in t4 (present, absent or undecided): the relation to the live table, and the supersession
// with its basis. Nothing here is a deletion: an item gone from the index may be live under another id.
func supersessionOf(itemLive bool, msg string) (relation sqlitefile.Relation, supersession, basis string) {
	switch {
	case itemLive:
		return sqlitefile.RelSupersededVersion, supersedesEarlier, basisItemLive
	case msg == liveKeyPresent:
		return sqlitefile.RelAbsentFromLive, supersedesUnknown, basisUnindexed
	case msg == liveKeyAbsent:
		return sqlitefile.RelAbsentFromLive, supersessionNotExcluded, t4Supersession
	}
	return sqlitefile.RelUnknown, supersessionNotExcluded, t4Supersession
}

// finding is one version: its record, or why it is none.
func (v *residueView) finding(ctx context.Context, m parse.MapContext, sc *storeCheck, ver fts5.Version, res fts5.Result, texts *textSet) (parse.Residue, error) {
	first := ver.Entries[0]
	f := parse.Residue{
		Table: tableTextData, Column: ftsBlock, Rowid: first.Leaf, Offset: int64(first.Offset), Relation: string(sqlitefile.RelUnknown),
	}
	term, key, why := versionItem(ver)
	if why != "" {
		f.Reason = why
		return f, nil
	}
	live, ok := res.Current[string(term)]
	if !ok { // never: the resolver keys every term a superseded entry holds in column 1
		return f, errNoCurrent
	}
	if _, equal := texts.seen[textDigest(ver.Entries)]; equal {
		f.Relation, f.Reason = string(sqlitefile.RelSupersededVersion), reasonResidueEqual
		return f, nil
	}
	msg, err := v.messageState(ctx, m, sc, key)
	if err != nil {
		return f, err
	}
	rel, supersession, basis := supersessionOf(len(live) > 0, msg)
	f.Relation = string(rel)
	raw := map[string]any{
		"live_message_state": msg, "supersession": supersession, "supersession_basis": basis, "live_item_state": liveKeyAbsent,
	}
	if len(live) > 0 {
		raw["live_item_state"] = liveKeyPresent
		raw["live_item_rowids_total"] = int64(len(live))
	}
	if v.cfg.SecureDelete != "" {
		raw["index_secure_delete"] = v.cfg.SecureDelete
	}
	rec, err := residueRecord(m, ver, key, raw)
	if err != nil {
		return f, err
	}
	f.Record = &rec
	return f, nil
}

// residueRecord is the message record of one version (design 6.4.3, plan calls P8, P9), raw already holding its states:
// the peer, thread and id as a t7 key of that message gives them with no join, the words of the contents column as Body,
// and no time, direction, status or participant. It sets no place: the host stamps it.
func residueRecord(m parse.MapContext, ver fts5.Version, key postbox.IndexKey, raw map[string]any) (records.Record, error) {
	b := m.Input().Budget
	cols, charged, err := columnWords(b, ver)
	if err != nil {
		return records.Record{}, budgetErr("the words of a text-index version", err)
	}
	defer b.Free(charged)
	k := key.MessageKey(0)
	keyParts(raw, key)
	th := threadOf(k)
	if _, _, err := participantsOf(raw, k, true, th, entryRead{}, message.DirUnknown, joins{m: m}); err != nil {
		return records.Record{}, err // never: a recovered version joins nothing
	}
	raw["counterparty_state"] = joinNotJoined
	raw["trace"], raw["body_form"], raw["time_state"] = traceTextIndex, bodyTokens, contentNotInIndex
	raw["fts_rowid"], raw["segment"] = ver.Rowid, int64(ver.Segment)
	raw["level"], raw["segment_age_rank"] = int64(ver.Level), int64(ver.AgeRank)
	text, gaps := tokenText(cols[ftsContents])
	raw["content_tokens_total"], raw["token_coverage"] = int64(len(cols[ftsContents])), coverageNoGap
	if gaps > 0 {
		raw["token_coverage"], raw["content_gaps"] = coverageGaps, int64(gaps)
	}
	raw["collection_state"] = collectionState(cols[ftsCollection], key)
	tagsInto(raw, cols[ftsTags])
	if peerNamespaceLabel(postbox.SplitPeerID(key.PeerID).Namespace) != ftsNamespaces {
		raw["peer_namespace_state"] = peerNotSeeded
	}
	body := cleanInto(raw, "body", text, maxBody)
	ch := channelTelegram
	if secretDialog(k, true) {
		ch += " secret"
	}
	msg := message.Message{
		Channel: channelTelegram, Direction: message.DirUnknown, Kind: message.KindUnknown, Status: message.StatusUnknown,
		GUID:   strconv.FormatInt(int64(key.Namespace), 10) + ":" + strconv.FormatInt(int64(key.ID), 10),
		Thread: th, Participants: []message.Participant{}, ParticipantsUnknown: true, Raw: raw,
	}
	return records.Record{Type: message.Type, Summary: message.Summary(ch, message.DirUnknown, "", body), Body: body, Payload: msg.Payload()}, nil
}

// word is one token of a column: its offset there and the term.
type word struct {
	off  int
	term []byte
}

// wordCost is what columnWords charges for each word.
const wordCost = 32

// columnWords are the words of a version by column, in offset order, charged to b; the caller frees the charge.
func columnWords(b fts5.Budget, ver fts5.Version) (cols [ftsColumns][]word, charged int64, err error) {
	var n [ftsColumns]int
	for _, e := range ver.Entries {
		for _, p := range e.Pos {
			n[p.Col]++
			charged += wordCost
		}
	}
	if err := b.Alloc(charged); err != nil {
		return cols, 0, err
	}
	for i := range cols {
		cols[i] = make([]word, 0, n[i])
	}
	for _, e := range ver.Entries {
		for _, p := range e.Pos {
			cols[p.Col] = append(cols[p.Col], word{off: p.Off, term: e.Term})
		}
	}
	for _, ws := range cols {
		slices.SortFunc(ws, func(a, b word) int {
			if a.off != b.off {
				return a.off - b.off
			}
			return bytes.Compare(a.term, b.term)
		})
	}
	return cols, charged, nil
}

// tokenText is the words joined by single spaces, one gapMark for each run of positions with no word, and the number of
// runs. The text stops growing once it is past what a Body keeps (cleanInto cuts it there and never shortens it before);
// the runs are counted to the end.
func tokenText(words []word) (text []byte, gaps int) {
	add := func(w []byte) {
		if len(text) > maxBody+utf8.UTFMax {
			return
		}
		if len(text) > 0 {
			text = append(text, ' ')
		}
		text = append(text, w...)
	}
	at := 0
	for _, w := range words {
		if w.off > at {
			add([]byte(gapMark))
			gaps++
		}
		add(w.term)
		at = w.off + 1
	}
	return text, gaps
}

// collectionState says whether the collection column names the peer of the item identifier.
func collectionState(words []word, key postbox.IndexKey) string {
	switch {
	case len(words) == 0:
		return collectionAbsent
	case len(words) == 1 && words[0].off == 0 && string(words[0].term) == "p"+strconv.FormatUint(uint64(key.PeerID), 10): //nolint:gosec // G115: the app writes the bits as unsigned
		return collectionMatch
	}
	return collectionMismatch
}

// tagsInto states the tags column (facts.tsv fts.tags: t<number> words): raw.tags the numbers, in order, at most maxItems
// of them (raw.tags_total and raw.tags_truncated past that); a word of another form is counted in
// raw.tags_unexpected_total, never given a number.
func tagsInto(raw map[string]any, words []word) {
	tags, total, odd := []any{}, 0, 0
	for _, w := range words {
		digits, ok := bytes.CutPrefix(w.term, []byte("t"))
		n, isNum := canonicalUint(digits, math.MaxUint32)
		if !ok || !isNum {
			odd++
			continue
		}
		if total++; total <= maxItems {
			tags = append(tags, int64(n)) //nolint:gosec // G115: at most MaxUint32
		}
	}
	raw["tags"] = tags
	if total > maxItems {
		raw["tags_total"], raw["tags_truncated"] = int64(total), true
	}
	if odd > 0 {
		raw["tags_state"], raw["tags_unexpected_total"] = tagsUnexpected, int64(odd)
	}
}
