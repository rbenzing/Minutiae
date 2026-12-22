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
	sums := make([][sha256.Size]byte, len(man))
	bySHA256, byMD5 := map[[sha256.Size]byte][]int{}, map[[md5.Size]byte][]int{}
	ids := make(map[string]bool, len(man))
	for i, m := range man {
		var weak [md5.Size]byte
		if !decode(sums[i][:], []byte(m.SHA256)) || !decode(weak[:], []byte(m.MD5)) {
			return Result{}, fmt.Errorf("hashsets: %w: the manifest holds no valid SHA-256 and MD5 for artifact %s", evidence.ErrIntegrity, m.ID)
		}
		if ids[m.ID] {
			return Result{}, fmt.Errorf("hashsets: %w: the manifest holds artifact %s twice", evidence.ErrIntegrity, m.ID)
		}
		ids[m.ID] = true
		arts[i] = artifactOf(m)
		bySHA256[sums[i]] = append(bySHA256[sums[i]], i)
		byMD5[weak] = append(byMD5[weak], i)
	}

	sets = slices.Clone(sets)
	slices.SortStableFunc(sets, func(a, b Source) int { return cmp.Compare(rank(a.Role), rank(b.Role)) })
	res := Result{Artifacts: len(man)}
	in := map[Role]map[int]bool{Known: {}, Notable: {}}
	for no, src := range sets {
		s := Set{Name: src.Name, Role: src.Role}
		found := map[int]*Match{}
		add := func(i int, by string, e entry) {
			m := found[i]
			if m == nil {
				m = &Match{Set: no, Artifact: arts[i]}
				found[i] = m
			}
			m.Entries++
			if m.By == "" || m.By == ByMD5 && by == BySHA256 {
				m.By, m.Line, m.Name = by, e.line, strings.ToValidUTF8(string(e.name), "\ufffd")
			}
		}
		err := readList(ctx, src.R, &s, func(e entry) {
			if !e.hasSHA256 {
				if e.hasMD5 {
					for _, i := range byMD5[e.md5] {
						add(i, ByMD5, e)
					}
				}
				return
			}
			for _, i := range bySHA256[e.sha256] {
				add(i, BySHA256, e)
			}
			if e.hasMD5 {
				for _, i := range byMD5[e.md5] {
					if sums[i] != e.sha256 {
						s.MD5Conflicts++
					}
				}
			}
		})
		if err != nil {
			return Result{}, err
		}
		for i := range arts {
			m := found[i]
			if m == nil {
				continue
			}
			s.Matched++
			if m.By == ByMD5 {
				s.MatchedByMD5++
			}
			in[src.Role][i] = true
			res.Matches = append(res.Matches, *m)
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
	a.Undecided = len(why) > 0
	if !a.Undecided {
		why = append(why, "complete")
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
