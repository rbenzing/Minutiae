package examine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"slices"

	"github.com/rbenzing/minutiae/internal/decode/sqlcipher"
	"github.com/rbenzing/minutiae/internal/evidence"
)

// ErrNotDecryptInput: the artifact is of a kind that cannot be decrypted.
var ErrNotDecryptInput = errors.New("this artifact cannot be decrypted")

// decryptInput is an encrypted artifact, opened and checked against its recorded hash.
type decryptInput struct {
	rec evidence.ManifestRecord
	f   *os.File
}

// check requires that the held file still has the recorded hash.
func (in *decryptInput) check(ctx context.Context) error {
	h := sha256.New()
	if _, err := io.Copy(h, &ctxReader{ctx: ctx, r: io.NewSectionReader(in.f, 0, in.rec.Size+1), onRead: func(int) {}}); err != nil {
		return fmt.Errorf("hash artifact %s: %w", in.rec.ID, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != in.rec.SHA256 {
		return fmt.Errorf("%w: artifact %s has SHA-256 %s, the manifest records %s", evidence.ErrIntegrity, in.rec.ID, got, in.rec.SHA256)
	}
	return nil
}

// blame returns err, joined with an integrity failure when the held file no longer has its recorded hash: a file that
// changed under the run is never reported as a wrong key or a short read only. A cancel is returned as it is.
func (in *decryptInput) blame(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	return errors.Join(err, in.check(ctx))
}

func openDecryptInput(ctx context.Context, c *evidence.Case, id string) (*decryptInput, error) {
	f, rec, err := c.OpenArtifact(id)
	if err != nil {
		return nil, err
	}
	in := &decryptInput{rec: rec, f: f}
	if !slices.Contains([]string{"file", "backup", "extract", evidence.KindRecover, evidence.KindCarve}, rec.Source.Kind) {
		err = fmt.Errorf("%w: artifact %s is of kind %q", ErrNotDecryptInput, rec.ID, rec.Source.Kind)
	} else {
		err = in.check(ctx)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return in, nil
}

// decryptPass is one of the two passes over an input: the first writes nothing and gives the counts, the second
// writes the artifact.
type decryptPass func(io.Writer) (sqlcipher.Stats, error)

// DecryptDatabase writes the decrypted copy of the encrypted database dbID, and of its write-ahead log walID when that
// is not empty, as new artifacts. Both are read whole and checked with the key before the first artifact is created: a
// key that does not fit, or a log that does not belong, writes nothing. logSearch says in a word how the log was looked
// for (evidence.Decryption.LogSearch); the audit log and the copy keep it. The key reaches no output.
func DecryptDatabase(ctx context.Context, c *evidence.Case, dbID, walID, logSearch string, key sqlcipher.Key) (Summary, error) {
	db, err := openDecryptInput(ctx, c, dbID)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = db.f.Close() }()
	details := map[string]any{"parent_id": db.rec.ID, "parent_sha256": db.rec.SHA256, "log_search": logSearch}
	var wal *decryptInput
	if walID != "" {
		if walID == db.rec.ID {
			return Summary{}, fmt.Errorf("%w: artifact %s is named as the database and as its log", ErrNotDecryptInput, walID)
		}
		if wal, err = openDecryptInput(ctx, c, walID); err != nil {
			return Summary{}, err
		}
		defer func() { _ = wal.f.Close() }()
		details["log_id"], details["log_sha256"] = wal.rec.ID, wal.rec.SHA256
	}
	return runAnalysis(c, db.rec.Source.DeviceID, "sqlite-decrypt", details, func(a *analysis) error {
		d, err := sqlcipher.Open(db.f, db.rec.Size, key)
		if err != nil {
			return db.blame(ctx, err)
		}
		a.setEnd("profile", d.Profile())
		mainPass := func(w io.Writer) (sqlcipher.Stats, error) { return d.DecryptMain(ctx, w) }
		mainStats, err := mainPass(io.Discard)
		if err != nil {
			return db.blame(ctx, err)
		}
		var walStats sqlcipher.Stats
		var walPass decryptPass
		if wal != nil {
			walPass = func(w io.Writer) (sqlcipher.Stats, error) { return d.DecryptWAL(ctx, wal.f, wal.rec.Size, w) }
			if walStats, err = walPass(io.Discard); err != nil {
				return wal.blame(ctx, err)
			}
		}
		name := decryptedName(db.rec)
		note := evidence.Decryption{Scheme: evidence.SchemeSQLCipher, Profile: d.Profile(), Role: evidence.DecryptedDatabase, Database: db.rec.ID, PageSize: sqlcipher.PageSize, LogSearch: logSearch}
		if err := a.writeDecrypted(ctx, db, name, note, mainStats, mainPass); err != nil {
			return err
		}
		if wal == nil {
			return nil
		}
		note.Role, note.LogSearch = evidence.DecryptedLog, ""
		return a.writeDecrypted(ctx, wal, name+"-wal", note, walStats, walPass)
	})
}

// decryptedName is the file name of the copy: that of the source file, a label only (the identity is the parent's).
func decryptedName(rec evidence.ManifestRecord) string {
	for _, p := range []string{rec.Source.RemotePath, derivedPath(rec), rec.Path} {
		if b := path.Base(p); p != "" && b != "." && b != "/" {
			return b
		}
	}
	return "decrypted.db"
}

func derivedPath(rec evidence.ManifestRecord) string {
	if rec.Source.Derived == nil {
		return ""
	}
	return rec.Source.Derived.FSPath
}

func (a *analysis) writeDecrypted(ctx context.Context, in *decryptInput, name string, note evidence.Decryption, st sqlcipher.Stats, pass decryptPass) error {
	note.Pages, note.ZeroPages, note.FailedPages, note.TailBytes, note.RangesCut = st.Pages, st.Zero, st.Failed, st.TailBytes, st.RunsCut
	for _, r := range st.FailedRuns {
		note.FailedRanges = append(note.FailedRanges, evidence.PageRange{First: r.First, Count: r.Count})
	}
	d := &evidence.Derivation{ParentID: in.rec.ID, ParentSHA256: in.rec.SHA256, ParentIncomplete: in.rec.Incomplete, Decryption: &note}
	if p := in.rec.Source.Derived; p != nil && p.Snapshot != nil {
		sn := *p.Snapshot
		d.Snapshot = &sn
	}
	var lacks []error // why the copy is not whole
	if in.rec.Incomplete {
		lacks = append(lacks, fmt.Errorf("the encrypted original is incomplete: %s", in.rec.Error))
	}
	if st.Failed > 0 {
		lacks = append(lacks, fmt.Errorf("%d of %d pages failed their check and are zeros in this copy", st.Failed, max(st.Pages, st.Failed)))
	}
	if st.BadHeader {
		lacks = append(lacks, errors.New("the plain header of page 1 is damaged and is copied as it is"))
	}
	for _, l := range lacks {
		if err := a.warn(in.rec.Path, l.Error()); err != nil {
			return err
		}
	}
	src := evidence.Source{Kind: evidence.KindDecrypt, DeviceID: in.rec.Source.DeviceID, Derived: d}
	w, err := a.c.NewArtifact(src.DeviceID, a.sum.AnalysisID, name, src)
	if err != nil {
		return &caseWriteError{err}
	}
	again, err := pass(w)
	if err == nil && !reflect.DeepEqual(again, st) {
		err = fmt.Errorf("%w: artifact %s was read twice with different results", evidence.ErrIntegrity, in.rec.ID)
	}
	if err == nil {
		err = in.check(ctx) // what was decrypted is what the manifest records
	} else if !errors.Is(err, evidence.ErrIntegrity) {
		err = in.blame(ctx, err)
	}
	var rec evidence.ManifestRecord
	var cerr error
	if cause := errors.Join(append(lacks, err)...); cause != nil {
		rec, cerr = w.Abort(cause)
	} else {
		rec, cerr = w.Close()
	}
	a.add(rec)
	if cerr == nil && !rec.Incomplete {
		a.sum.Files++
		a.sum.Bytes += rec.Size
	}
	if cerr != nil {
		cerr = &caseWriteError{cerr}
	}
	return errors.Join(err, cerr)
}
