package androidsignal

import (
	"context"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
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

func limitsCtx(rows byte, text []byte) countingCtx {
	cols := tableColumns()
	in := &parse.Input{Primary: parse.Artifact{ID: "a1", Size: 100}}
	return countingCtx{asked: map[string]int{}, fakeCtx: fakeCtx{in: in, cols: cols, join: 1 | rows<<3, row: func(table string, n int) fakeRow {
		r := fakeRow{table: table, id: int64(n + 1), cells: make([]cell, len(cols[table]))}
		for i, name := range cols[table] {
			switch {
			case table == tblRecipient && name == "type":
				r.cells[i] = cell{kind: cInt, i: 3}
			case table == tblRecipient && name == "group_id", name == "title", name == "file_name", name == "option_text":
				r.cells[i] = cell{kind: cText, b: text}
			case name == "recipient_id":
				r.cells[i] = cell{kind: cInt, i: 5}
			}
		}
		return r
	}}}
}

// A question that many rows can repeat is asked once: otherwise a small file could make each row walk the same rows.
func TestARepeatedJoinIsAskedOnce(t *testing.T) {
	for _, rows := range []byte{1, 6} { // 6: more than maxList rows
		c, e := limitsCtx(rows, []byte("group")), &memo{}
		for id := range int64(20) {
			if _, err := e.quoted(c, quoteKey{1700000000000, 5}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.person(c, id, true); err != nil {
				t.Fatal(err)
			}
			if _, _, err := e.thread(c, id, true, map[string]any{}); err != nil {
				t.Fatal(err)
			}
		}
		for _, join := range []string{"message.date_sent", "groups.group_id", "group_membership.group_id"} {
			if c.asked[join] != 1 {
				t.Errorf("%d rows: %s asked %d times, want once", rows, join, c.asked[join])
			}
		}
	}
	c, e := limitsCtx(6, []byte("group")), &memo{}
	for author := range int64(20) { // another author every time
		if got, err := e.quoted(c, quoteKey{1700000000000, author}); err != nil || got.State != "too-many-candidates" || got.GUID != "" {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	if c.asked["message.date_sent"] != 1 {
		t.Errorf("a crowded time was asked %d times, want once", c.asked["message.date_sent"])
	}
}

// Lists of large texts are cut and the rest is counted, so the message itself is never refused for its size.
func TestLargeListsKeepTheMessage(t *testing.T) {
	c := limitsCtx(6, []byte(strings.Repeat("x", 200<<10)))
	r := &messageRow{m: c, e: &memo{}, id: 1, hasID: true}
	r.Raw, r.Unknown = map[string]any{}, map[string]any{}
	msg := message.Message{}
	if _, err := r.readAttachments(&msg); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Raw["attachments_unlisted"].(int64); len(msg.Attachments) != 10 || n != rowcell.MaxList-10 || r.Raw["attachments_total"] != int64(rowcell.MaxList+1) {
		t.Errorf("%d files listed, unlisted %v, total %v", len(msg.Attachments), r.Raw["attachments_unlisted"], r.Raw["attachments_total"])
	}
	if err := r.readMentions(); err != nil {
		t.Fatal(err)
	}
	if err := r.readPoll(); err != nil {
		t.Fatal(err)
	}
	poll, _ := r.Raw["poll"].(map[string]any)
	opts, _ := poll["options"].([]any)
	if len(opts) != 10 || poll["options_unlisted"] != int64(rowcell.MaxList+1-10) {
		t.Errorf("%d options, unlisted %v", len(opts), poll["options_unlisted"])
	}
	mentions, _ := r.Raw["mentions"].([]any)
	if n, _ := r.Raw["mentions_unlisted"].(int64); len(mentions) == 0 || int64(len(mentions))+n != rowcell.MaxList {
		t.Errorf("%d mentions, unlisted %v", len(mentions), r.Raw["mentions_unlisted"])
	}
}

type discard struct{ parse.Emitter }

func (discard) Emit(context.Context, records.Record) error { return nil }

// An outgoing row that names one person twice does not prove who the owner of the phone is.
func TestTheOwnerIsNotGuessed(t *testing.T) {
	out := func(id int64, addr string, same bool) records.Record {
		raw := map[string]any{"source_table": tblMessage, "type": int64(23), "from": map[string]any{"recipient_id": id, "e164": addr}}
		if same {
			raw["sender_state"] = stateSameSender
		}
		return records.Record{Payload: map[string]any{"direction": message.DirOut, "raw": raw}}
	}
	for _, tc := range []struct {
		name string
		recs []records.Record
		want string
	}{
		{"none", nil, "unknown: no outgoing message"},
		{"only the other person", []records.Record{out(2, "+2", true)}, "unknown: every outgoing message has the same sender and recipient"},
		{"one", []records.Record{out(2, "+2", true), out(1, "+1", false)}, "+1"},
		{"two", []records.Record{out(1, "+1", false), out(3, "+3", false)}, "unknown: 2 senders of outgoing messages"},
	} {
		c := &counter{Emitter: discard{}, senders: map[int64]string{}}
		for _, r := range tc.recs {
			if err := c.Emit(t.Context(), r); err != nil {
				t.Fatal(err)
			}
		}
		if got := c.localUser(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	c := &counter{Emitter: discard{}, senders: map[int64]string{}}
	for id := range int64(maxSenders + 5) {
		_ = c.Emit(t.Context(), out(id, "", false))
	}
	if got := c.localUser(); got != "unknown: at least 1000 senders of outgoing messages" {
		t.Error(got)
	}
}

func TestFilesInNamesOnlyWhatTheAppWrote(t *testing.T) {
	got := filesIn(`[{"title":"say \"rowId\":7","attachmentId":{"rowId":12,"valid":true}},{"attachmentId":{"rowId": 3}},{"rowId":99999999999999999999},{"rowId":`)
	if len(got) != 2 || !got[12] || !got[3] {
		t.Errorf("%v, want 12 and 3", got)
	}
}
