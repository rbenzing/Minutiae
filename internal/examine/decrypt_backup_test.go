package examine_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

type backupFixture struct {
	files  map[string][]byte
	expect struct {
		UDID, Password string
		ManifestSHA256 string `json:"manifest_sha256"`
		Keychain       []struct{ Table, Label, State string }
		Files          []struct {
			Domain, Path, Special, SHA256 string
			FileID                        string `json:"file_id"`
			Class                         uint32
			Size                          int64
		}
	}
}

func loadBackup(t *testing.T) backupFixture {
	t.Helper()
	z, err := zip.OpenReader("../decode/backupcrypt/testdata/backup.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	fx := backupFixture{files: map[string][]byte{}}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if fx.files[f.Name], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
	}
	if err := json.Unmarshal(fx.files["expect.json"], &fx.expect); err != nil {
		t.Fatal(err)
	}
	delete(fx.files, "expect.json")
	delete(fx.files, "Manifest-one-round.plist")
	return fx
}

func (fx backupFixture) password(t *testing.T) backupcrypt.Password {
	t.Helper()
	p, err := backupcrypt.ParsePassword([]byte(fx.expect.Password))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// add captures the backup and gives its artifacts by the name in the backup directory.
func (fx backupFixture) add(t *testing.T, c *evidence.Case, acq string) map[string]evidence.ManifestRecord {
	t.Helper()
	out := map[string]evidence.ManifestRecord{}
	for name, data := range fx.files {
		remote := fx.expect.UDID + "/" + name
		rec, err := c.Capture("DEV", acq, "backup/"+remote, evidence.Source{Kind: "backup", DeviceID: "DEV", RemotePath: remote}, func(w io.Writer) error {
			_, err := w.Write(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		out[name] = rec
	}
	return out
}

func byParent(sum examine.Summary) map[string]evidence.ManifestRecord {
	out := map[string]evidence.ManifestRecord{}
	for _, a := range sum.Artifacts {
		out[a.Source.Derived.ParentID] = a
	}
	return out
}

func TestDecryptBackupWritesEveryFileItCan(t *testing.T) {
	fx := loadBackup(t)
	c := newCase(t)
	recs := fx.add(t, c, "acq")
	fx.add(t, c, "other") // the same backup of another acquisition is not touched
	res, err := examine.DecryptBackup(context.Background(), c, recs["Manifest.db"].ID, nil, fx.password(t))
	if err != nil {
		t.Fatal(err)
	}
	got := byParent(res.Summary)
	m := got[recs["Manifest.db"].ID]
	if d := m.Source.Derived; m.Incomplete || m.SHA256 != fx.expect.ManifestSHA256 || d.Decryption.Role != evidence.DecryptedManifest || d.Decryption.Database != recs["Manifest.db"].ID {
		t.Errorf("Manifest.db: %+v", m)
	}
	// what each special file of the fixture must come to: whether there is a copy, whether it is whole, the reason
	want := map[string]struct {
		copy, whole bool
		reason      string
	}{
		"": {true, true, ""}, "size": {true, true, "20 bytes"}, "padding": {true, false, "padding"}, "cut": {true, false, "padding"},
		"nokey": {reason: "holds no key"}, "emptynokey": {true, true, ""}, "unlisted": {reason: "not listed"}, "badrow": {reason: "unreadable"}, "device": {reason: "bound to the device"},
	}
	copies := 1
	for _, f := range fx.expect.Files {
		sp := f.Special
		if f.Class == 11 {
			sp = "device"
		}
		w, parent := want[sp], recs[f.FileID[:2]+"/"+f.FileID]
		a, has := got[parent.ID]
		if has != w.copy {
			t.Errorf("%s: copy %v, want %v", f.Path, has, w.copy)
		}
		if has {
			copies++
			x := a.Source.Derived.Decryption
			if a.Incomplete == w.whole || x.Role != evidence.DecryptedFile || x.Database != recs["Manifest.db"].ID || x.Scheme != evidence.SchemeIOSBackup || x.Class != f.Class || x.DeclaredSize == nil {
				t.Errorf("%s: %+v, %+v", f.Path, a, x)
			}
			if w.whole && (a.SHA256 != f.SHA256 || a.Size != f.Size) {
				t.Errorf("%s: %d bytes %s, the oracle says %d bytes %s", f.Path, a.Size, a.SHA256, f.Size, f.SHA256)
			}
		}
		warned := false
		for _, x := range res.Warnings {
			warned = warned || x.Path == parent.Path && strings.Contains(x.Reason, w.reason)
		}
		if warned != (w.reason != "") {
			t.Errorf("%s: warned %v, want the reason %q in %+v", f.Path, warned, w.reason, res.Warnings)
		}
	}
	if len(res.Artifacts) != copies || res.Files != 9 || res.NotDecrypted != 4 || res.OtherDomain != 0 {
		t.Errorf("%d artifacts, want %d; %d whole, %d not decrypted, %d of other domains", len(res.Artifacts), copies, res.Files, res.NotDecrypted, res.OtherDomain)
	}
	reasons := 0
	for _, n := range res.NotDecryptedBy {
		reasons += n
	}
	if reasons != res.NotDecrypted || res.NotDecryptedBy["the file record holds no key"] != 1 {
		t.Errorf("files without a copy by reason: %v", res.NotDecryptedBy)
	}
	acts := strings.Join(auditActions(t, c), " ")
	if s, a := strings.Index(acts, "analysis.start"), strings.LastIndex(acts, "artifact.create"); s < 0 || a < s {
		t.Errorf("the audit does not start before the write: %s", acts)
	}
	verifyDecryptClean(t, c)
	root := os.DirFS(c.Dir)
	if err := fs.WalkDir(root, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || e.Name() == "case.lock" {
			return err
		}
		if b, err := fs.ReadFile(root, p); err == nil && bytes.Contains(b, []byte(fx.expect.Password)) {
			t.Errorf("%s holds the password", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDecryptBackupOfOneDomain(t *testing.T) {
	fx := loadBackup(t)
	c := newCase(t)
	recs := fx.add(t, c, "acq")
	res, err := examine.DecryptBackup(context.Background(), c, recs["Manifest.db"].ID, []string{"CameraRollDomain", "NoSuchDomain"}, fx.password(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artifacts) != 2 || res.Files != 2 || res.OtherDomain != 12 && res.OtherDomain != 11 {
		t.Errorf("%d artifacts, %d whole, %d of other domains", len(res.Artifacts), res.Files, res.OtherDomain)
	}
	if len(res.UnknownDomains) != 1 || res.UnknownDomains[0] != "NoSuchDomain" {
		t.Errorf("domains without a file: %q", res.UnknownDomains)
	}
	// every held file is accounted for: a file that no row names may be of the wanted domain
	if n := len(res.Artifacts) - 1 + res.OtherDomain + res.NotDecrypted; n != len(fx.expect.Files) {
		t.Errorf("%d of %d files accounted for", n, len(fx.expect.Files))
	}
	verifyDecryptClean(t, c)
}

func TestDecryptBackupRefusesBeforeItWrites(t *testing.T) {
	fx := loadBackup(t)
	wrong, err := backupcrypt.ParsePassword([]byte("wrong"))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		change func(fx backupFixture)
		input  string
		pw     backupcrypt.Password
		want   error
	}{
		"wrong password":    {nil, "Manifest.db", wrong, backupcrypt.ErrPassword},
		"not a manifest":    {nil, "Manifest.plist", fx.password(t), examine.ErrNotBackupManifest},
		"no Manifest.plist": {func(fx backupFixture) { delete(fx.files, "Manifest.plist") }, "Manifest.db", fx.password(t), examine.ErrNotBackupManifest},
		"backup not encrypted": {func(fx backupFixture) {
			fx.files["Manifest.plist"] = []byte(`<plist version="1.0"><dict><key>IsEncrypted</key><false/></dict></plist>`)
		}, "Manifest.db", fx.password(t), examine.ErrBackupNotEncrypted},
	} {
		fx := loadBackup(t)
		if tc.change != nil {
			tc.change(fx)
		}
		c := newCase(t)
		recs := fx.add(t, c, "acq")
		res, err := examine.DecryptBackup(context.Background(), c, recs[tc.input].ID, nil, tc.pw)
		if !errors.Is(err, tc.want) || len(res.Artifacts) != 0 {
			t.Errorf("%s: %v, %d artifacts", name, err, len(res.Artifacts))
		}
	}
}

// A backup file that no longer has its recorded hash ends the run as an integrity failure; its copy is kept incomplete.
func TestDecryptBackupChangedFileIsIntegrity(t *testing.T) {
	fx := loadBackup(t)
	for _, name := range []string{"Manifest.db", "Manifest.plist", "photo"} {
		c := newCase(t)
		recs := fx.add(t, c, "acq")
		key := name
		if name == "photo" {
			for _, f := range fx.expect.Files {
				if f.Domain == "CameraRollDomain" {
					key = f.FileID[:2] + "/" + f.FileID
				}
			}
		}
		b := bytes.Clone(fx.files[key])
		b[len(b)/2] ^= 1
		if err := os.WriteFile(filepath.Join(c.Dir, filepath.FromSlash(recs[key].Path)), b, 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := examine.DecryptBackup(context.Background(), c, recs["Manifest.db"].ID, nil, fx.password(t))
		if !errors.Is(err, evidence.ErrIntegrity) {
			t.Errorf("%s: %v", name, err)
		}
		for _, a := range res.Artifacts {
			if a.Source.Derived.ParentID == recs[key].ID && !a.Incomplete {
				t.Errorf("%s: the copy of a changed file is not incomplete", name)
			}
		}
	}
}

// A backup whose Manifest.db is plain (no ManifestKey) and was only partly copied would name files as not listed that are.
func TestDecryptBackupRefusesAPartlyCopiedPlainManifest(t *testing.T) {
	fx := loadBackup(t)
	fx.files["Manifest.plist"] = bytes.Replace(fx.files["Manifest.plist"], []byte("ManifestKey"), []byte("ManifestXey"), 1)
	delete(fx.files, "Manifest.db")
	c := newCase(t)
	fx.add(t, c, "acq")
	remote := fx.expect.UDID + "/Manifest.db"
	w, err := c.NewArtifact("DEV", "acq", "backup/"+remote, evidence.Source{Kind: "backup", DeviceID: "DEV", RemotePath: remote})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("SQLite format 3")); err != nil {
		t.Fatal(err)
	}
	db, err := w.Abort(errors.New("cut short"))
	if err != nil {
		t.Fatal(err)
	}
	if res, err := examine.DecryptBackup(context.Background(), c, db.ID, nil, fx.password(t)); !errors.Is(err, examine.ErrBackupManifestDamaged) || len(res.Artifacts) != 0 {
		t.Errorf("%v, %d artifacts", err, len(res.Artifacts))
	}
}
