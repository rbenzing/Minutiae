package chat

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/census"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
)

// ReasonNotSQLite is the reason of Probe for a file that is no database.
const ReasonNotSQLite = "not a SQLite file at the path of the application's database"

// Probe is rowrun.Probe for a path that names the application's database: whatever cannot be read there is encrypted or
// unsupported, never "another kind of file".
func Probe(ctx context.Context, in *parse.Input, reqs []rowrun.Req) (parse.Applicability, error) {
	if in == nil || in.Primary.R == nil {
		return parse.Applicability{}, rowrun.ErrNilInput
	}
	got, err := rowrun.Probe(ctx, in, reqs)
	if err != nil || got.Status != parse.NotApplicable {
		return got, err
	}
	got.Status = parse.UnsupportedSchema
	db, err := sqlitedb.Open(ctx, sqlitedb.Files{DB: in.Primary.R, DBSize: in.Primary.Size}, in.Budget)
	switch {
	case errors.Is(err, sqlitedb.ErrNotSQLite):
		got.Reason = ReasonNotSQLite
	case err != nil:
		return parse.Applicability{}, err
	default:
		db.Release()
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

// CheckStore checks the live view (Probe sees only the main file): every table of reqs must be readable with its
// columns, unless it is optional and not there, and a key that is joined by rowid must be the rowid alias. It notes the
// version and which of the unmapped tables, which hold content that gives no record, are present.
func CheckStore(ctx context.Context, in *parse.Input, out parse.Emitter, reqs []rowrun.Req, unmapped []string) error {
	files := filesOf(in)
	db, err := sqlitedb.Open(ctx, files, in.Budget)
	if err != nil {
		return err
	}
	defer db.Release()
	for _, rq := range reqs {
		t, err := db.Table(ctx, rq.Table, rq.Need, nil)
		if errors.Is(err, sqlitedb.ErrNoSuchTable) && rq.Optional {
			continue
		}
		if err != nil {
			return err
		}
		if rq.Alias != "" {
			if i := t.Col(rq.Alias); i < 0 || !t.Cols()[i].RowidAlias {
				return &sqlitedb.UnsupportedSchemaError{Table: rq.Table, Reason: "column " + rq.Alias + " is not the rowid alias"}
			}
		}
	}
	out.Note("database_version", strconv.FormatInt(int64(db.Info().Header.UserVersion), 10))
	specs := make([]census.CountSpec, len(unmapped))
	for i, t := range unmapped {
		specs[i].Table = t
	}
	rep, err := census.Take(ctx, files, in.Budget, specs)
	if err != nil {
		return err
	}
	var present []string
	for i, c := range rep.Counts { // no records: nobody should read their silence as absence
		switch {
		case !c.Present:
		case c.Unreadable != "":
			present = append(present, unmapped[i]+"=unknown")
		case c.Rows > 0:
			present = append(present, unmapped[i]+"="+strconv.FormatInt(c.Rows, 10))
		}
	}
	slices.Sort(present)
	if len(present) > 0 {
		out.Note("unmapped_tables", strings.Join(present, ","))
	}
	return nil
}

// DatabaseUser is the Android user in a path below /data/user/<n>/; /data/data/ is user 0.
func DatabaseUser(logical string) string {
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
