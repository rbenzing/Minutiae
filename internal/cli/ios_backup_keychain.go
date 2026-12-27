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
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

type backupKeychainJSON struct {
	AnalysisID string         `json:"analysis_id"`
	ID         string         `json:"id"`
	Path       string         `json:"path"`
	SHA256     string         `json:"sha256"`
	Size       int64          `json:"size"`
	Parent     string         `json:"parent"`
	Incomplete bool           `json:"incomplete"`
	Error      string         `json:"error,omitempty"`
	Secrets    string         `json:"secrets"` // the profile: whether the artifact holds passwords and keys
	Items      int            `json:"items"`
	ByState    map[string]int `json:"by_state"`
	NotReadBy  map[string]int `json:"not_read_by"`
	Warnings   []warningJSON  `json:"warnings"`
}

func newIOSBackupKeychainCmd(d Deps, opts *rootOptions) *cobra.Command {
	var casePath, passwordFile string
	var secrets bool
	cmd := &cobra.Command{
		Use:   "backup-keychain <Manifest.db artifact id or path>",
		Short: "List the keychain items of an encrypted backup",
		Long: "Write one artifact that lists every item of the keychain in an encrypted iOS backup of the case: accounts,\n" +
			"services, servers, dates. Run backup-decrypt first, at least with --domain KeychainDomain. The password comes from\n" +
			"a file, or from standard input with --password-file -, and is never stored, logged or printed.\n" +
			"Saved passwords and keys, and every attribute that is not known to be harmless, are withheld: the artifact names\n" +
			"them with their size. With --include-secrets the artifact holds them in clear; check that your authority covers\n" +
			"that. They are never printed here. Items bound to the device cannot be read and are listed as unavailable.\n" +
			"Exit 0 on success (items that cannot be read are counted), 1 when the password does not fit or on another error,\n" +
			"2 for a usage error, 4 when an input no longer matches the evidence.",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			res, err := examine.ReadBackupKeychain(ctx, c, in.DB, secrets, pw)
			if len(res.Artifacts) == 0 {
				return err
			}
			return errors.Join(err, printBackupKeychain(d.Out, res, opts.json))
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&casePath, "case", "", "path to the case directory")
	fl.StringVar(&passwordFile, "password-file", "", "file that holds the backup password (- reads standard input)")
	fl.BoolVar(&secrets, "include-secrets", false, "write the saved passwords and keys into the artifact")
	_ = cmd.MarkFlagRequired("case")
	_ = cmd.MarkFlagRequired("password-file")
	return cmd
}

func printBackupKeychain(w io.Writer, res examine.KeychainSummary, asJSON bool) error {
	a := res.Artifacts[0]
	x := a.Source.Derived
	out := backupKeychainJSON{
		AnalysisID: res.AnalysisID, ID: a.ID, Path: a.Path, SHA256: a.SHA256, Size: a.Size, Parent: x.ParentID, Incomplete: a.Incomplete, Error: a.Error,
		Secrets: x.Decryption.Profile, Items: res.Items, ByState: res.ByState, NotReadBy: res.NotReadBy, Warnings: []warningJSON{},
	}
	for _, x := range res.Warnings {
		out.Warnings = append(out.Warnings, warningJSON{Path: x.Path, Reason: x.Reason})
	}
	if asJSON {
		return writeJSON(w, out)
	}
	fmt.Fprintf(w, "analysis %s\n", printable(out.AnalysisID))
	fmt.Fprintf(w, "%s  %s  %s\n", printable(out.ID), printable(out.SHA256), printable(out.Path))
	if out.Incomplete {
		fmt.Fprintf(w, "INCOMPLETE: %s\n", printable(out.Error))
	}
	fmt.Fprintf(w, "%d keychain items, %s\n", out.Items, printable(out.Secrets))
	for _, s := range slices.Sorted(maps.Keys(out.ByState)) {
		fmt.Fprintf(w, "  %d %s\n", out.ByState[s], printable(s))
	}
	for _, why := range slices.Sorted(maps.Keys(out.NotReadBy)) {
		fmt.Fprintf(w, "  %d not read: %s\n", out.NotReadBy[why], printable(why))
	}
	for _, x := range out.Warnings {
		fmt.Fprintf(w, "  %s: %s\n", printable(x.Path), printable(x.Reason))
	}
	return nil
}
