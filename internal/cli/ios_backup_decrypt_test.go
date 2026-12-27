package cli

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

const smsFixture = "../parsers/iossms/testdata/ios17-wal"

type encryptedBackup struct {
	dir, password string
	ids           map[string]string // artifact ID by "domain/path", and "Manifest.db"
}

// newEncryptedBackup is a case that holds the generated encrypted backup, as `ios backup` captures one.
func newEncryptedBackup(t *testing.T) encryptedBackup {
	t.Helper()
	z, err := zip.OpenReader("../decode/backupcrypt/testdata/backup.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	files := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if files[f.Name], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
	}
	var expect struct {
		UDID, Password string
		Files          []struct {
			Domain, Path string
			FileID       string `json:"file_id"`
		}
	}
	if err := json.Unmarshal(files["expect.json"], &expect); err != nil {
		t.Fatal(err)
	}
	delete(files, "expect.json")
	delete(files, "Manifest-one-round.plist")
	c := recordstest.NewCase(t)
	out := encryptedBackup{dir: c.Dir, password: expect.Password, ids: map[string]string{}}
	for name, data := range files {
		remote := expect.UDID + "/" + name
		rec, err := c.Capture("DEV", "acq", "backup/"+remote, evidence.Source{Kind: "backup", DeviceID: "DEV", RemotePath: remote}, func(w io.Writer) error {
			_, err := w.Write(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		out.ids[name] = rec.ID
	}
	for _, f := range expect.Files {
		out.ids[f.Domain+"/"+f.Path] = out.ids[f.FileID[:2]+"/"+f.FileID]
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (b encryptedBackup) decrypt(t *testing.T, args ...string) (int, string) {
	t.Helper()
	return run(t, Deps{In: strings.NewReader(b.password + "\n")}, append([]string{"ios", "backup-decrypt", "--case", b.dir, "--password-file", "-", b.ids["Manifest.db"]}, args...)...)
}

// The messages of an encrypted backup are, once it is decrypted, those of the same files in a plain backup. Some of them
// are only in the log, which only the Manifest.db connects with its database.
func TestMessagesOfAnEncryptedBackup(t *testing.T) {
	const domain, rel = "HomeDomain", "Library/SMS/sms.db"
	c := recordstest.NewCase(t)
	(&iosBackupBuilder{t: t, c: c, acq: "acq"}).backup("DEV", cliPlistNo, map[iosE2EFile][]byte{
		{domain, rel}: unpacked(t, smsFixture+".db.gz"), {domain, rel + "-wal"}: unpacked(t, smsFixture+".db-wal.gz"),
	})
	plain := c.Dir
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if code, out := run(t, Deps{}, "parse", "run", "--case", plain, "--parser", "ios.sms"); code != 0 {
		t.Fatalf("parse the plain backup: %d %s", code, out)
	}
	want := recordTexts(t, plain)

	b := newEncryptedBackup(t)
	code, out := run(t, Deps{}, "parse", "run", "--case", b.dir, "--parser", "ios.sms")
	if code != 1 || !strings.Contains(out, "ios backup-decrypt") || len(recordTexts(t, b.dir)) != 0 {
		t.Fatalf("the encrypted backup does not name the next step: exit %d %s", code, out)
	}
	if code, out = b.decrypt(t, "--domain", "HomeDomain"); code != 0 {
		t.Fatalf("decrypt: %d %s", code, out)
	}
	if !strings.Contains(out, "2 of other domains") {
		t.Errorf("the summary does not count the files of other domains: %s", out)
	}
	// four files of the fixture cannot be decrypted and two were not asked for: the run says so and is not clean
	code, out = run(t, Deps{}, "parse", "run", "--case", b.dir, "--parser", "ios.sms")
	if code != 1 || !strings.Contains(out, "6 file(s) of encrypted backups") || !strings.Contains(out, "complete 1") || strings.Contains(out, "unparsed 1") {
		t.Fatalf("parse the copies: %d %s", code, out)
	}
	if got := recordTexts(t, b.dir); len(want) < 3 || !slices.Equal(got, want) {
		t.Errorf("%d records from the decrypted backup, %d from the plain one", len(got), len(want))
	}
	// a second run, now of everything, makes no record twice
	if code, out = b.decrypt(t); code != 0 {
		t.Fatalf("decrypt again: %d %s", code, out)
	}
	if code, out = run(t, Deps{}, "parse", "run", "--case", b.dir, "--parser", "ios.sms"); code != 1 || !strings.Contains(out, "4 file(s) of encrypted backups") {
		t.Errorf("parse again: %d %s", code, out)
	}
	if got := recordTexts(t, b.dir); !slices.Equal(got, want) {
		t.Errorf("%d records after a second decryption, want %d", len(got), len(want))
	}
	if code, out = run(t, Deps{}, "case", "verify", "--case", b.dir); code != 0 {
		t.Errorf("verify: %d %s", code, out)
	}
	if code, out = run(t, Deps{}, "case", "info", "--case", b.dir); code != 0 {
		t.Errorf("info: %d %s", code, out)
	}
}

func TestBackupDecryptJSONAndTheLogOfACopy(t *testing.T) {
	b := newEncryptedBackup(t)
	code, out := b.decrypt(t, "--json", "--domain", "HomeDomain", "--domain", "Nowhere")
	var res backupDecryptJSON
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	if res.HeldFiles != 14 || res.Whole != 6 || res.NotDecryptedBy["the file record holds no key"] != 1 || res.Incomplete != 2 || res.NotDecrypted != 4 || res.OtherDomains != 2 || !slices.Equal(res.UnknownDomains, []string{"Nowhere"}) {
		t.Errorf("%+v", res)
	}
	byParent := map[string]string{}
	for _, a := range res.Artifacts {
		byParent[a.Parent] = a.ID
	}
	db, wal := byParent[b.ids["HomeDomain/Library/SMS/sms.db"]], byParent[b.ids["HomeDomain/Library/SMS/sms.db-wal"]]
	code, out = run(t, Deps{}, "sqlite", "recover", "--case", b.dir, "--list", "--json", db)
	if code != 0 || wal == "" || !strings.Contains(out, wal) {
		t.Errorf("exit %d, the copy of the log is not found: %s", code, out)
	}
	if code, out = run(t, Deps{}, "parse", "recover", "--case", b.dir, "--parser", "ios.sms"); code == 2 || code == 4 {
		t.Errorf("recover: exit %d %s", code, out)
	}
}

func TestBackupDecryptRefusals(t *testing.T) {
	b := newEncryptedBackup(t)
	pw := filepath.Join(t.TempDir(), "pw.txt")
	if err := os.WriteFile(pw, []byte("SECRET-typo"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := b.ids["Manifest.db"]
	for name, tc := range map[string]struct {
		in   string
		args []string
		code int
		text string
	}{
		"wrong password":       {"", []string{"--password-file", pw, db}, 1, "does not fit"},
		"no such file":         {"", []string{"--password-file", "SECRET-as-name", db}, 2, "--password-file"},
		"empty password":       {"\n", []string{"--password-file", "-", db}, 2, "empty"},
		"two lines":            {"SECRET\nb", []string{"--password-file", "-", db}, 2, "more than one line"},
		"no password file":     {"", []string{db}, 2, "password-file"},
		"another artifact":     {"", []string{"--password-file", pw, b.ids["Manifest.plist"]}, 1, "Manifest.db"},
		"an unknown one":       {"", []string{"--password-file", pw, "nope"}, 1, "nope"},
		"an empty domain":      {"", []string{"--password-file", pw, "--domain", "", db}, 2, "--domain"},
		"password as argument": {"", []string{"--password-file", pw, db, "SECRET-arg"}, 2, "argument"},
	} {
		code, out := run(t, Deps{In: strings.NewReader(tc.in)}, append([]string{"ios", "backup-decrypt", "--case", b.dir}, tc.args...)...)
		if code != tc.code || !strings.Contains(out, tc.text) || strings.Contains(out, "SECRET") {
			t.Errorf("%s: exit %d, want %d with %q: %s", name, code, tc.code, tc.text, out)
		}
	}
	c, err := evidence.Open(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	recs, err := c.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Source.Kind == evidence.KindDecrypt {
			t.Errorf("a refused run wrote %s", r.Path)
		}
	}
}
