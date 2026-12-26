package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

const signalPath = "/data/user/10/org.thoughtcrime.securesms/databases/signal.db"

func unpacked(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// androidCase is a case whose device DEV is known as an Android phone and that holds Signal's database and its log.
func androidCase(t *testing.T, db, wal string) (dir, dbID string) {
	t.Helper()
	dir = newCLICase(t)
	c, err := evidence.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Audit.Append("acquire.start", "DEV", map[string]any{"acquisition_id": "acq", "type": "logical"})
	if err := errors.Join(err, c.Close()); err != nil {
		t.Fatal(err)
	}
	dbID = addPulledFile(t, dir, signalPath, unpacked(t, db))
	addPulledFile(t, dir, signalPath+"-wal", unpacked(t, wal))
	return dir, dbID
}

// iosSignalCase is a case with one backup that holds Signal's database and its log.
func iosSignalCase(t *testing.T, db, wal string) (dir, dbID string) {
	t.Helper()
	const domain, rel = "AppDomainGroup-group.org.whispersystems.signal.group", "grdb/signal.sqlite"
	c := recordstest.NewCase(t)
	recs := (&iosBackupBuilder{t: t, c: c, acq: "acq"}).backup("DEV", cliPlistNo, map[iosE2EFile][]byte{
		{domain, rel}: unpacked(t, db), {domain, rel + "-wal"}: unpacked(t, wal),
	})
	dir = c.Dir
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, recs["ios:"+domain+"/"+rel].ID
}

// recordTexts is every live record of the case without what names the artifact or the place in the file.
func recordTexts(t *testing.T, dir string) []string {
	t.Helper()
	c, err := evidence.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	r, err := records.NewReader(c)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	err = r.EachFull(t.Context(), records.Filter{}, func(f records.Full) error {
		if f.Recovered || f.Deleted {
			return nil
		}
		j, err := json.Marshal([]any{f.Type, recTimeJSON(f.TS), recTimeJSON(f.TSEnd), f.Summary, f.Body, f.Payload})
		out = append(out, string(j))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// A Signal database the real library encrypted gives, once decrypted, the records of the plain database. The message
// bodies reach their final values only in the encrypted log.
func TestSignalFromTheEncryptedDatabaseToRecords(t *testing.T) {
	for _, tc := range []struct {
		parser, plain, profile string
		caseOf                 func(t *testing.T, db, wal string) (dir, dbID string)
	}{
		{"android.signal", "../parsers/androidsignal/testdata/signal-333", "passphrase-v3", androidCase},
		{"ios.signal", "../parsers/iossignal/testdata/signal-ios-new", "rawkey-v4", iosSignalCase},
	} {
		t.Run(tc.parser, func(t *testing.T) { signalEndToEnd(t, tc.parser, tc.plain, tc.profile, tc.caseOf) })
	}
}

func signalEndToEnd(t *testing.T, parser, plainFile, profile string, caseOf func(t *testing.T, db, wal string) (dir, dbID string)) {
	plain, _ := caseOf(t, plainFile+".db.gz", plainFile+".db-wal.gz")
	if code, out := run(t, Deps{}, "parse", "run", "--case", plain, "--parser", parser); code != 0 {
		t.Fatalf("parse the plain database: %d %s", code, out)
	}

	encrypted := "testdata/" + filepath.Base(plainFile) + ".encrypted.db"
	dir, db := caseOf(t, encrypted+".gz", encrypted+"-wal.gz")
	code, out := run(t, Deps{}, "parse", "run", "--case", dir, "--parser", parser)
	if code != 1 || !strings.Contains(out, "sqlite decrypt") {
		t.Errorf("the encrypted database does not name the next step: exit %d %s", code, out)
	}
	if got := recordTexts(t, dir); len(got) != 0 {
		t.Fatalf("%d records out of an encrypted database", len(got))
	}
	keyFile := filepath.Join(t.TempDir(), "key.txt")
	if err := os.WriteFile(keyFile, []byte(cipherKey(t, profile)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out = run(t, Deps{}, "sqlite", "decrypt", "--case", dir, "--key-file", keyFile, db); code != 0 {
		t.Fatalf("decrypt: %d %s", code, out)
	}
	// The original stays in the case and stays unreadable: that is still reported, beside the copy's records.
	if code, out = run(t, Deps{}, "parse", "run", "--case", dir, "--parser", parser); code != 1 || !strings.Contains(out, "complete 1, unparsed 1") {
		t.Fatalf("parse the copy: %d %s", code, out)
	}
	want, got := recordTexts(t, plain), recordTexts(t, dir)
	if len(want) < 50 {
		t.Fatalf("only %d records in the plain case", len(want))
	}
	if !slices.Equal(got, want) {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Errorf("first difference:\n got %s\nwant %s", got[i], want[i])
				break
			}
		}
		t.Errorf("%d records from the decrypted copy, %d from the plain database", len(got), len(want))
	}
	if code, out = run(t, Deps{}, "case", "verify", "--case", dir); code != 0 {
		t.Errorf("verify: %d %s", code, out)
	}
}
