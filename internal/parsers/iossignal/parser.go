package iossignal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// Identity of the parser.
const (
	Name    = "ios.signal"
	Version = "1.0.0"
)

// The reasons of Probe.
const (
	reasonEncrypted = "the database is encrypted: decrypt it with 'minutiae sqlite decrypt' and its key, then parse the copy"
	reasonNotSQLite = "not a SQLite file at the Signal database path"
	reasonOld       = "the layout of the Signal database is not supported (the oldest one that is has the tables Attachment, MessageAttachmentReference and CallRecord): "
)

// Parser is the ios.signal parser. It holds no state.
type Parser struct{}

var _ parse.RowMapper = Parser{}

// ClaimableTables are the tables whose deleted rows the typed recovery maps: every row gives a record, a counted
// warning, or (the row of a stored call) is told by the record of the call.
func ClaimableTables() []string { return []string{tblMessage, tblCall, tblRecipient} }

// Meta describes the parser. The app writes its database to grdb, or to grdb_<time>_<number> after a transfer, and old
// ones can lie beside the live one: each is parsed, and which one is live is not guessed.
func (Parser) Meta() parse.Meta {
	const shared, backup = "ios:HomeDomain/Containers/Shared/AppGroup/*/", "ios:AppDomainGroup-group.*.signal.group/"
	meta := parse.Meta{
		Name: Name, Version: Version, Title: "iOS Signal messages, calls and contacts (decrypted signal.sqlite)",
		Platforms: []string{parse.PlatformIOS},
		Emits: []parse.Emit{
			{Type: message.Type, PayloadVersion: message.PayloadVersion},
			{Type: call.Type, PayloadVersion: call.PayloadVersion},
			{Type: contact.Type, PayloadVersion: contact.PayloadVersion},
		},
		Inputs: []parse.InputSpec{
			{Role: "db", Required: true, Globs: []string{shared + "grdb/signal.sqlite", shared + "grdb_*/signal.sqlite", backup + "grdb/signal.sqlite", backup + "grdb_*/signal.sqlite"}},
			{Role: "wal", Companions: []string{"-wal"}},
			{Role: "journal", Companions: []string{"-journal"}},
		},
	}
	for _, t := range ClaimableTables() {
		meta.Claims = append(meta.Claims, parse.TableClaim{Role: "db", Table: t})
	}
	return meta
}

// Mappings are the mappings of the claimed tables.
func (Parser) Mappings() []parse.TableMapping {
	e := &memo{}
	return []parse.TableMapping{messageMapping(e), callMapping(e), recipientMapping(e)}
}

// needed are the tables a supported database has. A key that is joined by rowid must be the rowid alias, or the wrong row
// would be attached.
func needed() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblMessage, Need: messageRequired(), Alias: "id"},
		{Table: tblRecipient, Need: []string{"recipientPhoneNumber", "recipientUUID"}, Alias: "id"},
		{Table: tblThread, Need: []string{"uniqueId", "recordType", "contactUUID", "contactPhoneNumber", "groupModel"}, Alias: "id"},
		{Table: tblAttachment, Need: []string{"mimeType", "localRelativeFilePath"}, Alias: "id"},
		{Table: tblReference, Need: []string{"ownerType", "ownerRowId", "attachmentRowId"}},
		{Table: tblCall, Need: callRequired(), Alias: "id"},
	}
}

// rowTables are the other tables whose rows give records. A supported database has one of them, but one that is there must
// have its columns, or its rows would be lost after others were stored.
func rowTables() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblReaction, Need: []string{"messageId", "reactorId", "emoji", "sentTimestamp"}, Optional: true},
		{Table: tblOldReaction, Need: []string{"uniqueId", "uniqueMessageId", "emoji"}, Optional: true},
	}
}

func joins() []rowrun.Req {
	person := []string{"recipientUUID", "recipientPhoneNumber"}
	return []rowrun.Req{
		{Table: tblKeyValue, Need: []string{"KEY", "collection", "VALUE"}, Optional: true},
		{Table: tblAccount, Need: person, Optional: true},
		{Table: tblProfile, Need: append(person, "profileName"), Optional: true},
		{Table: tblUsername, Need: []string{"aci", "username"}, Optional: true},
		{Table: tblNickname, Need: []string{"givenName", "familyName"}, Alias: "recipientRowID", Optional: true},
		{Table: tblCard, Need: []string{"givenName", "familyName"}, Alias: "recipientRowID", Optional: true},
		{Table: "EditRecord", Need: []string{"latestRevisionId", "pastRevisionId"}, Optional: true},
		{Table: "AdminDelete", Need: []string{"deleteAuthorId"}, Alias: "interactionId", Optional: true},
		{Table: "Poll", Need: []string{"interactionId"}, Alias: "id", Optional: true},
		{Table: "PollOption", Need: []string{"pollId", "option"}, Optional: true},
		{Table: tblLongText, Need: []string{"attachmentRowId", "text"}, Optional: true},
		{Table: tblOldFile, Need: []string{"uniqueId", "contentType"}, Optional: true},
		{Table: tblCallLink, Need: []string{"name"}, Alias: "id", Optional: true},
	}
}

// Probe decides from the main file only. The path names Signal's database, so whatever cannot be read there is
// encrypted or unsupported, never "another kind of file".
func (Parser) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	if in == nil || in.Primary.R == nil {
		return parse.Applicability{}, rowrun.ErrNilInput
	}
	got, err := rowrun.Probe(ctx, in, slices.Concat(needed(), rowTables(), joins()))
	if err != nil {
		return got, err
	}
	switch got.Status {
	case parse.Encrypted:
		got.Reason = reasonEncrypted
	case parse.NotApplicable, parse.UnsupportedSchema:
		got.Status = parse.UnsupportedSchema
		db, err := sqlitedb.Open(ctx, sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}, in.Budget)
		switch {
		case errors.Is(err, sqlitedb.ErrNotSQLite):
			got.Reason = reasonNotSQLite
		case err != nil:
			return parse.Applicability{}, err
		default:
			got.Reason = reasonOld + got.Reason
			db.Release()
		}
	}
	return got, nil
}

func filesOf(in *parse.Input) sqlitedb.Files {
	f := sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}
	if a, ok := in.Artifacts["wal"]; ok && a.R != nil {
		f.WAL, f.WALSize = a.R, a.Size
	}
	if a, ok := in.Artifacts["journal"]; ok && a.R != nil {
		f.Journal, f.JournalSize = a.R, a.Size
	}
	return f
}

// Parse checks the live view (Probe sees only the main file), notes the store and maps contacts, messages, calls and
// reactions.
func (Parser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	if in == nil || out == nil || in.Primary.R == nil {
		return rowrun.ErrNilInput
	}
	if err := noteStore(ctx, in, out); err != nil {
		return fmt.Errorf("%s: %w", Name, err)
	}
	e, ce := &memo{}, &counter{Emitter: out}
	steps := []rowrun.Step{
		{Mapping: recipientMapping(e)},
		{Mapping: messageMapping(e)},
		{Mapping: callMapping(e)},
		{Mapping: reactionMapping(e), Optional: true},
		{Mapping: oldReactionMapping(e), Optional: true},
	}
	if _, err := rowrun.Run(ctx, in, ce, steps); err != nil {
		return fmt.Errorf("%s: %w", Name, err)
	}
	if e.people == nil { // no row asked for a person
		out.Note("local_user", "unknown: no message and no contact")
	} else {
		out.Note("local_user", e.local.note())
	}
	if ce.unknown > 0 {
		return out.Warn(ctx, "sqlite:table="+tblMessage, strconv.FormatInt(ce.unknown, 10)+" message rows have a type this parser does not know")
	}
	return nil
}

// counter counts the message rows of an unknown type.
type counter struct {
	parse.Emitter
	unknown int64
}

func (c *counter) Emit(ctx context.Context, r records.Record) error {
	if raw, _ := r.Payload["raw"].(map[string]any); raw["source_table"] == tblMessage {
		if n, ok := raw["type"].(int64); !ok || decodeRow(n).Class == classUnknown {
			c.unknown++
		}
	}
	return c.Emitter.Emit(ctx, r)
}

// unmappedTables hold content that gives no record; the ones present are noted.
func unmappedTables() []string {
	return []string{
		"ArchivedPayment", "BlockedGroup", "BlockedRecipient", "DeletedCallRecord", "HiddenRecipient", "MessageSendLog_Payload", "OrphanedAttachment",
		"PinnedMessage", "PollVote", "indexable_text", "model_IncomingGroupsV2MessageJob", "model_StoryMessage", "model_TSMention", "model_TSPaymentModel",
	}
}

// databaseDirectory is the directory the database lies in: it tells apart the live one and the ones a transfer left.
func databaseDirectory(logical string) string {
	parts := strings.Split(logical, "/")
	if len(parts) < 2 {
		return "unknown"
	}
	return parts[len(parts)-2]
}

func noteStore(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	files := filesOf(in)
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return err
	}
	defer db.Release()
	if err := checkSchema(ctx, db, out); err != nil {
		return err
	}
	out.Note("database_directory", databaseDirectory(in.Primary.Logical))
	rep, err := census.Take(ctx, files, in.Budget, []census.CountSpec{{Table: "model_StoryMessage"}, {Table: "DeletedCallRecord"}})
	if err != nil {
		return err
	}
	for i, key := range []string{"stories", "deleted_call_records"} { // no records: nobody should read their silence as absence
		switch c := rep.Counts[i]; {
		case !c.Present:
		case c.Unreadable != "":
			out.Note(key, "unknown: at least "+strconv.FormatInt(c.Rows, 10))
		default:
			out.Note(key, strconv.FormatInt(c.Rows, 10))
		}
	}
	var present []string
	for _, o := range rep.Objects {
		if o.Type != "table" {
			continue
		}
		if i := slices.IndexFunc(unmappedTables(), func(t string) bool { return strings.EqualFold(t, o.Name) }); i >= 0 {
			present = append(present, unmappedTables()[i])
		}
	}
	slices.Sort(present)
	if len(present) > 0 {
		out.Note("unmapped_tables", strings.Join(slices.Compact(present), ","))
	}
	return nil
}

// checkSchema checks the live view: a table whose rows give records must be readable, and a key that is joined by
// rowid must be the rowid alias, as in Probe; a join table that is not is stated once, and its joins fail as undecided row by row.
func checkSchema(ctx context.Context, db *sqlitedb.DB, out parse.Emitter) error {
	records := slices.Concat(needed(), rowTables())
	for i, rq := range slices.Concat(records, joins()) {
		t, err := db.Table(ctx, rq.Table, rq.Need, nil)
		if errors.Is(err, sqlitedb.ErrNoSuchTable) && rq.Optional {
			continue
		}
		if err == nil && rq.Alias != "" {
			if i := t.Col(rq.Alias); i < 0 || !t.Cols()[i].RowidAlias {
				// read by rowid all the same it would attach the wrong rows
				return &sqlitedb.UnsupportedSchemaError{Table: rq.Table, Reason: "column " + rq.Alias + " is not the rowid alias"}
			}
		}
		var us *sqlitedb.UnsupportedSchemaError
		switch {
		case err == nil:
		case i < len(records) || !errors.As(err, &us):
			return err
		default:
			out.Note("join_undecided."+rq.Table, "the table does not have the expected columns")
			if err := out.Warn(ctx, "sqlite:schema", "table "+rq.Table+" does not have the expected columns: what it says of messages, calls and people is unknown"); err != nil {
				return err
			}
		}
	}
	return nil
}
