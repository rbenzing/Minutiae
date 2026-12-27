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

// A parser sees a copy as the backup file it stands for, so two backups of one acquisition stay apart, and a file that has no
// copy yet is still a file of its own backup.
func TestLookupTellsTheBackupOfACopy(t *testing.T) {
	bc := newBackupCase(t)
	sms, att := smsDomain+"/"+smsRel, attDomain+"/"+attRel
	mk := func(dir string, attCopy bool) (*bres, evidence.ManifestRecord) {
		r := bc.add(bspec{dev: "UDID1", dir: dir, files: []bfile{{domain: smsDomain, rel: smsRel, data: "enc-" + dir}, {domain: attDomain, rel: attRel, data: "att-" + dir}}, plist: plistYes, manifest: randomBytes(4096)})
		db := manifestBytes(false, []frow{
			{id: r.fileIDOf[sms], domain: smsDomain, rel: smsRel, flags: 1}, {id: r.fileIDOf[att], domain: attDomain, rel: attRel, flags: 1},
		})
		run := "run-" + dir
		bc.copyOf(run, evidence.DecryptedManifest, r.db, r.db, db, true)
		bc.copyOf(run, evidence.DecryptedFile, r.files[sms], r.db, []byte("SMSDB"), true)
		if !attCopy {
			return r, r.files[att]
		}
		return r, bc.copyOf(run, evidence.DecryptedFile, r.files[att], r.db, []byte("JPG"), true)
	}
	r1, att1 := mk("UDID1", true)
	r2, att2 := mk("UDID2", false)
	h := bc.host(nil)
	snap, err := h.TakeSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ResolveBackups(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	jobs, _, err := h.Discover(t.Context(), snap, artparse.Selection{})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("%d jobs, %v", len(jobs), err)
	}
	for _, j := range jobs {
		b, err := artparse.OpenBundle(t.Context(), h, snap, j, "p1")
		if err != nil {
			t.Fatal(err)
		}
		in := b.Input(false)
		own, file := r1, att1
		if j.Primary.Artifact.Source.Derived.ParentID == r2.files[sms].ID {
			own, file = r2, att2
		}
		if s := in.Primary.Source; s.Kind != "backup" || s.RemotePath != own.files[sms].Source.RemotePath || in.Primary.Acquisition != own.key {
			t.Errorf("the database of %s: %+v of %q", own.dir, s, in.Primary.Acquisition)
		}
		found := in.Lookup.Find("ios:" + att)
		if len(found) != 2 {
			t.Fatalf("%d files, want that of each backup", len(found))
		}
		for _, a := range found {
			if a.Source.Kind != "backup" || a.Acquisition != own.key || (a.ID == file.ID) != strings.HasPrefix(a.Source.RemotePath, own.dir+"/") {
				t.Errorf("job of %s: %s is %+v of %q", own.dir, a.ID, a.Source, a.Acquisition)
			}
		}
		b.Close()
	}
}
