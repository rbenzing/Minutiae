package iostelegram_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// fuzzParser is ios.telegram with its own typed refusals accepted (plan "Parse errors"): a store that is not plaintext,
// not a Postbox store or of another version is the documented answer to hostile input, not a contract break. Every
// other error is still refused by parsertest.FuzzParseIOS unless it is one of the reader's typed hostile-input errors.
type fuzzParser struct{ iostelegram.Parser }

func (p fuzzParser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	err := p.Parser.Parse(ctx, in, out)
	for _, typed := range []error{
		iostelegram.ErrEncryptedStore, iostelegram.ErrHeaderUndecided, iostelegram.ErrNotSQLite,
		iostelegram.ErrNoMessageTable, iostelegram.ErrSignatureMismatch, iostelegram.ErrUnsupportedVersion,
		iostelegram.ErrVersionUndecided, iostelegram.ErrSignatureUndecided,
	} {
		if errors.Is(err, typed) {
			return nil
		}
	}
	return err
}

// maxSeedBytes is the largest file a fuzz seed may hold (docs/testing.md, T59; ruling T10d): every execution builds a
// case, so a big seed slows the target until the fuzzer explores nothing.
const maxSeedBytes = 64 << 10

// The minimal seed's rows: an outgoing text to user 1000002 (a contact in t16), an incoming group message from that
// user, the user's TelegramUser row and the group's TelegramGroup row (titled), so a seed reaches the t7 and t2 mappings,
// the peer join and the t16 lookup.
const (
	seedUser  = 1000002
	seedGroup = 1<<32 | 2000001
)

func seedRows() []string {
	return []string{
		insertT7(msgKey(seedUser, 1), blobLit(pbEntry(0, nil, "seed out", nil, nil, nil))),
		insertT7(msgKey(seedGroup, 2), blobLit(pbEntryAuthor(flagIncomingSeed, nil, seedUser, "seed in group", nil))),
		userRow(seedUser, pbStr("fn", "Seed")),
		insertT2(seedGroup, pbRoot(pbObj("TelegramGroup", pbI64("i", 2000001), pbStr("t", "Seed group")))),
		"INSERT INTO t16 VALUES " + t16Value(seedUser),
	}
}

// flagIncomingSeed is the Incoming flag bit of a t7 entry (design 10.1: bit 4, value 4).
const flagIncomingSeed = 4

// minimalSeed is the hand-built minimal Postbox store (rollback journal, no WAL) holding seedRows.
func minimalSeed(t testing.TB) []byte { return goStore(t, seedRows()...) }

// walSeed is a store in WAL mode whose main file holds the pinned tables, t0 key 1 and seedRows, and whose WAL holds
// one more committed message (id 3, "seed in wal"): the engine writes it with autocheckpoint off, and the files are read
// while the connection is open.
func walSeed(t testing.TB) (db, wal []byte) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "store.db")
	conn, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	defer func() { _ = conn.Close() }()
	stmts := append([]string{
		"PRAGMA page_size = 4096", "PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE t0 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t2 (key INTEGER PRIMARY KEY, value BLOB)",
		"CREATE TABLE t7 (key BLOB PRIMARY KEY, value BLOB)",
		"CREATE TABLE t16 (key BLOB PRIMARY KEY, value BLOB) WITHOUT ROWID",
		"INSERT INTO t0 VALUES (1, X'19000000')",
	}, seedRows()...)
	stmts = append(stmts, "PRAGMA wal_checkpoint(TRUNCATE)",
		insertT7(msgKey(seedUser, 3), blobLit(pbEntry(0, nil, "seed in wal", nil, nil, nil))))
	for _, s := range stmts {
		if _, err := conn.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return read(p), read(p + "-wal")
}

type fuzzSeed struct {
	name    string
	db, wal []byte
}

func fuzzSeeds(t testing.TB) []fuzzSeed {
	db, wal := walSeed(t)
	return []fuzzSeed{{name: "minimal", db: minimalSeed(t)}, {name: "wal", db: db, wal: wal}}
}

// TestTelegramIOSFuzzSeedsAreSmall (docs/testing.md, T59, ruling T10d): every seed file is at most maxSeedBytes; the
// minimal seed parses to its three records (two messages, one contact; the group row gives none) with the group's
// title from the t2 join and contact_row from t16, and the WAL seed adds the message only its WAL holds.
func TestTelegramIOSFuzzSeedsAreSmall(t *testing.T) {
	seeds := fuzzSeeds(t)
	for _, s := range seeds {
		for role, data := range map[string][]byte{"db": s.db, "wal": s.wal} {
			if len(data) > maxSeedBytes {
				t.Errorf("seed %s %s is %d bytes, over %d", s.name, role, len(data), maxSeedBytes)
			}
		}
	}
	res := parseOf(t, map[string][]byte{"db": seeds[0].db}, appRemote, appLogical)
	if res.Err != nil || len(res.Records) != 3 || len(res.Violations) != 0 {
		t.Fatalf("minimal seed: err %v, %d records, violations %v", res.Err, len(res.Records), res.Violations)
	}
	bodies := map[string]bool{}
	for _, r := range res.Records {
		bodies[r.Body] = true
		switch r.Type {
		case "message":
			if r.Body == "seed in group" && threadOf(r)["title"] != "Seed group" {
				t.Errorf("minimal seed: the group message's title %v, want Seed group from the t2 join", threadOf(r)["title"])
			}
		case "contact":
			if rawOf(r)["contact_row"] != true {
				t.Errorf("minimal seed: contact_row %v, want true from t16", rawOf(r)["contact_row"])
			}
		}
	}
	if !bodies["seed out"] || !bodies["seed in group"] {
		t.Errorf("minimal seed: bodies %v", bodies)
	}
	if len(seeds[1].wal) == 0 {
		t.Fatal("the WAL seed has an empty WAL")
	}
	wres := parseOf(t, map[string][]byte{"db": seeds[1].db, "wal": seeds[1].wal}, appRemote, appLogical)
	found := false
	for _, r := range wres.Records {
		found = found || r.Body == "seed in wal"
	}
	if wres.Err != nil || len(wres.Records) != 4 || !found {
		t.Errorf("WAL seed: err %v, %d records, the WAL's message found %v", wres.Err, len(wres.Records), found)
	}
}

// FuzzParseIOSTelegram (design 14) mutates whole stores (and their WAL) at the app path and requires the contract to
// hold: no panic, no refused record, only typed errors. The seeds are the hand-built minimal store and the WAL seed
// (each at most maxSeedBytes, ruling T10d); seeds run under go test, go test -fuzz is run by hand.
func FuzzParseIOSTelegram(f *testing.F) {
	for _, s := range fuzzSeeds(f) {
		f.Add(s.db, s.wal)
	}
	f.Fuzz(func(t *testing.T, db, wal []byte) {
		parsertest.FuzzParseIOS(t, fuzzParser{}, appRemote, appLogical, db, wal, nil)
	})
}
