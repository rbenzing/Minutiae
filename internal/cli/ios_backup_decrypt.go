package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/dbrecover"
	"github.com/rbenzing/minutiae/internal/decode/backupcrypt"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

type backupCopyJSON struct {
	ID         string              `json:"id"`
	Path       string              `json:"path"`
	SHA256     string              `json:"sha256"`
	Size       int64               `json:"size"`
	Parent     string              `json:"parent"`
	Incomplete bool                `json:"incomplete"`
	Error      string              `json:"error,omitempty"`
	Decryption evidence.Decryption `json:"decryption"`
}

type backupDecryptJSON struct {
	AnalysisID     string           `json:"analysis_id"`
	HeldFiles      int              `json:"held_files"`       // files of the backup in the case, without Manifest.db
	Whole          int              `json:"whole"`            // of these, decrypted whole
	Incomplete     int              `json:"incomplete"`       // decrypted, their end in doubt
	NotDecrypted   int              `json:"not_decrypted"`    // no copy, a warning each
	NotDecryptedBy map[string]int   `json:"not_decrypted_by"` // the same by reason
	OtherDomains   int              `json:"other_domains"`    // not asked for
	UnknownDomains []string         `json:"unknown_domains"`
	Artifacts      []backupCopyJSON `json:"artifacts"`
	Warnings       []warningJSON    `json:"warnings"` // the first ones; the audit log has more
	WarningsTotal  int              `json:"warnings_total"`
}

type warningJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func newIOSBackupDecryptCmd(d Deps, opts *rootOptions) *cobra.Command {
	var casePath, passwordFile string
	var domains []string
	cmd := &cobra.Command{
		Use:   "backup-decrypt <Manifest.db artifact id or path>",
		Short: "Decrypt an encrypted backup of the case with its password",
		Long: "Write the decrypted copy of an encrypted iOS backup that the case holds: its Manifest.db and every file, as new\n" +
			"artifacts linked to the encrypted originals. The parsers then read the copies. The password comes from a file, or\n" +
			"from standard input with --password-file -, and is never stored, logged or printed. The copies need about as much\n" +
			"space as the backup; --domain (repeatable) limits them to one domain, such as HomeDomain or CameraRollDomain.\n" +
			"A file that cannot be decrypted is counted and named with its reason. A backup file carries no check value: only\n" +
			"the padding at its end can show damage, and a copy without it is marked incomplete. Checking the password takes\n" +
			"some seconds. Exit 0 on success (files without a copy are printed), 1 when the password does not fit or on another\n" +
			"error, 2 for a usage error, 4 when an input no longer matches the evidence.",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if slices.Contains(domains, "") {
				return usageErrorf("--domain needs a name")
			}
			pw, err := readPasswordFile(d.In, passwordFile)
			if err != nil {
				return err
			}
			c, err := openCase(casePath)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			if err := c.RequireSchema(evidence.CurrentSchema); err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			in, err := dbrecover.ResolveSiblings(c, dbrecover.Inputs{DB: args[0], NoSiblings: true})
			if err != nil {
				return err
			}
			res, err := examine.DecryptBackup(ctx, c, in.DB, domains, pw)
			if len(res.Artifacts) == 0 && err != nil {
				return err
			}
			return errors.Join(err, printBackupDecrypted(d.Out, res, opts.json))
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&casePath, "case", "", "path to the case directory")
	fl.StringVar(&passwordFile, "password-file", "", "file that holds the backup password (- reads standard input)")
	fl.StringArrayVar(&domains, "domain", nil, "decrypt only the files of this backup domain (repeatable)")
	_ = cmd.MarkFlagRequired("case")
	_ = cmd.MarkFlagRequired("password-file")
	return cmd
}

func readPasswordFile(stdin io.Reader, name string) (backupcrypt.Password, error) {
	b, err := readSecretFile(stdin, name, "--password-file", backupcrypt.MaxPassword)
	if err != nil {
		return backupcrypt.Password{}, err
	}
	pw, err := backupcrypt.ParsePassword(b)
	if err != nil {
		return backupcrypt.Password{}, usageErrorf("--password-file: %w", err)
	}
	return pw, nil
}

func printBackupDecrypted(w io.Writer, res examine.BackupSummary, asJSON bool) error {
	out := backupDecryptJSON{
		AnalysisID: res.AnalysisID, HeldFiles: res.HeldFiles, NotDecrypted: res.NotDecrypted, NotDecryptedBy: res.NotDecryptedBy, OtherDomains: res.OtherDomain,
		UnknownDomains: append([]string{}, res.UnknownDomains...), Artifacts: []backupCopyJSON{}, Warnings: []warningJSON{}, WarningsTotal: res.Skipped,
	}
	for _, a := range res.Artifacts {
		x := a.Source.Derived
		out.Artifacts = append(out.Artifacts, backupCopyJSON{
			ID: a.ID, Path: a.Path, SHA256: a.SHA256, Size: a.Size, Parent: x.ParentID, Incomplete: a.Incomplete, Error: a.Error, Decryption: *x.Decryption,
		})
		switch {
		case x.Decryption.Role != evidence.DecryptedFile:
		case a.Incomplete:
			out.Incomplete++
		default:
			out.Whole++
		}
	}
	for _, x := range res.Warnings {
		out.Warnings = append(out.Warnings, warningJSON{Path: x.Path, Reason: x.Reason})
	}
	if asJSON {
		return writeJSON(w, out)
	}
	fmt.Fprintf(w, "analysis %s\n", printable(out.AnalysisID))
	fmt.Fprintf(w, "%d files of the backup are in the case: %d decrypted, %d decrypted but INCOMPLETE, %d not decrypted, %d of other domains\n",
		out.HeldFiles, out.Whole, out.Incomplete, out.NotDecrypted, out.OtherDomains)
	for _, why := range slices.Sorted(maps.Keys(out.NotDecryptedBy)) {
		fmt.Fprintf(w, "  %d not decrypted: %s\n", out.NotDecryptedBy[why], printable(why))
	}
	for _, n := range out.UnknownDomains {
		fmt.Fprintf(w, "no file of the domain %s was found\n", printable(n))
	}
	for _, x := range out.Warnings {
		fmt.Fprintf(w, "  %s: %s\n", printable(x.Path), printable(x.Reason))
	}
	if more := out.WarningsTotal - len(out.Warnings); more > 0 {
		fmt.Fprintf(w, "  and %d more warnings; see the audit log\n", more)
	}
	return nil
}
