package iostelegram

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Referenced media through t6 (design 6.4, G1; plan 4I6b Task 6, rulings B1, B2, Q8, Q14, Q17, F3-F6, T5a). A live
// message's media_refs entry (namespace, id) is looked up in t6 by its 12-byte key: a Direct entry gives the medium
// itself, a Reference the index of the one message whose entry embeds it, looked up in the live t7 by its 20-byte key
// (one hop: a Reference never leads to another t6 read). Every ref states how far it got. The typed pass (a nil env)
// looks nothing up: a recovered row joins only its own key.

// defaultMediaCap is the entry cap of the media and embedding caches (ruling Q17): past it lookups are repeated,
// never skipped.
const defaultMediaCap = 100_000

// The states of a media ref (plan "State vocabularies", design 6.4). A t6 value cell that holds no BLOB states its
// cell word (null, type-mismatch, undecided) and an entry the reader stops in its stop word (unknown-kind, truncated,
// malformed).
const (
	refResolvedDirect   = "resolved-direct"
	refResolvedEmbedded = "resolved-embedded"
	refNoMediaRow       = "no-media-row"
	refAmbiguousRow     = "ambiguous-row"
	refTableAbsent      = "media-table-absent"
	refEmbeddingAbsent  = "embedding-message-absent"
	refEmbeddedAbsent   = "embedded-media-absent"
	refSelf             = "self-reference"
	refDuplicate        = "duplicate-ref"
	refUnknownKind      = "unknown-kind"
)

// The summaries of raw.media_ref_state (design 6.4): every counted ref resolved, some, none; the typed pass joins
// nothing. A duplicate ref is not counted.
const (
	refsResolved     = "resolved"
	refsPartial      = "partial"
	refsNoneResolved = "none-resolved"
)

// The sources of a resolved medium on its ref (design 6.4).
const (
	sourceT6         = "t6"
	sourceT6Embedded = "t6-embedded"
)

// The notes of the media refs: the first failed lookup of a run, and the live t6 rows no live message names (B2).
const (
	noteRefsLookupUndecided = "media_refs_lookup_undecided"
	noteT6Unreferenced      = "t6_unreferenced"
)

// The budget charges of the caches (ruling B1, the B10 rule: only decoded values the mappings emit are kept, each
// charged with its key): an entry's fixed part, each kept value's, and each named key of the t6_unreferenced set.
const (
	cacheEntryCost = 256
	refKeyCost     = 64
	refSeenCost    = 48 // one distinct ref of a message, while its refs are resolved
)

// detailCtx is what the detail of a medium may use (ruling F3): the type table, the site table (plan 4I6b Task 7:
// the site-typed arrays of a medium), the peer joins, the raw map of the record (text flags) and the label its text
// flags are named under; plan 4I6c Task 10: the job budget the poll voter join charges.
type detailCtx struct {
	tab   typeTable
	s     siteTable
	j     joins
	raw   map[string]any
	label string
	b     postbox.Budget
}

// mediumDetail is the flat detail of one decoded medium on its raw entry (design 6.5), embedded or resolved: a file's
// summary (fileDetail: mime, size, name and their states, its cleaned name named <label>.name in the record's
// text_flags), the detail of an image, a map, a contact, a dice or a story (detailOf, plan 4I6b Task 8), a webpage
// (Task 9) or a poll with its rows (plan 4I6c Task 10); nil for any other class. The error, naming the medium's class,
// is a refused budget of a read (plan 4I6c ruling T11b) or a poll's refused charge of its voter join (ruling T6c), fatal to the
// run.
func mediumDetail(it item, dc detailCtx) (map[string]any, pollRows, error) {
	var d map[string]any
	var rows pollRows
	var err error
	if it.Class == classFile {
		d, err = fileDetail(dc.raw, dc.label+".name", it.Obj, dc.tab)
	} else {
		d, rows, err = detailOf(it, dc)
	}
	if err != nil {
		return nil, pollRows{}, fmt.Errorf("the %s detail: %w", it.Class, err)
	}
	return d, rows, nil
}

// describe is the item part of a resolved medium on its ref (the fields of an embedded item, with item_state for its
// state): hash whenever its bytes are there, class when the table names it, item_state.
func describe(d map[string]any, it item) {
	e := itemEntry(it)
	if h, ok := e["hash"]; ok {
		d["hash"] = h
	}
	if c, ok := e["class"]; ok {
		d["class"] = c
	}
	d["item_state"] = it.State
}

// medium maps a resolved medium as an embedded one onto d: its item part, then, decoded, an action's raw value or
// the detail of its class (with a poll's rows); a file with a mime, size or name is an attachment. The error is
// mediumDetail's, fatal to the run.
func medium(d map[string]any, it item, dc detailCtx) (*message.Attachment, pollRows, error) {
	describe(d, it)
	if it.State != stateDecoded {
		return nil, pollRows{}, nil
	}
	if it.Class == classAction {
		rv, st, ok, err := lookup(it.Obj, "_rawValue", postbox.TInt32)
		switch {
		case err != nil:
			return nil, pollRows{}, fmt.Errorf("the %s: %w", classAction, err)
		case ok:
			d["action"] = rv.Int
		case st != "":
			d["action_state"] = st
		}
		return nil, pollRows{}, nil
	}
	x, rows, err := mediumDetail(it, dc)
	if err != nil {
		return nil, pollRows{}, err
	}
	if had, _ := d["value_flags"].(string); had != "" {
		if got, _ := x["value_flags"].(string); got != "" {
			x["value_flags"] = mergeFlagNames(had, got) // the entry's trailing bytes beside the copies its keys saw
		}
	}
	maps.Copy(d, x)
	if it.Class != classFile {
		return nil, rows, nil
	}
	if a := fileAttachment(x); a.Mime != "" || a.Size != nil || a.Name != "" {
		return &a, rows, nil
	}
	return nil, rows, nil
}

// marksOf are the text flag names a scratch raw map collected.
func marksOf(scratch map[string]any) string {
	s, _ := scratch["text_flags"].(string)
	return s
}

// resolved is what one t6 lookup gives (ruling B1: decoded values only, never a row or an object): the ref's state,
// the keys its entry adds (source, ref_count, the medium's item part and detail, the embedding_* keys of a
// Reference), the attachment of a resolved file, a resolved poll's rows (plan 4I6c P6), the text flags its detail
// named, the embedding index of a Reference (resolved per message: a self-reference depends on the message), whether
// the lookup failed (undecided, noted once per run) and what it charges.
type resolved struct {
	State      string
	Detail     map[string]any
	Attachment *message.Attachment
	Poll       pollRows
	marks      string
	ref        postbox.MessageIndex
	isRef      bool
	failed     error
	cost       int64
}

// embedded is one embedded medium of an embedding message (ruling F5): its MediaId and its state (IDState "" when i
// read as a 12-byte MediaId, absent, or undecided), its class, state and hash, and, for a decodable id, the decoded
// detail, attachment and poll rows a ref to it maps. No item or object is kept: the views are released with their row.
type embedded struct {
	ID           postbox.MediaRef
	IDState      string
	Class, State string
	Hash         uint32
	HasHash      bool
	Detail       map[string]any
	Attachment   *message.Attachment
	Poll         pollRows
	marks        string
}

// embedding is what one embedding t7 lookup gives: the state of the message (embedding-message-absent,
// ambiguous-row, undecided for a value that is not read), whether the lookup failed, and its media.
type embedding struct {
	State     string
	failed    error
	undecided bool
	media     []embedded
	cost      int64
}

// cache is an entry-capped, budget-charged map (rulings B1, Q17): cap 0 keeps nothing; past the cap or on a budget
// refusal an entry is not kept and its lookup is repeated, never skipped. release frees every charge.
type cache[V any] struct {
	m       map[string]V
	cap     int
	b       postbox.Budget
	charged int64
}

func newCache[V any](b postbox.Budget, limit int) *cache[V] {
	return &cache[V]{m: map[string]V{}, cap: limit, b: b}
}

func (c *cache[V]) get(k string) (V, bool) {
	v, ok := c.m[k]
	return v, ok
}

// put keeps v at k when the cap and the budget allow it; cost is the value's charge, the key's is added.
func (c *cache[V]) put(k string, v V, cost int64) {
	if len(c.m) >= c.cap || c.b == nil {
		return
	}
	cost += int64(len(k))
	if c.b.Alloc(cost) != nil {
		return
	}
	c.charged += cost
	c.m[k] = v
}

func (c *cache[V]) release() {
	if c == nil {
		return
	}
	if c.b != nil && c.charged > 0 {
		c.b.Free(c.charged)
	}
	c.charged, c.m = 0, nil
}

// mediaCache maps a t6 key to its resolved summary; embedCache a 20-byte t7 key to its embedding.
type (
	mediaCache = cache[resolved]
	embedCache = cache[embedding]
)

// detailCost charges a kept detail map by the B10 rule: each value FieldOverhead plus its key and a text's bytes.
func detailCost(d map[string]any) int64 {
	n := int64(0)
	for k, v := range d {
		n += postbox.FieldOverhead + int64(len(k))
		if s, ok := v.(string); ok {
			n += int64(len(s))
		}
	}
	return n
}

// attachmentCost is the charge of a kept attachment.
func attachmentCost(a *message.Attachment) int64 {
	if a == nil {
		return 0
	}
	return postbox.FieldOverhead + int64(len(a.Mime)+len(a.Name))
}

// refSet is the set of t6 keys the live messages name (B2, Q8), charged per key; on a refusal the set is dropped and
// its state is undecided, so t6_unreferenced is never a count from a partial set.
type refSet struct {
	m         map[string]struct{}
	b         postbox.Budget
	charged   int64
	undecided bool
}

func newRefSet(b postbox.Budget) *refSet { return &refSet{m: map[string]struct{}{}, b: b} }

func (s *refSet) add(k string) {
	if s.undecided {
		return
	}
	if _, ok := s.m[k]; ok {
		return
	}
	if s.b == nil || s.b.Alloc(refKeyCost) != nil {
		s.release()
		s.undecided = true
		return
	}
	s.charged += refKeyCost
	s.m[k] = struct{}{}
}

func (s *refSet) has(k string) bool { _, ok := s.m[k]; return ok }

func (s *refSet) release() {
	if s == nil {
		return
	}
	if s.b != nil && s.charged > 0 {
		s.b.Free(s.charged)
	}
	s.charged, s.m = 0, nil
}

// blobKey is the JoinKey of a BLOB key column.
func blobKey(b []byte) parse.JoinKey {
	return parse.JoinKey{Kind: parse.JoinBlob, S: string(b), Class: parse.ClassBlob}
}

// mediaStopState is the word of a t6 entry the reader stopped in: unknown-kind for an entry type no pinned writer
// writes (ruling T3a), else the item word of the stop (truncated, malformed, budget).
func mediaStopState(err error) string {
	if errors.Is(err, postbox.ErrKind) {
		return refUnknownKind
	}
	return errState(err)
}

// lookupMedia is the t6 lookup of one ref (design 6.4): absent table, no row, two rows, a value that is no BLOB or
// whose entry the reader stops in each give their state; a failed lookup is undecided; a Direct entry whose object
// reads (its count may be missing, P9) is resolved-direct and mapped as an embedded medium; a Reference states the
// embedding_* keys of its index, resolved by the caller. The error is a refused budget of the lookup or of a read
// (plan 4I6c ruling T11b) or a resolved poll's refused charge of its voter join (ruling T6c), fatal to the run.
func lookupMedia(m parse.MapContext, e *env, key []byte, dc detailCtx) (resolved, error) {
	rows, err := m.Match(tableMedia, "key", blobKey(key))
	switch {
	case budgetRefused(err):
		return resolved{}, budgetErr(fmt.Sprintf("the %s lookup of a media ref", tableMedia), err)
	case errors.Is(err, sqlitedb.ErrNoSuchTable) && !e.schemaPartial:
		return resolved{State: refTableAbsent}, nil
	case err != nil:
		return resolved{State: fieldUndecided, failed: err}, nil
	case len(rows) == 0:
		return resolved{State: refNoMediaRow}, nil
	case len(rows) > 1:
		return resolved{State: refAmbiguousRow}, nil
	}
	vb, st := blobCell(rows[0], m.Column(tableMedia, "value"))
	if st != "" {
		return resolved{State: st}, nil
	}
	en, err := postbox.ReadMediaEntry(vb)
	direct := en.Kind == postbox.MediaDirect && en.Object != nil
	// a Direct entry whose object reads resolves without its count (P9: the app reads it only to change it)
	countOnly := direct && errors.Is(err, postbox.ErrTruncated) && !en.HasRefCount
	if err != nil && !countOnly {
		return resolved{State: mediaStopState(err)}, nil
	}
	d := map[string]any{}
	if en.Flags&postbox.FlagTrailingBytes != 0 {
		d["value_flags"] = "trailing-bytes"
	}
	if !direct {
		r := resolved{Detail: d, ref: en.Ref, isRef: true}
		if err := embeddingInto(d, en.Ref, dc.j); err != nil {
			return resolved{}, err
		}
		return r, nil
	}
	d["source"] = sourceT6
	if en.HasRefCount {
		d["ref_count"] = int64(en.RefCount)
	} else {
		d["ref_count_state"] = stateTruncated
	}
	bud := budgetOf(m)
	items, vals := readItems([][]byte{en.Object}, dc.tab, postboxOpts(bud))
	scratch := map[string]any{}
	sdc := dc
	sdc.raw = scratch
	a, polls, err := medium(d, items[0], sdc)
	for _, v := range vals {
		v.Release()
	}
	if err != nil {
		return resolved{}, err
	}
	return resolved{State: refResolvedDirect, Detail: d, Attachment: a, Poll: polls, marks: marksOf(scratch)}, nil
}

// embeddingInto states the index of a Reference (design 6.4, ruling T5a): embedding_peer as an address (with
// embedding_peer_class_state beside a namespace-2 address whose class the t2 join cannot give), else
// embedding_peer_packed, the packed id, with its peer state (plan 4I6c ruling Q13: embedding_peer is an address only,
// the peerInto <role>_packed convention); then the namespace, id and timestamp. The error is a refused budget of the
// t2 join (plan 4I6c ruling T11b).
func embeddingInto(d map[string]any, idx postbox.MessageIndex, j joins) error {
	a, st, err := j.addr(idx.PeerID)
	switch {
	case err != nil:
		return err
	case a != "":
		d["embedding_peer"] = a
		if st != "" {
			d["embedding_peer_class_state"] = st
		}
	default:
		d["embedding_peer_packed"] = idx.PeerID
		peerStateInto(d, "embedding_peer", idx.PeerID)
	}
	d["embedding_namespace"] = int64(idx.Namespace)
	d["embedding_id"] = int64(idx.ID)
	d["embedding_timestamp"] = int64(idx.Timestamp)
	return nil
}

// keyOf is the t7 key of a message index.
func keyOf(idx postbox.MessageIndex) postbox.MessageKey {
	return postbox.MessageKey{PeerID: idx.PeerID, Namespace: idx.Namespace, Timestamp: idx.Timestamp, ID: idx.ID}
}

// lookupEmbedding is the live t7 lookup of an embedding message by its 20-byte key and the read of its embedded
// media (design 6.4): each medium's MediaId (i, a 12-byte MediaId; a copy the typed lookup cannot give, a root that
// does not read or is sealed: undecided), its class and state and, for a decodable id, its decoded detail. The entry
// and every view are released before it returns (ruling F5). The error is a refused budget of the lookup, of the
// entry (whether or not its media were read whole) or of a read (plan 4I6c ruling T11b) or an embedded poll's refused charge of its voter join (ruling T6c), fatal
// to the run.
func lookupEmbedding(m parse.MapContext, key []byte, dc detailCtx) (embedding, error) {
	rows, err := m.Match(tableMessages, "key", blobKey(key))
	switch {
	case budgetRefused(err):
		return embedding{}, budgetErr(fmt.Sprintf("the %s embedding lookup of a media ref", tableMessages), err)
	case err != nil:
		return embedding{State: fieldUndecided, failed: err}, nil
	case len(rows) == 0:
		return embedding{State: refEmbeddingAbsent}, nil
	case len(rows) > 1:
		return embedding{State: refAmbiguousRow}, nil
	}
	vb, st := blobCell(rows[0], m.Column(tableMessages, "value"))
	if st != "" {
		return embedding{undecided: true}, nil
	}
	bud := budgetOf(m)
	o := postboxOpts(bud)
	en, err := postbox.ReadMessageEntry(vb, o)
	defer func() {
		if bud != nil {
			bud.Free(en.Charged())
		}
	}()
	out := embedding{undecided: !(entryRead{en: en, err: err}).read(postbox.FMedia)}
	switch {
	case budgetRefused(err):
		return embedding{}, budgetErr(fmt.Sprintf("the %s embedding entry of a media ref", tableMessages), err)
	case out.undecided:
		return out, nil
	}
	for _, v := range en.Media {
		x, err := embeddedOf(v, o, dc)
		if err != nil {
			return embedding{}, err
		}
		out.media = append(out.media, x)
	}
	for _, x := range out.media {
		out.cost += cacheEntryCost + detailCost(x.Detail) + attachmentCost(x.Attachment) + x.Poll.cost()
	}
	return out, nil
}

// embeddedOf reads one embedded medium of an embedding message; the error is a refused budget of its root or of its
// MediaId (plan 4I6c ruling T11b) or medium's, fatal to the run.
func embeddedOf(v []byte, o postbox.Opts, dc detailCtx) (embedded, error) {
	refused := func(err error) (embedded, error) {
		return embedded{}, fmt.Errorf("the embedded medium of a %s embedding message: %w", tableMessages, err)
	}
	val, root, err := postbox.ReadRoot(v, o)
	defer val.Release()
	switch {
	case budgetRefused(err):
		return embedded{}, budgetErr(fmt.Sprintf("the root of an embedded medium of a %s embedding message", tableMessages), err)
	case err != nil || root.Sealed:
		return embedded{IDState: fieldUndecided}, nil
	}
	x := embedded{Hash: root.Hash, HasHash: true}
	cls, st := dc.tab.classOf(root.Hash)
	x.Class, x.State = cls, stateDecoded
	if st != "" {
		x.State = st
	}
	f, st, _, ok, err := findTyped(root, "i", postbox.TBytes)
	switch {
	case err != nil:
		return refused(err)
	case !ok && st == "": // no copy, a Nil copy alone
		x.IDState = "absent"
	case !ok: // conflict, undecided
		x.IDState = fieldUndecided
	default:
		id, err := postbox.ParseMediaID(f.Bytes)
		if err != nil {
			x.IDState = fieldUndecided
			break
		}
		x.ID = id
		it := item{Class: x.Class, State: x.State, Hash: x.Hash, HasHash: true}
		if x.State == stateDecoded {
			it.Obj = root
		}
		scratch := map[string]any{}
		sdc := dc
		sdc.raw = scratch
		x.Detail = map[string]any{}
		if x.Attachment, x.Poll, err = medium(x.Detail, it, sdc); err != nil {
			return refused(err)
		}
		x.marks = marksOf(scratch)
	}
	return x, nil
}

// refOut is one ref's resolution for one message.
type refOut struct {
	state  string
	detail map[string]any
	att    *message.Attachment
	poll   pollRows
	marks  string
	failed error
}

// resolveRef resolves one ref of the message keyed k (design 6.4): its t6 summary from the cache, else one lookup
// (counted); a Reference whose index is the message's own key is a self-reference (decided before any t7 lookup);
// else its embedding message from the cache, else one lookup (counted), and the one decoded medium whose MediaId is
// the ref. The error is a lookup's fatal error (a refused charge of a poll's voter join, ruling T6c): that lookup is
// not cached and the mapping returns it.
func resolveRef(m parse.MapContext, e *env, ref postbox.MediaRef, k postbox.MessageKey, keyOK bool, dc detailCtx) (refOut, error) {
	key := postbox.MediaKey(ref)
	r, ok := e.media.get(string(key))
	if !ok {
		e.stats.mediaGets++
		var err error
		if r, err = lookupMedia(m, e, key, dc); err != nil {
			return refOut{}, err
		}
		r.cost = cacheEntryCost + detailCost(r.Detail) + attachmentCost(r.Attachment) + r.Poll.cost() + int64(len(r.marks))
		e.media.put(string(key), r, r.cost)
	}
	if !r.isRef {
		return refOut{state: r.State, detail: r.Detail, att: r.Attachment, poll: r.Poll, marks: r.marks, failed: r.failed}, nil
	}
	out := refOut{detail: maps.Clone(r.Detail)}
	if keyOK && keyOf(r.ref) == k {
		// the app returns the medium embedded there (.Embed); a stored self-reference is not the pinned writer's
		out.state = refSelf
		return out, nil
	}
	ek := keyOf(r.ref).Bytes()
	emb, ok := e.embeds.get(string(ek))
	if !ok {
		e.stats.embedGets++
		var err error
		if emb, err = lookupEmbedding(m, ek, dc); err != nil {
			return refOut{}, err
		}
		e.embeds.put(string(ek), emb, cacheEntryCost+emb.cost)
	}
	if emb.State != "" {
		out.state, out.failed = emb.State, emb.failed
		return out, nil
	}
	undecided := emb.undecided
	var found []embedded
	for _, x := range emb.media {
		switch {
		case x.IDState == fieldUndecided:
			undecided = true
		case x.IDState == "" && x.ID == ref:
			found = append(found, x)
		}
	}
	switch {
	case len(found) == 1 && !undecided:
		x := found[0]
		out.state = refResolvedEmbedded
		out.detail["source"] = sourceT6Embedded
		maps.Copy(out.detail, x.Detail)
		out.att, out.poll, out.marks = x.Attachment, x.Poll, x.marks
	case undecided || len(found) > 0:
		out.state = fieldUndecided
	default:
		out.state = refEmbeddedAbsent
	}
	return out, nil
}

// resolveRefs states raw.media_refs of a live message with a state per ref (design 6.4, ruling T5a), raw.media_ref_state
// and, for a failed lookup, raw.media_refs_lookup_state undecided with one note per run; it returns the attachments of
// the resolved files in ref order. A ref equal to an earlier one is duplicate-ref and looks nothing up; the typed
// pass (a nil env) states every ref not-joined-recovered and looks nothing up. The list holds the first maxItems refs
// (media_refs_total and media_refs_truncated when cut); every ref is resolved and counted, and a listed ref's resolved
// poll places its rows (raw.poll_options, raw.poll_recent_voters with media_list media_refs, plan 4I6c P6). Every key
// the message names joins the env's set of named t6 keys (B2). The duplicate check of a live message is charged to the
// budget; a refusal is returned, fatal to the run (ruling T6c, the 4I6 T13 rule of the contact key set), never a ref
// state, and so is a refused charge of a resolved poll's voter join (resolveRef).
func resolveRefs(m parse.MapContext, raw map[string]any, k postbox.MessageKey, keyOK bool, refs []postbox.MediaRef, e *env, dc detailCtx) ([]message.Attachment, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if e != nil {
		bud := budgetOf(m)
		if bud == nil {
			return nil, budgetErr("the media ref check", postbox.ErrNoBudget)
		}
		seenCost := int64(len(refs)) * refSeenCost
		if err := bud.Alloc(seenCost); err != nil {
			return nil, budgetErr("the media ref check", err)
		}
		defer bud.Free(seenCost)
	}
	list := make([]any, 0, min(len(refs), maxItems))
	var atts []message.Attachment
	counted, resolvedN, failed := 0, 0, false
	seen := map[postbox.MediaRef]struct{}{}
	for i, ref := range refs {
		ent := map[string]any{"namespace": int64(ref.Namespace), "id": ref.ID}
		_, dup := seen[ref]
		switch {
		case dup:
			ent["state"] = refDuplicate
		case e == nil:
			seen[ref] = struct{}{}
			counted++
			ent["state"] = joinNotJoined
		default:
			seen[ref] = struct{}{}
			counted++
			key := postbox.MediaKey(ref)
			e.refKeys.add(string(key))
			o, err := resolveRef(m, e, ref, k, keyOK, dc)
			if err != nil {
				return nil, err
			}
			maps.Copy(ent, o.detail)
			if i < maxItems {
				o.poll.put(raw, "media_refs", i) // a resolved poll's rows (P6)
			}
			ent["state"] = o.state
			if o.marks != "" {
				for _, n := range splitMarks(o.marks) {
					markText(raw, n)
				}
			}
			if o.failed != nil {
				failed = true
				if !e.lookupNoted {
					e.lookupNoted = true
					m.Note(noteRefsLookupUndecided, "a media ref lookup failed: "+o.failed.Error())
				}
			}
			if o.state == refResolvedDirect || o.state == refResolvedEmbedded {
				resolvedN++
			}
			if o.att != nil {
				atts = append(atts, *o.att)
			}
		}
		if i < maxItems {
			list = append(list, ent)
		}
	}
	raw["media_refs"] = list
	if len(refs) > maxItems {
		raw["media_refs_total"] = int64(len(refs))
		raw["media_refs_truncated"] = true
	}
	switch {
	case e == nil:
		raw["media_ref_state"] = joinNotJoined
	case resolvedN == counted:
		raw["media_ref_state"] = refsResolved
	case resolvedN == 0:
		raw["media_ref_state"] = refsNoneResolved
	default:
		raw["media_ref_state"] = refsPartial
	}
	if failed {
		raw["media_refs_lookup_state"] = fieldUndecided
	}
	return atts, nil
}

// nameRefs adds the keys a phone call's refs name to the env's set of named t6 keys (ruling T6d), with no lookup: a
// call resolves no referenced media, yet a t6 row it names is referenced.
func nameRefs(e *env, refs []postbox.MediaRef) {
	if e == nil {
		return
	}
	for _, ref := range refs {
		e.refKeys.add(string(postbox.MediaKey(ref)))
	}
}

// splitMarks splits a comma-joined text_flags value.
func splitMarks(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// mediaColumns are the two columns of t6 (design 4.2: key BLOB, value BLOB).
func mediaColumns() []parse.ColumnSpec {
	return []parse.ColumnSpec{{Name: "key", Required: true, Affinity: "blob"}, {Name: "value", Required: true, Affinity: "blob"}}
}

// mediaTableMapping is the t6 step of Parse (B2, Q8): it emits no record and counts the live t6 rows whose key no
// live message names (a key that is not a 12-byte BLOB can never be named, so it counts); a key cell the database does
// not vouch for, or a row the reader flagged as damaged, makes the count undecided (ruling T6d). Every row first
// returns the store check's answer.
func mediaTableMapping(e *env, sc *storeCheck) parse.TableMapping {
	return parse.TableMapping{Table: tableMedia, Columns: mediaColumns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		if err := sc.check(m); err != nil {
			return nil, err
		}
		kb, st := blobCell(row, m.Column(tableMedia, "key"))
		switch {
		case st == fieldUndecided || rowrun.DamageFlags(row) != nil:
			e.unrefUndecided = true
		case st != "" || len(kb) != 12 || !e.refKeys.has(string(kb)):
			e.unreferenced++
		}
		return nil, nil
	}}
}

// The certainty of t6_unreferenced (ruling T6d): beside a count that may be too high, the companion note
// t6_unreferenced_bound is upper.
const (
	noteT6UnreferencedBound = "t6_unreferenced_bound"
	boundUpper              = "upper"
)

// unreferencedNotes states t6_unreferenced with its certainty (ruling T6d): undecided, with no number, when the set of
// named keys was refused by the budget, the census could not count t6 whole (its own walk of t6 lost pages or cells,
// the contactsStateOf pattern) or the t6 step met a key it could not read or a damaged row; else the count, with
// t6_unreferenced_bound upper when the named keys may be incomplete (the census could not count t7 whole, a live t7
// value cell was not an entry, or a live entry stopped before its refs: a key such a message names is unknown, so a
// row counted as unreferenced may be named); else the exact count.
func (e *env) unreferencedNotes(out parse.Emitter, rep census.Report) {
	t6Lost, t7Lost := false, false
	for _, c := range rep.Counts {
		switch {
		case c.Unreadable == "":
		case c.Table == tableMedia:
			t6Lost = true
		case c.Table == tableMessages:
			t7Lost = true
		}
	}
	if e.refKeys.undecided || e.unrefUndecided || t6Lost {
		out.Note(noteT6Unreferenced, noteUndecided)
		return
	}
	out.Note(noteT6Unreferenced, strconv.FormatInt(e.unreferenced, 10))
	if e.refsIncomplete || t7Lost {
		out.Note(noteT6UnreferencedBound, boundUpper)
	}
}

// secondViewError is a failure of the typed pass's second view (ruling T1c-M3): the error of its open or its read,
// worded "ios.telegram: <error>" and still matched by errors.Is.
type secondViewError struct{ err error }

func (e *secondViewError) Error() string { return Name + ": " + e.err.Error() }
func (e *secondViewError) Unwrap() error { return e.err }

// The states of t6 for the t6 step (B2): present, absent, or undecided (its definition could not be read, or the
// schema was read in part and t6 was not among what was read).
const (
	mediaPresent   = "present"
	mediaAbsent    = "absent"
	mediaUndecided = "undecided"
)

// mediaTableState decides whether Parse steps over t6 (B2): present when its key and value columns are there;
// absent only when the schema was read whole and holds no t6; else undecided (an unreadable, damaged or differing
// definition, or a schema read in part that may hold it), so the note t6_unreferenced is then undecided, never absent,
// and a damaged t6 never fails the run. Any other failure (a cancel, the budget, an I/O error) is returned.
func mediaTableState(ctx context.Context, db *sqlitedb.DB, rep census.Report) (string, error) {
	_, err := db.Table(ctx, tableMedia, []string{"key", "value"}, nil)
	var us *sqlitedb.UnsupportedSchemaError
	switch {
	case err == nil:
		return mediaPresent, nil
	case errors.Is(err, sqlitedb.ErrNoSuchTable) && rep.SchemaSkipped == 0:
		return mediaAbsent, nil
	case errors.Is(err, sqlitedb.ErrNoSuchTable), errors.Is(err, sqlitedb.ErrCorrupt), errors.As(err, &us):
		return mediaUndecided, nil
	}
	return "", err
}
