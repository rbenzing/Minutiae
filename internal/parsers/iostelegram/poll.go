package iostelegram

import (
	"fmt"
	"maps"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// Poll detail (plan 4I6c Task 10, design 4.4, 6.6, G2; rulings Q9, T6a, T6c, T6e, PF-F5, P6-P8): a decoded
// TelegramMediaPoll, embedded or resolved through t6, states flat keys on its own media entry and rows in
// raw.poll_options and raw.poll_recent_voters (pollRows.put, at most 64 rows each per poll, every element still read
// and counted). Every key is read with the app's typed lookup and an absent key is <key>_state absent, never the app's
// default. kn and rs are field objects typed by their field site (siteField); when one is not read, kind_state or
// results_state covers every key built from it (P7). Never read: ca, ph, sub, cnt, rd, sa, hr, and the bodies of am,
// an option's md and solmd (their presence only). An option's or a results entry's opaque i is compared as bytes and
// never emitted. A poll time (dd, dt, an option's d) is raw with its unit from facts.tsv, never a record time.

// The classes and the row cap of poll detail.
const (
	classPoll        = "TelegramMediaPoll"
	classPollResults = "TelegramMediaPollResults"
	maxPollRows      = 64 // raw.poll_options and raw.poll_recent_voters, per poll
)

// The states of poll detail (plan "State vocabularies"): a value the facts do not name, and an option's voters (P7,
// P8; undecided is fieldUndecided).
const (
	stateUnknownValue   = "unknown-value"
	votersResultsAbsent = "results-absent"
	votersNoEntry       = "no-results-entry"
	votersAmbiguous     = "ambiguous"
)

// joinKeyCost is the fixed charge of one id in the voter join's map; the id's bytes are charged beside it.
const joinKeyCost = 64

// pollRows are the rows one decoded poll gives: its options (at most 64, each {index, element_hash_state, ...} or
// {index, state, hash} for an element of another class, ruling T6e) and its recent voters (at most 64). They are kept
// with the medium's detail (a cached t6 lookup included) and placed on the record by put.
type pollRows struct{ Options, Voters []map[string]any }

// put appends copies of the rows to raw.poll_options and raw.poll_recent_voters, each led by media_list (the raw list
// of the medium: media or media_refs) and media_index (its index there) (P6).
func (p pollRows) put(raw map[string]any, list string, index int) {
	for _, l := range []struct {
		key  string
		rows []map[string]any
	}{{"poll_options", p.Options}, {"poll_recent_voters", p.Voters}} {
		if len(l.rows) == 0 {
			continue
		}
		out, _ := raw[l.key].([]any)
		for _, r := range l.rows {
			c := maps.Clone(r)
			c["media_list"], c["media_index"] = list, int64(index)
			out = append(out, c)
		}
		raw[l.key] = out
	}
}

// cost is the charge of the rows kept in a cache (detailCost of each row).
func (p pollRows) cost() int64 {
	n := int64(0)
	for _, rows := range [][]map[string]any{p.Options, p.Voters} {
		for _, r := range rows {
			n += detailCost(r)
		}
	}
	return n
}

// pollKindLabel is the label facts.tsv gives a TelegramMediaPollKind _v (poll.kind.<v>), "" for one it names not.
func pollKindLabel(v int64) string {
	switch v {
	case 0:
		return pollKind0
	case 1:
		return pollKind1
	}
	return ""
}

// boolKey states a key the app reads as a flag (an Int32 or a Bool, non-zero is true) under name.
func boolKey(k *keyReader, o postbox.Object, key string, t postbox.Type, name string) {
	if f, ok := k.want(o, key, t, name); ok {
		k.out[name] = f.Int != 0
	}
}

// countKey states the element count of an array key under name (its elements are not read).
func countKey(k *keyReader, o postbox.Object, key string, t postbox.Type, name string) {
	if f, ok := k.want(o, key, t, name); ok {
		k.out[name] = int64(f.Count)
	}
}

// unitKey states an Int32 time key raw under name with <name>_unit (P12: never a record time).
func unitKey(k *keyReader, o postbox.Object, key, name, unit string) {
	if f, ok := k.want(o, key, postbox.TInt32, name); ok {
		k.out[name], k.out[name+"_unit"] = f.Int, unit
	}
}

// pollText states a free text cut at 4 KiB under name (a cut or cleaned text named in the entry's text_flags; an
// empty text kept as stored).
func pollText(k *keyReader, o postbox.Object, key, name string) {
	if f, ok := k.want(o, key, postbox.TString, name); ok {
		k.out[name] = cleanInto(k.out, name, f.Bytes, maxText)
	}
}

// pollOption is one element of a poll's os: its row (nil past the cap), its opaque i and whether it was read, and
// whether the element was read as the site's class (an element of another class is never mapped, ruling T6e).
type pollOption struct {
	k      *keyReader
	id     []byte
	idOK   bool
	mapped bool
}

// pollDetail is a TelegramMediaPoll's detail on k (design 6.6): poll_id_namespace and poll_id from i (poll_id_state
// malformed for another length, Q9); public from pb against facts.tsv poll.public and poll.anonymous (another value
// public_state unknown-value with public_value, ruling T6a); kind from kn's _v against poll.kind.<v> (another value
// kind_state unknown-value with kind_value) and multiple_answers; question (4 KiB), question_entities_total, closed,
// is_creator, open_answers; deadline and deadline_timeout with their units; attached_media_present; the options
// (pollOptions); from rs: total_voters, the recent voters, solution (4 KiB), solution_entities_total,
// solution_media_present, has_unseen_votes, can_view_stats and the voters of each option (pollVoters). The error is a
// refused charge of the voter join, fatal to the run (ruling T6c); a refused key read is kept on k (plan 4I6c ruling T11b).
func pollDetail(o postbox.Object, dc detailCtx, k *keyReader) (pollRows, error) {
	if f, ok := k.want(o, "i", postbox.TBytes, "poll_id"); ok {
		mediaIDOf(k, f, "poll_id")
	}
	if f, ok := k.want(o, "pb", postbox.TInt32, "public"); ok {
		switch f.Int {
		case pollPublic:
			k.out["public"] = true
		case pollAnonymous:
			k.out["public"] = false
		default:
			k.out["public_state"], k.out["public_value"] = stateUnknownValue, f.Int
		}
	}
	if kn, ok := siteField(o, classPoll, "kn", dc.s, k, "kind"); ok {
		if f, ok := k.want(kn, "_v", postbox.TInt32, "kind"); ok {
			if l := pollKindLabel(f.Int); l != "" {
				k.out["kind"] = l
			} else {
				k.out["kind_state"], k.out["kind_value"] = stateUnknownValue, f.Int
			}
		}
		boolKey(k, kn, "m", postbox.TInt32, "multiple_answers")
	}
	pollText(k, o, "t", "question")
	countKey(k, o, "te", postbox.TObjectArray, "question_entities_total")
	boolKey(k, o, "ic", postbox.TInt32, "closed")
	boolKey(k, o, "cr", postbox.TInt32, "is_creator")
	boolKey(k, o, "oa", postbox.TInt32, "open_answers")
	unitKey(k, o, "dd", "deadline", unitPollDeadline)
	unitKey(k, o, "dt", "deadline_timeout", unitPollDeadlineTimeout)
	presentKey(k, o, "am", "attached_media_present")
	opts := pollOptions(o, dc, k)
	var rows pollRows
	var err error
	if rs, ok := siteField(o, classPoll, "rs", dc.s, k, "results"); ok {
		if f, ok := k.want(rs, "t", postbox.TInt32, "total_voters"); ok {
			k.out["total_voters"] = f.Int
		}
		rows.Voters = recentVoters(rs, dc, k)
		pollText(k, rs, "sol", "solution")
		countKey(k, rs, "solent", postbox.TObjectArray, "solution_entities_total")
		presentKey(k, rs, "solmd", "solution_media_present")
		boolKey(k, rs, "uns", postbox.TBool, "has_unseen_votes")
		boolKey(k, rs, "cvs", postbox.TBool, "can_view_stats")
		err = pollVoters(rs, opts, dc, k)
	} else if k.out["results_state"] == fieldAbsent {
		// the app's "not loaded": stated on every option (P7); rs of another class, conflict or undecided states
		// nothing on them, results_state covers them
		setVoters(opts, votersResultsAbsent)
	}
	if err != nil {
		return pollRows{}, err
	}
	for _, op := range opts {
		if op.k != nil {
			op.k.done()
			rows.Options = append(rows.Options, op.k.out)
		}
	}
	return rows, nil
}

// setVoters states voters_state w on every listed option read as the site's class.
func setVoters(opts []pollOption, w string) {
	for _, op := range opts {
		if op.mapped && op.k != nil {
			op.k.out["voters_state"] = w
		}
	}
}

// pollOptions reads every element of the site array os (options_total, options_truncated past 64): each typed by its
// site (an element of another class is a row {index, state, hash} with nothing of it mapped, ruling T6e); the first
// 64 get their rows (optionKeys), and every one its opaque i, for the voter join. An element the view cannot give
// makes the list undecided (options_total_state undecided, no row): none of it is stated. A refused budget of an
// element or of an option's key (plan 4I6c ruling T11b) is kept on k and stops the read.
func pollOptions(o postbox.Object, dc detailCtx, k *keyReader) []pollOption {
	f, ok := k.want(o, "os", postbox.TObjectArray, "options_total")
	if !ok {
		return nil
	}
	var opts []pollOption
	_, stopped, err := siteElems(f, classPoll, dc.s, f.Count, func(i int, el postbox.Object, st string) error {
		var op pollOption
		if st != elemMatch && st != elemUnverified {
			if i < maxPollRows {
				op.k = &keyReader{out: map[string]any{"index": int64(i), "state": st, "hash": fmt.Sprintf("0x%08x", el.Hash)}}
			}
			opts = append(opts, op)
			return nil
		}
		op.mapped = true
		if i < maxPollRows {
			op.k = &keyReader{out: map[string]any{"index": int64(i), "element_hash_state": st}}
			optionKeys(el, dc, op.k)
			if op.k.err != nil {
				return op.k.err
			}
		}
		id, _, fl, ok, err := findTyped(el, "i", postbox.TBytes)
		if err != nil {
			return err
		}
		if op.k != nil {
			op.k.flags |= fl
		}
		op.id, op.idOK = id.Bytes, ok
		opts = append(opts, op)
		return nil
	})
	switch {
	case err != nil:
		k.keep(err)
		return nil
	case stopped:
		k.out["options_total_state"] = fieldUndecided
		return nil
	}
	k.out["options_total"] = int64(f.Count)
	if f.Count > maxPollRows {
		k.out["options_truncated"] = true
	}
	return opts
}

// optionKeys are an option's keys on its row: text (4 KiB, the row's text_flags), entities_total, media_present (md is
// never walked), added_by (peerInto under the prefix added_by: added_by_packed with added_by_state or
// added_by_namespace_label for a peer with no address, added_by_class_state beside a namespace-2 address) and date
// with date_unit.
func optionKeys(el postbox.Object, dc detailCtx, k *keyReader) {
	pollText(k, el, "t", "text")
	countKey(k, el, "et", postbox.TObjectArray, "entities_total")
	presentKey(k, el, "md", "media_present")
	if f, ok := k.want(el, "ab", postbox.TInt64, "added_by"); ok {
		k.keep(peerInto(k.out, "added_by", "added_by", f.Int, dc.j))
	}
	unitKey(k, el, "d", "date", unitPollOptionDate)
}

// recentVoters are the rows of rs.rv (recent_voters_total, recent_voters_truncated past 64): each {peer} as peerInto
// states it. An element the view cannot give makes the list undecided (recent_voters_total_state undecided, no row).
// A refused budget (plan 4I6c ruling T11b) is kept on k and stops the read.
func recentVoters(rs postbox.Object, dc detailCtx, k *keyReader) []map[string]any {
	f, ok := k.want(rs, "rv", postbox.TInt64Array, "recent_voters_total")
	if !ok {
		return nil
	}
	var out []map[string]any
	for i := range min(f.Count, maxPollRows) {
		e, failed, err := elemOf(f, i)
		if err != nil {
			k.keep(err)
			return nil
		}
		if failed {
			k.out["recent_voters_total_state"] = fieldUndecided
			return nil
		}
		r := map[string]any{}
		if err := peerInto(r, "peer", "peer", e.Int, dc.j); err != nil {
			k.keep(err)
			return nil
		}
		out = append(out, r)
	}
	k.out["recent_voters_total"] = int64(f.Count)
	if f.Count > maxPollRows {
		k.out["recent_voters_truncated"] = true
	}
	return out
}

// pollVoters states the voters of each listed option (design 6.6, P7, P8, ruling T6c): rs.v absent is results-absent,
// its key conflict or undecided undecided; else every element of the site array v is read: one of another class, one
// whose i cannot be read or one the view cannot give is undecidable; then joinVoters decides each option and an
// option's one entry gives its voter keys (voterKeys). The flags of v and of each entry's i join the poll's
// value_flags. The error is a refused charge of the join; a refused key or element read (plan 4I6c ruling T11b) is kept on k
// and stops the read.
func pollVoters(rs postbox.Object, opts []pollOption, dc detailCtx, k *keyReader) error {
	f, st, ok := k.typed(rs, "v", postbox.TObjectArray)
	if k.err != nil {
		return nil
	}
	if !ok {
		w := fieldUndecided
		if st == "" {
			w = votersResultsAbsent
		}
		setVoters(opts, w)
		return nil
	}
	var entries []voterEntry
	_, stopped, err := siteElems(f, classPollResults, dc.s, f.Count, func(_ int, el postbox.Object, st string) error {
		if st != elemMatch && st != elemUnverified {
			entries = append(entries, voterEntry{})
			return nil
		}
		id, _, ok := k.typed(el, "i", postbox.TBytes)
		entries = append(entries, voterEntry{id: id.Bytes, ok: ok, obj: el})
		return k.err
	})
	switch {
	case err != nil:
		k.keep(err)
		return nil
	case stopped:
		entries = append(entries, voterEntry{}) // an element the view cannot give: nothing past it is read
	}
	ids := make([][]byte, len(opts))
	known := make([]bool, len(opts))
	for i, op := range opts {
		ids[i], known[i] = op.id, op.mapped && op.idOK
	}
	j, err := joinVoters(ids, known, entries, dc.b)
	if err != nil {
		return err
	}
	for i, op := range opts {
		if !op.mapped || op.k == nil {
			continue
		}
		if j.states[i] != "" {
			op.k.out["voters_state"] = j.states[i]
			continue
		}
		voterKeys(entries[j.match[i]].obj, op.k)
		if op.k.err != nil {
			k.keep(op.k.err)
			return nil
		}
	}
	return nil
}

// voterKeys are the keys of an option's one results entry on its row: voters (c, else voters_count_state), selected
// (s), correct (cr) and recent_voters_total (the orv count); the entry's flags join the row's value_flags.
func voterKeys(el postbox.Object, k *keyReader) {
	c, st, ok := k.typed(el, "c", postbox.TInt32)
	switch {
	case k.err != nil:
		return
	case ok:
		k.out["voters"] = c.Int
	case st != "":
		k.out["voters_count_state"] = st
	default:
		k.out["voters_count_state"] = fieldAbsent
	}
	boolKey(k, el, "s", postbox.TInt32, "selected")
	boolKey(k, el, "cr", postbox.TInt32, "correct")
	countKey(k, el, "orv", postbox.TInt64Array, "recent_voters_total")
}

// voterEntry is one element of rs.v for the join: its opaque i and whether it is decidable (read as the site's class
// with its i read), and its object (for voterKeys).
type voterEntry struct {
	id  []byte
	ok  bool
	obj postbox.Object
}

// voterJoin is the join's answer per option: its state ("" decided, no-results-entry, ambiguous, undecided), the index
// of its one entry (-1 unless decided), and the work the join did (the work counter of PF-F5: one step per iteration
// of each of its loops and one per map operation).
type voterJoin struct {
	states []string
	match  []int
	ops    int
}

// joinVoters joins the options to the results entries by opaque id, compared as bytes (design 6.6, P8, rulings T6c,
// PF-F5): an option whose id is not read (optOK false) is undecided; an id two options or two entries carry is
// ambiguous; else any undecidable entry, or any option whose id is not read (it may carry the same id), makes the
// option undecided; else no entry is no-results-entry and one entry decides it. The ids of both sides are kept in one
// map, each distinct id charged len(id)+64 to b and freed before it returns: one pass over the entries, one over the
// options and one over the decisions, with one map operation per read option id and per decidable entry, so the join
// is linear in options + entries (every step counted in ops). A refused charge is returned, fatal to the run (ruling
// T6c), never a state.
func joinVoters(opts [][]byte, optOK []bool, entries []voterEntry, b postbox.Budget) (voterJoin, error) {
	if b == nil {
		return voterJoin{}, budgetErr("the poll voter join", postbox.ErrNoBudget)
	}
	type slot struct{ options, entries, first int }
	m := map[string]*slot{}
	var charged int64
	defer func() { b.Free(charged) }()
	out := voterJoin{states: make([]string, len(opts)), match: make([]int, len(opts))}
	at := func(id []byte) (*slot, error) {
		out.ops++
		if s, ok := m[string(id)]; ok {
			return s, nil
		}
		c := int64(len(id)) + joinKeyCost
		if err := b.Alloc(c); err != nil {
			return nil, budgetErr("the poll voter join", err)
		}
		charged += c
		s := &slot{first: -1}
		m[string(id)] = s
		return s, nil
	}
	undecidable := false
	for i, e := range entries {
		out.ops++
		if !e.ok {
			undecidable = true
			continue
		}
		s, err := at(e.id)
		if err != nil {
			return voterJoin{}, err
		}
		if s.entries == 0 {
			s.first = i
		}
		s.entries++
	}
	unknown := false
	slots := make([]*slot, len(opts))
	for i, id := range opts {
		out.ops++
		if !optOK[i] {
			unknown = true
			continue
		}
		s, err := at(id)
		if err != nil {
			return voterJoin{}, err
		}
		s.options++
		slots[i] = s
	}
	for i, s := range slots {
		out.ops++
		out.match[i] = -1
		switch {
		case s == nil:
			out.states[i] = fieldUndecided
		case s.options > 1 || s.entries > 1:
			out.states[i] = votersAmbiguous
		case undecidable || unknown:
			out.states[i] = fieldUndecided
		case s.entries == 0:
			out.states[i] = votersNoEntry
		default:
			out.match[i] = s.first
		}
	}
	return out, nil
}
