package evidence

import (
	"errors"
	"fmt"
	"strings"
)

// KindDecrypt is the Source.Kind of an artifact that holds the decrypted content of its parent (plan 10A). It is not a
// recovered kind: a copy is live or recovered as its parent is.
const KindDecrypt = "decrypt"

// The roles of a decrypted artifact.
const (
	DecryptedDatabase = "database"
	DecryptedLog      = "log"
	DecryptedManifest = "manifest" // the Manifest.db of an iOS backup
	DecryptedFile     = "file"     // another file of an iOS backup
	DecryptedKeychain = "keychain" // the list of the keychain items of an iOS backup, made from the decrypted copy of its file
)

// The schemes of a Decryption.
const (
	SchemeSQLCipher = "sqlcipher"
	SchemeIOSBackup = "ios-backup"
	// SchemeIOSKeychain is that of the items of a backup's keychain, each encrypted with a key of its own (plan 10C).
	SchemeIOSKeychain = "ios-keychain"
)

// The profiles of a list of keychain items: whether it holds passwords and keys.
const (
	SecretsWithheld = "secrets-withheld"
	SecretsIncluded = "secrets-included"
)

// ErrDecryptNeedsDecryption: an artifact of kind decrypt must say how it was made.
var ErrDecryptNeedsDecryption = errors.New("an artifact of kind decrypt needs a derivation with a decryption description")

// PageRange is a run of pages or log frames, counted from 1.
type PageRange struct {
	First int64 `json:"first"`
	Count int64 `json:"count"`
}

// Decryption says how a decrypted artifact was made. It never holds a key or anything computed from one.
type Decryption struct {
	Scheme   string `json:"scheme"`
	Profile  string `json:"profile"`
	Role     string `json:"role"`
	Database string `json:"database"` // the id of the ENCRYPTED database (of a backup: its Manifest.db); for the roles database and manifest that is the parent
	PageSize int64  `json:"page_size,omitempty"`
	// LogSearch says, for the role database, how the search for its write-ahead log ended: "found" and "explicit" mean
	// that the log was decrypted with it; any other word means that this copy was made without a log.
	LogSearch string `json:"log_search,omitempty"`
	Pages     int64  `json:"pages"` // whole pages, or log frames, of the input
	// ZeroPages were all zeros in the input too.
	ZeroPages int64 `json:"zero_pages,omitempty"`
	// FailedPages failed their check and are zeros in this artifact: their content is unknown.
	FailedPages  int64       `json:"failed_pages,omitempty"`
	FailedRanges []PageRange `json:"failed_ranges,omitempty"`
	RangesCut    bool        `json:"ranges_cut,omitempty"` // FailedRanges does not list every failed page
	TailBytes    int64       `json:"tail_bytes,omitempty"` // length of an incomplete last page, zeros in this artifact and one of FailedPages

	// The scheme ios-backup has no pages. Class is the protection class of the key; Padding is what the end of the
	// decrypted data showed ("valid": removed; "invalid": the end is missing or damaged, nothing was removed; "empty":
	// the original has no byte; "": the run stopped before the end). DeclaredSize is the size the Manifest.db states.
	Class        uint32 `json:"class,omitempty"`
	Padding      string `json:"padding,omitempty"`
	DeclaredSize *int64 `json:"declared_size,omitempty"`
}

// IsDecryptedBackupFile says whether r is the decrypted copy of a file of an iOS backup, other than its Manifest.db.
func IsDecryptedBackupFile(r ManifestRecord) bool {
	return r.Source.Kind == KindDecrypt && isDecrypted(r.Source) && r.Source.Derived.Decryption.Scheme == SchemeIOSBackup &&
		r.Source.Derived.Decryption.Role == DecryptedFile
}

// AcquisitionOf is "artifacts/<device>/<acquisition>" of the path of an artifact, or "".
func AcquisitionOf(path string) string {
	parts := strings.SplitN(path, "/", 4)
	if len(parts) != 4 {
		return ""
	}
	return strings.Join(parts[:3], "/")
}

func isDecrypted(src Source) bool { return src.Derived != nil && src.Derived.Decryption != nil }

// checkDecryptions requires that a decrypted artifact and its description belong together, that it has the size of its
// parent and counts its pages, that failed pages or an incomplete parent make it incomplete, and that a log names the database it was decrypted with. The content
// cannot be recomputed: the case holds no key.
func checkDecryptions(rep *VerifyReport, recs []ManifestRecord) {
	byID := make(map[string]ManifestRecord, len(recs))
	for _, r := range recs {
		byID[r.ID] = r
	}
	n, problems := 0, 0
	for _, r := range recs {
		if r.Source.Kind != KindDecrypt && !isDecrypted(r.Source) {
			continue
		}
		n++
		for _, p := range decryptionProblems(r, byID) {
			if problems++; problems <= verifyMaxPerKind {
				rep.problemf("artifact %q (%q): %s", r.ID, r.Path, p)
			}
		}
	}
	if problems > verifyMaxPerKind {
		rep.problemf("%d further decryption problems are not listed", problems-verifyMaxPerKind)
	}
	if n > 0 {
		rep.noticef("%d decrypted artifact(s): the hash and the link to the encrypted original are checked; the decryption is not repeated (the case holds no key)", n)
	}
}

// The headers of a write-ahead log and of each of its frames.
const (
	walHeaderSize   = 32
	frameHeaderSize = 24
)

// split says how many whole pages, or frames of a log, and how many further bytes an input of size bytes has.
func (x *Decryption) split(size int64) (pages, tail int64) {
	unit := x.PageSize
	if x.Role == DecryptedLog {
		if size == 0 {
			return 0, 0
		}
		unit += frameHeaderSize
		size = max(size-walHeaderSize, 0)
	}
	return size / unit, size % unit
}

func completeness(incomplete bool) string {
	if incomplete {
		return "incomplete"
	}
	return "complete"
}

func decryptionProblems(r ManifestRecord, byID map[string]ManifestRecord) (out []string) {
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	if !isDecrypted(r.Source) {
		return []string{"is of kind decrypt without a decryption description"}
	}
	if r.Source.Kind != KindDecrypt {
		return []string{fmt.Sprintf("carries a decryption description but is of kind %q", r.Source.Kind)}
	}
	d := r.Source.Derived
	x := d.Decryption
	parent, known := byID[d.ParentID] // a missing parent is a problem of checkDerived
	if known && parent.Source.Kind == KindDecrypt && x.Scheme != SchemeIOSKeychain {
		add("is decrypted from an artifact that is itself decrypted")
	}
	if known && parent.Incomplete && !r.Incomplete {
		add("its encrypted original is incomplete but it is not flagged incomplete")
	}
	if known && parent.Incomplete != d.ParentIncomplete {
		add("records its original as %s, the manifest as %s", completeness(d.ParentIncomplete), completeness(parent.Incomplete))
	}
	switch x.Scheme {
	case SchemeIOSBackup:
		return append(out, backupProblems(r, parent, known, byID)...)
	case SchemeIOSKeychain:
		return append(out, keychainProblems(x, parent, known)...)
	case SchemeSQLCipher:
	default:
		add("has the unknown scheme %q", x.Scheme)
	}
	switch {
	case known && r.Size > parent.Size, known && r.Size < parent.Size && !r.Incomplete:
		add("holds %d bytes, its encrypted original %d", r.Size, parent.Size)
	}
	if x.PageSize < 1 || x.PageSize > 65536 {
		add("has an impossible page size")
	} else if known {
		if pages, tail := x.split(parent.Size); x.Pages != pages || x.TailBytes != tail {
			add("counts %d pages and %d further bytes, its original has %d and %d", x.Pages, x.TailBytes, pages, tail)
		}
	}
	if x.FailedPages > 0 && !r.Incomplete {
		add("%d pages failed their check but it is not flagged incomplete", x.FailedPages)
	}
	if x.Pages < 0 || x.ZeroPages < 0 || x.FailedPages < 0 || x.TailBytes < 0 || x.ZeroPages > x.Pages || x.FailedPages > x.Pages+1 {
		add("has impossible page counts")
	}
	listed := int64(0)
	for _, g := range x.FailedRanges {
		if g.First < 1 || g.Count < 1 || g.Count > x.Pages+1 || g.First > x.Pages+1 {
			add("has an impossible range of failed pages")
			return out
		}
		listed += g.Count
	}
	if listed != x.FailedPages && (!x.RangesCut || listed > x.FailedPages) {
		add("lists %d failed pages but counts %d", listed, x.FailedPages)
	}
	switch x.Role {
	case DecryptedDatabase:
		if x.Database != d.ParentID {
			add("names database %q but is decrypted from %q", x.Database, d.ParentID)
		}
	case DecryptedLog:
		if _, ok := byID[x.Database]; !ok || x.Database == d.ParentID {
			add("names database %q, which is not another artifact of this case", x.Database)
		}
	default:
		add("has the unknown role %q", x.Role)
	}
	return out
}

// keychainProblems are the rules of a list of keychain items. Its size says nothing about that of its parent.
func keychainProblems(x *Decryption, parent ManifestRecord, known bool) (out []string) {
	if x.Role != DecryptedKeychain {
		out = append(out, fmt.Sprintf("has the unknown role %q", x.Role))
	}
	if x.Profile != SecretsWithheld && x.Profile != SecretsIncluded {
		out = append(out, fmt.Sprintf("has the unknown profile %q", x.Profile))
	}
	switch {
	case !known:
	case !IsDecryptedBackupFile(parent):
		out = append(out, fmt.Sprintf("its parent %q is not a decrypted file of a backup", parent.ID))
	case parent.Source.Derived.Decryption.Database != x.Database:
		out = append(out, fmt.Sprintf("names Manifest.db %q, its parent names %q", x.Database, parent.Source.Derived.Decryption.Database))
	}
	return out
}

// backupBlock is the cipher block of a backup file: the padding is 1 to backupBlock bytes.
const backupBlock = 16

// backupProblems are the rules of a decrypted file of an iOS backup.
func backupProblems(r, parent ManifestRecord, known bool, byID map[string]ManifestRecord) (out []string) {
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	x := r.Source.Derived.Decryption
	sized := true // whether the size fits what the padding says
	switch x.Padding {
	case "valid":
		sized = parent.Size-r.Size >= 1 && parent.Size-r.Size <= backupBlock
	case "empty":
		sized = r.Size == 0 && parent.Size == 0
	case "invalid", "":
		sized = r.Size <= parent.Size
		if !r.Incomplete {
			add("its end is missing or damaged but it is not flagged incomplete")
		}
	default:
		add("has the unknown padding state %q", x.Padding)
	}
	if known && !sized {
		add("holds %d bytes, its encrypted original %d", r.Size, parent.Size)
	}
	switch x.Role {
	case DecryptedManifest:
		if x.Database != r.Source.Derived.ParentID {
			add("names Manifest.db %q but is decrypted from %q", x.Database, r.Source.Derived.ParentID)
		}
	case DecryptedFile:
		db, ok := byID[x.Database]
		dir, _, _ := strings.Cut(parent.Source.RemotePath, "/")
		switch {
		case !ok || x.Database == r.Source.Derived.ParentID:
			add("names Manifest.db %q, which is not another artifact of this case", x.Database)
		case known && (db.Source.Kind != "backup" || db.Source.RemotePath != dir+"/Manifest.db" || AcquisitionOf(db.Path) != AcquisitionOf(parent.Path)):
			add("names artifact %q, which is not the Manifest.db of its backup", x.Database)
		}
	default:
		add("has the unknown role %q", x.Role)
	}
	return out
}
