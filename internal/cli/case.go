package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

func openCase(path string) (*evidence.Case, error) {
	if path == "" {
		return nil, usageErrorf("--case is required")
	}
	return evidence.Open(path)
}

func newCaseCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := newGroupCmd("case", "Create, inspect, upgrade and verify cases")
	cmd.AddCommand(newCaseNewCmd(d, opts), newCaseInfoCmd(d, opts), newCaseVerifyCmd(d, opts), newCaseUpgradeCmd(d, opts),
		newCaseAnchorCmd(d, opts), newCaseAnchorKeygenCmd(d, opts), newCaseHashesCmd(d, opts))
	return cmd
}

func newCaseUpgradeCmd(d Deps, opts *rootOptions) *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade the case database to the current schema (audited; never implicit)",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := openCase(path)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			res, err := c.Upgrade()
			if err != nil {
				return err
			}
			if opts.json {
				return writeJSON(d.Out, map[string]any{"from": res.From, "to": res.To, "upgraded": res.Upgraded, "resumed": res.Resumed, "resumed_from": res.ResumedFrom, "resumed_to": res.ResumedTo, "records_to_index": res.RecordsToIndex})
			}
			fmt.Fprint(d.Out, upgradeSummary(res))
			if res.RecordsToIndex > 0 {
				fmt.Fprintf(d.Out, "%d records are not searchable until the full-text index is built; run: minutiae records reindex --case %s\n", res.RecordsToIndex, c.Dir)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "case", "", "case directory")
	_ = cmd.MarkFlagRequired("case")
	return cmd
}

// upgradeSummary is the text of `case upgrade`: an interrupted upgrade that was concluded (with its
// own versions, as the audit log has them) and the upgrade that was run now (with its), one line each.
func upgradeSummary(res evidence.UpgradeResult) string {
	var b strings.Builder
	if res.Resumed {
		fmt.Fprintf(&b, "concluded an interrupted upgrade v%d -> v%d (audited)\n", res.ResumedFrom, res.ResumedTo)
	}
	switch {
	case res.Upgraded:
		fmt.Fprintf(&b, "upgraded case schema v%d -> v%d\n", res.From, res.To)
	case !res.Resumed:
		fmt.Fprintf(&b, "case schema v%d is already current\n", res.To)
	}
	return b.String()
}

func newCaseNewCmd(d Deps, opts *rootOptions) *cobra.Command {
	var dir string
	var co evidence.CreateOptions
	cmd := &cobra.Command{
		Use:   "new",
		Short: "Create a new case directory",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := evidence.Create(dir, co)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if opts.json {
				return writeJSON(d.Out, map[string]any{"dir": c.Dir, "meta": c.Meta})
			}
			fmt.Fprintf(d.Out, "created case %s at %s\n", c.Meta.ID, c.Dir)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "parent directory for the case")
	cmd.Flags().StringVar(&co.ID, "id", "", "case identifier")
	cmd.Flags().StringVar(&co.Examiner, "examiner", "", "examiner name")
	cmd.Flags().StringVar(&co.Description, "description", "", "case description")
	for _, f := range []string{"dir", "id", "examiner"} {
		_ = cmd.MarkFlagRequired(f)
	}
	return cmd
}

func newCaseInfoCmd(d Deps, opts *rootOptions) *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Show case metadata and artifact count",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := openCase(path)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			recs, err := c.Manifest()
			if err != nil {
				return err
			}
			schema, err := c.SchemaVersion()
			if err != nil {
				return err
			}
			if opts.json {
				return writeJSON(d.Out, map[string]any{
					"id": c.Meta.ID, "examiner": c.Meta.Examiner, "description": c.Meta.Description,
					"created": c.Meta.Created, "tool_version": c.Meta.ToolVersion, "artifacts": len(recs),
					"schema_version": schema,
				})
			}
			fmt.Fprintf(d.Out, "Case:        %s\nExaminer:    %s\nCreated:     %s\nTool:        %s\nArtifacts:   %d\nSchema:      v%d",
				c.Meta.ID, c.Meta.Examiner, c.Meta.Created, c.Meta.ToolVersion, len(recs), schema)
			if schema < evidence.CurrentSchema {
				fmt.Fprintf(d.Out, " (older than v%d; run: minutiae case upgrade --case %s)", evidence.CurrentSchema, c.Dir)
			}
			fmt.Fprintln(d.Out)
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "case", "", "case directory")
	_ = cmd.MarkFlagRequired("case")
	return cmd
}

func newCaseVerifyCmd(d Deps, opts *rootOptions) *cobra.Command {
	var path string
	var af anchorFlags
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Re-hash all artifacts and check the audit chain",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			vo, err := af.options()
			if err != nil {
				return err
			}
			c, err := openCase(path)
			if err != nil {
				// a case that does not open for an integrity reason (a corrupt audit log) is the integrity failure the
				// outcome line names; any other open error keeps today's output
				if !opts.json && errIsTerminal(d) {
					if line, ok := outcomeLine(evidence.VerifyReport{}, err); ok {
						fmt.Fprintln(d.Err, line)
					}
				}
				return err
			}
			defer func() { _ = c.Close() }()
			// the status line and the outcome line exist only on a terminal stderr outside --json
			var prog *evidence.VerifyProgress
			stopStatus := func() {}
			defer func() { stopStatus() }() // a panic or an early return still clears the line
			if !opts.json && errIsTerminal(d) {
				prog = evidence.NewVerifyProgress()
				ticker := time.NewTicker(statusInterval)
				stopDraw := startStatus(d.Err, prog, ticker.C, time.Now, cmd.Context().Done(), consoleUTF8(), statusWidth(d))
				stopStatus = sync.OnceFunc(func() { stopDraw(); ticker.Stop() })
			}
			rep, err := runVerify(cmd.Context(), d, c, vo.with(prog))
			stopStatus() // the line is cleared before anything reaches stdout
			if err != nil {
				if line, ok := outcomeLine(rep, err); ok && prog != nil {
					fmt.Fprintln(d.Err, line)
				}
				return err
			}
			var jerr error
			if opts.json {
				if jerr = writeJSON(d.Out, rep); jerr != nil {
					// nothing was written to stdout: the report goes to stderr as text, so no finding is lost
					printVerifyText(d.Err, rep)
				}
			} else {
				printVerifyText(d.Out, rep)
			}
			if line, ok := outcomeLine(rep, nil); ok && prog != nil {
				fmt.Fprintln(d.Err, line)
			}
			// a refused JSON output never decides the exit code over the report: a report that is not OK is
			// exit 4 whatever the writer did, a clean one with a refused JSON is exit 1
			var verr error
			if rep.CancelledOnly() {
				// cut short by a cancel with no other finding: a plain cancelled error (exit 1, as a cancelled parse
				// run), never an integrity failure; any other problem next to a cancel is still exit 4
				verr = fmt.Errorf("verify cancelled: %w", context.Canceled)
			} else if !rep.OK() {
				verr = fmt.Errorf("%w: %d problem(s)", evidence.ErrIntegrity, len(rep.Problems))
			}
			return joinJSON(verr, jerr)
		},
	}
	af.register(cmd)
	cmd.Flags().StringVar(&path, "case", "", "case directory")
	_ = cmd.MarkFlagRequired("case")
	return cmd
}

// runVerify is the verify call of `case verify` (a variable so a test can make it fail).
var runVerify = func(ctx context.Context, d Deps, c *evidence.Case, o evidence.VerifyOptions) (evidence.VerifyReport, error) {
	o.Checks = append(examine.VerifyChecks(examine.Options{Drivers: d.FSDrivers}), artparse.ParseJobsCheck()) // the caller cannot pass fewer
	return c.VerifyWithOptions(ctx, o)
}

// printVerifyText prints a verification report as text: the notices, the problems (each escaped, one
// line each) and the status line.
func printVerifyText(w io.Writer, rep evidence.VerifyReport) {
	for _, n := range rep.Notices {
		fmt.Fprintln(w, "NOTICE:", escapeText(n))
	}
	for _, p := range rep.Problems {
		fmt.Fprintln(w, "PROBLEM:", escapeText(p))
	}
	printAnchorLine(w, rep.Anchor)
	status := "OK"
	if !rep.OK() {
		status = "FAILED"
	}
	fmt.Fprintf(w, "%s: %d artifacts%s, %d audit entries, %d problems%s\n",
		status, rep.ArtifactsChecked, rep.RecordsSummary(), rep.AuditEntries, len(rep.Problems), rep.RecoveredSummary())
}
