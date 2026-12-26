package androidsignal_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/androidsignal"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// parseDB runs Parse over the bytes of a database at the app path.
func parseDB(t testing.TB, db []byte) parsertest.Result {
	t.Helper()
	h := parsertest.NewHarness(t)
	b := parsertest.Fixture{Files: map[string][]byte{"db": db}}.Bundle(h, remotePlain)
	p := androidsignal.Parser{}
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
		{"oldest", dbOf(t, "signal-215"), string(parse.Applicable), ""},
		{"newest", dbOf(t, "signal-333"), string(parse.Applicable), ""},
		{"encrypted", noise, string(parse.Encrypted), "minutiae sqlite decrypt"},
		{"version 184", dbOf(t, "signal-old"), string(parse.UnsupportedSchema), "version 184 is not supported (oldest: 215)"},
		{"another database", dbOf(t, "signal-other"), string(parse.UnsupportedSchema), "version 1 is not supported"},
		{"text", []byte(strings.Repeat("not a database ", 500)), string(parse.UnsupportedSchema), "not a SQLite file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := parsertest.NewHarness(t)
			b := parsertest.Fixture{Files: map[string][]byte{"db": tc.db}}.Bundle(h, remotePlain)
			p := androidsignal.Parser{}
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
	res := parseDB(t, dbOf(t, "signal-old"))
	if res.Err == nil || !strings.Contains(res.Err.Error(), "version 184 is older than the oldest supported one (215)") || len(res.Records) != 0 {
		t.Errorf("err %v, %d records; want the version named and no record", res.Err, len(res.Records))
	}
}

// A table whose rows give records must have its columns: without them nothing is read, and Probe says so.
func TestANeededTableWithoutItsColumnFails(t *testing.T) {
	for _, tc := range [][2]string{
		{"to_recipient_id INTEGER", "tx_recipient_id INTEGER"},
		{"direction INTEGER", "dirextion INTEGER"}, // call
		{"emoji TEXT NOT NULL", "emoxi TEXT NOT NULL"},
	} {
		db := patched(t, dbOf(t, "signal-215"), tc[0], tc[1])
		if res := parseDB(t, db); res.Err == nil || len(res.Records) != 0 {
			t.Errorf("%s: err %v, %d records; want an error and no record", tc[1], res.Err, len(res.Records))
		}
		h, p := parsertest.NewHarness(t), androidsignal.Parser{}
		b := parsertest.Fixture{Files: map[string][]byte{"db": db}}.Bundle(h, remotePlain)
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
	t.Run("remapped recipients", func(t *testing.T) {
		res := parseDB(t, patched(t, dbOf(t, "signal-215"), "old_id INTEGER", "olx_id INTEGER"))
		if res.Err != nil || res.Notes["join_undecided.remapped_recipients"] == "" {
			t.Fatalf("err %v, notes %v", res.Err, res.Notes)
		}
		from, _ := rawOf(t, res, "message", "11")["from"].(map[string]any)
		if from["state"] != "undecided" {
			t.Errorf("the sender of message 11 is %v, want undecided", from)
		}
	})
	t.Run("calls", func(t *testing.T) {
		db := patched(t, dbOf(t, "signal-215"), "message_id INTEGER DEFAULT NULL, peer", "messagx_id INTEGER DEFAULT NULL, peer")
		res := parseDB(t, db)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		// message 41 has its call in the call table: when that cannot be asked, the event is told, with the doubt stated
		raw := rawOf(t, res, "message", "41")
		if l, _ := raw["join_undecided"].([]any); len(l) != 1 || l[0] != "call" {
			t.Errorf("join_undecided = %v, want call", raw["join_undecided"])
		}
	})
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
	db := dbOf(t, "signal-215")
	for _, f := range []string{marker, forms[0], forms[2]} {
		if !bytes.Contains(db, []byte(f)) {
			t.Fatalf("the fixture holds no %q: the check proves nothing", f)
		}
	}
	for _, v := range parsedVariants() {
		h := parsertest.NewHarness(t)
		p := androidsignal.Parser{}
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
	b, p := bundle(t, h, "signal-333"), androidsignal.Parser{}
	parsertest.AssertDeterministic(t, func() parsertest.Result { return h.RunLenient(p, b.Input(h, p, false)) })
}

// A recovered row maps as the live row does.
func TestMappersAreSourceAgnostic(t *testing.T) {
	h := parsertest.NewHarness(t)
	parsertest.AssertMapperSourceAgnostic(t, h, androidsignal.Parser{}, bundle(t, h, "signal-215"), 100)
}

// A recovered message that lost its row number says so and joins nothing by it.
func TestARecoveredMessageWithoutItsRowNumber(t *testing.T) {
	h := parsertest.NewHarness(t)
	b := bundle(t, h, "signal-deleted")
	rr, ok := parsertest.FirstClaimedRow(t, h, androidsignal.Parser{}, b, "message", nil)
	if !ok {
		t.Fatal("the fixture delivers no message row to the typed pass")
	}
	rr.Rowid = nil
	got := parsertest.MapRecoveredRow(t, h, androidsignal.Parser{}, b, rr)
	if got.Err != nil || len(got.Records) != 1 {
		t.Fatalf("%+v, want one record", got)
	}
	raw, _ := got.Records[0].Payload["raw"].(map[string]any)
	if _, has := got.Records[0].Payload["guid"]; has || raw["rowid_state"] != "lost" {
		t.Errorf("payload %v: want no id and the state lost", got.Records[0].Payload)
	}
}

// A database cut anywhere gives a typed error or fewer rows with a warning, never fewer rows in silence.
func TestATruncatedDatabaseIsStated(t *testing.T) {
	db := dbOf(t, "signal-215")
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

// FuzzParseAndroidSignal mutates whole databases and requires the contract to hold: no panic, no refused record and only
// typed errors.
func FuzzParseAndroidSignal(f *testing.F) {
	for _, v := range []string{"signal-old", "signal-deleted"} {
		fx := parsertest.LoadFixture(f, "testdata", v)
		f.Add(fx.Files["db"], fx.Files["wal"], []byte(nil))
	}
	f.Fuzz(func(t *testing.T, db, wal, journal []byte) {
		parsertest.FuzzParse(t, androidsignal.Parser{}, remotePlain, db, wal, journal)
	})
}
