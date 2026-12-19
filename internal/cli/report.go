package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/report"
)

func newReportCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := newGroupCmd("report", "Write a case as a report another person can read")
	cmd.AddCommand(newReportCreateCmd(d, opts))
	return cmd
}

func newReportCreateCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Write the records and the chain of custody of a case as HTML pages and CSV tables",
		Long: "Writes a new folder that can be read without Minutiae and without a network: report.html is the first page,\n" +
			"csv/ holds the same data as tables and SHA256SUMS the hash of every file. The folder must not exist and must be\n" +
			"outside the case. Without --verify the report says that integrity was not checked for it.",
		Args: exactArgs(0),
	}
	filter := recordFilterFlags(cmd)
	var filterFlags []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) { filterFlags = append(filterFlags, f.Name) })
	path := cmd.Flags().String("case", "", "case directory")
	out := cmd.Flags().String("out", "", "folder to create for the report")
	title := cmd.Flags().String("title", "", "title of the report (default: the case id)")
	verify := cmd.Flags().Bool("verify", false, "run the full case verify first and print its result in the report")
	_ = cmd.MarkFlagRequired("case")
	_ = cmd.MarkFlagRequired("out")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		f, err := filter()
		if err != nil {
			return err
		}
		if *out == "" {
			return usageErrorf("--out is required")
		}
		c, err := openCase(*path)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		o := report.Options{Title: *title, Filter: f, Created: time.Now()}
		for _, name := range filterFlags {
			if fl := cmd.Flags().Lookup(name); fl.Changed {
				o.FilterText = append(o.FilterText, "--"+name+" "+fl.Value.String())
			}
		}
		var verr error // the result of the check: no later error may hide it
		if *verify {
			rep, err := runVerify(cmd.Context(), d, c, evidence.VerifyOptions{})
			if err != nil {
				return err
			}
			if rep.CancelledOnly() {
				return fmt.Errorf("verify cancelled, no report written: %w", context.Canceled)
			}
			o.Verify = &rep
			if !rep.OK() {
				verr = fmt.Errorf("%w: %d problem(s)", evidence.ErrIntegrity, len(rep.Problems))
			}
		}
		res, err := report.Create(cmd.Context(), c, *out, o)
		if errors.Is(err, report.ErrInsideCase) {
			err = usageErrorf("--out %s: %v", printable(*out), err)
		}
		if err != nil {
			if verr != nil { // no report says what the check found
				printVerifyText(d.Err, *o.Verify)
			}
			return errors.Join(verr, err)
		}
		var jerr error
		if opts.json {
			jerr = writeJSON(d.Out, res)
		} else {
			fmt.Fprintf(d.Out, "report written to %s: %d records, %d files, %d bytes\nopen report.html first; SHA256SUMS has sha256 %s\n",
				printable(res.Dir), res.Records, res.Files, res.Bytes, res.SumsSHA256)
			if o.Verify == nil {
				fmt.Fprintln(d.Out, "integrity was not checked for this report (use --verify)")
			}
		}
		return joinJSON(verr, jerr)
	}
	return cmd
}
