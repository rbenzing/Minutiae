package examine

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // the format of the backup names a file by this digest; not a choice of this program
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
	"github.com/rbenzing/minutiae/internal/decode/keychain"
	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/evidence"
)

var (
	// ErrNoKeychain: the case holds no keychain file of the backup.
	ErrNoKeychain = errors.New("the case does not hold the keychain of this backup")
	// ErrKeychainNotDecrypted: the file is held, but no whole decrypted copy of it.
	ErrKeychainNotDecrypted = errors.New("the keychain of this backup has no whole decrypted copy: run ios backup-decrypt with --domain KeychainDomain first")
)

// The states of a keychain item.
const (
	ItemRead        = "read"        // decrypted, its check value fits
	ItemUnverified  = "unverified"  // decrypted; the old form has no check value, so damage may go unseen
	ItemUnavailable = "unavailable" // the backup password does not give its key
	ItemDamaged     = "damaged"
	ItemUnsupported = "unsupported" // a version this program does not know, or more content than it reads
)

// itemMemory bounds what reading the content of one item may hold.
const itemMemory = 128 << 20

// KeychainSummary is the Summary of ReadBackupKeychain. It names no account and holds no secret.
type KeychainSummary struct {
	Summary
	Items     int
	ByState   map[string]int
	NotReadBy map[string]int // the items without content, by reason
}

type keychainItemJSON struct {
	Table      string               `json:"table"`
	State      string               `json:"state"`
	Reason     string               `json:"reason,omitempty"`
	Version    *uint32              `json:"version"` // null when it could not be read
	Class      *uint32              `json:"class"`
	ClassName  string               `json:"class_name,omitempty"`
	Reference  string               `json:"persistent_ref,omitempty"`
	Attributes []keychain.Attribute `json:"attributes"` // from the encrypted content
	Beside     []keychain.Attribute `json:"beside"`     // what the file states outside the encrypted content
}

// classNames are the protection classes of keychain items.
var classNames = map[uint32]string{
	6: "when unlocked", 7: "after first unlock", 8: "always",
	9: "when unlocked, this device only", 10: "after first unlock, this device only", 11: "always, this device only",
}

// keychainFileID is the name of keychain-backup.plist in every backup directory.
func keychainFileID() string {
	sum := sha1.Sum([]byte("KeychainDomain-keychain-backup.plist")) //nolint:gosec // see the import
	return hex.EncodeToString(sum[:])
}

// ReadBackupKeychain writes the list of all keychain items of the encrypted iOS backup whose Manifest.db is dbID as one
// new artifact. It reads the decrypted copy of the keychain file. An item that cannot be read is listed with its reason.
// Passwords, keys and every attribute not known to be harmless are withheld from the list unless secrets is set; they
// never reach the summary, the audit log or an error.
func ReadBackupKeychain(ctx context.Context, c *evidence.Case, dbID string, secrets bool, pw backupcrypt.Password) (KeychainSummary, error) {
	recs, err := c.Manifest()
	if err != nil {
		return KeychainSummary{}, err
	}
	set, err := findBackup(recs, dbID)
	if err != nil {
		return KeychainSummary{}, err
	}
	in, err := keychainCopy(recs, set)
	if err != nil {
		return KeychainSummary{}, err
	}
	b := &backupRun{ctx: ctx, set: set, ix: evidence.NewManifestIndex(recs), budget: &memBudget{left: backupMemory}}
	material, err := b.keyMaterial(c)
	if err != nil {
		return KeychainSummary{}, err
	}
	out := KeychainSummary{ByState: map[string]int{}, NotReadBy: map[string]int{}}
	details := map[string]any{
		"parent_id": in.ID, "parent_sha256": in.SHA256, "manifest_id": dbID, "plist_id": set.plist.ID, "plist_sha256": set.plist.SHA256,
		"include_secrets": secrets,
	}
	out.Summary, err = runAnalysis(c, in.Source.DeviceID, "backup-keychain", details, func(a *analysis) error {
		b.a = a
		bag, err := backupcrypt.ParseKeyBag(material.KeyBag)
		if err != nil {
			return err
		}
		if b.keys, err = bag.Unlock(ctx, pw); err != nil {
			return err
		}
		err = b.keychain(in, secrets, &out)
		a.setEnd("items", out.Items)
		a.setEnd("items_by_state", out.ByState)
		return err
	})
	return out, err
}

// keychainCopy is the whole decrypted copy of the keychain file of the backup. Whole copies are equal: the first counts.
func keychainCopy(recs []evidence.ManifestRecord, set backupSet) (evidence.ManifestRecord, error) {
	held, want := map[string]bool{}, keychainFileID()
	for id, file := range set.ids {
		if file == want {
			held[id] = true
		}
	}
	if len(held) == 0 {
		return evidence.ManifestRecord{}, ErrNoKeychain
	}
	for _, r := range recs {
		if evidence.IsDecryptedBackupFile(r) && !r.Incomplete && held[r.Source.Derived.ParentID] && r.Source.Derived.Decryption.Database == set.db.ID {
			return r, nil
		}
	}
	return evidence.ManifestRecord{}, ErrKeychainNotDecrypted
}

func (b *backupRun) keychain(in evidence.ManifestRecord, secrets bool, out *KeychainSummary) error {
	if in.Size > keychain.MaxFile {
		return fmt.Errorf("the keychain file has %d bytes, the limit is %d", in.Size, keychain.MaxFile)
	}
	f, _, err := b.a.c.OpenArtifactIn(b.ix, in.ID)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, in.Size+1))
	if err != nil {
		return err
	}
	if err := sameHash(in, sha256.Sum256(raw)); err != nil {
		return err
	}
	file, err := keychain.Read(raw, b.budget)
	if err != nil {
		return err
	}
	if n := len(file.Problems); n > 0 { // the names come from the file: the list has them, the audit log does not
		if err := b.a.warn(in.Path, fmt.Sprintf("%d tables of the keychain file are no list and were not read; the list of items names them", n)); err != nil {
			return err
		}
	}
	profile := evidence.SecretsWithheld
	if secrets {
		profile = evidence.SecretsIncluded
	}
	src := evidence.Source{Kind: evidence.KindDecrypt, DeviceID: in.Source.DeviceID, Derived: &evidence.Derivation{
		ParentID: in.ID, ParentSHA256: in.SHA256,
		Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSKeychain, Profile: profile, Role: evidence.DecryptedKeychain, Database: b.set.db.ID},
	}}
	w, err := b.a.c.NewArtifact(src.DeviceID, b.a.sum.AnalysisID, "keychain/items.json", src)
	if err != nil {
		return &caseWriteError{err}
	}
	var rec evidence.ManifestRecord
	var cerr error
	if err = b.writeItems(w, in, file, profile, out); err != nil {
		rec, cerr = w.Abort(err)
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
	return errors.Join(err, cerr)
}

// writeItems writes the list item by item, so that the content of one item at a time is in memory.
func (b *backupRun) writeItems(w io.Writer, in evidence.ManifestRecord, file keychain.File, profile string, out *KeychainSummary) error {
	head, err := json.Marshal(struct {
		Format   string   `json:"format"`
		Artifact string   `json:"artifact"`
		SHA256   string   `json:"sha256"`
		Secrets  string   `json:"secrets"`
		Problems []string `json:"problems"`
	}{"minutiae-ios-keychain/1", in.ID, in.SHA256, map[string]string{evidence.SecretsWithheld: "withheld", evidence.SecretsIncluded: "included"}[profile], append([]string{}, file.Problems...)})
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	_, _ = bw.Write(head[:len(head)-1]) // bufio keeps the first error until Flush
	_, _ = bw.WriteString(`,"items":[`)
	for i, e := range file.Entries {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		item := b.item(e, profile == evidence.SecretsIncluded)
		line, err := json.Marshal(item)
		if err != nil {
			return errors.New("a keychain item cannot be written as JSON") // the library's error may quote the item
		}
		if i > 0 {
			_ = bw.WriteByte(',')
		}
		_ = bw.WriteByte('\n')
		if _, err := bw.Write(line); err != nil {
			return &caseWriteError{err}
		}
		out.Items++
		out.ByState[item.State]++
		if item.Reason != "" && item.State != ItemUnverified {
			why := item.Reason
			if _, has := out.NotReadBy[why]; !has && len(out.NotReadBy) >= maxReasons {
				why = "other reasons"
			}
			out.NotReadBy[why]++
		}
	}
	_, _ = bw.WriteString("\n]}\n")
	if err := bw.Flush(); err != nil {
		return &caseWriteError{err}
	}
	return nil
}

func (b *backupRun) item(e keychain.Entry, secrets bool) keychainItemJSON {
	reveal := func(as []keychain.Attribute) []keychain.Attribute {
		out := make([]keychain.Attribute, 0, len(as))
		for _, a := range as {
			if secrets {
				a = a.Reveal()
			}
			out = append(out, a)
		}
		return out
	}
	out := keychainItemJSON{Table: e.Table, Reference: hex.EncodeToString(e.Ref), Attributes: []keychain.Attribute{}, Beside: reveal(e.Clear)}
	if e.Problem != "" {
		out.State, out.Reason = ItemDamaged, e.Problem
		if e.Unread {
			out.State = ItemUnsupported
		}
		return out
	}
	it, err := b.keys.OpenItem(e.Data)
	if len(e.Data) >= 8 { // both numbers are there
		out.Version, out.Class, out.ClassName = &it.Version, &it.Class, classNames[it.Class]
	}
	switch {
	case errors.Is(err, backupcrypt.ErrClass):
		out.State = ItemUnavailable
	case errors.Is(err, backupcrypt.ErrItemVersion):
		out.State = ItemUnsupported
	case err != nil:
		out.State = ItemDamaged
	}
	if err != nil {
		out.Reason = err.Error()
		return out
	}
	as, err := keychain.Attributes(it.Version, it.Plain, &memBudget{left: itemMemory})
	switch {
	case errors.Is(err, plist.ErrNoBudget):
		out.State, out.Reason = ItemUnsupported, "its content needs more memory than one item may take"
	case errors.Is(err, keychain.ErrUnread):
		out.State, out.Reason = ItemUnsupported, err.Error()
	case err != nil:
		out.State, out.Reason = ItemDamaged, err.Error()
	case it.Authenticated:
		out.State, out.Attributes = ItemRead, reveal(as)
	default:
		out.State, out.Attributes = ItemUnverified, reveal(as)
		out.Reason = "an item of this old form has no check value: damage may go unseen"
	}
	return out
}
