package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/hashsets"
)

// hashSetFlags registers the flags that name hash sets and returns a getter: the paths by role, and whether any was given.
func hashSetFlags(cmd *cobra.Command) func() (hashSetPaths, error) {
	const format = "a hash set of %s: a file with one SHA-256 or MD5 per line, or a CSV with a header (repeatable)"
	var p hashSetPaths
	cmd.Flags().StringArrayVar(&p.notable, "notable-hashes", nil, fmt.Sprintf(format, "files of interest"))
	cmd.Flags().StringArrayVar(&p.known, "known-hashes", nil, fmt.Sprintf(format, "known files, such as published software"))
	return func() (hashSetPaths, error) {
		for _, x := range append(append([]string{}, p.notable...), p.known...) {
			if x == "" {
				return p, usageErrorf("--known-hashes and --notable-hashes need the path of a list file")
			}
		}
		return p, nil
	}
}

type hashSetPaths struct{ notable, known []string }

func (p hashSetPaths) none() bool { return len(p.notable)+len(p.known) == 0 }

// compareHashSets reads the sets and compares them with the artifacts of c.
func compareHashSets(ctx context.Context, c *evidence.Case, p hashSetPaths) (hashsets.Result, error) {
	var sets []hashsets.Source
	for _, x := range []struct {
		role  hashsets.Role
		paths []string
	}{{hashsets.Notable, p.notable}, {hashsets.Known, p.known}} {
		for _, path := range x.paths {
			f, err := os.Open(path) //nolint:gosec // the examiner names the list file
			if err != nil {
				return hashsets.Result{}, fmt.Errorf("hash set: %w", err)
			}
			defer func() { _ = f.Close() }()
			sets = append(sets, hashsets.Source{Name: filepath.Base(path), Role: x.role, R: f})
		}
	}
	man, err := c.Manifest()
	if err != nil {
		return hashsets.Result{}, err
	}
	return hashsets.Compare(ctx, man, sets)
}

func newCaseHashesCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hashes",
		Short: "Say which artifacts of a case are in a hash set",
		Long: "Compares the SHA-256 and MD5 of every artifact of the case with lists of hashes: sets of known files, such as a\n" +
			"reference set of published software, and sets of files of interest. A list is a text file with one hash per line,\n" +
			"with or without a name after it, or a CSV whose header names a sha256 or md5 column. A list with a line that is no\n" +
			"entry is refused whole, naming the lines. An entry with a SHA-256 is compared by it alone; a match by MD5 is marked,\n" +
			"because MD5 can be forged; an entry with only a SHA-1 cannot be compared and is counted.\n" +
			"Only artifacts are compared: a file inside an acquired image is not, unless it was extracted. Known does not mean\n" +
			"harmless, and in no set means only that these lists do not hold the hash. Only the audit log of the case is written to.",
		Args: exactArgs(0),
	}
	casePath := caseFlag(cmd)
	sets := hashSetFlags(cmd)
	unmatched := cmd.Flags().Bool("unmatched", false, "also list the artifacts without a match (in no set, or undecided)")
	verify := recordsVerifyFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		p, err := sets()
		if err != nil {
			return err
		}
		if p.none() {
			return usageErrorf("name at least one hash set with --known-hashes or --notable-hashes")
		}
		c, err := openCase(*casePath)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		res, err := compareHashSets(cmd.Context(), c, p) // first, so that a bad list does not wait for the check
		if err != nil {
			return err
		}
		if err := verifyPreamble(cmd.Context(), d, c, *verify, "the hashes compared are those recorded at acquisition"); err != nil {
			return err
		}
		if opts.json {
			return writeJSON(d.Out, hashesJSON(res))
		}
		printHashes(d.Out, res, *unmatched)
		return nil
	}
	return cmd
}

func printHashes(w io.Writer, res hashsets.Result, unmatched bool) {
	for _, m := range res.Matches {
		s := res.Sets[m.Set]
		role := string(s.Role)
		if s.Role == hashsets.Notable {
			role = strings.ToUpper(role)
		}
		a := m.Artifact
		fmt.Fprintf(w, "%s  %s  %s  [%s]  by %s  set %d (%s) line %d", role, escapeText(a.ID), escapeText(a.Path), escapeText(a.State), m.By, m.Set+1, escapeText(s.Name), m.Line)
		if m.Name != "" {
			fmt.Fprintf(w, "  %s", escapeText(m.Name))
		}
		fmt.Fprintln(w)
	}
	if unmatched {
		for _, a := range res.Unmatched {
			fmt.Fprintf(w, "%s  %s  %s  [%s]\n", a.Verdict(), escapeText(a.ID), escapeText(a.Path), escapeText(a.State))
		}
	}
	for i, s := range res.Sets {
		fmt.Fprintf(w, "# set %d: %s %s  sha256 %s  entries %d (%d with SHA-256, %d MD5 only, %d SHA-1 only, NOT compared)  artifacts %d (%d by MD5 only)\n",
			i+1, s.Role, escapeText(s.Name), s.SHA256, s.Entries, s.WithSHA256, s.MD5Only, s.SHA1Only, s.Matched, s.MatchedByMD5)
		if s.MD5Conflicts > 0 {
			fmt.Fprintf(w, "# WARNING: set %d: %d time(s) an entry has the MD5 of an artifact and another SHA-256; that is no match\n", i+1, s.MD5Conflicts)
		}
	}
	fmt.Fprintf(w, "# artifacts compared: %d\n# in a notable set: %d\n# in a known set: %d\n# in no set: %d\n# undecided: %d\n",
		res.Artifacts, res.Notable, res.Known, len(res.Unmatched)-res.Undecided, res.Undecided)
	fmt.Fprintln(w, "# known does not mean harmless; files inside an image that were not extracted are not compared")
}

type hashSetJSON struct {
	Name         string `json:"name"`
	Role         string `json:"role"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	Lines        int64  `json:"lines"`
	Entries      int64  `json:"entries"`
	WithSHA256   int64  `json:"with_sha256"`
	MD5Only      int64  `json:"md5_only"`
	SHA1Only     int64  `json:"sha1_only"` // not compared
	MD5Conflicts int64  `json:"md5_conflicts"`
	Artifacts    int    `json:"artifacts"`
	ByMD5        int    `json:"artifacts_by_md5"`
}

type hashArtifactJSON struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MD5    string `json:"md5"`
}

type hashUnmatchedJSON struct {
	hashArtifactJSON
	Undecided bool `json:"undecided"`
}

type hashEntryJSON struct {
	Line  int64  `json:"line"`
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type hashMatchJSON struct {
	Set      int              `json:"set"` // index into sets
	Role     string           `json:"role"`
	By       string           `json:"by"`
	Artifact hashArtifactJSON `json:"artifact"`
	Entry    hashEntryJSON    `json:"entry"`
}

type hashTotalsJSON struct {
	Artifacts int `json:"artifacts"`
	Notable   int `json:"notable"`
	Known     int `json:"known"`
	InNoSet   int `json:"in_no_set"`
	Undecided int `json:"undecided"`
}

type hashesResultJSON struct {
	Sets      []hashSetJSON       `json:"sets"`
	Matches   []hashMatchJSON     `json:"matches"`
	Unmatched []hashUnmatchedJSON `json:"unmatched"`
	Totals    hashTotalsJSON      `json:"totals"`
}

func hashesJSON(res hashsets.Result) hashesResultJSON {
	artifact := func(a hashsets.Artifact) hashArtifactJSON {
		return hashArtifactJSON{ID: a.ID, Path: a.Path, Kind: a.Kind, State: a.State, Size: a.Size, SHA256: a.SHA256, MD5: a.MD5}
	}
	out := hashesResultJSON{
		Sets: make([]hashSetJSON, 0, len(res.Sets)), Matches: make([]hashMatchJSON, 0, len(res.Matches)), Unmatched: make([]hashUnmatchedJSON, 0, len(res.Unmatched)),
		Totals: hashTotalsJSON{res.Artifacts, res.Notable, res.Known, len(res.Unmatched) - res.Undecided, res.Undecided},
	}
	for _, s := range res.Sets {
		out.Sets = append(out.Sets, hashSetJSON{
			s.Name, string(s.Role), s.Size, s.SHA256, s.Lines, s.Entries, s.WithSHA256, s.MD5Only, s.SHA1Only, s.MD5Conflicts, s.Matched, s.MatchedByMD5,
		})
	}
	for _, m := range res.Matches {
		out.Matches = append(out.Matches, hashMatchJSON{
			Set: m.Set, Role: string(res.Sets[m.Set].Role), By: m.By, Artifact: artifact(m.Artifact), Entry: hashEntryJSON{m.Line, m.Name, m.Entries},
		})
	}
	for _, a := range res.Unmatched {
		out.Unmatched = append(out.Unmatched, hashUnmatchedJSON{artifact(a), a.Undecided})
	}
	return out
}
