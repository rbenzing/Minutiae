package iostelegram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/sqlitefile"
)

// Message-index traces (plan 4I6c, design 6.3; rulings Q2-Q5, Q21, C1, C2, C6, C7, T6d, T6f). The typed pass claims
// t4 beside t7 and maps each recovered t4 row it is handed: a trace when the host decided the row's key absent from
// the live t4 and the trace's own t7 key is not live, else a row error with a named reason (counted as
// unmapped_recovered.t4, its db_row kept by the generic run). Parse never maps a live t4 row: it indexes a live t7 row.
// A trace is never live and never asserts a deletion: the app frees a t4 cell on a timestamp update, a re-insert and
// an id change too (design 4.1), and an id change leaves an old key that names nothing of the new one, so every trace
// states supersession not-excluded; the Deleted flag a trace carries is the host's recovery stamp (C1).

// The trace labels of plan 4I6c "State vocabularies".
const (
	traceMessageIndex       = "message-index"
	contentNotInIndex       = "not-in-index"
	supersessionNotExcluded = "not-excluded"
	liveIndexAbsent         = "absent"
	liveIndexSuperseded     = "superseded"
	liveIndexUndecided      = "undecided"
)

// The reasons a recovered t4 row maps nothing with (fixed prefixes, plan 4I6c "State vocabularies").
const (
	reasonIndexKey        = "message-index row: the key is not a 16-byte BLOB; it names no message"
	reasonIndexKeyUnread  = "message-index row: the key could not be read"
	reasonIndexValUnread  = "message-index row: the value could not be read"
	reasonIndexValue      = "message-index row: the value is not a 5-byte index entry"
	reasonIndexSuperseded = "message-index trace of a live message: its key is in the live t4 (an earlier version freed by a timestamp update or a re-insert)"
	reasonIndexUndecided  = "message-index row: live index state undecided"
	reasonIndexT7Live     = "message-index trace of a live message: its t7 key is live"
)

func reasonIndexType(n int) string {
	return "message-index entry type " + strconv.Itoa(n) + " is not a message entry of the pinned writer"
}

// indexColumns are the two columns of t4 (facts.tsv ddl.binary.compact: key BLOB PRIMARY KEY, value BLOB).
func indexColumns() []parse.ColumnSpec {
	return []parse.ColumnSpec{{Name: "key", Required: true, Affinity: "blob"}, {Name: "value", Required: true, Affinity: "blob"}}
}

// indexMapping is the typed pass's mapping of t4 (design 6.3.2): it shares the pass's one store check (sc) with the
// t7 mapping, so every row returns the store's answer, then the t4 definition's, before any decode.
func indexMapping(sc *storeCheck) parse.TableMapping {
	return parse.TableMapping{Table: tableIndex, Columns: indexColumns(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return mapIndexTrace(m, row, sc)
	}}
}

// relationOf is the host's relation of a recovered row to the live table (plan 4I6c P3, ruling Q3): read from the
// concrete sqlitedb.Row the typed pass hands over; ok is false for any other row or one that carries no recovery
// label.
func relationOf(row parse.Row) (sqlitefile.Relation, bool) {
	r, isRow := row.(sqlitedb.Row)
	if !isRow {
		return "", false
	}
	rec := r.Recovered()
	if rec == nil {
		return "", false
	}
	return rec.Relation, true
}

// indexLiveState is the live index state of a recovered t4 row (design 6.3.2 step 4, P3): absent when the host
// decided its key absent from the live t4, superseded when the live t4 holds its key with other bytes, else (a fit or
// guessed table, an undecidable key, an uncommitted image, a relation not read) undecided.
func indexLiveState(rel sqlitefile.Relation, ok bool) string {
	switch {
	case !ok:
		return liveIndexUndecided
	case rel == sqlitefile.RelAbsentFromLive:
		return liveIndexAbsent
	case rel == sqlitefile.RelSupersededVersion:
		return liveIndexSuperseded
	}
	return liveIndexUndecided
}

// traceRead is the entry a trace's participants are derived from (rulings T6d, T6f): the index stores no author, so
// in a user or secret dialog the author is read as absent, as a t7 entry with no author is (the dialog is the
// counterparty; a secret dialog's needs the t2 join a recovered row never makes, so it stays unknown), and in any
// other dialog the author is not reached (participants unknown, no sender_state).
func traceRead(k postbox.MessageKey) entryRead {
	var r entryRead
	if p := postbox.SplitPeerID(k.PeerID); p.Namespace == 0 || p.Namespace == 3 {
		r.en.Done = postbox.FAuthor + 1
	}
	return r
}

// mapIndexTrace maps one recovered t4 row (design 6.3.2, 6.3.3; rulings C1, C2, PL2): the store check's answer first,
// then the t4 definition's; then the key (read, a 16-byte BLOB), the value (read, a BLOB of at least 5 bytes), the entry type
// (bit 0 clear), the live index state (only absent emits, C2) and the trace's own t7 key against live t7 (live is no
// trace; a failed lookup is live_message_state undecided, noted once on sc). Each refusal is a *rowrun.RowError with
// its named reason. A trace is one message record: kind and status unknown, no Body; the guid, thread, raw key parts
// and time exactly as a t7 key of the trace's peer, namespace, index timestamp and id gives them (keyRaw, keyTime,
// threadOf); direction from flags bit 1; the participants of traceRead with no join; raw.flags, raw.tail_len when
// above 0 (the tail's bytes are never read) and the trace labels. It never sets Deleted (C1).
func mapIndexTrace(m parse.MapContext, row parse.Row, sc *storeCheck) ([]records.Record, error) {
	if err := sc.check(m); err != nil {
		return nil, err
	}
	if sc.indexReason != "" {
		return nil, rowrun.Unmappable("%s", sc.indexReason)
	}
	kb, kst := blobCell(row, m.Column(tableIndex, "key"))
	if kst == fieldUndecided {
		return nil, rowrun.Unmappable("%s", reasonIndexKeyUnread)
	}
	ik, err := postbox.ParseIndexKey(kb)
	if kst != "" || err != nil {
		return nil, rowrun.Unmappable("%s", reasonIndexKey)
	}
	vb, vst := blobCell(row, m.Column(tableIndex, "value"))
	if vst == fieldUndecided {
		return nil, rowrun.Unmappable("%s", reasonIndexValUnread)
	}
	en, err := postbox.ReadIndexEntry(vb)
	if vst != "" || err != nil {
		return nil, rowrun.Unmappable("%s", reasonIndexValue)
	}
	// the t4 flag bits (facts.tsv layout.t4.flags): EntryType bit 0 (0 a message), Incoming bit 1
	if t := en.EntryType(); t != 0 {
		return nil, rowrun.Unmappable("%s", reasonIndexType(int(t)))
	}
	switch indexLiveState(relationOf(row)) {
	case liveIndexSuperseded:
		return nil, rowrun.Unmappable("%s", reasonIndexSuperseded)
	case liveIndexUndecided:
		return nil, rowrun.Unmappable("%s", reasonIndexUndecided)
	}
	k := ik.MessageKey(en.Timestamp)
	kb7 := k.Bytes()
	live, err := liveKeyState(m, sc, kb7)
	if err != nil {
		return nil, err
	}
	if live == liveKeyPresent {
		return nil, rowrun.Unmappable("%s", reasonIndexT7Live)
	}
	place, err := rowrun.Where(m, row)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{}
	if fl := rowrun.DamageFlags(row); fl != nil {
		raw["row_flags"] = fl
	}
	keyRaw(raw, kb7, "")
	tm := keyTime(raw, k)
	raw["trace"] = traceMessageIndex
	raw["content_state"] = contentNotInIndex
	raw["live_index_state"] = liveIndexAbsent
	raw["live_message_state"] = live
	raw["supersession"] = supersessionNotExcluded
	raw["supersession_basis"] = t4Supersession
	raw["flags"] = int64(en.Flags)
	if en.TailLen > 0 {
		raw["tail_len"] = int64(en.TailLen)
	}
	dir := message.DirOut
	if en.Incoming() {
		dir = message.DirIn
	}
	msg := message.Message{
		Channel: channelTelegram, Direction: dir, Kind: message.KindUnknown, Status: message.StatusUnknown,
		GUID:   strconv.FormatInt(int64(k.Namespace), 10) + ":" + strconv.FormatInt(int64(k.ID), 10),
		Thread: threadOf(k),
	}
	parts, unknown, err := participantsOf(raw, k, true, msg.Thread, traceRead(k), dir, joins{m: m})
	if err != nil {
		return nil, err // never: a trace joins nothing
	}
	msg.Participants, msg.ParticipantsUnknown = parts, unknown
	if msg.Participants == nil {
		msg.Participants = []message.Participant{}
	}
	counterparty := ""
	if len(parts) > 0 {
		counterparty = parts[0].Address
	}
	msg.Raw = raw
	ch := channelTelegram
	if secretDialog(k, true) {
		ch += " secret"
	}
	return []records.Record{{
		Type: message.Type, ArtifactID: place.ArtifactID, SourcePath: place.SourcePath, Locator: place.Locator,
		Range: &place.Range, Time: tm, Summary: message.Summary(ch, dir, counterparty, ""), Payload: msg.Payload(),
	}}, nil
}
