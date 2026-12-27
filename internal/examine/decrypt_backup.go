package examine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
	"github.com/rbenzing/minutiae/internal/decode/iosbackup"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb"
	"github.com/rbenzing/minutiae/internal/evidence"
)

var (
	// ErrNotBackupManifest: the artifact is not the Manifest.db of an iOS backup that can be decrypted.
	ErrNotBackupManifest = errors.New("not the Manifest.db of a complete iOS backup")
	// ErrBackupNotEncrypted: the Manifest.plist says so.
	ErrBackupNotEncrypted = errors.New("the backup is not encrypted")
	// ErrBackupManifestDamaged: Manifest.db is not whole, so a file it does not name may still be listed in it.
	ErrBackupManifestDamaged = errors.New("the Manifest.db is damaged or incomplete")
)

// backupMemory bounds what the reading of Manifest.plist and Manifest.db may hold.
const backupMemory = 1 << 30

type memBudget struct{ left int64 }

func (b *memBudget) Alloc(n int64) error {
	if n < 0 || n > b.left {
		return fmt.Errorf("the backup metadata needs more than %d bytes of memory", int64(backupMemory))
	}
	b.left -= n
	return nil
}

func (b *memBudget) Free(n int64) { b.left += n }

// BackupSummary is the Summary of DecryptBackup and what became of the files that have no copy.
type BackupSummary struct {
	Summary
	HeldFiles      int            // files of the backup the case holds, without its Manifest files
	NotDecrypted   int            // held files without a copy, each with a warning
	NotDecryptedBy map[string]int // the same files by reason
	OtherDomain    int            // held files of domains that were not asked for
	UnknownDomains []string       // domains asked for that name no held file
}

// maxReasons bounds the reasons NotDecryptedBy tells apart; the files of any further reason are counted together.
const maxReasons = 32

func (s *BackupSummary) countNotDecrypted(why string) {
	s.NotDecrypted++
	if _, has := s.NotDecryptedBy[why]; !has && len(s.NotDecryptedBy) >= maxReasons {
		why = "other reasons"
	}
	s.NotDecryptedBy[why]++
}

// backupSet are the held files of one backup: one acquisition, one backup directory.
type backupSet struct {
	db, plist evidence.ManifestRecord
	files     []evidence.ManifestRecord
	ids       map[string]string // file ID by artifact ID
	logs      []evidence.ManifestRecord
}

func findBackup(recs []evidence.ManifestRecord, dbID string) (backupSet, error) {
	set := backupSet{ids: map[string]string{}}
	i := slices.IndexFunc(recs, func(r evidence.ManifestRecord) bool { return r.ID == dbID })
	if i < 0 {
		return set, fmt.Errorf("%w: %q", evidence.ErrUnknownArtifact, dbID)
	}
	set.db = recs[i]
	dir, name, _ := strings.Cut(set.db.Source.RemotePath, "/")
	acq := evidence.AcquisitionOf(set.db.Path)
	if set.db.Source.Kind != "backup" || name != "Manifest.db" || dir == "" || acq == "" {
		return set, fmt.Errorf("%w: artifact %s", ErrNotBackupManifest, dbID)
	}
	plists := 0
	for _, r := range recs {
		if r.Source.Kind != "backup" || evidence.AcquisitionOf(r.Path) != acq {
			continue
		}
		switch r.Source.RemotePath {
		case dir + "/Manifest.plist":
			set.plist = r
			plists++
		case dir + "/Manifest.db-wal", dir + "/Manifest.db-journal":
			set.logs = append(set.logs, r)
		case dir + "/Manifest.db":
			if r.ID != dbID {
				return set, fmt.Errorf("%w: the backup has two, %s and %s", ErrNotBackupManifest, dbID, r.ID)
			}
		default:
			if d, id, ok := iosbackup.SplitRemote(r.Source.RemotePath); ok && d == dir {
				set.files, set.ids[r.ID] = append(set.files, r), id
			}
		}
	}
	if plists != 1 {
		return set, fmt.Errorf("%w: the case holds %d Manifest.plist of this backup", ErrNotBackupManifest, plists)
	}
	return set, nil
}

// DecryptBackup writes the decrypted copy of the iOS backup whose Manifest.db is dbID: the database, then every held file
// of the domains (all when none is given), as new artifacts. A password that does not fit writes nothing. A file without
// a copy is a warning with its reason, never left out silently. The password and the keys reach no output.
func DecryptBackup(ctx context.Context, c *evidence.Case, dbID string, domains []string, pw backupcrypt.Password) (BackupSummary, error) {
	recs, err := c.Manifest()
	if err != nil {
		return BackupSummary{}, err
	}
	set, err := findBackup(recs, dbID)
	if err != nil {
		return BackupSummary{}, err
	}
	b := &backupRun{ctx: ctx, set: set, ix: evidence.NewManifestIndex(recs), domains: domains, budget: &memBudget{left: backupMemory}}
	material, err := b.keyMaterial(c)
	if err != nil {
		return BackupSummary{}, err
	}
	details := map[string]any{
		"parent_id": set.db.ID, "parent_sha256": set.db.SHA256, "plist_id": set.plist.ID, "plist_sha256": set.plist.SHA256,
		"held_files": len(set.files), "domains": append([]string{}, domains...),
	}
	b.out.HeldFiles, b.out.NotDecryptedBy = len(set.files), map[string]int{}
	b.out.Summary, err = runAnalysis(c, set.db.Source.DeviceID, "backup-decrypt", details, func(a *analysis) error {
		b.a = a
		err := b.run(material, pw)
		a.setEnd("not_decrypted", b.out.NotDecrypted)
		a.setEnd("not_decrypted_by", b.out.NotDecryptedBy)
		a.setEnd("other_domain", b.out.OtherDomain)
		return err
	})
	return b.out, err
}

type backupRun struct {
	ctx     context.Context
	a       *analysis
	set     backupSet
	ix      *evidence.ManifestIndex
	domains []string
	budget  *memBudget
	keys    *backupcrypt.Keys
	out     BackupSummary
}

// keyMaterial reads the Manifest.plist, checked against its recorded hash.
func (b *backupRun) keyMaterial(c *evidence.Case) (iosbackup.KeyMaterial, error) {
	var none iosbackup.KeyMaterial
	p := b.set.plist
	switch {
	case p.Incomplete:
		return none, fmt.Errorf("%w: its Manifest.plist is incomplete: %s", ErrNotBackupManifest, p.Error)
	case p.Size > iosbackup.MaxManifestPlistBytes:
		return none, fmt.Errorf("%w: its Manifest.plist has %d bytes, the limit is %d", ErrNotBackupManifest, p.Size, iosbackup.MaxManifestPlistBytes)
	}
	f, _, err := c.OpenArtifactIn(b.ix, p.ID)
	if err != nil {
		return none, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, p.Size+1))
	if err != nil {
		return none, err
	}
	if err := sameHash(p, sha256.Sum256(raw)); err != nil {
		return none, err
	}
	if enc, _ := iosbackup.ReadEncryption(raw, b.budget); enc == iosbackup.EncNo {
		return none, fmt.Errorf("%w: its Manifest.plist says so", ErrBackupNotEncrypted)
	}
	return iosbackup.ReadKeyMaterial(raw, b.budget)
}

func sameHash(rec evidence.ManifestRecord, sum [sha256.Size]byte) error {
	if got := hex.EncodeToString(sum[:]); got != rec.SHA256 {
		return fmt.Errorf("%w: artifact %s has SHA-256 %s, the manifest records %s", evidence.ErrIntegrity, rec.ID, got, rec.SHA256)
	}
	return nil
}

func (b *backupRun) run(material iosbackup.KeyMaterial, pw backupcrypt.Password) error {
	bag, err := backupcrypt.ParseKeyBag(material.KeyBag)
	if err != nil {
		return err
	}
	if b.keys, err = bag.Unlock(b.ctx, pw); err != nil {
		return err
	}
	for _, p := range b.keys.Problems() {
		if err := b.a.warn(b.set.plist.Path, fmt.Sprintf("no key for protection class %d: %s", p.Class, p.Reason)); err != nil {
			return err
		}
	}
	for _, r := range b.set.logs {
		if err := b.a.warn(r.Path, "a log of Manifest.db is not decrypted: changes that are only in it are missing"); err != nil {
			return err
		}
	}
	space := &Session{Case: b.a.c}
	if err := space.checkSpace(b.set.db.Size); err != nil {
		return err
	}
	files, err := b.manifest(material.ManifestKey)
	if err != nil {
		return err
	}
	defer files.Release()
	todo, planned, err := b.choose(files)
	if err != nil {
		return err
	}
	if err := space.checkSpace(planned); err != nil {
		return err
	}
	for _, f := range todo {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if _, err := b.write(f.rec, f.key, f.note); err != nil {
			return err
		}
	}
	return nil
}

func (b *backupRun) note(role string, key backupcrypt.FileKey) evidence.Decryption {
	return evidence.Decryption{Scheme: evidence.SchemeIOSBackup, Profile: "aes-256-cbc", Role: role, Database: b.set.db.ID, Class: key.Class()}
}

// manifest writes the decrypted Manifest.db and reads the rows of the held files from it. A backup without a ManifestKey
// has a plain Manifest.db, which is read as it is.
func (b *backupRun) manifest(wrapped []byte) (*iosbackup.Files, error) {
	rec, open := b.set.db, func(id string) (io.ReadCloser, error) {
		f, _, err := b.a.c.OpenArtifactIn(b.ix, id)
		return f, err
	}
	if wrapped == nil && rec.Incomplete {
		return nil, fmt.Errorf("%w: %s", ErrBackupManifestDamaged, rec.Error)
	}
	if wrapped != nil {
		key, err := b.keys.FileKey(wrapped)
		if err != nil {
			return nil, fmt.Errorf("the key of Manifest.db: %w", err)
		}
		if rec, err = b.write(rec, key, b.note(evidence.DecryptedManifest, key)); err != nil {
			return nil, err
		}
		if rec.Incomplete {
			return nil, fmt.Errorf("%w: %s", ErrBackupManifestDamaged, rec.Error)
		}
		open = func(id string) (io.ReadCloser, error) {
			f, _, err := b.a.c.OpenArtifact(id)
			return f, err
		}
	}
	r, err := open(rec.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, &ctxReader{ctx: b.ctx, r: io.LimitReader(r, rec.Size+1), onRead: func(int) {}}); err != nil {
		return nil, err
	}
	if err := sameHash(rec, [sha256.Size]byte(h.Sum(nil))); err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(b.set.ids))
	for _, id := range b.set.ids {
		ids[id] = true
	}
	at, ok := r.(io.ReaderAt)
	if !ok {
		return nil, errors.New("examine: the case gave a file that cannot be read at an offset")
	}
	files, err := iosbackup.ReadFiles(b.ctx, sqlitedb.Files{DB: at, DBSize: rec.Size}, b.budget, func(id string) bool { return ids[id] }, iosbackup.Options{Keys: true})
	if err != nil {
		return nil, fmt.Errorf("the decrypted Manifest.db: %w", err)
	}
	return files, nil
}

type backupJob struct {
	rec  evidence.ManifestRecord
	key  backupcrypt.FileKey
	note evidence.Decryption
}

// choose decides for every held file whether it is written, and warns for each that cannot be. planned is the most bytes
// the copies need.
func (b *backupRun) choose(files *iosbackup.Files) (todo []backupJob, planned int64, err error) {
	found := map[string]bool{}
	for _, rec := range b.set.files {
		id := b.set.ids[rec.ID]
		skip := func(why string) error {
			b.out.countNotDecrypted(why)
			return b.a.warn(rec.Path, "not decrypted: "+why)
		}
		entry, state, why := files.Lookup(id)
		if state == iosbackup.Mapped {
			found[entry.Domain] = true
			if len(b.domains) > 0 && !slices.Contains(b.domains, entry.Domain) {
				b.out.OtherDomain++
				continue
			}
		}
		crypt, has := files.Crypt(id)
		switch {
		case state != iosbackup.Mapped:
			err = skip(why)
		case crypt.WrappedKey == nil && crypt.HasSize && crypt.Size == 0 && rec.Size == 0 && !rec.Incomplete:
			// an empty file needs no key: its copy is the empty file, so that a database finds its empty log
			note := b.note(evidence.DecryptedFile, backupcrypt.FileKey{})
			note.DeclaredSize = &crypt.Size
			todo = append(todo, backupJob{rec: rec, note: note})
		case !has || crypt.WrappedKey == nil:
			err = skip(crypt.Reason)
		default:
			key, kerr := b.keys.FileKey(crypt.WrappedKey)
			if kerr != nil {
				err = skip(kerr.Error())
				break
			}
			job := backupJob{rec: rec, key: key, note: b.note(evidence.DecryptedFile, key)}
			if crypt.HasSize {
				job.note.DeclaredSize = &crypt.Size
			}
			todo = append(todo, job)
			planned += rec.Size
		}
		if err != nil {
			return nil, 0, err
		}
	}
	for _, d := range b.domains {
		if !found[d] && !slices.Contains(b.out.UnknownDomains, d) {
			b.out.UnknownDomains = append(b.out.UnknownDomains, d)
		}
	}
	return todo, planned, nil
}

// write decrypts one file into a new artifact. It reads the file once: what is decrypted is what is hashed, and a hash
// other than the recorded one ends the run with the copy kept incomplete.
func (b *backupRun) write(in evidence.ManifestRecord, key backupcrypt.FileKey, note evidence.Decryption) (evidence.ManifestRecord, error) {
	f, _, err := b.a.c.OpenArtifactIn(b.ix, in.ID)
	if err != nil {
		return evidence.ManifestRecord{}, err
	}
	defer func() { _ = f.Close() }()
	src := evidence.Source{Kind: evidence.KindDecrypt, DeviceID: in.Source.DeviceID, Derived: &evidence.Derivation{
		ParentID: in.ID, ParentSHA256: in.SHA256, ParentIncomplete: in.Incomplete, Decryption: &note,
	}}
	// the name in the backup: a domain and a path may differ from another only in case, a file ID does not
	w, err := b.a.c.NewArtifact(src.DeviceID, b.a.sum.AnalysisID, "backup/"+in.Source.RemotePath, src)
	if err != nil {
		return evidence.ManifestRecord{}, &caseWriteError{err}
	}
	h := sha256.New()
	enc := io.TeeReader(io.LimitReader(f, in.Size+1), h)
	res := backupcrypt.Result{Padding: backupcrypt.PaddingEmpty}
	if in.Size == 0 { // perhaps without a key; a byte that is there now fails the hash
		_, err = io.Copy(io.Discard, enc)
	} else {
		res, err = key.Decrypt(b.ctx, enc, w)
	}
	note.Padding, note.TailBytes = string(res.Padding), res.Tail
	if err == nil {
		err = sameHash(in, [sha256.Size]byte(h.Sum(nil)))
	}
	var lacks []error // why the copy is not whole
	if in.Incomplete {
		lacks = append(lacks, fmt.Errorf("the encrypted original is incomplete: %s", in.Error))
	}
	empty := note.DeclaredSize == nil || *note.DeclaredSize == 0
	switch {
	case err != nil:
	case res.Padding == backupcrypt.PaddingInvalid:
		lacks = append(lacks, fmt.Errorf("the padding at its end is missing or damaged, with %d bytes that are no whole block: the end of the file is in doubt", res.Tail))
	case res.Padding == backupcrypt.PaddingEmpty && !empty:
		lacks = append(lacks, fmt.Errorf("the encrypted original is empty, the Manifest.db states %d bytes", *note.DeclaredSize))
	case note.DeclaredSize != nil && *note.DeclaredSize != res.Written:
		// the whole file is there; the row was written at another moment
		if werr := b.a.warn(in.Path, fmt.Sprintf("the decrypted file has %d bytes, the Manifest.db states %d bytes", res.Written, *note.DeclaredSize)); werr != nil {
			lacks = append(lacks, werr)
		}
	}
	for _, l := range lacks {
		err = errors.Join(err, b.a.warn(in.Path, l.Error()))
	}
	var rec evidence.ManifestRecord
	var cerr error
	if cause := errors.Join(append(lacks, err)...); cause != nil {
		rec, cerr = w.Abort(cause)
	} else {
		rec, cerr = w.Close()
	}
	b.a.add(rec)
	if cerr != nil {
		cerr = &caseWriteError{cerr}
	} else if !rec.Incomplete {
		b.a.sum.Files++
		b.a.sum.Bytes += rec.Size
	}
	return rec, errors.Join(err, cerr)
}
