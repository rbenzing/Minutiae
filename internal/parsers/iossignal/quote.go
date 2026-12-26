package iossignal

import (
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

type quoteKey struct {
	Sent   int64
	Author address
}

// quoteTarget is the message a quote names, or why none is named.
type quoteTarget struct{ GUID, State string }

// readQuote states the quote a message carries. It names the quoted message by its sent time and author only: the target
// is named when exactly one stored message has both.
func (r *messageRow) readQuote() error {
	b := r.Blob("quotedMessage")
	if len(b) == 0 {
		return nil
	}
	d := map[string]any{}
	r.Raw["quote"] = d
	q, state := readQuote(b, r.budget())
	rowcell.PutText(d, "state", state)
	if state != "" && state != keyed.StateDamaged {
		return nil
	}
	by := q.Author.clean()
	author, err := r.e.person(r.m, by)
	if err != nil {
		return err
	}
	d["author"] = author.Raw
	rowcell.PutText(d, "body", rowcell.CleanField(r.Raw, "quote.body", []byte(q.Body)))
	rowcell.PutText(d, "source", q.Source)
	switch {
	case q.Gift:
		d["type"] = "gift_badge"
	case q.Poll:
		d["type"] = "poll"
	}
	if q.Once {
		d["view_once"] = true
	}
	rowcell.PutText(d, "file_type", rowcell.CleanField(r.Raw, "quote.file_type", []byte(q.FileType)))
	rowcell.PutText(d, "file_name", rowcell.CleanField(r.Raw, "quote.file_name", []byte(q.FileName)))
	t := quoteTarget{State: stateUndecided}
	if q.Sent != 0 {
		d["quoted_sent"] = q.Sent
		if !by.none() {
			if t, err = r.e.quoted(r.m, quoteKey{q.Sent, by}); err != nil {
				return err
			}
		}
	}
	rowcell.PutText(d, "target_guid", t.GUID)
	rowcell.PutText(d, "target_state", t.State)
	return nil
}

// sameAs says whether two stored names of a person are one person; decided is false when they cannot be compared.
func (p address) sameAs(o address) (same, decided bool) {
	switch {
	case p.ID != "" && o.ID != "":
		return p.ID == o.ID, true
	case p.Phone != "" && o.Phone != "":
		return p.Phone == o.Phone, true
	}
	return false, false
}

// quoted finds the message with that sent time and author. A sender that cannot be compared could be the author.
func (e *memo) quoted(m parse.MapContext, k quoteKey) (quoteTarget, error) {
	const crowded = "too-many-candidates"
	if _, err := e.of(m); err != nil {
		return quoteTarget{}, err
	}
	if e.crowded[k.Sent] {
		return quoteTarget{State: crowded}, nil
	}
	if t, hit := e.quotes[k]; hit {
		return t, nil
	}
	rows, st, err := rowcell.MatchInt(m, tblMessage, "timestamp", k.Sent)
	if err != nil {
		return quoteTarget{}, err
	}
	if len(rows) > rowcell.MaxList {
		e.crowded[k.Sent] = true
		return quoteTarget{State: crowded}, nil
	}
	cols, n := rowrun.Resolve(m, tblMessage, "recordType", "authorUUID", "authorPhoneNumber", "uniqueId"), 0
	var t quoteTarget
	for _, row := range rows {
		num, kind := rowrun.IntCell(row, cols.At("recordType"))
		typ := decodeRow(num)
		if kind == rowrun.CellValue && typ.Class != classMessage {
			if typ.Class == classUnknown { // it can be a message all the same
				st = rowcell.Undecided
			}
			continue
		}
		by := address{ID: e.local.ACI, Phone: e.local.Phone}
		if typ.Direction != message.DirOut {
			c := rowcell.Cells{Row: row, Cols: cols, Raw: map[string]any{}, Unknown: map[string]any{}}
			by = address{c.Text("authorUUID"), c.Text("authorPhoneNumber")}
		}
		same, decided := k.Author.sameAs(by)
		if !decided || kind != rowrun.CellValue {
			st = rowcell.Undecided
			continue
		}
		if !same {
			continue
		}
		b, k := rowrun.TextCell(row, cols.At("uniqueId"))
		id, ok := rowcell.Ident(b)
		if n, t.GUID = n+1, id; k != rowrun.CellValue || !ok {
			st = rowcell.Undecided
		}
	}
	switch {
	case st == rowcell.Undecided:
		t = quoteTarget{State: stateUndecided}
	case n == 0:
		t.State = "not-stored"
	case n > 1:
		t = quoteTarget{State: "several"}
	}
	e.quotes[k] = t
	return t, nil
}
