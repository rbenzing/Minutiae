package iostelegram

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"

	"github.com/rbenzing/minutiae/internal/decode/fts5"
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/decode/ts"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// maxItems is the cap of raw.attributes and raw.media (plan "State vocabularies"): the list is cut there, with
// <list>_total always and <list>_truncated when cut; every item past it is still read, counted and mapped.
const maxItems = 64

// The classes the message mapping reads by name (design 4.8). A class is named only by the type table, never by the
// keys an object holds.
const (
	classReply      = "ReplyMessageAttribute"
	classEdited     = "EditedMessageAttribute"
	classAutoremove = "AutoremoveTimeoutMessageAttribute"
	classFile       = "TelegramMediaFile"
	classFileAttr   = "TelegramMediaFileAttribute"
	classAction     = "TelegramMediaAction"
)

// item is one attribute or embedded media object of an entry: its index in its list, its class when the table names
// it, its state, its hash (HasHash false when the value is too short to hold one) and, when decoded, its root view.
type item struct {
	Index        int
	Class, State string
	Hash         uint32
	HasHash      bool
	Obj          postbox.Object
}

// readItems checks every object of b with ReadRoot (nothing is materialised until a mapping asks for a key, B10) and
// returns the items and the values to release (the caller releases them once the row is mapped). The state of an
// item is decoded for a named class read whole, else the table's word (unknown-class, ambiguous, sealed), else the
// stop's word; a stopped item keeps its hash and class name.
func readItems(b [][]byte, tab typeTable, o postbox.Opts) ([]item, []*postbox.Value) {
	out := make([]item, 0, len(b))
	var vals []*postbox.Value
	for i, v := range b {
		val, root, err := postbox.ReadRoot(v, o)
		if val != nil {
			vals = append(vals, val)
		}
		it := item{Index: i}
		// the hash of the root object whenever its bytes are there (bytes 3-6 after the field "_" of type Object)
		if len(v) >= 7 && v[0] == 1 && v[1] == '_' && v[2] == byte(postbox.TObject) {
			it.Hash, it.HasHash = binary.LittleEndian.Uint32(v[3:]), true
		}
		var st string
		if it.HasHash {
			it.Class, st = tab.classOf(it.Hash)
		}
		switch {
		case err != nil:
			it.State = errState(err)
		case st != "":
			it.State = st
		default:
			it.State, it.Obj = stateDecoded, root
		}
		out = append(out, it)
	}
	return out, vals
}

// itemEntry is the raw form of an item: {index, class (only when named), hash, state}.
func itemEntry(it item) map[string]any {
	e := map[string]any{"index": int64(it.Index), "state": it.State}
	if it.HasHash {
		e["hash"] = fmt.Sprintf("0x%08x", it.Hash)
	}
	if it.Class != "" {
		e["class"] = it.Class
	}
	return e
}

// itemList states raw.<key> (the first maxItems entries), <key>_total and <key>_truncated for a non-empty list; it
// returns the listed entries for the media extras: at most maxItems, an entry past the cap is never built (final
// review F4).
func itemList(raw map[string]any, key string, items []item) []map[string]any {
	if len(items) == 0 {
		return nil
	}
	entries := make([]map[string]any, min(len(items), maxItems))
	list := make([]any, len(entries))
	for i, it := range items[:len(entries)] {
		entries[i] = itemEntry(it)
		list[i] = entries[i]
	}
	raw[key] = list
	raw[key+"_total"] = int64(len(items))
	if len(items) > maxItems {
		raw[key+"_truncated"] = true
	}
	return entries
}

// The field states of a mapped key (plan "State vocabularies", rulings Q13, T2c1, T5v1, T5s): copies that differ are
// conflict and give no value; a key whose uniqueness or presence the view cannot decide (a stopped value, a sealed
// object, a failed read) is undecided and gives no value; a key of another wire type is type-mismatch.
const (
	fieldConflict     = "conflict"
	fieldUndecided    = "undecided"
	fieldAbsent       = "absent" // siteField: no copy of the field is stored (another type alone included)
	fieldTypeMismatch = "type-mismatch"
)

// budgetRefused says err is a refused budget (plan 4I6c ruling T11b): a charge the postbox view, the job budget or the
// page reader refused, or a database given no budget. A refusal is a limit of the run, not a property of the evidence:
// wherever it is met the mapping returns it, fatal to the run, and states nothing for it (never undecided, never a
// note). Two refusals are stated instead: the decoder's word budget of a whole entry, item or t2 value (errState), and
// the run-wide t6_unreferenced note left undecided by a refused named-key charge (refSet), a note, not a record value.
func budgetRefused(err error) bool {
	return errors.Is(err, postbox.ErrNoBudget) || errors.Is(err, parse.ErrBudget) ||
		errors.Is(err, sqlitefile.ErrBudget) || errors.Is(err, sqlitedb.ErrNoBudget) || errors.Is(err, fts5.ErrNoBudget)
}

// budgetErr is the fatal error of a refused budget at site (plan 4I6c rulings T11b, T11c): it wraps parse.ErrBudget, so
// the host gives the memory-budget reason and a hostile-input check accepts it, as well as err itself (a decoder's own
// sentinel, postbox.ErrNoBudget among them, stays visible). An err that already wraps parse.ErrBudget is wrapped once.
func budgetErr(site string, err error) error {
	if errors.Is(err, parse.ErrBudget) {
		return fmt.Errorf("%s: %s: %w", Name, site, err)
	}
	return fmt.Errorf("%s: %s: %w: %w", Name, site, parse.ErrBudget, err)
}

// refusedKey is the fatal error of a read of key the budget refused (plan 4I6c ruling T11b), naming the key.
func refusedKey(key string, err error) error {
	return budgetErr(fmt.Sprintf("a refused budget reading key %q", key), err)
}

// elemOf is element i of the array field f: failed when the view cannot give it (a seek past the step budget, a
// recovered panic); a refused budget is the fatal error naming the element (plan 4I6c ruling T11b).
func elemOf(f postbox.Field, i int) (el postbox.Field, failed bool, err error) {
	el, err = f.Elem(i)
	switch {
	case budgetRefused(err):
		return postbox.Field{}, true, budgetErr(fmt.Sprintf("a refused budget reading element %d of key %q", i, f.Key), err)
	case err != nil:
		return postbox.Field{}, true, nil
	}
	return el, false, nil
}

// lookup reads key of type t from o through the find-by-key view: ok with the field when every copy agrees, else
// absent (state "") or the field state. Nothing else of o is materialised. The error is a refused budget (plan 4I6c
// ruling T11b).
func lookup(o postbox.Object, key string, t postbox.Type) (postbox.Field, string, bool, error) {
	f, _, st, ok, err := find(o, key, t)
	if !ok {
		return postbox.Field{}, st, false, err
	}
	return f, st, ok, nil
}

// find is lookup that also returns the view's Found state (Undecided for a failed read) and, on type-mismatch, the
// field as found (its Type says which wire type it holds). A refused budget is the error, with no state (plan 4I6c
// ruling T11b).
func find(o postbox.Object, key string, t postbox.Type) (postbox.Field, postbox.Found, string, bool, error) {
	f, found, err := o.Find(key)
	switch {
	case budgetRefused(err):
		return postbox.Field{}, postbox.Undecided, "", false, refusedKey(key, err)
	case err != nil:
		return postbox.Field{}, postbox.Undecided, fieldUndecided, false, nil
	case found == postbox.Absent:
		return postbox.Field{}, found, "", false, nil
	case found == postbox.Conflict:
		return postbox.Field{}, found, fieldConflict, false, nil
	case found == postbox.Unique || found == postbox.Agree:
		if f.Type != t {
			return f, found, fieldTypeMismatch, false, nil
		}
		return f, found, "", true, nil
	}
	return postbox.Field{}, found, fieldUndecided, false, nil // Undecided, UniquenessUndecided
}

// lookupInto is lookup that states a field state at raw[stateKey] (absent states nothing).
func lookupInto(raw map[string]any, stateKey string, o postbox.Object, key string, t postbox.Type) (postbox.Field, bool, error) {
	f, st, ok, err := lookup(o, key, t)
	if st != "" {
		raw[stateKey] = st
	}
	return f, ok, err
}

// attrOut collects what the attributes give: the raw values by key and the edit time.
type attrOut struct {
	raw   map[string]any
	times []records.NamedTime
}

// timeEdited is the Times kind of a message's edit time.
const timeEdited = "edited"

// attrKey is the raw key a mapped attribute class gives ("" for a class the mapping does not read).
func attrKey(class string) string {
	switch class {
	case classReply:
		return "reply_to"
	case classEdited:
		return "edit_date"
	case classAutoremove:
		return "autoremove"
	}
	return ""
}

// mapAttributes maps the attributes (design 4.8, 10.1): ReplyMessageAttribute to raw.reply_to,
// EditedMessageAttribute to raw.edit_date and edit_hidden (Times.edited while unitEditDate is seconds),
// AutoremoveTimeoutMessageAttribute to raw.autoremove. No copy is ever picked (rulings Q13, T2c1): when an attribute of
// a mapped class was not decoded (its value could differ), the key is raw.<key>_state undecided with no value and no
// time; two decoded attributes of one class that map to different values are raw.<key>_state conflict with none. The
// error is a refused budget, naming the attribute's class (plan 4I6c ruling T11b).
func mapAttributes(raw map[string]any, items []item, j joins) ([]records.NamedTime, error) {
	got := map[string]attrOut{}
	state := map[string]string{}
	for _, it := range items {
		key := attrKey(it.Class)
		if key == "" {
			continue
		}
		if it.State != stateDecoded {
			state[key] = fieldUndecided
			continue
		}
		var o attrOut
		var err error
		switch it.Class {
		case classReply:
			o, err = replyOf(it.Obj, j)
		case classEdited:
			o, err = editOf(it.Obj)
		default:
			o, err = autoremoveOf(it.Obj)
		}
		if err != nil {
			return nil, fmt.Errorf("the %s: %w", it.Class, err)
		}
		// fmt prints maps in key order, so two outputs print alike exactly when they state the same values
		if prev, seen := got[key]; seen && state[key] == "" && fmt.Sprint(prev.raw, prev.times) != fmt.Sprint(o.raw, o.times) {
			state[key] = fieldConflict
		}
		got[key] = o
	}
	for key, st := range state {
		raw[key+"_state"] = st
	}
	var times []records.NamedTime
	for key, o := range got {
		if state[key] != "" {
			continue
		}
		for k, v := range o.raw {
			raw[k] = v
		}
		times = append(times, o.times...)
	}
	return times, nil
}

// replyOf is raw.reply_to of a ReplyMessageAttribute: i holds the namespace in its low 32 bits and the id above them,
// p the peer (design 4.8).
func replyOf(o postbox.Object, j joins) (attrOut, error) {
	out := attrOut{raw: map[string]any{}}
	i, ok, err := lookupInto(out.raw, "reply_to_state", o, "i", postbox.TInt64)
	if err != nil {
		return attrOut{}, err
	}
	p, pok, err := lookupInto(out.raw, "reply_to_peer_state", o, "p", postbox.TInt64)
	if err != nil || !ok {
		return out, err
	}
	rt := map[string]any{"namespace": int64(int32(uint32(i.Int))), "id": i.Int >> 32} //nolint:gosec // G115: the low 32 bits as the app reads them
	if pok {
		if err := peerInto(rt, "peer", "peer", p.Int, j); err != nil {
			return attrOut{}, err
		}
	}
	out.raw["reply_to"] = rt
	return out, nil
}

// editOf is raw.edit_date and edit_hidden of an EditedMessageAttribute, and Times.edited from d while unitEditDate is
// seconds (P12): a sentinel or out-of-range d states raw.edit_date_status and gives no time (as
// androidtelegram/message.go editTime).
func editOf(o postbox.Object) (attrOut, error) {
	out := attrOut{raw: map[string]any{}}
	d, ok, err := lookupInto(out.raw, "edit_date_state", o, "d", postbox.TInt32)
	if err != nil {
		return attrOut{}, err
	}
	if ok {
		out.raw["edit_date"] = d.Int
		inst := rowrun.Seconds(d.Int)
		switch {
		case inst.Status != ts.StatusValid:
			out.raw["edit_date_status"] = inst.Status.String()
		case unitEditDate == "seconds":
			out.times = []records.NamedTime{{Kind: timeEdited, Time: records.Time{T: inst.T, Basis: records.BasisUTC}}}
		default:
			out.raw["edit_date_unit"] = "unestablished"
		}
	}
	h, ok, err := lookupInto(out.raw, "edit_hidden_state", o, "h", postbox.TInt32)
	if ok {
		out.raw["edit_hidden"] = h.Int != 0
	}
	return out, err
}

// autoremoveOf is raw.autoremove of an AutoremoveTimeoutMessageAttribute: the timeout and the countdown start, raw
// only, each with its unit from facts.tsv (design 10.5).
func autoremoveOf(o postbox.Object) (attrOut, error) {
	out := attrOut{raw: map[string]any{}}
	ar := map[string]any{}
	t, ok, err := lookupInto(out.raw, "autoremove_timeout_state", o, "t", postbox.TInt32)
	if err != nil {
		return attrOut{}, err
	}
	if ok {
		ar["timeout"], ar["timeout_unit"] = t.Int, unitAutoremoveTimeout
	}
	c, ok, err := lookupInto(out.raw, "autoremove_countdown_state", o, "c", postbox.TInt32)
	if err != nil {
		return attrOut{}, err
	}
	if ok {
		ar["countdown"], ar["countdown_unit"] = c.Int, unitAutoremoveCountdown
	}
	if len(ar) > 0 {
		out.raw["autoremove"] = ar
	}
	return out, nil
}

// mediaOut is what the embedded media give: the attachments and the first decoded TelegramMediaAction with a raw
// value (its object and that value), if any.
type mediaOut struct {
	atts      []message.Attachment
	attsTotal int64 // the attachments in all, listed or past the cap
	action    postbox.Object
	actionRaw int64
	hasAction bool
	// actionUndecided: a TelegramMediaAction item was not decoded, or its _rawValue could not be read; with no
	// decoded action, whether the row is a phone call (and its kind) is undecided
	actionUndecided bool
}

// mapMedia maps the decoded media items (design 10.1): a TelegramMediaFile is an attachment (fileAttachment) whose
// values are also stated on its raw entry; a TelegramMediaAction states its _rawValue on its raw entry as action; any
// other class states its detail (mediumDetail, plan 4I6b Task 8) on its raw entry, a poll its rows in raw.poll_options
// and raw.poll_recent_voters (media_list media, plan 4I6c P6). dc.label is "media". entries holds
// the listed items only (itemList: the first maxItems), so an item past the cap states nothing on a raw entry, yet
// every item is still read: an action past the cap still decides the call, a file past it is still counted. The
// attachments are cut at maxItems with raw.attachments_total always and raw.attachments_truncated when cut (final
// review F4: every cap is counted). The error is a refused budget (plan 4I6c ruling T11b) or a poll's refused charge
// of its voter join (ruling T6c), fatal to the run.
func mapMedia(raw map[string]any, items []item, entries []map[string]any, dc detailCtx) (mediaOut, error) {
	var out mediaOut
	for i, it := range items {
		if it.State != stateDecoded {
			out.actionUndecided = out.actionUndecided || it.Class == classAction
			continue
		}
		switch it.Class {
		case classAction:
			rv, st, ok, err := lookup(it.Obj, "_rawValue", postbox.TInt32)
			switch {
			case err != nil:
				return mediaOut{}, fmt.Errorf("the %s: %w", classAction, err)
			case ok:
				if i < len(entries) {
					entries[i]["action"] = rv.Int
				}
				if !out.hasAction {
					out.action, out.actionRaw, out.hasAction = it.Obj, rv.Int, true
				}
			case st != "":
				if i < len(entries) {
					entries[i]["action_state"] = st
				}
				out.actionUndecided = true
			}
		default:
			if it.Class != classFile && i >= len(entries) {
				continue // past the cap only a file is still read (it is still counted)
			}
			extra, polls, err := mediumDetail(it, dc)
			if err != nil {
				return mediaOut{}, err // a refused budget, fatal to the run (plan 4I6c rulings T6c, T11b)
			}
			if i < len(entries) {
				maps.Copy(entries[i], extra)
				polls.put(raw, "media", i) // a poll's rows (plan 4I6c P6)
			}
			if it.Class != classFile {
				continue
			}
			if a := fileAttachment(extra); a.Mime != "" || a.Size != nil || a.Name != "" {
				out.attsTotal++
				if len(out.atts) < maxItems {
					out.atts = append(out.atts, a)
				}
			}
		}
	}
	out.stateTotals(raw)
	return out, nil
}

// stateTotals states raw.attachments_total whenever there is an attachment and raw.attachments_truncated past the cap.
func (o *mediaOut) stateTotals(raw map[string]any) {
	if o.attsTotal > 0 {
		raw["attachments_total"] = o.attsTotal
		if o.attsTotal > maxItems {
			raw["attachments_truncated"] = true
		}
	}
}

// addAttachments appends the attachments of resolved media refs after the embedded ones (design 6.4), under the same
// cap and count.
func (o *mediaOut) addAttachments(raw map[string]any, atts []message.Attachment) {
	for _, a := range atts {
		o.attsTotal++
		if len(o.atts) < maxItems {
			o.atts = append(o.atts, a)
		}
	}
	o.stateTotals(raw)
}

// fileDetail is the raw entry additions of a TelegramMediaFile (design 4.8, 10.1): mime from mt (an identifier, never
// cut), size from s64, or from s when s64 is absent, and the name of its one FileName attribute: its values (mime,
// size as stored, name) and its states (mime_state with mime_len and mime_sha256, size_state, file_name_state:
// conflict for two names, type-mismatch or undecided when the at list cannot give one), so the states of one file
// never overwrite another's (ruling T7d). A cleaned name is named nameFlag in raw.text_flags. Nothing is ever a
// source_ref. The error is a refused budget (plan 4I6c ruling T11b).
func fileDetail(raw map[string]any, nameFlag string, o postbox.Object, tab typeTable) (map[string]any, error) {
	extra := map[string]any{}
	mt, ok, err := lookupInto(extra, "mime_state", o, "mt", postbox.TString)
	if err != nil {
		return nil, err
	}
	if ok {
		if s, ok := ident(extra, "mime", mt.Bytes); ok && s != "" {
			extra["mime"] = s
		}
	}
	size, hasSize := int64(0), false
	s64, st, ok, err := lookup(o, "s64", postbox.TInt64)
	switch {
	case err != nil:
		return nil, err
	case ok:
		size, hasSize = s64.Int, true
	case st != "":
		extra["size_state"] = st
	default:
		s, ok, err := lookupInto(extra, "size_state", o, "s", postbox.TInt32)
		if err != nil {
			return nil, err
		}
		if ok {
			size, hasSize = s.Int, true
		}
	}
	if hasSize {
		extra["size"] = size
	}
	names, st, err := fileNames(o, tab)
	if err != nil {
		return nil, err
	}
	switch {
	case st != "":
		extra["file_name_state"] = st
	case len(names) == 1:
		if n := cleanInto(raw, nameFlag, names[0], maxName); n != "" {
			extra["name"] = n
		}
	case len(names) > 1:
		extra["file_name_state"] = fieldConflict
	}
	return extra, nil
}

// fileAttachment is the attachment of a file's raw entry additions (fileDetail): its mime, its size when not negative
// (the contract's size is never negative; a negative stored size stays on the raw entry only) and its name.
func fileAttachment(extra map[string]any) message.Attachment {
	var a message.Attachment
	a.Mime, _ = extra["mime"].(string)
	a.Name, _ = extra["name"].(string)
	if size, ok := extra["size"].(int64); ok && size >= 0 {
		a.Size = &size
	}
	return a
}

// fileNames are the distinct names of the FileName attributes of a file's at list (kind fileAttrKindFileName, the
// name in fn), in order. The state says why the list gives no name (fix round 1 I3): the state of the at key;
// undecided for an element that cannot be read or is sealed (its body is never read, so its class is unknown); for a
// FileName attribute, type-mismatch when its t or fn has another wire type, undecided when either is undecidable,
// conflict when fn's copies differ. The first such element decides. The error is a refused budget (plan 4I6c ruling
// T11b).
func fileNames(o postbox.Object, tab typeTable) ([][]byte, string, error) {
	at, st, ok, err := lookup(o, "at", postbox.TObjectArray)
	if !ok {
		return nil, st, err
	}
	var names [][]byte
	for i := range at.Count {
		el, failed, err := elemOf(at, i)
		if err != nil {
			return nil, "", err
		}
		if failed || el.Obj.Sealed {
			return nil, fieldUndecided, nil
		}
		if name, _ := tab.classOf(el.Obj.Hash); name != classFileAttr {
			continue
		}
		kind, st, ok, err := lookup(el.Obj, "t", postbox.TInt32)
		switch {
		case err != nil:
			return nil, "", err
		case st == fieldTypeMismatch:
			return nil, fieldTypeMismatch, nil
		case st != "":
			return nil, fieldUndecided, nil
		case !ok || kind.Int != fileAttrKindFileName:
			continue
		}
		fn, st, ok, err := lookup(el.Obj, "fn", postbox.TString)
		if err != nil || st != "" {
			return nil, st, err
		}
		if !ok {
			continue
		}
		dup := false
		for _, n := range names {
			dup = dup || string(n) == string(fn.Bytes)
		}
		if !dup {
			names = append(names, fn.Bytes)
		}
	}
	return names, "", nil
}
