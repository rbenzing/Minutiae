package iossignal

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// countingCtx counts how often each join is asked.
type countingCtx struct {
	fakeCtx
	asked map[string]int
}

func (c countingCtx) Match(table, col string, k parse.JoinKey) ([]parse.Row, error) {
	c.asked[table+"."+col]++
	return c.fakeCtx.Match(table, col, k)
}

const limitsID = "0000000A-0000-4000-8000-000000000001"

func limitsCtx(rows byte, text []byte) countingCtx {
	cols := tableColumns()
	in := &parse.Input{Primary: parse.Artifact{ID: "a1", Size: 100}}
	return countingCtx{asked: map[string]int{}, fakeCtx: fakeCtx{in: in, cols: cols, join: 1 | rows<<3, row: func(table string, n int) fakeRow {
		r := fakeRow{table: table, id: int64(n + 1), cells: make([]cell, len(cols[table]))}
		for i, name := range cols[table] {
			switch name {
			case "sourceFilename", "option":
				r.cells[i] = cell{kind: cText, b: text}
			case "authorUUID", "contactUUID", "recipientUUID", "uniqueId":
				r.cells[i] = cell{kind: cText, b: []byte(limitsID)}
			case "recordType":
				r.cells[i] = cell{kind: cInt, i: 27}
				if table == tblMessage {
					r.cells[i].i = 19
				}
			}
		}
		return r
	}}}
}

// A question that many rows can repeat is asked once: otherwise a small file could make each row walk the same rows.
func TestARepeatedJoinIsAskedOnce(t *testing.T) {
	for _, rows := range []byte{1, 6} { // 6: more than maxList rows
		c, e := limitsCtx(rows, nil), &memo{}
		for range 20 {
			if _, err := e.quoted(c, quoteKey{1700000000000, address{ID: limitsID}}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.person(c, address{ID: limitsID}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.threadByID(c, "thread", map[string]any{}, map[string]any{}); err != nil {
				t.Fatal(err)
			}
		}
		for _, join := range []string{"model_TSInteraction.timestamp", "model_TSThread.uniqueId", "model_SignalRecipient.recipientUUID"} {
			if c.asked[join] != 1 {
				t.Errorf("%d rows: %s asked %d times, want once", rows, join, c.asked[join])
			}
		}
	}
	c, e := limitsCtx(6, nil), &memo{}
	for author := range 20 { // another author every time
		k := quoteKey{1700000000000, address{Phone: strings.Repeat("1", author+1)}}
		if got, err := e.quoted(c, k); err != nil || got.State != "too-many-candidates" || got.GUID != "" {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	if c.asked["model_TSInteraction.timestamp"] != 1 {
		t.Errorf("a crowded time was asked %d times, want once", c.asked["model_TSInteraction.timestamp"])
	}
}

// Lists of large texts are cut and the rest is counted, so the message itself is never refused for its size.
func TestLargeListsKeepTheMessage(t *testing.T) {
	c := limitsCtx(6, []byte(strings.Repeat("x", 200<<10)))
	r := &messageRow{m: c, e: &memo{}, id: 1, hasID: true}
	r.row, r.raw, r.unknown = fakeRow{}, map[string]any{}, map[string]any{}
	msg := message.Message{}
	if _, err := r.readAttachments(&msg); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.raw["attachments_unlisted"].(int64); len(msg.Attachments) != 10 || n != maxList-10 || r.raw["attachments_total"] != int64(maxList+1) {
		t.Errorf("%d files listed, unlisted %v, total %v", len(msg.Attachments), r.raw["attachments_unlisted"], r.raw["attachments_total"])
	}
	if err := r.readPoll(); err != nil {
		t.Fatal(err)
	}
	poll, _ := r.raw["poll"].(map[string]any)
	opts, _ := poll["options"].([]any)
	if len(opts) != 10 || poll["options_unlisted"] != int64(maxList+1-10) {
		t.Errorf("%d options, unlisted %v", len(opts), poll["options_unlisted"])
	}
}

// An identifier over the contract's limit is stated, never cut: a cut one would name another thing.
func TestALongIdentifierIsNeverCut(t *testing.T) {
	long := strings.Repeat("9", maxAddr+1)
	if id, ok := ident([]byte(long)); ok || id != "" {
		t.Errorf("ident gives %d bytes", len(id))
	}
	if id, ok := ident([]byte(long[1:])); !ok || len(id) != maxAddr {
		t.Errorf("an identifier of the limit: %d bytes, %v", len(id), ok)
	}
	c := limitsCtx(0, nil)
	raw := map[string]any{}
	cv, err := (&memo{}).threadByID(c, long, raw, map[string]any{})
	if err != nil || cv.Thread.ID != "" || raw["thread_id_state"] != stateTooLong || raw["thread_id_len"] != int64(maxAddr+1) {
		t.Errorf("thread %q, raw %v, %v", cv.Thread.ID, raw, err)
	}
	w, err := (&memo{}).person(c, address{Phone: long})
	if err != nil || w.Addr != "" || w.Raw["state"] != "address-too-long" && w.Raw["state"] != "no-recipient-row" {
		t.Errorf("person %q, state %v, %v", w.Addr, w.Raw["state"], err)
	}
}

// Two stored names of a person that share nothing to compare say nothing: the quoted message stays undecided.
func TestAnAuthorIsComparedOnlyByWhatBothHave(t *testing.T) {
	a, p := address{ID: limitsID}, address{Phone: "+1"}
	for _, tc := range []struct {
		x, y          address
		same, decided bool
	}{
		{a, a, true, true},
		{a, address{ID: "other"}, false, true},
		{a, p, false, false},
		{p, p, true, true},
		{address{limitsID, "+1"}, address{limitsID, "+2"}, true, true}, // the account decides, a number can change
		{address{}, a, false, false},
	} {
		if same, decided := tc.x.sameAs(tc.y); same != tc.same || decided != tc.decided {
			t.Errorf("%v and %v: %v, %v", tc.x, tc.y, same, decided)
		}
	}
}
