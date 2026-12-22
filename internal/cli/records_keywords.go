package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/keywords"
)

type keywordsListJSON struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Lines  int    `json:"lines"`
	Terms  int    `json:"terms"`
	Mode   string `json:"mode"`
}

type keywordsHitJSON struct {
	ID      int64     `json:"id"`
	Type    string    `json:"type"`
	Time    *timeJSON `json:"time"`
	State   string    `json:"state"`
	Summary string    `json:"summary"`
}

type keywordsTermJSON struct {
	Line          int               `json:"line"`
	Term          string            `json:"term"`
	Hits          int64             `json:"hits"`
	Listed        int64             `json:"listed"`
	NotLiveListed *int64            `json:"not_live_listed"` // null: no hit listed, so no state was read
	More          int64             `json:"more"`
	Records       []keywordsHitJSON `json:"records"`
}

// keywordsMode names the kind of terms of a list.
func keywordsMode(l keywords.List) string {
	if l.Substring {
		return "substring"
	}
	return "word"
}

// readKeywordList opens and parses a list file; a bad list is ErrBadList (exit 2).
func readKeywordList(path string, substring bool) (keywords.List, error) {
	f, err := os.Open(path) //nolint:gosec // the examiner names the list file
	if err != nil {
		return keywords.List{}, fmt.Errorf("keyword list: %w", err)
	}
	defer func() { _ = f.Close() }()
	return keywords.ParseList(filepath.Base(path), f, substring)
}

// keywordsState is the not-live column of a term's line.
func keywordsState(tr keywords.TermResult) string {
	if tr.Listed == 0 {
		return "state not read"
	}
	s := fmt.Sprintf("listed %d, not live %d", tr.Listed, tr.NotLiveListed)
	if tr.More > 0 {
		s += " (of listed)"
	}
	return s
}

// keywordsHitLine is one listed hit under its term.
func keywordsHitLine(h keywords.Hit) string {
	when := "untimed"
	if h.Time != nil {
		when = h.Time.Display()
	}
	return fmt.Sprintf("  %d  %s  %s  %s  %s", h.ID, printable(h.Type), when, printable(h.State), printable(h.Summary))
}

func newRecordsKeywordsCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keywords",
		Short: "Count and list the selected records that hold each term of a keyword list",
		Long: "Reads a keyword list (UTF-8, one term per line, blank lines skipped, no comment syntax) and searches the\n" +
			"selected records for every term in one snapshot of the full-text index: no line is query syntax. A\n" +
			"line is a word or phrase, matched without regard to case, accents, punctuation, symbols or emoji (C++ finds\n" +
			"every c), and a word inside a run written without spaces is missed, so 0 hits is not proof that a text is\n" +
			"absent; with --substring a line is a piece of text of at least 3 characters, found anywhere. Every term gets\n" +
			"its exact count of matching records;\n" +
			"--hits N lists the first N hits (lowest record ids) with their state. A list with a line that cannot be\n" +
			"searched is refused whole, naming the lines. The list's name and SHA-256 are printed with the results.",
		Args: exactArgs(0),
	}
	casePath := caseFlag(cmd)
	sel := recordFilterFlags(cmd)
	fl := cmd.Flags()
	listPath := fl.String("list", "", "the keyword list file (required)")
	substring := fl.Bool("substring", false, "every term is a substring (the trigram index), not a word or phrase")
	hits := fl.Int("hits", 0, fmt.Sprintf("hits to list per term, with their state (0..%d)", keywords.MaxListed))
	timeout := fl.Duration("timeout", 10*time.Minute, "give up after this long (0 = no limit)")
	verify := recordsVerifyFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		f, err := sel()
		if err != nil {
			return err
		}
		switch {
		case *listPath == "":
			return usageErrorf("--list is required")
		case *hits < 0 || *hits > keywords.MaxListed:
			return usageErrorf("--hits must be 0..%d, got %d", keywords.MaxListed, *hits)
		case *timeout < 0:
			return usageErrorf("--timeout must not be negative, got %s", *timeout)
		}
		l, err := readKeywordList(*listPath, *substring)
		if err != nil {
			return err
		}
		c, r, err := openRecords(*casePath)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if err := recordsPreamble(cmd.Context(), d, c, *verify); err != nil {
			return err
		}
		ctx := cmd.Context()
		if *timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = searchContext(ctx, *timeout)
			defer cancel()
		}
		res, err := keywords.Run(ctx, r, f, l, *hits)
		if err != nil {
			return err
		}
		if opts.json {
			return writeJSON(d.Out, keywordsJSON(res))
		}
		for _, tr := range res.Terms {
			fmt.Fprintf(d.Out, "%d  hits %d  %s  %s\n", tr.Line, tr.Count, keywordsState(tr), printable(tr.Text))
			for _, h := range tr.Hits {
				fmt.Fprintln(d.Out, keywordsHitLine(h))
			}
		}
		fmt.Fprintf(d.Out, "# terms: %d\n# terms with hits: %d\n# list: %s\n# list sha256: %s\n# list lines: %d\n# mode: %s\n",
			len(res.Terms), res.WithHits, printable(l.Name), l.SHA256, l.Lines, keywordsMode(l))
		return nil
	}
	return cmd
}

func keywordsJSON(res keywords.Result) any {
	l := res.List
	out := struct {
		List   keywordsListJSON   `json:"list"`
		Terms  []keywordsTermJSON `json:"terms"`
		Totals struct {
			Terms         int `json:"terms"`
			TermsWithHits int `json:"terms_with_hits"`
		} `json:"totals"`
	}{
		List:  keywordsListJSON{Name: l.Name, Size: l.Size, SHA256: l.SHA256, Lines: l.Lines, Terms: len(l.Terms), Mode: keywordsMode(l)},
		Terms: make([]keywordsTermJSON, 0, len(res.Terms)),
	}
	out.Totals.Terms, out.Totals.TermsWithHits = len(res.Terms), res.WithHits
	for _, tr := range res.Terms {
		t := keywordsTermJSON{Line: tr.Line, Term: tr.Text, Hits: tr.Count, Listed: tr.Listed, More: tr.More, Records: make([]keywordsHitJSON, 0, len(tr.Hits))}
		if tr.Listed > 0 {
			n := tr.NotLiveListed
			t.NotLiveListed = &n
		}
		for _, h := range tr.Hits {
			t.Records = append(t.Records, keywordsHitJSON{ID: h.ID, Type: h.Type, Time: recTimeJSON(h.Time), State: h.State, Summary: h.Summary})
		}
		out.Terms = append(out.Terms, t)
	}
	return out
}
