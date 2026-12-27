package report

import (
	"fmt"
	"strconv"

	"github.com/rbenzing/minutiae/internal/present"

	"github.com/rbenzing/minutiae/internal/hashsets"
)

var (
	hashSetCols       = []string{"set", "role", "name", "sha256", "size", "lines", "entries", "with sha256", "md5 only", "sha1 only, not compared", "same md5, other sha256", "artifacts", "artifacts by md5 only"}
	hashMatchCols     = []string{"set", "role", "artifact id", "artifact path", "state", "matched by", "sha256", "md5", "list line", "name in list", "entries"}
	hashUnmatchedCols = []string{"result", "artifact id", "artifact path", "state", "kind", "size", "sha256", "md5"}
)

// hashSetDetails names the sets in the audit entry of the report.
func hashSetDetails(res *hashsets.Result) []map[string]any {
	out := make([]map[string]any, len(res.Sets))
	for i, s := range res.Sets {
		out[i] = map[string]any{"name": s.Name, "role": string(s.Role), "sha256": s.SHA256}
	}
	return out
}

// writeHashes writes the comparison of the case's artifacts with the examiner's hash sets: the sets, the matches and the
// artifacts without one.
func (w *writer) writeHashes(ov *overview) error {
	res := w.o.Hashes
	if res == nil {
		return nil
	}
	row := func(cells ...string) (any, []string) { return cells, cells }
	no := 0
	sets, err := writeEntries(w, "Hash sets", "", "hashes", "sets", "row", "csv/hashes-sets.csv", hashSetCols, hashSetCols, res.Sets, func(s hashsets.Set) (any, []string) {
		no++
		return row(strconv.Itoa(no), string(s.Role), s.Name, s.SHA256, n64(s.Size), n64(s.Lines), n64(s.Entries), n64(s.WithSHA256), n64(s.MD5Only), n64(s.SHA1Only),
			n64(s.MD5Conflicts), strconv.Itoa(s.Matched), strconv.Itoa(s.MatchedByMD5))
	})
	if err != nil {
		return err
	}
	matches, err := writeEntries(w, "Artifacts in a hash set", "", "hashes", "matches", "row", "csv/hashes-matches.csv", hashMatchCols, hashMatchCols, res.Matches, func(m hashsets.Match) (any, []string) {
		a := m.Artifact
		return row(strconv.Itoa(m.Set+1), string(res.Sets[m.Set].Role), a.ID, a.Path, a.State, m.By, a.SHA256, a.MD5, n64(m.Line), m.Name, n64(m.Entries))
	})
	if err != nil {
		return err
	}
	unmatched, err := writeEntries(w, "Artifacts without a match", "", "hashes", "unmatched", "row", "csv/hashes-unmatched.csv", hashUnmatchedCols, hashUnmatchedCols, res.Unmatched, func(a hashsets.Artifact) (any, []string) {
		return row(a.Verdict(), a.ID, a.Path, a.State, a.Kind, n64(a.Size), a.SHA256, a.MD5)
	})
	if err != nil {
		return err
	}
	ov.Hashes = []listed{sets, matches, unmatched}
	for i, s := range res.Sets {
		text := fmt.Sprintf("%s\nSHA-256 %s\n%s entries; %s artifacts match, %s of them by MD5 only", s.Name, s.SHA256, present.Count(s.Entries), present.Count(int64(s.Matched)), present.Count(int64(s.MatchedByMD5)))
		if s.SHA1Only > 0 {
			text += fmt.Sprintf("\n%s entries hold only a SHA-1 and were NOT compared", present.Count(s.SHA1Only))
		}
		if s.MD5Conflicts > 0 {
			text += fmt.Sprintf("\n%s times an entry has the MD5 of an artifact and another SHA-256: no match", present.Count(s.MD5Conflicts))
		}
		ov.HashSets = append(ov.HashSets, field{fmt.Sprintf("Set %d, %s", i+1, s.Role), text})
	}
	ov.HashSets = append(ov.HashSets,
		field{"Artifacts compared", present.Count(int64(res.Artifacts))},
		field{"In a notable set", present.Count(int64(res.Notable))},
		field{"In a known set", present.Count(int64(res.Known))},
		field{"In no set", present.Count(int64(len(res.Unmatched) - res.Undecided))},
		field{"Undecided", present.Count(int64(res.Undecided)) + " without a match, and not known to hold the whole original file"})
	return nil
}
