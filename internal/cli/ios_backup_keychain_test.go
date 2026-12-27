package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func (b encryptedBackup) keychain(t *testing.T, args ...string) (int, string) {
	t.Helper()
	return run(t, Deps{In: strings.NewReader(b.password + "\n")}, append([]string{"ios", "backup-keychain", "--case", b.dir, "--password-file", "-", b.ids["Manifest.db"]}, args...)...)
}

func TestIOSBackupKeychain(t *testing.T) {
	b := newEncryptedBackup(t)
	if code, out := b.keychain(t); code != 1 || !strings.Contains(out, "backup-decrypt") {
		t.Fatalf("before backup-decrypt: exit %d %s", code, out)
	}
	if code, out := b.decrypt(t, "--domain", "KeychainDomain"); code != 0 {
		t.Fatalf("decrypt: %d %s", code, out)
	}
	code, text := b.keychain(t, "--include-secrets")
	if code != 0 || !strings.Contains(text, "8 keychain items, secrets-included") || !strings.Contains(text, "1 unavailable") || !strings.Contains(text, "bound to the device") {
		t.Fatalf("exit %d %s", code, text)
	}
	code, js := b.keychain(t, "--json")
	var got backupKeychainJSON
	if err := json.Unmarshal([]byte(js), &got); code != 0 || err != nil {
		t.Fatalf("exit %d %v %s", code, err, js)
	}
	if got.Secrets != "secrets-withheld" || got.Items != 8 || got.ByState["read"] != 3 || got.ByState["unverified"] != 1 || got.ByState["damaged"] != 2 {
		t.Errorf("%+v", got)
	}
	for _, s := range []string{"SECRET", "Cafe Network", "ann@example.org", b.password} {
		if strings.Contains(text+js, s) {
			t.Errorf("the output holds %q", s)
		}
	}
	// the list is no input of a parser and no file of the device
	if code, out := run(t, Deps{}, "case", "verify", "--case", b.dir); code != 0 {
		t.Errorf("verify: %d %s", code, out)
	}
	if code, out := run(t, Deps{}, "parse", "plan", "--case", b.dir); code != 0 && code != 1 || strings.Contains(out, got.ID+" ios") {
		t.Errorf("plan: %d %s", code, out)
	}
}
