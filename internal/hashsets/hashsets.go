// Package hashsets says which artifacts of a case are in an examiner's hash sets (plan 6D): lists of files known from
// elsewhere, such as published software, or of files of interest. It compares the hashes the manifest holds, reads each list
// as a stream, so memory follows the case and not the list, and writes nothing. A set only names files: being in one never
// means harmless, and being in none means no more than that these lists do not hold the hash.
package hashsets

import (
	"cmp"
	"context"
	"crypto/md5" //nolint:gosec // the hash the manifest stores
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
)

// Role is what the examiner uses a set for.
type Role string

// The roles. A known file is known, not good: reference sets hold hacker tools too.
const (
	Known   Role = "known"
	Notable Role = "notable"
)

// The hash a match rests on. MD5 can be forged, so a match by MD5 is a lead and not an identity.
const (
	BySHA256 = "SHA-256"
	ByMD5    = "MD5"
)

// Source is a list to read.
type Source struct {
	Name string // the file name as given
	Role Role
	R    io.Reader
}

// Set is a list that was compared: its identity, what it holds and what it matched.
type Set struct {
	Name   string
	Role   Role
	Size   int64  // bytes read
	SHA256 string // of the bytes read, lower-case hex
	Lines  int64
	// Entries is every entry: the sum of the three after it.
	Entries, WithSHA256, MD5Only, SHA1Only int64 // SHA1Only entries were not compared: a case holds no SHA-1
	MD5Conflicts                           int64 // pairs of entry and artifact with the same MD5 and another SHA-256: no match
	Matched, MatchedByMD5                  int   // artifacts in the set, and how many of them by MD5 alone
}

// Artifact is an artifact of the case as it was compared.
type Artifact struct {
	ID, Path, Kind, SHA256, MD5 string
	Size                        int64
	State                       string // complete, or what qualifies the bytes
	Undecided                   bool   // the bytes may not be the whole original file, so no match says nothing about that file
}

// Match is one artifact in one set.
type Match struct {
	Set      int // index into Result.Sets
	Artifact Artifact
	By       string // BySHA256 or ByMD5: the strongest hash that matched
	Line     int64  // of the first entry that matched by that hash
	Name     string // the name that entry gives, "" for none
	Entries  int64  // how many entries matched
}

// Result is the comparison of a case with some sets.
type Result struct {
	Sets           []Set      // the notable ones first, else as given
	Matches        []Match    // by set, then in the order of the manifest
	Unmatched      []Artifact // in no set, in the order of the manifest
	Artifacts      int        // compared
	Known, Notable int        // artifacts in at least one set of the role
	Undecided      int        // of Unmatched
}

// Compare reads every set and compares it with every artifact of the manifest. A bad set refuses the whole comparison
// (ErrBadSet); a manifest hash that is none, or an id it holds twice, is evidence.ErrIntegrity.
func Compare(ctx context.Context, man []evidence.ManifestRecord, sets []Source) (Result, error) {
	arts := make([]Artifact, len(man))
	// Lists are compared with the distinct hashes of the case, not with its artifacts, so a line costs the same however many
	// artifacts are equal. The value is the number of artifacts.
	type pair struct {
		sha256 [sha256.Size]byte
		md5    [md5.Size]byte
	}
	sums := make([]pair, len(man))
	bySHA256, byMD5, byBoth := map[[sha256.Size]byte]int{}, map[[md5.Size]byte]int{}, map[pair]int{}
	ids := make(map[string]bool, len(man))
	for i, m := range man {
		if !decode(sums[i].sha256[:], []byte(m.SHA256)) || !decode(sums[i].md5[:], []byte(m.MD5)) {
			return Result{}, fmt.Errorf("hashsets: %w: the manifest holds no valid SHA-256 and MD5 for artifact %s", evidence.ErrIntegrity, m.ID)
		}
		if ids[m.ID] {
			return Result{}, fmt.Errorf("hashsets: %w: the manifest holds artifact %s twice", evidence.ErrIntegrity, m.ID)
		}
		ids[m.ID] = true
		arts[i] = artifactOf(m)
		bySHA256[sums[i].sha256]++
		byMD5[sums[i].md5]++
		byBoth[sums[i]]++
	}

	sets = slices.Clone(sets)
	slices.SortStableFunc(sets, func(a, b Source) int { return cmp.Compare(rank(a.Role), rank(b.Role)) })
	res := Result{Artifacts: len(man)}
	in := map[Role]map[int]bool{Known: {}, Notable: {}}
	for no, src := range sets {
		s := Set{Name: src.Name, Role: src.Role}
		strong, weak := map[[sha256.Size]byte]*hit{}, map[[md5.Size]byte]*hit{}
		err := readList(ctx, src.R, &s, func(e entry) {
			switch {
			case e.hasSHA256:
				if bySHA256[e.sha256] > 0 {
					addHit(strong, e.sha256, e)
				}
				if e.hasMD5 {
					s.MD5Conflicts += int64(byMD5[e.md5] - byBoth[pair{e.sha256, e.md5}])
				}
			case e.hasMD5 && byMD5[e.md5] > 0:
				addHit(weak, e.md5, e)
			}
		})
		if err != nil {
			return Result{}, err
		}
		for i := range arts {
			first, by, other := strong[sums[i].sha256], BySHA256, weak[sums[i].md5]
			if first == nil {
				first, by, other = other, ByMD5, nil
			}
			if first == nil {
				continue
			}
			m := Match{Set: no, Artifact: arts[i], By: by, Line: first.line, Name: first.name, Entries: first.entries}
			if other != nil {
				m.Entries += other.entries
			}
			s.Matched++
			if by == ByMD5 {
				s.MatchedByMD5++
			}
			in[src.Role][i] = true
			res.Matches = append(res.Matches, m)
		}
		res.Sets = append(res.Sets, s)
	}
	res.Known, res.Notable = len(in[Known]), len(in[Notable])
	for i, a := range arts {
		if in[Known][i] || in[Notable][i] {
			continue
		}
		res.Unmatched = append(res.Unmatched, a)
		if a.Undecided {
			res.Undecided++
		}
	}
	return res, nil
}

// hit is what a list says of one hash of the case: the first entry that names it, and how many do.
type hit struct {
	line, entries int64
	name          string
}

func addHit[K comparable](hits map[K]*hit, k K, e entry) {
	h := hits[k]
	if h == nil {
		h = &hit{line: e.line, name: strings.ToValidUTF8(string(e.name), "\ufffd")}
		hits[k] = h
	}
	h.entries++
}

func rank(r Role) int {
	if r == Notable {
		return 0
	}
	return 1
}

// artifactOf says what the bytes of an artifact are: a hash of a part of a file, of leftover data or of ciphertext is not the
// hash of the original file.
func artifactOf(m evidence.ManifestRecord) Artifact {
	a := Artifact{ID: m.ID, Path: m.Path, Kind: m.Source.Kind, SHA256: m.SHA256, MD5: m.MD5, Size: m.Size}
	var why []string
	if m.Incomplete {
		why = append(why, "INCOMPLETE")
	}
	d := m.Source.Derived
	if evidence.IsRecoveredKind(m.Source.Kind) {
		s := "recovered"
		if d != nil && d.Recovery != nil {
			s += " (" + d.Recovery.Class + ")"
		}
		why = append(why, s)
	}
	if d != nil && d.AcquisitionGaps != nil {
		why = append(why, "acquisition gaps")
	}
	if d != nil && d.Encrypted {
		why = append(why, "encrypted")
	}
	if m.Source.Kind == "backup" { // the manifest does not say whether the device encrypted its backup
		why = append(why, "backup file, encryption not checked")
	}
	list := d != nil && d.Decryption != nil && d.Decryption.Scheme == evidence.SchemeIOSKeychain
	if m.Source.Kind == evidence.KindDecrypt && !list && !evidence.IsDecryptedBackupFile(m) { // this tool wrote it: the device held the ciphertext
		why = append(why, "decrypted copy, not the hash of the original file")
	}
	a.Undecided = len(why) > 0
	if !a.Undecided {
		why = append(why, "complete")
	}
	if list {
		why = append(why, "list written by this tool, no file of the device")
	}
	if evidence.IsDecryptedBackupFile(m) { // the device held this very file: the backup encrypted it on the way out
		why = append(why, "decrypted from a backup")
	}
	if d != nil && d.ParentIncomplete { // no reason for doubt: an extract that missed bytes is itself incomplete
		why = append(why, "from an incomplete image")
	}
	if m.Size == 0 {
		why = append(why, "empty file")
	}
	a.State = strings.Join(why, ", ")
	return a
}

// Verdict says what no match means for an artifact of Result.Unmatched.
func (a Artifact) Verdict() string {
	if a.Undecided {
		return "undecided"
	}
	return "in no set"
}
