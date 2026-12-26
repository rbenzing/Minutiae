package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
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
		"wrong key":     {strings.Repeat("ab", 32), nil, 1, "does not fit"},
		"no key":        {"SECRETWORDS", nil, 2, "neither 64 nor 96"},
		"both log ways": {key, []string{"--wal", "x", "--no-wal"}, 2, "exclude each other"},
		"unknown log":   {key, []string{"--wal", "x"}, 1, "x"},
		"no log held":   {key, nil, 0, "none found"},
	} {
		args := append([]string{"sqlite", "decrypt", "--case", dir, "--key-file", "-", db}, tc.args...)
		code, out := run(t, Deps{In: strings.NewReader(tc.in)}, args...)
		if code != tc.code || !strings.Contains(out, tc.want) || strings.Contains(out, "SECRET") || strings.Contains(out, tc.in) {
			t.Errorf("%s: exit %d: %s", name, code, out)
		}
	}
}
