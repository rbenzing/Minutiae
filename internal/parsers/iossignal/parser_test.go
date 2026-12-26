package iossignal_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iossignal"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// parseDB runs Parse over the bytes of a database at the app path.
func parseDB(t testing.TB, db []byte) parsertest.Result {
	t.Helper()
	h := parsertest.NewHarness(t)
	b := parsertest.Fixture{Files: map[string][]byte{"db": db}}.BundleIOS(h, remotePlain, "ios:"+remotePlain)
	p := iossignal.Parser{}
	return h.RunLenient(p, b.Input(h, p, false))
}

func dbOf(t testing.TB, variant string) []byte {
	t.Helper()
	return parsertest.LoadFixture(t, "testdata", variant).Files["db"]
}

// patched is the database with every occurrence of old, which is in the schema, replaced by a text of the same length.
func patched(t testing.TB, db []byte, old, repl string) []byte {
	t.Helper()
	if len(old) != len(repl) || !bytes.Contains(db, []byte(old)) {
		t.Fatalf("cannot patch %q to %q", old, repl)
	}
	return bytes.ReplaceAll(db, []byte(old), []byte(repl))
}

// Whatever lies at the path of Signal's database is Signal's: it is read, encrypted, or unsupported with a reason, and
// never reported as another kind of file.
func TestProbeSaysWhatToDo(t *testing.T) {
	noise := make([]byte, 64<<10)
	state := uint64(1)
	for i := range noise {
		state = state*6364136223846793005 + 1442695040888963407
		noise[i] = byte(state >> 56)
	}
	for _, tc := range []struct {
		name   string
		db     []byte
		status string
		want   string
	}{
		{"oldest", dbOf(t, "signal-ios-old"), string(parse.Applicable), ""},
		{"newest", dbOf(t, "signal-ios-new"), string(parse.Applicable), ""},
		{"encrypted", noise, string(parse.Encrypted), "minutiae sqlite decrypt"},
		{"encrypted with a readable header", append(bytes.Clone(dbOf(t, "signal-ios-old")[:32]), noise[32:]...), string(parse.Encrypted), "minutiae sqlite decrypt"},
		{"older than the attachment tables", dbOf(t, "signal-ios-legacy"), string(parse.UnsupportedSchema), "the layout of the Signal database is not supported"},
		{"another database", dbOf(t, "signal-ios-other"), string(parse.UnsupportedSchema), "the layout of the Signal database is not supported"},
		{"text", []byte(strings.Repeat("not a database ", 500)), string(parse.UnsupportedSchema), "not a SQLite file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := parsertest.NewHarness(t)
			b := parsertest.Fixture{Files: map[string][]byte{"db": tc.db}}.BundleIOS(h, remotePlain, "ios:"+remotePlain)
			p := iossignal.Parser{}
			got, err := p.Probe(context.Background(), b.Input(h, p, true))
			if err != nil || got.Status != tc.status || !strings.Contains(got.Reason, tc.want) {
				t.Errorf("Probe = %+v, %v; want %v with %q", got, err, tc.status, tc.want)
			}
		})
	}
}

// A database that is too old fails as a whole when it reaches Parse (Probe defers when a log is present): nothing is
// read in part.
func TestAnOldDatabaseIsNeverReadInPart(t *testing.T) {
	res := parseDB(t, dbOf(t, "signal-ios-legacy"))
	if res.Err == nil || !strings.Contains(res.Err.Error(), "no such table") || len(res.Records) != 0 {
		t.Errorf("err %v, %d records; want the missing table named and no record", res.Err, len(res.Records))
	}
}

// A table whose rows give records must have its columns: without them nothing is read, and Probe says so.
func TestANeededTableWithoutItsColumnFails(t *testing.T) {
	for _, tc := range [][2]string{
		{"uniqueThreadId TEXT NOT NULL", "uniqueThreadXd TEXT NOT NULL"},
		{"direction INTEGER NOT NULL", "dirextion INTEGER NOT NULL"}, // CallRecord
		{"emoji TEXT NOT NULL", "emoxi TEXT NOT NULL"},
		{"recipientRowID INTEGER ", "recipientRowID INTXXXX "}, // a join by rowid that is no longer the key
	} {
		db := patched(t, dbOf(t, "signal-ios-new"), tc[0], tc[1])
		if res := parseDB(t, db); res.Err == nil || len(res.Records) != 0 {
			t.Errorf("%s: err %v, %d records; want an error and no record", tc[1], res.Err, len(res.Records))
		}
		h, p := parsertest.NewHarness(t), iossignal.Parser{}
		b := parsertest.Fixture{Files: map[string][]byte{"db": db}}.BundleIOS(h, remotePlain, "ios:"+remotePlain)
		if got, err := p.Probe(context.Background(), b.Input(h, p, true)); err != nil || got.Status != string(parse.UnsupportedSchema) {
			t.Errorf("%s: Probe = %+v, %v", tc[1], got, err)
		}
	}
}

func rawOf(t testing.TB, res parsertest.Result, table string, rowid string) map[string]any {
	t.Helper()
	for _, r := range res.Records {
		if r.Locator == "sqlite:table="+table+";rowid="+rowid {
			raw, _ := r.Payload["raw"].(map[string]any)
			return raw
		}
	}
	t.Fatalf("no record of %s row %s", table, rowid)
	return nil
}

// Unknown is never absent: with a join table that cannot be used, what it says is undecided, not missing.
func TestAJoinThatCannotBeMadeIsUndecided(t *testing.T) {
	res := parseDB(t, patched(t, dbOf(t, "signal-ios-new"), "pastRevisionId INTEGER", "pastRevisixnId INTEGER"))
	if res.Err != nil || res.Notes["join_undecided.EditRecord"] == "" {
		t.Fatalf("err %v, notes %v", res.Err, res.Notes)
	}
	raw := rawOf(t, res, "model_TSInteraction", "13") // an older version of message 14
	if raw["revision_state"] != "superseded" || raw["latest_revision_state"] != "undecided" || raw["latest_revision"] != nil {
		t.Errorf("revision %v, latest %v (%v); want superseded and undecided", raw["revision_state"], raw["latest_revision"], raw["latest_revision_state"])
	}
}

// No key the database holds reaches a record, a note or a warning, as stored, in base64 or in hex (R9).
func TestKeysAreNeverEmitted(t *testing.T) {
	const marker = "NOT-A-KEY-" // every key of the fixtures starts with it
	var forms []string
	for off := range 3 { // base64 of the marker at each alignment, without the characters its neighbours change
		e := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", off) + marker))
		forms = append(forms, e[(off*8+5)/6:(off+len(marker))*8/6])
	}
	forms = append(forms, marker, hex.EncodeToString([]byte(marker)))
	db := dbOf(t, "signal-ios-old")
	if !bytes.Contains(db, []byte(marker)) {
		t.Fatal("the fixture holds no key: the check proves nothing")
	}
	for _, v := range parsedVariants() {
		h := parsertest.NewHarness(t)
		p := iossignal.Parser{}
		res := h.RunLenient(p, bundle(t, h, v).Input(h, p, false))
		for _, line := range parsertest.CanonicalResult(res) {
			for _, f := range forms {
				if strings.Contains(line, f) {
					t.Errorf("%s: %q is in the output: %.300s", v, f, line)
				}
			}
		}
	}
}

func TestSignalIsDeterministic(t *testing.T) {
	h := parsertest.NewHarness(t)
	b, p := bundle(t, h, "signal-ios-new"), iossignal.Parser{}
	parsertest.AssertDeterministic(t, func() parsertest.Result { return h.RunLenient(p, b.Input(h, p, false)) })
}

// A recovered row maps as the live row does.
func TestMappersAreSourceAgnostic(t *testing.T) {
	h := parsertest.NewHarness(t)
	parsertest.AssertMapperSourceAgnostic(t, h, iossignal.Parser{}, bundle(t, h, "signal-ios-old"), 100)
}

// A recovered message that lost its row number says so and joins nothing by it.
func TestARecoveredMessageWithoutItsRowNumber(t *testing.T) {
	h := parsertest.NewHarness(t)
	b := bundle(t, h, "signal-ios-deleted")
	rr, ok := parsertest.FirstClaimedRow(t, h, iossignal.Parser{}, b, "model_TSInteraction", nil)
	if !ok {
		t.Fatal("the fixture delivers no message row to the typed pass")
	}
	rr.Rowid = nil
	got := parsertest.MapRecoveredRow(t, h, iossignal.Parser{}, b, rr)
	if got.Err != nil || len(got.Records) != 1 {
		t.Fatalf("%+v, want one record", got)
	}
	raw, _ := got.Records[0].Payload["raw"].(map[string]any)
	if _, has := raw["row_id"]; has || raw["rowid_state"] != "lost" {
		t.Errorf("payload %v: want no row number and the state lost", got.Records[0].Payload)
	}
}

// A database cut anywhere gives a typed error or fewer rows with a warning, never fewer rows in silence.
func TestATruncatedDatabaseIsStated(t *testing.T) {
	db := dbOf(t, "signal-ios-old")
	whole, stated := len(parseDB(t, db).Records), 0
	for cut := len(db) - 4096; cut > 0; cut -= 4096 {
		res := parseDB(t, db[:cut])
		if res.Err != nil && !parsertest.HostileOK(res.Err) || len(res.Violations) != 0 || res.Refused != 0 {
			t.Fatalf("cut at %d: err %v, violations %v", cut, res.Err, res.Violations)
		}
		if res.Err != nil || len(res.Records) < whole {
			stated++
			if res.Err == nil && len(res.Warnings) == 0 {
				t.Errorf("cut at %d: %d of %d records and no warning", cut, len(res.Records), whole)
			}
		}
	}
	if stated == 0 {
		t.Error("no cut lost a row: the check proves nothing")
	}
}

// FuzzParseIOSSignal mutates whole databases and requires the contract to hold: no panic, no refused record and only
// typed errors.
func FuzzParseIOSSignal(f *testing.F) {
	for _, v := range []string{"signal-ios-legacy", "signal-ios-deleted"} {
		fx := parsertest.LoadFixture(f, "testdata", v)
		f.Add(fx.Files["db"], fx.Files["wal"], []byte(nil))
	}
	f.Fuzz(func(t *testing.T, db, wal, journal []byte) {
		parsertest.FuzzParseIOS(t, iossignal.Parser{}, remotePlain, "ios:"+remotePlain, db, wal, journal)
	})
}

// A transfer leaves a second database directory. Both are read, and each says where it lay: which one is live is not
// guessed.
func TestTwoDatabaseDirectoriesAreToldApart(t *testing.T) {
	for dir, remote := range map[string]string{"grdb": remotePlain, "grdb_1700000000000_42": remoteMoved} {
		h, p := parsertest.NewHarness(t), iossignal.Parser{}
		b := parsertest.Fixture{Files: map[string][]byte{"db": dbOf(t, "signal-ios-old")}}.BundleIOS(h, remote, "ios:"+remote)
		if res := h.RunLenient(p, b.Input(h, p, false)); res.Err != nil || res.Notes["database_directory"] != dir {
			t.Errorf("%s: err %v, note %q", dir, res.Err, res.Notes["database_directory"])
		}
	}
}
