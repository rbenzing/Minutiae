package evidence

import (
	"errors"
	"fmt"
)

// KindDecrypt is the Source.Kind of an artifact that holds the decrypted content of its parent (plan 10A). It is not a
// recovered kind: a copy is live or recovered as its parent is.
const KindDecrypt = "decrypt"

// The roles of a decrypted artifact.
const (
	DecryptedDatabase = "database"
	DecryptedLog      = "log"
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
	Database string `json:"database"` // the id of the ENCRYPTED database; for the role database that is the parent
	PageSize int64  `json:"page_size"`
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
	if known && parent.Source.Kind == KindDecrypt {
		add("is decrypted from an artifact that is itself decrypted")
	}
	switch {
	case known && r.Size > parent.Size, known && r.Size < parent.Size && !r.Incomplete:
		add("holds %d bytes, its encrypted original %d", r.Size, parent.Size)
	}
	if known && parent.Incomplete && !r.Incomplete {
		add("its encrypted original is incomplete but it is not flagged incomplete")
	}
	if known && parent.Incomplete != d.ParentIncomplete {
		add("records its original as %s, the manifest as %s", completeness(d.ParentIncomplete), completeness(parent.Incomplete))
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
