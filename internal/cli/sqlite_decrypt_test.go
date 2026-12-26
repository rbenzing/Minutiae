package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
)

func cipherFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../decode/sqlcipher/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cipherKey(t *testing.T, profile string) string {
	t.Helper()
	var exp map[string]struct{ Key string }
	if err := json.Unmarshal(cipherFile(t, "expect.json"), &exp); err != nil {
		t.Fatal(err)
	}
	return exp[profile].Key
}

func addPulledFile(t *testing.T, dir, remote string, data []byte) string {
	t.Helper()
	c, err := evidence.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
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
	return rec.ID
}

// The whole route: decrypt, verify, and recover from the copy with the log it was paired with.
func TestSQLiteDecryptEndToEnd(t *testing.T) {
	for _, profile := range []string{"passphrase-v3", "rawkey-v4"} {
		dir := newCLICase(t)
		db := addPulledFile(t, dir, "/data/s.db", cipherFile(t, profile+".db"))
		wal := addPulledFile(t, dir, "/data/s.db-wal", cipherFile(t, profile+".db-wal"))
		key := cipherKey(t, profile)
		keyFile := filepath.Join(t.TempDir(), "key.txt")
		if err := os.WriteFile(keyFile, []byte(key+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out := run(t, Deps{}, "sqlite", "decrypt", "--case", dir, "--key-file", keyFile, "--json", db)
		if code != 0 || strings.Contains(out, key) {
			t.Fatalf("exit %d: %s", code, out)
		}
		var res sqliteDecryptJSON
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Artifacts) != 2 || res.Artifacts[0].Parent != db || res.Artifacts[1].Parent != wal || res.Log.ArtifactID != wal {
			t.Fatalf("%s", out)
		}
		copied := res.Artifacts[0].ID
		code, out = run(t, Deps{}, "sqlite", "recover", "--case", dir, "--json", copied)
		if code != 0 || !strings.Contains(out, `"artifact_id": "`+res.Artifacts[1].ID+`"`) {
			t.Errorf("recover from the copy: exit %d, or the log is not paired: %s", code, out)
		}
		var rec sqliteReportJSON
		if err := json.Unmarshal([]byte(out), &rec); err != nil || rec.Counts.Written == 0 {
			t.Errorf("no deleted row came out of the copy: %v", err)
		}
		if code, out = run(t, Deps{}, "case", "verify", "--case", dir); code != 0 {
			t.Errorf("verify: %d %s", code, out)
		}
	}
}

func TestSQLiteDecryptRefusals(t *testing.T) {
	dir := newCLICase(t)
	db := addPulledFile(t, dir, "/data/s.db", cipherFile(t, "passphrase-v3.db"))
	key := cipherKey(t, "passphrase-v3")
	for name, tc := range map[string]struct {
		in   string
		args []string
		code int
		want string
	}{
		"wrong key":      {strings.Repeat("ab", 32), nil, 1, "does not fit"},
		"no key":         {"SECRETWORDS", nil, 2, "neither 64 nor 96"},
		"both log ways":  {key, []string{"--wal", "x", "--no-wal"}, 2, "exclude each other"},
		"unknown log":    {key, []string{"--wal", "x"}, 1, "x"},
		"no log held":    {key, nil, 0, "none found"},
		"log turned off": {key, []string{"--no-wal"}, 0, "not searched"},
	} {
		args := append([]string{"sqlite", "decrypt", "--case", dir, "--key-file", "-", db}, tc.args...)
		code, out := run(t, Deps{In: strings.NewReader(tc.in)}, args...)
		if code != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out, "SECRET") || strings.Contains(out, tc.in) {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
}

// A key typed where the name of its file belongs is not shown.
func TestSQLiteDecryptDoesNotEchoAMistypedKey(t *testing.T) {
	dir := newCLICase(t)
	db := addPulledFile(t, dir, "/data/s.db", cipherFile(t, "passphrase-v3.db"))
	key := cipherKey(t, "passphrase-v3")
	code, out := run(t, Deps{}, "sqlite", "decrypt", "--case", dir, "--key-file", key, db)
	if code != 2 || strings.Contains(out, key) || !strings.Contains(out, "--key-file: ") {
		t.Errorf("exit %d: %s", code, out)
	}
}

// A log the backup lists and the case lacks is said to be missing, on the screen, in the JSON and in the case.
func TestSQLiteDecryptReportsABackupLogTheCaseDoesNotHold(t *testing.T) {
	enc := cipherFile(t, "rawkey-v4.db")
	w := newWALBackupWith(t, backupPlistNo, []iosBackupFile{{"HomeDomain", "Library/S/s.db", enc}}, backupExtras{listedOnly: []iosBackupFile{{"HomeDomain", "Library/S/s.db-wal", nil}}})
	c, err := evidence.Open(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	man, err := c.Manifest()
	_ = c.Close()
	if err != nil {
		t.Fatal(err)
	}
	db := ""
	for _, r := range man {
		if r.Size == int64(len(enc)) && r.Source.Kind == "backup" {
			db = r.ID
		}
	}
	in := func() Deps { return Deps{In: strings.NewReader(cipherKey(t, "rawkey-v4"))} }
	code, out := run(t, in(), "sqlite", "decrypt", "--case", w.dir, "--key-file", "-", db)
	if code != 0 || !strings.Contains(out, "case holds no such file") {
		t.Errorf("exit %d: %s", code, out)
	}
	code, out = run(t, in(), "sqlite", "decrypt", "--case", w.dir, "--key-file", "-", "--json", db)
	var res sqliteDecryptJSON
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	if res.BackupSiblings == nil || !res.BackupSiblings.WALListedNotHeld || res.Artifacts[0].Decryption.LogSearch != "listed-not-held" {
		t.Errorf("%s", out)
	}
}

// Two runs over one database give two copies, each read with the log of its own run.
func TestSQLiteDecryptTwiceKeepsTheRunsApart(t *testing.T) {
	dir := newCLICase(t)
	db := addPulledFile(t, dir, "/data/s.db", cipherFile(t, "rawkey-v4.db"))
	addPulledFile(t, dir, "/data/s.db-wal", cipherFile(t, "rawkey-v4.db-wal"))
	for range 2 {
		code, out := run(t, Deps{In: strings.NewReader(cipherKey(t, "rawkey-v4"))}, "sqlite", "decrypt", "--case", dir, "--key-file", "-", "--json", db)
		var res sqliteDecryptJSON
		if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || len(res.Artifacts) != 2 {
			t.Fatalf("exit %d, %v: %s", code, err, out)
		}
		code, out = run(t, Deps{}, "sqlite", "recover", "--case", dir, "--list", "--json", res.Artifacts[0].ID)
		if code != 0 || !strings.Contains(out, `"artifact_id": "`+res.Artifacts[1].ID+`"`) {
			t.Errorf("exit %d, not the log of its own run: %s", code, out)
		}
	}
}

func TestProvenanceOfADecryptedCopyKeepsItsSnapshot(t *testing.T) {
	var b strings.Builder
	h := records.Hop{Artifact: evidence.ManifestRecord{ID: "c", Source: evidence.Source{Kind: evidence.KindDecrypt, Derived: &evidence.Derivation{
		ParentID: "p", Snapshot: &evidence.SnapshotRef{Name: "snap", Xid: 7}, Decryption: &evidence.Decryption{Role: "database", Pages: 9, ZeroPages: 2},
	}}}}
	printProvHop(&b, records.Provenance{Chain: []records.Hop{h}}, 0, h)
	if out := b.String(); !strings.Contains(out, `snapshot "snap" (xid 7)`) || !strings.Contains(out, "9 pages, 2 empty, 0 failed") {
		t.Error(out)
	}
}
