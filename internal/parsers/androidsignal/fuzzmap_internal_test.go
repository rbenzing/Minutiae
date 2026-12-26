package androidsignal

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Storage classes of the fuzzed cells.
const (
	cNull byte = iota
	cInt
	cFloat
	cText
	cBlob
	numKinds
)

type cell struct {
	kind byte
	i    int64
	b    []byte
}

// fakeRow is a decoded row: a mapping sees only the parse.Row interface, so any class in any column is tried without a
// database.
type fakeRow struct {
	table string
	id    int64
	noID  bool
	cells []cell
}

func (r fakeRow) Table() string               { return r.table }
func (r fakeRow) Rowid() (int64, bool)        { return r.id, !r.noID }
func (r fakeRow) IsNull(c int) bool           { return r.cells[c].kind == cNull }
func (r fakeRow) Int(c int) (int64, bool)     { return r.cells[c].i, r.cells[c].kind == cInt }
func (r fakeRow) Float(c int) (float64, bool) { return math.NaN(), r.cells[c].kind == cFloat }
func (r fakeRow) Text(c int) ([]byte, bool)   { return r.cells[c].b, r.cells[c].kind == cText }
func (r fakeRow) Blob(c int) ([]byte, bool)   { return r.cells[c].b, r.cells[c].kind == cBlob }
func (r fakeRow) Locator() (string, bool)     { return "sqlite:table=" + r.table + ";rowid=1", true }

func (fakeRow) Range() (records.Range, parse.FileRole) {
	return records.Range{Offset: 0, Length: 10}, "db"
}

// tableColumns are the columns of every table the parser reads.
func tableColumns() map[string][]string {
	return map[string][]string{
		tblMessage: rowcell.Names(messageSpecs()), tblRecipient: rowcell.Names(recipientSpecs()), tblCall: rowcell.Names(callSpecs()), tblReaction: rowcell.Names(reactionSpecs()),
		tblThread: {"recipient_id"}, tblGroups: {"title", "active"}, tblMembership: {"recipient_id"}, tblRemapped: {"new_id"},
		tblAttachment: attachmentColumns(), tblCallLink: {"name", "revoked", "expiration"}, "mention": {"recipient_id", "range_start", "range_length"},
		"poll": {"question", "allow_multiple_votes"}, "poll_option": {"option_text", "option_order"},
	}
}

// fakeCtx answers every join with rows made of the same bytes, in the number join says; 7 is an undecidable key.
type fakeCtx struct {
	in   *parse.Input
	cols map[string][]string
	join byte
	row  func(table string, n int) fakeRow
}

func (c fakeCtx) Input() *parse.Input          { return c.in }
func (fakeCtx) Note(_, _ string)               {}
func (c fakeCtx) Column(table, col string) int { return slices.Index(c.cols[table], col) }
func (c fakeCtx) Get(table string, _ int64) (parse.Row, bool, error) {
	switch c.join & 7 {
	case 0:
		return nil, false, nil
	case 7:
		return nil, false, sqlitedb.ErrKeyUndecidable
	}
	return c.row(table, 0), true, nil
}

func (c fakeCtx) Match(table, _ string, _ parse.JoinKey) ([]parse.Row, error) {
	n := int(c.join >> 3 & 7)
	switch n {
	case 7:
		return nil, sqlitedb.ErrKeyUndecidable
	case 6:
		n = rowcell.MaxList + 1
	}
	out := make([]parse.Row, n)
	for i := range out {
		out[i] = c.row(table, i)
	}
	return out, nil
}

// checkMapped holds a mapping to its contract on any row and any join: no panic, and a typed row error or at most one
// record that validates and carries its place; a direction only from an integer type; a time only from an integer.
func checkMapped(t testing.TB, which, join byte, noID bool, kinds, nums, texts []byte) {
	t.Helper()
	cols := tableColumns()
	cellsOf := func(table string, n int) fakeRow {
		return fakeRow{table: table, id: int64(n + 1), noID: noID && n == 0 && table == tblMessage, cells: cellsFrom(len(cols[table]), n, kinds, nums, texts)}
	}
	art := parse.Artifact{ID: "a1", Size: 100, Source: parse.SourceInfo{RemotePath: "/data/data/org.thoughtcrime.securesms/databases/signal.db"}}
	in := &parse.Input{Primary: art, Artifacts: map[string]parse.Artifact{"db": art}}
	ms := append(Parser{}.Mappings(), reactionMapping(&memo{}))
	mp := ms[int(which)%len(ms)]
	row := cellsOf(mp.Table, 0)
	recs, err := mp.Map(fakeCtx{in: in, cols: cols, join: join, row: cellsOf}, row)
	if err != nil {
		var re *rowrun.RowError
		if !errors.As(err, &re) {
			t.Fatalf("%s: untyped error %v", mp.Table, err)
		}
		return
	}
	if len(recs) > 1 {
		t.Fatalf("%s: %d records", mp.Table, len(recs))
	}
	at := func(col string) cell { return row.cells[slices.Index(cols[mp.Table], col)] }
	for _, r := range recs {
		validate := map[string]func(map[string]any) error{message.Type: message.Validate, call.Type: call.Validate, contact.Type: contact.Validate}[r.Type]
		if validate == nil {
			t.Fatalf("%s: a record of type %q", mp.Table, r.Type)
		}
		if err := validate(r.Payload); err != nil {
			t.Fatalf("%s: payload refused: %v", mp.Table, err)
		}
		if r.ArtifactID != "a1" || r.Range == nil || r.Locator == "" || r.Recovery != "" || r.Confidence != nil {
			t.Fatalf("%s: record lost its place or claims a recovery: %+v", mp.Table, r)
		}
		if mp.Table == tblMessage && at("type").kind != cInt && r.Payload["direction"] != "unknown" {
			t.Errorf("direction %v without a type", r.Payload["direction"])
		}
		if mp.Table == tblMessage && at("date_sent").kind != cInt && r.Time != nil {
			t.Error("a time without date_sent")
		}
	}
}

// cellsFrom builds a row of n columns from fuzz bytes; rows differ by their number.
func cellsFrom(n, row int, kinds, nums, texts []byte) []cell {
	cs := make([]cell, n)
	for i := range cs {
		at := i + row
		if len(kinds) > 0 {
			cs[i].kind = kinds[at%len(kinds)] % numKinds
		}
		var w [8]byte
		if len(nums) > 0 {
			for j := range w {
				w[j] = nums[(at*8+j)%len(nums)]
			}
		}
		cs[i].i = int64(binary.LittleEndian.Uint64(w[:])) //nolint:gosec // any bit pattern is wanted
		cs[i].b = texts
		if len(texts) > 3 && at%3 != 0 {
			cs[i].b = texts[len(texts)*(at%3)/3:]
		}
	}
	return cs
}

func num(vs ...int64) []byte {
	var out []byte
	for _, v := range vs {
		out = binary.LittleEndian.AppendUint64(out, uint64(v)) //nolint:gosec // the bit pattern
	}
	return out
}

// Every type of a message, with every answer a join can give, stays inside the contract.
func TestEveryTypeAndJoinStaysInTheContract(t *testing.T) {
	types := []int64{0, 1, 2, 3, 7, 8, 10, 11, 12, 16, 18, 19, 20, 23, 27, 0xA00014, 0xA00017, 0x10014, 0x20014, 2<<32 | 20, 3<<32 | 23, 1<<32 | 20, 7<<32 | 20, -1, math.MaxInt64}
	texts := [][]byte{nil, []byte("text"), []byte("CgNlcmE="), []byte("\xff\x00\xfe bad")}
	for which := range byte(4) {
		for _, join := range []byte{0, 1 | 1<<3, 1 | 2<<3, 1 | 6<<3, 7 | 7<<3, 7 << 3} {
			for _, typ := range types {
				for _, txt := range texts {
					checkMapped(t, which, join, false, []byte{cInt, cInt, cInt, cInt, cInt, cText}, num(typ, 1700000000000, 3), txt)
					checkMapped(t, which, join, true, []byte{cInt, cText, cBlob, cNull, cFloat}, num(typ), txt)
				}
			}
		}
	}
}

// FuzzMapAndroidSignalRows gives every column of a row and of every joined row any storage class and value.
func FuzzMapAndroidSignalRows(f *testing.F) {
	f.Add(byte(0), byte(1|1<<3), false, []byte{cInt, cInt, cInt, cInt, cInt, cText}, num(0xA00014, 1700000000000, 2, 1), []byte("hello"))
	f.Add(byte(0), byte(1|2<<3), false, []byte{cInt, cInt, cInt, cInt, cInt, cText, cBlob}, num(16), []byte("CgwrMTU1NTAwMDAwMjI="))
	f.Add(byte(1), byte(7|7<<3), false, []byte{cInt}, num(0, 12, 4), []byte{})
	f.Add(byte(2), byte(0), true, []byte{cText, cInt, cBlob}, num(0), []byte("\xff\x00name"))
	f.Add(byte(3), byte(1), false, []byte{cInt, cInt, cText}, num(5, 1700000000000), []byte("\U0001F44D"))
	f.Fuzz(func(t *testing.T, which, join byte, noID bool, kinds, nums, texts []byte) {
		checkMapped(t, which, join, noID, kinds, nums, texts)
	})
}
