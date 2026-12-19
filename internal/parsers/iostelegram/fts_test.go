package iostelegram_test

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
)

// storedFTS is the text index's definition as the engine stores it at the pin (facts.tsv ddl.fts.stored, <id> 41).
const storedFTS = "CREATE VIRTUAL TABLE ft41 USING fts5(collectionId, itemId, contents, tags)"

// The reasons of the text-index store check (plan 4I6d "State vocabularies"), pinned literally.
const (
	reasonTextDiffers    = "text index differs from the pinned definition: "
	reasonTextUnreadable = "text index could not be read: "
)

// TestTelegramIOSTextIndexSQLNormalisation (plan 4I6d P15, design 6.4.1): the stored definition of ft41 passes as the
// engine stores it, with IF NOT EXISTS, with other ASCII whitespace and in upper case; an option, another column order, a
// quoted name, a missing column or another kind of object differs; a trigger of that name is no table of it. A statement the
// census cut or the reader could not read (it is then empty), or an ft41 not seen in a
// schema read in part, is unreadable, never absent and never different; an ft41 missing from a schema read whole is no
// reason (the host then delivers no row of it).
func TestTelegramIOSTextIndexSQLNormalisation(t *testing.T) {
	object := func(typ, sql string, cut bool) census.Report {
		return census.Report{Objects: []census.Object{
			{Type: "table", Name: "t7", TblName: "t7", SQL: "CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)"},
			{Type: typ, Name: "ft41", TblName: "ft41", SQL: sql, SQLTruncated: cut},
		}}
	}
	for _, c := range []struct {
		name, want string
		rep        census.Report
	}{
		{"as stored", "", object("table", storedFTS, false)},
		{"IF NOT EXISTS", "", object("table", strings.Replace(storedFTS, "TABLE ", "TABLE IF NOT EXISTS ", 1), false)},
		{"whitespace", "", object("table", "CREATE  VIRTUAL\n\tTABLE ft41 USING fts5 ( collectionId ,itemId,\r\n contents , tags ) ", false)},
		{"upper case", "", object("table", strings.ToUpper(storedFTS), false)},
		{"an option", reasonTextDiffers, object("table", strings.Replace(storedFTS, "tags)", "tags, tokenize='porter')", 1), false)},
		{"column order", reasonTextDiffers, object("table", strings.Replace(storedFTS, "itemId, contents", "contents, itemId", 1), false)},
		{"a quoted name", reasonTextDiffers, object("table", strings.Replace(storedFTS, "ft41", `"ft41"`, 1), false)},
		{"another name", reasonTextDiffers, object("table", strings.Replace(storedFTS, "ft41", "ft42", 1), false)},
		{"another module", reasonTextDiffers, object("table", strings.Replace(storedFTS, "fts5", "fts4", 1), false)},
		{"IF EXISTS", reasonTextDiffers, object("table", strings.Replace(storedFTS, "TABLE ", "TABLE IF EXISTS ", 1), false)},
		{"not a virtual table", reasonTextDiffers, object("table", strings.Replace(storedFTS, "VIRTUAL ", "", 1), false)},
		{"no statement read", reasonTextUnreadable, object("table", "", false)},
		{"a trigger of that name first", "", census.Report{Objects: append([]census.Object{{Type: "trigger", Name: "ft41", TblName: "t7", SQL: "CREATE TRIGGER ft41 AFTER INSERT ON t7 BEGIN SELECT 1; END"}}, object("table", storedFTS, false).Objects...)}},
		{"absent beside a trigger of that name", "", census.Report{Objects: []census.Object{{Type: "trigger", Name: "ft41", TblName: "t7"}}}},
		{"a missing column", reasonTextDiffers, object("table", strings.Replace(storedFTS, ", tags", "", 1), false)},
		{"a view", reasonTextDiffers, object("view", "CREATE VIEW ft41 AS SELECT 1", false)},
		{"cut", reasonTextUnreadable, object("table", storedFTS, true)},
		{"absent", "", census.Report{Objects: []census.Object{{Type: "table", Name: "ft41_content"}}}},
		{"absent from a schema read in part", reasonTextUnreadable, census.Report{SchemaSkipped: 1}},
	} {
		got, present := iostelegram.TextSQLReason(c.rep)
		if present == strings.HasPrefix(c.name, "absent") {
			t.Errorf("%s: present %v", c.name, present)
		}
		if c.want == "" && got != "" || c.want != "" && !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: reason %q, want %q", c.name, got, c.want)
		}
	}
}

// TestTelegramIOSItemID (plan 4I6d P10, facts.tsv fts.itemid): an item identifier is p<peer>a<namespace>b<id>, each an
// unsigned decimal in range with no sign and no leading zero but 0 itself, read as the bits of the t4 key's signed
// integers. Anything else is not an identifier.
func TestTelegramIOSItemID(t *testing.T) {
	for s, want := range map[string]postbox.IndexKey{
		"p12888901890a0b7": {PeerID: itSecret, ID: 7},
		"p0a0b0":           {},
		"p18446744073709551615a4294967295b4294967295": {PeerID: -1, Namespace: -1, ID: -1},
		"p9223372036854775808a2147483648b2147483647":  {PeerID: -1 << 63, Namespace: -1 << 31, ID: 1<<31 - 1},
	} {
		if got, ok := iostelegram.ParseItemID([]byte(s)); !ok || got != want {
			t.Errorf("%q: %+v, %v; want %+v", s, got, ok, want)
		}
	}
	for _, s := range []string{
		"", "p", "p1", "p1a0", "p1a0b", "pa0b1", "p1ab1", "1a0b1", "P1a0b1", "x1a0b1", "p01a0b1", "p1a00b1", "p1a0b01",
		"p+1a0b1", "p-1a0b1", "p1a0b1 ", " p1a0b1", "p1a0b1b2", "p1a0a0b1", "p1b0a1", "p18446744073709551616a0b1",
		"p1a4294967296b1", "p1a0b4294967296", "p\u0661a0b1", "p1a0b1\x00", "p1_0a0b1",
	} {
		if got, ok := iostelegram.ParseItemID([]byte(s)); ok {
			t.Errorf("%q is read as %+v, want no identifier", s, got)
		}
	}
}
