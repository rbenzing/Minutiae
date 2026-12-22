package iostelegram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/decode/ts"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// env is what a live parse gives a mapping (P9): the account of the path, the t2 peer cache, the t16 key set (or the
// state of its lookup, ruling B2) and the work counters; plan 4I6b Task 6 adds the media and embedding caches, the set
// of t6 keys the live messages name and the counts of the t6 step (B2), whether the schema was read in part (an
// absent t6 is then undecided, never absent) and whether a failed media lookup was noted; Task 10 adds the read-state
// cache, the state every read-state lookup takes when t14 cannot be read by rowid (ruling F8) and whether a failed
// read-state lookup was noted; plan 4I6c Task 11 adds the same pair for t18 (the about text). A nil *env is the typed recovery pass: a recovered row joins nothing and carries no
// account.
type env struct {
	Account       string
	peers         *peerCache
	contacts      *keySet
	contactsState string
	stats         counters

	media          *mediaCache
	embeds         *embedCache
	refKeys        *refSet
	schemaPartial  bool
	lookupNoted    bool
	unreferenced   int64
	unrefUndecided bool
	refsIncomplete bool // a live t7 value cell was not an entry, or a live entry stopped before its refs (T6d)

	reads      *readCache
	readsState string // "" when t14 is read by rowid, else the read_state of every lookup (ruling F8)
	readNoted  bool

	aboutState string // "" when t18 is read by rowid, else the about_state of every contact (plan 4I6c Task 11)
	aboutNoted bool   // an about lookup that failed, or a t18 that differs, was noted
}

// newEnv is the env of one live run: its peer, media, embedding and read-state caches charge b (the media and
// embedding caches keep at most mediaCap entries each) and count their lookups in the env's counters; its set of
// named t6 keys charges b.
func newEnv(account string, b postbox.Budget, mediaCap int) *env {
	e := &env{Account: account, stats: newCounters()}
	e.peers = newPeerCache(b, &e.stats.peerGets)
	e.media = newCache[resolved](b, mediaCap)
	e.embeds = newCache[embedding](b, mediaCap)
	e.refKeys = newRefSet(b)
	e.reads = newReadCache(b)
	return e
}

// release frees what the env's caches and its set of named keys charged.
func (e *env) release() {
	if e == nil {
		return
	}
	e.peers.release()
	e.media.release()
	e.embeds.release()
	e.refKeys.release()
	e.reads.release()
}

// The fixed values of the message mapping (design 10.1).
const (
	channelTelegram = "telegram"
	timeBasisSched  = "scheduled"
	senderAbsent    = "absent"
	keyMalformed    = "malformed"
	peerMax         = "max"
	peerNonCanon    = "non-canonical"
	peerUnknownNS   = "unknown-namespace"
)

// namespaceLabel is the name facts.tsv gives a message namespace (namespace.message.<n>, design 4.4), "" for a
// namespace it names not.
func namespaceLabel(ns int32) string {
	switch ns {
	case 0:
		return namespaceMessage0
	case 1:
		return namespaceMessage1
	case 2:
		return namespaceMessage2
	case 3:
		return namespaceMessage3
	case 4:
		return namespaceMessage4
	case 5:
		return namespaceMessage5
	case 6:
		return namespaceMessage6
	case 7:
		return namespaceMessage7
	case 8:
		return namespaceMessage8
	case 9:
		return namespaceMessage9
	case 10:
		return namespaceMessage10
	}
	return ""
}

// peerNamespaceLabel is the name facts.tsv gives a peer namespace (namespace.peer.<n>; 7 is empty), "" for one it
// names not (ruling T5p).
func peerNamespaceLabel(ns int32) string {
	switch ns {
	case 0:
		return namespacePeer0
	case 1:
		return namespacePeer1
	case 2:
		return namespacePeer2
	case 3:
		return namespacePeer3
	case 7:
		return namespacePeer7
	}
	return ""
}

// scheduledNS says a message namespace holds messages waiting to be sent (scheduled or quick reply, 3-6): their key
// timestamp is not a send time (Review Focus 5).
func scheduledNS(ns int32) bool { return ns >= 3 && ns <= 6 }

// messageColumns are the two columns of t7 (design 4.3: key BLOB PRIMARY KEY, value BLOB).
func messageColumns() []parse.ColumnSpec {
	return []parse.ColumnSpec{{Name: "key", Required: true, Affinity: "blob"}, {Name: "value", Required: true, Affinity: "blob"}}
}

// messageMapping is the mapping of t7: one record per row (design 10.1; ruling B5: the mapping is total). Every row
// first returns the store check's answer (P8, B4), before any decode. A nil e is the typed recovery pass.
func messageMapping(e *env, tab typeTable, s siteTable, sc *storeCheck) parse.TableMapping {
	return parse.TableMapping{Table: tableMessages, Columns: messageColumns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		if err := sc.check(m); err != nil {
			return nil, err
		}
		return mapMessage(m, row, e, tab, s, sc)
	}}
}

// budgetOf is the job budget a decode charges, nil when the context has none (every decode is then budget).
func budgetOf(m parse.MapContext) postbox.Budget {
	if in := m.Input(); in != nil && in.Budget != nil {
		return in.Budget
	}
	return nil
}

// blobCell reads a BLOB cell: the bytes and "" when it holds one; else null, type-mismatch (a value of another
// class) or undecided (a cell the database does not vouch for: unread, clipped, lost, ...).
func blobCell(row parse.Row, col int) ([]byte, string) {
	switch {
	case col < 0 || !rowrun.StateOf(row, col).Known():
		return nil, fieldUndecided
	case row.IsNull(col):
		return nil, cellNull
	}
	if b, ok := row.Blob(col); ok {
		return b, ""
	}
	return nil, fieldTypeMismatch
}

// valueCellRaw states a t7 value cell that holds no BLOB (ruling T7a): raw.entry_state is null, type-mismatch or
// undecided; entry_len is stated whenever the stored length of a text or blob is known, entry_sha256 whenever its
// bytes were read whole.
func valueCellRaw(raw map[string]any, row parse.Row, col int, state string) {
	raw["entry_state"] = state
	r, ok := row.(sqlitedb.Row)
	if !ok || col < 0 {
		return
	}
	v := r.Value(col)
	if v.Kind != sqlitefile.KindText && v.Kind != sqlitefile.KindBlob {
		return
	}
	raw["entry_len"] = v.Len
	if !v.Omitted && !v.Clipped && !v.Unread && int64(len(v.Bytes)) == v.Len {
		raw["entry_sha256"] = sha256Hex(v.Bytes)
	}
}

// keyRaw states the message key (design 4.4, 10.1, 11): its parts, the namespace's label and time basis, the peer
// split (raw.peer, or raw.peer_state max | non-canonical; a canonical peer of a namespace above 3 is labelled from
// facts, or unknown-namespace, T5p) and the timestamp's status. A key that is not 20 bytes is raw.key_state
// malformed with none of them (so is a NULL key or one of another class); an unreadable key cell is undecided.
func keyRaw(raw map[string]any, b []byte, cellState string) (postbox.MessageKey, bool) {
	if cellState == fieldUndecided {
		raw["key_state"] = fieldUndecided
		return postbox.MessageKey{}, false
	}
	k, err := postbox.ParseMessageKey(b)
	if cellState != "" || err != nil {
		raw["key_state"] = keyMalformed
		return postbox.MessageKey{}, false
	}
	raw["timestamp"] = int64(k.Timestamp)
	if k.Namespace == 3 || k.Namespace == 4 {
		raw["time_basis"] = timeBasisSched
	}
	keyParts(raw, postbox.IndexKey{PeerID: k.PeerID, Namespace: k.Namespace, ID: k.ID})
	return k, true
}

// keyParts states the parts of a message's identity that need no timestamp: the peer, the namespace with its label and
// the id, as keyRaw words them.
func keyParts(raw map[string]any, k postbox.IndexKey) {
	raw["peer_packed"] = k.PeerID
	raw["namespace"] = int64(k.Namespace)
	raw["id"] = int64(k.ID)
	if l := namespaceLabel(k.Namespace); l != "" {
		raw["namespace_label"] = l
	}
	p := postbox.SplitPeerID(k.PeerID)
	switch {
	case p.Max:
		raw["peer_state"] = peerMax
	case !p.Canonical:
		raw["peer_state"] = peerNonCanon
	default:
		raw["peer"] = map[string]any{"namespace": int64(p.Namespace), "id": p.ID}
		if p.Namespace > 3 {
			if l := peerNamespaceLabel(p.Namespace); l != "" {
				raw["peer_namespace_label"] = l
			} else {
				raw["peer_state"] = peerUnknownNS
			}
		}
	}
}

// keyTime is Record.Time from the key timestamp (design 10.1, 10.5, P12): Unix seconds while unitKeyTimestamp is
// seconds, through rowrun.Seconds; a sentinel (0, -1) or a value outside 1970-2100 states raw.timestamp_status and
// gives none; another unit keeps it raw with raw.timestamp_unit unestablished.
func keyTime(raw map[string]any, k postbox.MessageKey) *records.Time {
	inst := rowrun.Seconds(int64(k.Timestamp))
	switch {
	case inst.Status != ts.StatusValid:
		raw["timestamp_status"] = inst.Status.String()
	case unitKeyTimestamp != "seconds":
		raw["timestamp_unit"] = "unestablished"
	default:
		return &records.Time{T: inst.T, Basis: records.BasisUTC}
	}
	return nil
}

// directionOf is design 10.1: flags bit 4 (Incoming) set is in, clear is out; flags not read is unknown.
func directionOf(r entryRead) string {
	switch {
	case !r.read(postbox.FFlags):
		return message.DirUnknown
	case r.en.Flags&flagIncoming != 0:
		return message.DirIn
	}
	return message.DirOut
}

// statusOf is design 10.1 and Review Focus 5: out is failed (Failed), queued (Unsent or Sending, or a scheduled or
// quick-reply namespace 3-6, whose message waits to be sent), else sent; in is received; unknown is unknown.
func statusOf(dir string, flags uint32, k postbox.MessageKey, keyOK bool) string {
	switch dir {
	case message.DirIn:
		return message.StatusReceived
	case message.DirOut:
		switch {
		case flags&flagFailed != 0:
			return message.StatusFailed
		case flags&(flagUnsent|flagSending) != 0, keyOK && scheduledNS(k.Namespace):
			return message.StatusQueued
		}
		return message.StatusSent
	}
	return message.StatusUnknown
}

// kindOf is design 10.1: unknown until the media refs were read; a TelegramMediaAction is system; with no decoded
// action, an action item not decoded or whose raw value is unreadable leaves the kind unknown (it may be a phone call,
// fix round 1 of Task 9); any embedded or referenced media is media; else text.
func kindOf(r entryRead, md mediaOut) string {
	switch {
	case !r.read(postbox.FMediaRefs):
		return message.KindUnknown
	case md.hasAction:
		return message.KindSystem
	case md.actionUndecided:
		return message.KindUnknown
	case len(r.en.Media) > 0 || len(r.en.MediaRefs) > 0:
		return message.KindMedia
	}
	return message.KindText
}

// threadOf is the thread of a key (design 10.2): the stored packed peer id in decimal; group for a canonical peer of
// namespace 1 or 2, false for 0 and 3, absent otherwise. The title is the t2 join's (dialogOf).
func threadOf(k postbox.MessageKey) *message.Thread {
	th := &message.Thread{ID: strconv.FormatInt(k.PeerID, 10)}
	if p := postbox.SplitPeerID(k.PeerID); !p.Max && p.Canonical && p.Namespace <= 3 {
		g := p.Namespace == 1 || p.Namespace == 2
		th.Group = &g
	}
	return th
}

// mediaRefsRaw states raw.media_refs of a phone call (the first maxItems {namespace, id}) and media_ref_state
// not-resolved: a call resolves no referenced media.
func mediaRefsRaw(raw map[string]any, refs []postbox.MediaRef) {
	if len(refs) == 0 {
		return
	}
	list := make([]any, 0, min(len(refs), maxItems))
	for _, r := range refs[:min(len(refs), maxItems)] {
		list = append(list, map[string]any{"namespace": int64(r.Namespace), "id": r.ID})
	}
	raw["media_refs"] = list
	raw["media_ref_state"] = "not-resolved"
}

// setBodyFields states what CleanText did to the text (C4; restated from androidtelegram/message.go, F29).
func setBodyFields(msg *message.Message, raw []byte) string {
	cl := common.CleanText(raw, maxBody)
	if len(cl.Flags) > 0 {
		msg.BodyFlags = cl.Flags
	}
	if cl.Truncated {
		t, n := true, int64(cl.TotalBytes)
		msg.BodyTruncated, msg.BodyTotalBytes = &t, &n
	}
	if cl.RawB64 != "" || cl.RawSHA256 != "" {
		n := int64(cl.RawLen)
		msg.BodyRawB64, msg.BodyRawSHA256, msg.BodyRawLen = cl.RawB64, cl.RawSHA256, &n
	}
	if cl.Text != "" {
		msg.TextSource = message.TextSourceText
	}
	return cl.Text
}

// mapMessage turns one t7 row into its message record (design 10.1, 11), or into its call when the entry holds a
// phone-call action (design 10.3, callOf): the key with its parts, label and time; the
// entry with its state (a stop keeps every field read before it and nothing after); the attributes and media with
// their states, the attachments, the reply, edit and autoremove values, and for a message the entities and reactions
// read through their pinned sites (s, plan 4I6b Task 7); direction, kind, status, guid and the text as
// Body; the participants, the thread title and the join states of the t2 peer join (participantsOf; the typed pass, a
// nil e, joins nothing, and states raw.live_key_state, noting a failed lookup once on sc). Every decode charges the job
// budget and is freed before the mapping returns; a refused charge of a poll's voter join (plan 4I6c Task 10, ruling
// T6c) or a refused budget at any read past the entry (plan 4I6c ruling T11b) is returned, fatal to the run, and the
// row gives no record. The entry's own decode keeps its stated word (entry_state budget).
func mapMessage(m parse.MapContext, row parse.Row, e *env, tab typeTable, s siteTable, sc *storeCheck) ([]records.Record, error) {
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{}
	if fl := rowrun.DamageFlags(row); fl != nil {
		raw["row_flags"] = fl
	}
	if e != nil {
		raw["account"] = e.Account
	}
	kb, kst := blobCell(row, m.Column(tableMessages, "key"))
	k, keyOK := keyRaw(raw, kb, kst)
	if e == nil {
		// the typed pass: the row's liveness by its own key against live t7 (design 13, P10); a key cell that holds
		// no BLOB cannot be looked up
		raw["live_key_state"] = liveKeyUndecided
		if kst == "" {
			live, err := liveKeyState(m, sc, kb)
			if err != nil {
				return nil, err
			}
			raw["live_key_state"] = live
		}
	}
	var tm *records.Time
	if keyOK {
		tm = keyTime(raw, k)
	}

	bud := budgetOf(m)
	o := postboxOpts(bud)
	j := joins{m: m, tab: tab, e: e}
	var r entryRead
	var items []item
	var md mediaOut
	var times []records.NamedTime
	vb, vst := blobCell(row, m.Column(tableMessages, "value"))
	if vst != "" {
		// the value cell is not an entry (ruling T7a): its state is the entry's, with what is known of its bytes
		valueCellRaw(raw, row, m.Column(tableMessages, "value"), vst)
		r.en.Done = postbox.FType // nothing of the entry was read
		if e != nil {
			e.refsIncomplete = true // the keys this message names are unknown (ruling T6d)
		}
	} else {
		raw["entry_len"] = int64(len(vb))
		raw["entry_sha256"] = sha256Hex(vb)
		if e != nil {
			e.stats.entryDecodes++
		}
		r.en, r.err = postbox.ReadMessageEntry(vb, o)
		defer func() {
			if bud != nil {
				bud.Free(r.en.Charged())
			}
		}()
		entryRaw(raw, r)
		if r.read(postbox.FForward) && r.en.Forward != nil {
			if err := forwardRaw(raw, r.en.Forward, j); err != nil {
				return nil, err
			}
		}
		attrs, avals := readItems(r.en.Attributes, tab, o)
		media, mvals := readItems(r.en.Media, tab, o)
		defer func() {
			for _, v := range append(avals, mvals...) {
				v.Release()
			}
		}()
		itemList(raw, "attributes", attrs)
		entries := itemList(raw, "media", media)
		items = append(attrs, media...)
		if e != nil {
			for _, it := range items {
				e.stats.countItem(it)
			}
		}
		if times, err = mapAttributes(raw, attrs, j); err != nil {
			return nil, err // a refused budget (plan 4I6c ruling T11b)
		}
		dc := detailCtx{tab: tab, s: s, j: j, raw: raw, label: "media", b: bud}
		if md, err = mapMedia(raw, media, entries, dc); err != nil {
			return nil, err // a refused budget, or a refused charge of a poll's voter join (plan 4I6c rulings T6c, T11b)
		}
		if e != nil && !r.read(postbox.FMediaRefs) {
			e.refsIncomplete = true // the keys this message names are unknown (ruling T6d)
		}
		if _, call := md.phoneCall(); call {
			mediaRefsRaw(raw, r.en.MediaRefs) // a call carries none of the message-level mappings (plan 4I6b P5)
			nameRefs(e, r.en.MediaRefs)       // yet the t6 rows it names are referenced (ruling T6d)
		} else {
			dc.label = "media_refs"
			ratts, err := resolveRefs(m, raw, k, keyOK, r.en.MediaRefs, e, dc)
			if err != nil {
				return nil, err
			}
			// a resolved file is an attachment as an embedded one, after the embedded ones (design 6.4)
			md.addAttachments(raw, ratts)
			// the site-typed attributes (design 6.3, 6.6, 6.7): a message's, never a call's (plan 4I6b P5)
			if err := entitiesRaw(raw, attrs, s, j); err != nil {
				return nil, err
			}
			if err := reactionsRaw(raw, attrs, s, j); err != nil {
				return nil, err
			}
		}
		entryState(raw, r, items)
	}

	dir := directionOf(r)
	if act, ok := md.phoneCall(); ok {
		// a phone-call action is one call and no message (design 10.3, 4I4 Q6): no participant or thread join
		c, end, err := callOf(k, keyOK, dir, tm, act, raw)
		if err != nil {
			return nil, err
		}
		c.Raw = raw
		return []records.Record{{
			Type: call.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator,
			Range: &place.Range, Time: tm, TimeEnd: end,
			Summary: call.Summary(c.Direction, c.Outcome, c.Address), Payload: c.Payload(),
		}}, nil
	}
	read, err := readRaw(m, raw, k, keyOK, dir, e) // a message's read state (plan 4I6b Task 10); a call takes none
	if err != nil {
		return nil, err
	}
	msg := message.Message{
		Channel: channelTelegram, Direction: dir, Kind: kindOf(r, md),
		Status:      statusOf(dir, r.en.Flags, k, keyOK),
		Attachments: md.atts,
		Locations:   locationsOf(raw),
		Read:        read,
	}
	if keyOK {
		msg.GUID = strconv.FormatInt(int64(k.Namespace), 10) + ":" + strconv.FormatInt(int64(k.ID), 10)
		msg.Thread = threadOf(k)
	}
	parts, unknown, err := participantsOf(raw, k, keyOK, msg.Thread, r, dir, j)
	if err != nil {
		return nil, err
	}
	msg.Participants, msg.ParticipantsUnknown = parts, unknown
	if msg.Participants == nil {
		msg.Participants = []message.Participant{}
	}
	counterparty := ""
	if len(parts) > 0 {
		counterparty = parts[0].Address
	}
	body := ""
	if r.read(postbox.FText) {
		body = setBodyFields(&msg, r.en.Text)
	}
	msg.Raw = raw
	ch := channelTelegram
	if secretDialog(k, keyOK) {
		ch += " secret"
	}
	return []records.Record{{
		Type: message.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator,
		Range: &place.Range, Time: tm, Times: times, Body: body,
		Summary: message.Summary(ch, dir, counterparty, body),
		Payload: msg.Payload(),
	}}, nil
}
