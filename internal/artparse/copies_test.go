package artparse_test

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
)

// copyOf stores data as the decrypted copy of a file of an encrypted backup, written by the run acq.
func (bc *bcase) copyOf(acq, role string, parent, manifest evidence.ManifestRecord, data []byte, whole bool) evidence.ManifestRecord {
	bc.t.Helper()
	src := evidence.Source{Kind: evidence.KindDecrypt, DeviceID: parent.Source.DeviceID, Derived: &evidence.Derivation{
		ParentID: parent.ID, ParentSHA256: parent.SHA256,
		Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSBackup, Role: role, Database: manifest.ID, Padding: "valid"},
	}}
	w, err := bc.c.NewArtifact(parent.Source.DeviceID, acq, "backup/"+parent.Source.RemotePath, src)
	if err != nil {
		bc.t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		bc.t.Fatal(err)
	}
	var rec evidence.ManifestRecord
	if whole {
		rec, err = w.Close()
	} else {
		rec, err = w.Abort(io.ErrUnexpectedEOF)
	}
	if err != nil {
		bc.t.Fatal(err)
	}
	return rec
}

// Two encrypted backups and a plain one in one case: each is named by its own Manifest.db, or not at all.
func TestEncryptedBackupsAreNamedByTheirOwnCopy(t *testing.T) {
	bc := newBackupCase(t)
	enc := func(acq string) *bres {
		return bc.add(bspec{acq: acq, files: stdFiles(), plist: plistYes, manifest: randomBytes(4096)})
	}
	a, b := enc("acqA"), enc("acqB")
	plain := bc.add(bspec{acq: "acqC", files: stdFiles()})
	sms := smsDomain + "/" + smsRel
	rows := []frow{
		{id: a.fileIDOf[sms], domain: smsDomain, rel: smsRel, flags: 1},
		{id: a.fileIDOf[sms+"-wal"], domain: smsDomain, rel: smsRel + "-wal", flags: 1},
		{id: a.fileIDOf[attDomain+"/"+attRel], domain: attDomain, rel: attRel, flags: 1},
	}
	db := manifestBytes(false, rows)
	named := bc.copyOf("run1", evidence.DecryptedManifest, a.db, a.db, db, true)
	// the first copy of the database is cut, the second is whole; the log is only in the second run
	bc.copyOf("run1", evidence.DecryptedFile, a.files[sms], a.db, []byte("SM"), false)
	bc.copyOf("run2", evidence.DecryptedManifest, a.db, a.db, db, true)
	smsCopy := bc.copyOf("run2", evidence.DecryptedFile, a.files[sms], a.db, []byte("SMSDB"), true)
	walCopy := bc.copyOf("run3", evidence.DecryptedFile, a.files[sms+"-wal"], a.db, []byte("WAL"), true)

	h := newHost(t, bc.c)
	snap, err := h.TakeSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	rs, err := h.ResolveBackups(t.Context(), snap)
	if err != nil || len(rs) != 3 {
		t.Fatalf("%d backups, %v", len(rs), err)
	}
	if r := rs[0]; r.Status != artparse.BackupMapped || r.Encryption != "encrypted" || r.NoCopy != 1 || r.DecryptedDB == nil || r.DecryptedDB.ArtifactID != named.ID || r.ManifestDB.ArtifactID != a.db.ID {
		t.Errorf("the decrypted backup: %+v", r)
	}
	if r := rs[1]; r.Status != artparse.BackupUnparsed || r.DecryptedDB != nil || !strings.Contains(r.Reason, "ios backup-decrypt") {
		t.Errorf("the other encrypted backup: %+v", r)
	}
	if r := rs[2]; r.Status != artparse.BackupMapped || r.Encryption != "not-encrypted" || r.NoCopy != 0 {
		t.Errorf("the plain backup: %+v", r)
	}

	// the copy of the database finds the copy of its log across the runs
	sib, err := h.BackupSiblings(t.Context(), smsCopy.ID)
	if err != nil || !sib.Named || sib.WAL != walCopy.ID || sib.ManifestDB.ArtifactID != named.ID || len(sib.HeldEncrypted) != 0 {
		t.Errorf("companions of the copy: %+v, %v", sib, err)
	}
	if sib, err = h.BackupSiblings(t.Context(), a.files[sms].ID); err != nil || sib.Named {
		t.Errorf("the encrypted original has companions: %+v, %v", sib, err)
	}
	if sib, err = h.BackupSiblings(t.Context(), b.files[sms].ID); err != nil || sib.Named {
		t.Errorf("a file of the other backup is named: %+v, %v", sib, err)
	}
	if sib, err = h.BackupSiblings(t.Context(), plain.files[sms].ID); err != nil || sib.WAL != plain.files[sms+"-wal"].ID {
		t.Errorf("the plain backup: %+v, %v", sib, err)
	}
}

func TestCompanionWithoutACopyIsNamed(t *testing.T) {
	bc := newBackupCase(t)
	a := bc.add(bspec{files: stdFiles(), plist: plistYes, manifest: randomBytes(4096)})
	sms := smsDomain + "/" + smsRel
	db := manifestBytes(false, []frow{
		{id: a.fileIDOf[sms], domain: smsDomain, rel: smsRel, flags: 1},
		{id: a.fileIDOf[sms+"-wal"], domain: smsDomain, rel: smsRel + "-wal", flags: 1},
	})
	bc.copyOf("run1", evidence.DecryptedManifest, a.db, a.db, db, true)
	c := bc.copyOf("run1", evidence.DecryptedFile, a.files[sms], a.db, []byte("SMSDB"), true)
	h := newHost(t, bc.c)
	sib, err := h.BackupSiblings(t.Context(), c.ID)
	if err != nil || sib.WAL != "" || !slices.ContainsFunc(sib.Warnings(), func(s string) bool { return strings.Contains(s, "-wal only encrypted") }) {
		t.Errorf("%+v, %q, %v", sib, sib.Warnings(), err)
	}
	// two copies that differ cannot both be the Manifest.db
	bc.copyOf("run2", evidence.DecryptedManifest, a.db, a.db, manifestBytes(false, nil), true)
	if sib, err = h.BackupSiblings(t.Context(), c.ID); err != nil || sib.Named || !strings.Contains(sib.Reason, "differ") {
		t.Errorf("copies that differ: %+v, %v", sib, err)
	}
}
