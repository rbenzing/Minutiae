package examine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

type keychainDoc struct {
	Format, Secrets string
	Items           []struct {
		Table, State, Reason string
		Class                *uint32
		Attributes, Beside   []struct {
			Name, Value string
			Withheld    bool
		}
	}
}

func TestReadBackupKeychain(t *testing.T) {
	fx := loadBackup(t)
	c := newCase(t)
	db := fx.add(t, c, "acq")["Manifest.db"].ID
	other := fx.add(t, c, "other")["Manifest.db"].ID
	ctx := context.Background()
	if _, err := examine.ReadBackupKeychain(ctx, c, db, false, fx.password(t)); !errors.Is(err, examine.ErrKeychainNotDecrypted) {
		t.Fatalf("without a decrypted copy: %v", err)
	}
	if _, err := examine.DecryptBackup(ctx, c, db, []string{"KeychainDomain"}, fx.password(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := examine.ReadBackupKeychain(ctx, c, other, false, fx.password(t)); !errors.Is(err, examine.ErrKeychainNotDecrypted) {
		t.Errorf("the copy of another backup was used: %v", err)
	}
	wrong, err := backupcrypt.ParsePassword([]byte("wrong"))
	if err != nil {
		t.Fatal(err)
	}
	if res, err := examine.ReadBackupKeychain(ctx, c, db, true, wrong); !errors.Is(err, backupcrypt.ErrPassword) || len(res.Artifacts) != 0 {
		t.Errorf("wrong password: %d artifacts, %v", len(res.Artifacts), err)
	}
	for _, secrets := range []bool{false, true} {
		res, err := examine.ReadBackupKeychain(ctx, c, db, secrets, fx.password(t))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Artifacts) != 1 || res.Artifacts[0].Incomplete || res.Items != len(fx.expect.Keychain) {
			t.Fatalf("%d artifacts, %d items", len(res.Artifacts), res.Items)
		}
		body := readArtifact(t, c, res.Artifacts[0])
		var doc keychainDoc
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Items) != len(fx.expect.Keychain) || (doc.Secrets == "included") != secrets {
			t.Fatalf("%d items, secrets %q", len(doc.Items), doc.Secrets)
		}
		states := map[string]int{}
		for i, want := range fx.expect.Keychain {
			got := doc.Items[i]
			states[want.State]++
			if got.Table != want.Table || got.State != want.State || (got.Reason == "") != (want.State == "read") {
				t.Errorf("%s: %s %s %q, want %s", want.Label, got.Table, got.State, got.Reason, want.State)
			}
			readable := want.State == "read" || want.State == "unverified"
			if readable != (len(got.Attributes) > 0) {
				t.Errorf("%s: %d attributes in state %s", want.Label, len(got.Attributes), want.State)
			}
			if readable && secrets != bytes.Contains(body, []byte("SECRET-"+want.Label)) && want.Label != "key" {
				t.Errorf("%s: its secret is in the artifact: %v, want %v", want.Label, !secrets, secrets)
			}
			if !readable && bytes.Contains(body, []byte("SECRET-"+want.Label)) {
				t.Errorf("%s: the secret of an unread item is in the artifact", want.Label)
			}
		}
		if !secrets && bytes.Contains(body, []byte("SECRET-")) {
			t.Error("a secret is in the artifact though it was not asked for")
		}
		for _, name := range []string{"Cafe Network", "ann@example.org", "bob"} {
			if !bytes.Contains(body, []byte(name)) {
				t.Errorf("the account %q is missing", name)
			}
		}
		for s, n := range states {
			if res.ByState[s] != n {
				t.Errorf("%d items %s, want %d", res.ByState[s], s, n)
			}
		}
	}
	audit, err := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"SECRET-", "Cafe Network", "ann@example.org", fx.expect.Password} {
		if strings.Contains(string(audit), s) {
			t.Errorf("the audit log holds %q", s)
		}
	}
	rep, err := c.Verify()
	if err != nil || len(rep.Problems) != 0 {
		t.Errorf("verify: %v %v", err, rep.Problems)
	}
}

// Only a whole copy is read, and only while it is the one the manifest records.
func TestReadBackupKeychainNeedsASoundCopy(t *testing.T) {
	fx := loadBackup(t)
	c := newCase(t)
	ctx := context.Background()
	recs := fx.add(t, c, "acq")
	db := recs["Manifest.db"].ID
	var in evidence.ManifestRecord
	for _, f := range fx.expect.Files {
		if f.Domain == "KeychainDomain" {
			in = recs[f.FileID[:2]+"/"+f.FileID]
		}
	}
	w, err := c.NewArtifact("DEV", "cut", "backup/x", evidence.Source{Kind: evidence.KindDecrypt, DeviceID: "DEV", Derived: &evidence.Derivation{
		ParentID: in.ID, ParentSHA256: in.SHA256,
		Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSBackup, Role: evidence.DecryptedFile, Database: db},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("bplist00 cut")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Abort(errors.New("stopped")); err != nil {
		t.Fatal(err)
	}
	if _, err := examine.ReadBackupKeychain(ctx, c, db, false, fx.password(t)); !errors.Is(err, examine.ErrKeychainNotDecrypted) {
		t.Errorf("a cut copy alone: %v", err)
	}
	dec, err := examine.DecryptBackup(ctx, c, db, []string{"KeychainDomain"}, fx.password(t))
	if err != nil {
		t.Fatal(err)
	}
	whole := byParent(dec.Summary)[in.ID]
	res, err := examine.ReadBackupKeychain(ctx, c, db, false, fx.password(t))
	if err != nil || res.Artifacts[0].Source.Derived.ParentID != whole.ID {
		t.Fatalf("a cut copy before a whole one: %v", err)
	}
	b := readArtifact(t, c, whole)
	b[len(b)/2] ^= 1
	if err := os.WriteFile(filepath.Join(c.Dir, filepath.FromSlash(whole.Path)), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := examine.ReadBackupKeychain(ctx, c, db, false, fx.password(t)); !errors.Is(err, evidence.ErrIntegrity) || len(res.Artifacts) != 0 {
		t.Errorf("a changed copy: %d artifacts, %v", len(res.Artifacts), err)
	}
}
