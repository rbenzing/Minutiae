package androidsignal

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
	Name    = "android.signal"
	Version = "1.0.0"
)

// The versions (PRAGMA user_version) whose layout was read in the source. The shape decides, not the number: another
// version with the same tables is parsed and noted (R2).
const minVersion, maxVersion = 215, 333

// The reasons of Probe.
const (
	reasonEncrypted = "the database is encrypted: decrypt it with 'minutiae sqlite decrypt' and its key, then parse the copy"
	reasonNotSQLite = "not a SQLite file at the Signal database path"
	reasonOld       = "Signal database version %d is not supported (oldest: 215): %s"
)

// Parser is the android.signal parser. It holds no state.
type Parser struct{}

var _ parse.RowMapper = Parser{}

// ClaimableTables are the tables whose deleted rows the typed recovery maps: every row gives a record, a counted
// warning, or (the event row of a stored call) is told by the record of the call.
func ClaimableTables() []string { return []string{tblMessage, tblCall, tblRecipient} }

// Meta describes the parser.
func (Parser) Meta() parse.Meta {
	meta := parse.Meta{
		Name: Name, Version: Version, Title: "Android Signal messages, calls and contacts (decrypted signal.db)",
		Platforms: []string{parse.PlatformAndroid},
		Emits: []parse.Emit{
			{Type: message.Type, PayloadVersion: message.PayloadVersion},
			{Type: call.Type, PayloadVersion: call.PayloadVersion},
			{Type: contact.Type, PayloadVersion: contact.PayloadVersion},
		},
		Inputs: []parse.InputSpec{
			{Role: "db", Required: true, Globs: []string{"android:**/org.thoughtcrime.securesms/databases/signal.db"}},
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
	return []parse.TableMapping{messageMapping(e), callMapping(e), recipientMapping()}
}

// needed are the tables a supported database has; joins are the ones read when they exist. A key that is joined by
// rowid must be the rowid alias, or the wrong row would be attached.
func needed() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblMessage, Need: messageRequired(), Alias: "_id"},
		{Table: tblRecipient, Need: []string{"type", "e164", "aci"}, Alias: "_id"},
		{Table: tblThread, Need: []string{"recipient_id"}, Alias: "_id"},
		{Table: tblAttachment, Need: []string{"message_id", "data_file", "content_type"}, Alias: "_id"},
	}
}

// rowTables are the tables beside the needed ones whose rows give records. A supported database may lack one, but one
// that is there must have its columns, or its rows would be lost after others were stored.
func rowTables() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblCall, Need: []string{"peer", "type", "direction", "event", "timestamp"}, Optional: true},
		{Table: tblReaction, Need: []string{"message_id", "author_id", "emoji"}, Optional: true},
	}
}

func joins() []rowrun.Req {
	return []rowrun.Req{
		{Table: tblCallLink, Need: []string{"recipient_id", "name"}, Optional: true},
		{Table: tblGroups, Need: []string{"group_id", "title"}, Optional: true},
		{Table: tblMembership, Need: []string{"group_id", "recipient_id"}, Optional: true},
		{Table: tblRemapped, Need: []string{"old_id", "new_id"}, Optional: true},
		{Table: "mention", Need: []string{"message_id", "recipient_id"}, Optional: true},
		{Table: "poll", Need: []string{"_id", "message_id", "question"}, Optional: true},
		{Table: "poll_option", Need: []string{"poll_id", "option_text"}, Optional: true},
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
			if v := db.Info().Stored.UserVersion; v < minVersion {
				got.Reason = fmt.Sprintf(reasonOld, v, got.Reason)
			}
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
	e, ce := &memo{}, &counter{Emitter: out, senders: map[int64]string{}}
	steps := []rowrun.Step{
		{Mapping: recipientMapping()},
		{Mapping: messageMapping(e)},
		{Mapping: callMapping(e), Optional: true},
		{Mapping: reactionMapping(e), Optional: true},
	}
	if _, err := rowrun.Run(ctx, in, ce, steps); err != nil {
		return fmt.Errorf("%s: %w", Name, err)
	}
	out.Note("local_user", ce.localUser())
	if ce.unknown > 0 {
		return out.Warn(ctx, "sqlite:table="+tblMessage, strconv.FormatInt(ce.unknown, 10)+" message rows have a type this parser does not know")
	}
	return nil
}

// unmappedTables hold content that gives no record; the ones present are noted.
func unmappedTables() []string {
	return []string{
		"distribution_list", "distribution_list_member", "drafts", "group_receipts", "identities", "msl_payload", "name_collision",
		"payments", "poll_vote", "sticker", "story_sends",
	}
}

// databaseUser is the Android user in a path below /data/user/<n>/; /data/data/ is user 0.
func databaseUser(logical string) string {
	_, rest, ok := strings.Cut(logical, "/data/user/")
	if !ok {
		if strings.Contains(logical, "/data/data/") {
			return "0"
		}
		return "unknown"
	}
	user, _, _ := strings.Cut(rest, "/")
	if n, err := strconv.ParseUint(user, 10, 31); err == nil {
		return strconv.FormatUint(n, 10)
	}
	return "unknown"
}

func noteStore(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	files := filesOf(in)
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return err
	}
	defer db.Release()
	version := db.Info().Header.UserVersion
	if err := checkSchema(ctx, db, out); err != nil {
		if version < minVersion {
			return fmt.Errorf("version %d is older than the oldest supported one (%d): %w", version, minVersion, err)
		}
		return err
	}
	out.Note("database_user", databaseUser(in.Primary.Logical))
	out.Note("database_version", strconv.FormatInt(int64(version), 10))
	if version < minVersion || version > maxVersion {
		out.Note("database_version_state", "outside the versions whose layout was read (215 to 333): the tables have the expected columns")
	}
	rep, err := census.Take(ctx, files, in.Budget, nil)
	if err != nil {
		return err
	}
	var present []string
	for _, o := range rep.Objects {
		if n := strings.ToLower(o.Name); o.Type == "table" && slices.Contains(unmappedTables(), n) {
			present = append(present, n)
		}
	}
	slices.Sort(present)
	if len(present) > 0 {
		out.Note("unmapped_tables", strings.Join(slices.Compact(present), ","))
	}
	return nil
}

// checkSchema checks the live view: a table whose rows give records must be readable, a needed one with its key as the
// rowid alias; a join table that is not is stated once, and its joins fail as undecided row by row.
func checkSchema(ctx context.Context, db *sqlitedb.DB, out parse.Emitter) error {
	records := slices.Concat(needed(), rowTables())
	for i, rq := range slices.Concat(records, joins(), []rowrun.Req{{Table: tblCall, Need: []string{"message_id"}, Optional: true}}) {
		t, err := db.Table(ctx, rq.Table, rq.Need, nil)
		if errors.Is(err, sqlitedb.ErrNoSuchTable) && rq.Optional {
			continue
		}
		if err == nil && rq.Alias != "" {
			if i := t.Col(rq.Alias); i < 0 || !t.Cols()[i].RowidAlias {
				err = &sqlitedb.UnsupportedSchemaError{Table: rq.Table, Reason: "column " + rq.Alias + " is not the rowid alias"}
			}
		}
		var us *sqlitedb.UnsupportedSchemaError
		switch {
		case err == nil:
		case i < len(records) || !errors.As(err, &us):
			return err
		default:
			out.Note("join_undecided."+rq.Table, "the table does not have the expected columns")
			if err := out.Warn(ctx, "sqlite:schema", "table "+rq.Table+" does not have the expected columns: what it says of messages and calls is unknown"); err != nil {
				return err
			}
		}
	}
	return nil
}

// maxSenders bounds the ids counter keeps; more than one already means that the local user is not known.
const maxSenders = 1000

// counter counts what only the whole table shows: the rows of an unknown type and who sent the outgoing rows.
type counter struct {
	parse.Emitter
	unknown int64
	senders map[int64]string // recipient id -> address
	same    bool             // an outgoing row names one person as sender and recipient
}

func (c *counter) Emit(ctx context.Context, r records.Record) error {
	raw, _ := r.Payload["raw"].(map[string]any)
	if raw["source_table"] == tblMessage {
		n, ok := raw["type"].(int64)
		if !ok || decodeType(n).Class == classUnknown {
			c.unknown++
		}
		from, _ := raw["from"].(map[string]any)
		id, ok := from["recipient_id"].(int64)
		switch {
		case !ok || r.Payload["direction"] != message.DirOut:
		case raw["sender_state"] == stateSameSender: // it does not prove who the sender is
			c.same = true
		case len(c.senders) < maxSenders:
			addr := ""
			for _, col := range addressColumns() {
				if v, _ := from[col].(string); addr == "" {
					addr = v
				}
			}
			c.senders[id] = addr
		}
	}
	return c.Emitter.Emit(ctx, r)
}

// stateSameSender marks an outgoing row from a person to the same person: a note to self, or a row the app moved to its
// new layout while it did not know its own user, which names the other person twice.
const stateSameSender = "same-as-recipient"

// localUser is the one sender of all outgoing messages (R7): the database marks the local user nowhere.
func (c *counter) localUser() string {
	switch len(c.senders) {
	case maxSenders:
		return "unknown: at least " + strconv.Itoa(maxSenders) + " senders of outgoing messages"
	case 0:
		if c.same {
			return "unknown: every outgoing message has the same sender and recipient"
		}
		return "unknown: no outgoing message"
	case 1:
		for _, addr := range c.senders {
			if addr != "" {
				return addr
			}
		}
		return "unknown: the sender of the outgoing messages has no address"
	}
	return "unknown: " + strconv.Itoa(len(c.senders)) + " senders of outgoing messages"
}
