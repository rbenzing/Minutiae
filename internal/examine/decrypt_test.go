package examine_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/sqlcipher"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

const cipherData = "../decode/sqlcipher/testdata/"

func cipherFixture(t *testing.T, name string) (db, wal []byte, key sqlcipher.Key, digits string) {
	t.Helper()
	read := func(p string) []byte {
		b, err := os.ReadFile(cipherData + p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var exp map[string]struct{ Key string }
	if err := json.Unmarshal(read("expect.json"), &exp); err != nil {
		t.Fatal(err)
	}
	digits = exp[name].Key
	key, err := sqlcipher.ParseKey([]byte(digits))
	if err != nil {
		t.Fatal(err)
	}
	return read(name + ".db"), read(name + ".db-wal"), key, digits
}

func addPulled(t *testing.T, c *evidence.Case, remote string, data []byte) evidence.ManifestRecord {
	t.Helper()
	w, err := c.NewArtifact("DEV", "acq", strings.TrimPrefix(remote, "/"), evidence.Source{Kind: "file", DeviceID: "DEV", RemotePath: remote})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	rec, err := w.Close()
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func verifyDecryptClean(t *testing.T, c *evidence.Case) {
	t.Helper()
	rep, err := c.VerifyWith(context.Background(), examine.VerifyChecks(examine.Options{})...)
	if err != nil || len(rep.Problems) != 0 {
		t.Errorf("verify: %q, %v", rep.Problems, err)
	}
}

func auditActions(t *testing.T, c *evidence.Case) (out []string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e struct{ Action string }
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Action)
	}
	return out
}

func TestDecryptDatabaseWritesLinkedCopies(t *testing.T) {
	for _, name := range []string{"passphrase-v3", "rawkey-v4"} {
		c := newCase(t)
		dbBytes, walBytes, key, digits := cipherFixture(t, name)
		db, wal := addPulled(t, c, "/data/x.db", dbBytes), addPulled(t, c, "/data/x.db-wal", walBytes)
		sum, err := examine.DecryptDatabase(context.Background(), c, db.ID, wal.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		if len(sum.Artifacts) != 2 || sum.Files != 2 {
			t.Fatalf("%+v", sum)
		}
		for i, want := range []struct {
			parent evidence.ManifestRecord
			role   string
		}{{db, evidence.DecryptedDatabase}, {wal, evidence.DecryptedLog}} {
			a := sum.Artifacts[i]
			d := a.Source.Derived
			if a.Source.Kind != evidence.KindDecrypt || a.Incomplete || a.Size != want.parent.Size || d.ParentID != want.parent.ID ||
				d.ParentSHA256 != want.parent.SHA256 || d.Decryption.Role != want.role || d.Decryption.Database != db.ID || d.Decryption.Profile != name {
				t.Errorf("%s: %+v, %+v", name, a, d)
			}
		}
		acts := strings.Join(auditActions(t, c), " ")
		if s, a := strings.Index(acts, "analysis.start"), strings.LastIndex(acts, "artifact.create"); s < 0 || a < s {
			t.Errorf("the audit does not start before the write: %s", acts)
		}
		verifyDecryptClean(t, c)
		// no file of the case holds the key, as text or as bytes
		raw, root := string(mustHex(t, digits)), os.DirFS(c.Dir)
		if err := fs.WalkDir(root, ".", func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || e.Name() == "case.lock" {
				return err
			}
			b, err := fs.ReadFile(root, p)
			if err == nil && (strings.Contains(strings.ToLower(string(b)), digits) || strings.Contains(string(b), raw)) {
				t.Errorf("%s holds the key", p)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDecryptDatabaseRefusesBeforeItWrites(t *testing.T) {
	c := newCase(t)
	dbBytes, walBytes, key, digits := cipherFixture(t, "passphrase-v3")
	_, otherWAL, _, _ := cipherFixture(t, "rawkey-v4")
	db, wal, foreign := addPulled(t, c, "/x.db", dbBytes), addPulled(t, c, "/x.db-wal", walBytes), addPulled(t, c, "/y-wal", otherWAL)
	wrong, err := sqlcipher.ParseKey([]byte("ff" + digits[2:]))
	if err != nil {
		t.Fatal(err)
	}
	before, err := c.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		wal  string
		key  sqlcipher.Key
		want error
	}{
		"wrong key":             {wal.ID, wrong, sqlcipher.ErrKeyMismatch},
		"log of another":        {foreign.ID, key, sqlcipher.ErrLogMismatch},
		"the database twice":    {db.ID, key, examine.ErrNotDecryptInput},
		"a log not in the case": {"nope", key, evidence.ErrUnknownArtifact},
	} {
		if _, err := examine.DecryptDatabase(context.Background(), c, db.ID, tc.wal, tc.key); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(c.Dir, filepath.FromSlash(wal.Path)), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := examine.DecryptDatabase(context.Background(), c, db.ID, wal.ID, key); !errors.Is(err, evidence.ErrIntegrity) {
		t.Errorf("a changed log: %v", err)
	}
	after, err := c.Manifest()
	if err != nil || len(after) != len(before) {
		t.Errorf("%d artifacts, %d before, %v", len(after), len(before), err)
	}
}

func TestDecryptDatabaseFlagsFailedPagesAndRefusesACopy(t *testing.T) {
	c := newCase(t)
	dbBytes, _, key, _ := cipherFixture(t, "rawkey-v4")
	dbBytes[2*sqlcipher.PageSize+9] ^= 1
	sum, err := examine.DecryptDatabase(context.Background(), c, addPulled(t, c, "/x.db", dbBytes).ID, "", key)
	if err != nil {
		t.Fatal(err)
	}
	a := sum.Artifacts[0]
	if !a.Incomplete || !strings.Contains(a.Error, "1 of 9 pages failed") || a.Source.Derived.Decryption.FailedPages != 1 || sum.Skipped != 1 || sum.Files != 0 {
		t.Errorf("%+v, %+v", a, sum)
	}
	verifyDecryptClean(t, c)
	if _, err := examine.DecryptDatabase(context.Background(), c, a.ID, "", key); !errors.Is(err, examine.ErrNotDecryptInput) {
		t.Errorf("a copy as input: %v", err)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
