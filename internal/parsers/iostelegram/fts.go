package iostelegram

import (
	"bytes"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
)

// The text index ft41 (plan 4I6d, design 6.4.1, 6.5): an FTS5 table of the messages of the peer namespaces the app
// indexes, its four columns the collection (the peer), the item identifier, the contents and the tags. Its definition is
// checked against the pin before any of its rows is read.

// The reasons of the text-index store check; the object and the difference follow.
const (
	reasonTextDiffers    = "text index differs from the pinned definition"
	reasonTextUnreadable = "text index could not be read"
)

// contentTable is ft41_content as the engine creates it for the four columns of ft41 (facts.tsv ddl.fts5.content): id,
// then c0 to c3 with no declared type.
func contentTable() pinnedTable {
	return pinnedTable{name: tableTextContent, intKey: true, textIndex: true, cols: []pinnedColumn{
		{name: "id", decl: "INTEGER"}, {name: "c0"}, {name: "c1"}, {name: "c2"}, {name: "c3"},
	}}
}

// foldFTSSQL folds what does not change a stored virtual-table statement of this form (plan call P15): every run of ASCII
// whitespace is one space, none beside a parenthesis or a comma, and ASCII letters are lower case. A quoted name or an
// option is kept, so it differs.
func foldFTSSQL(s string) string {
	s = strings.Join(strings.FieldsFunc(asciiLower(s), func(r rune) bool { return r < 0x80 && strings.ContainsRune(" \t\n\r\f\v", r) }), " ")
	for _, p := range []string{"(", ")", ","} {
		s = strings.ReplaceAll(strings.ReplaceAll(s, " "+p, p), p+" ", p)
	}
	return s
}

// isTextIndexSQL says sql defines ft41 as pinned (facts.tsv ddl.fts.stored): a virtual table of that name, IF NOT EXISTS
// or not, over exactly the pinned module call, all under foldFTSSQL.
func isTextIndexSQL(sql string) bool {
	head, module, ok := strings.Cut(foldFTSSQL(sql), " using ")
	words := strings.Split(head, " ")
	if len(words) == 7 && slices.Equal(words[3:6], []string{"if", "not", "exists"}) {
		words = slices.Delete(words, 3, 6)
	}
	return ok && module == foldFTSSQL(ftsModule) && slices.Equal(words, []string{"create", "virtual", "table", tableText})
}

// asciiLower lower-cases the ASCII letters only, as SQLite does.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// textSQLReason is why the stored definition of ft41 in rep is not the pinned one (isTextIndexSQL), or cannot be decided (a
// statement the census cut or the reader could not read, or an ft41 not seen in a schema read in part); "" when it is as
// pinned or the schema, read whole, holds no ft41. present says rep holds an object of that name; a trigger is none, since
// it may share a table's name.
func textSQLReason(rep census.Report) (why string, present bool) {
	for _, o := range rep.Objects {
		if o.Type == "trigger" || !asciiEqualFold(o.Name, tableText) {
			continue
		}
		switch {
		case o.SQL == "": // the reader keeps an object whose statement it could not read, with none
			return reasonTextUnreadable + ": " + tableText + ": its stored statement could not be read", true
		case o.SQLTruncated:
			return reasonTextUnreadable + ": " + tableText + ": its stored statement is longer than is read", true
		case !isTextIndexSQL(o.SQL):
			return reasonTextDiffers + ": " + tableText + ": its stored statement is not the pinned one", true
		}
		return "", true
	}
	if rep.SchemaSkipped > 0 {
		return reasonTextUnreadable + ": " + tableText + ": " + reasonSchemaPart, false
	}
	return "", false
}

// contentReason is the reason every recovered ft41_content row is unmapped with (design 6.5): "" when the table and the
// ft41 definition that names its columns are as pinned, or there is no such table (the host then delivers no row of
// it); else the differs or could-not-be-read reason. An ft41 gone from the schema beside its content table differs
// (ruling T9g). schema is read only when the table is there. Budget, context and I/O errors are returned.
func contentReason(ctx context.Context, db *sqlitedb.DB, schema func() (census.Report, error)) (string, error) {
	st, why, err := tableState(ctx, db, contentTable())
	if err != nil || st != sigPresent {
		return why, err
	}
	rep, err := schema()
	if err != nil {
		return "", err
	}
	why, present := textSQLReason(rep)
	if why == "" && !present {
		why = reasonTextDiffers + ": " + tableText + ": the table is absent"
	}
	return why, nil
}

// parseItemID reads a text-index item identifier p<peer>a<namespace>b<id> (facts.tsv fts.itemid, plan call P10): three
// unsigned decimals in range, with no sign and no leading zero but 0 itself, each the bits of the signed integer the
// message index's key holds. ok is false for anything else.
func parseItemID(b []byte) (k postbox.IndexKey, ok bool) {
	rest, ok := bytes.CutPrefix(b, []byte("p"))
	if !ok {
		return k, false
	}
	peer, rest, ok := bytes.Cut(rest, []byte("a"))
	if !ok {
		return k, false
	}
	ns, id, ok := bytes.Cut(rest, []byte("b"))
	if !ok {
		return k, false
	}
	p, okP := canonicalUint(peer, math.MaxUint64)
	n, okN := canonicalUint(ns, math.MaxUint32)
	i, okI := canonicalUint(id, math.MaxUint32)
	if !okP || !okN || !okI {
		return k, false
	}
	return postbox.IndexKey{PeerID: int64(p), Namespace: int32(uint32(n)), ID: int32(uint32(i))}, true //nolint:gosec // G115: the bits are reinterpreted, as the key stores them
}

// canonicalUint reads b as an unsigned decimal of at most limit, written as strconv writes it.
func canonicalUint(b []byte, limit uint64) (uint64, bool) {
	if len(b) > 20 { // the digits of the largest uint64
		return 0, false
	}
	n, err := strconv.ParseUint(string(b), 10, 64)
	if err != nil || n > limit || strconv.FormatUint(n, 10) != string(b) {
		return 0, false
	}
	return n, true
}
