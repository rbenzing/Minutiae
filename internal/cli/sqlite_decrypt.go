package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/dbrecover"
	"github.com/rbenzing/minutiae/internal/decode/sqlcipher"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/examine"
)

type decryptedJSON struct {
	ID         string              `json:"id"`
	Path       string              `json:"path"`
	SHA256     string              `json:"sha256"`
	Size       int64               `json:"size"`
	Parent     string              `json:"parent"`
	Incomplete bool                `json:"incomplete"`
	Error      string              `json:"error,omitempty"`
	Decryption evidence.Decryption `json:"decryption"`
}

type sqliteDecryptJSON struct {
	AnalysisID string            `json:"analysis_id"`
	Artifacts  []decryptedJSON   `json:"artifacts"`
	Log        sqliteSiblingJSON `json:"log"`
	Journal    sqliteSiblingJSON `json:"journal"`
	// BackupSiblings is null for a database that is not a file of an iOS backup.
	BackupSiblings *backupSiblingsJSON `json:"backup_siblings"`
}

func newSQLiteDecryptCmd(d Deps, opts *rootOptions) *cobra.Command {
	var casePath, keyFile, wal string
	var noWAL bool
	cmd := &cobra.Command{
		Use:   "decrypt <artifact id or path>",
		Short: "Decrypt an SQLCipher database with a key you have",
		Long: "Write the decrypted copy of an SQLCipher database artifact, and of its write-ahead log, as new artifacts of the\n" +
			"case. Every page keeps its place, so deleted rows stay recoverable. Supported: the settings of Signal for\n" +
			"Android (a key of 64 hexadecimal digits) and for iOS (96 digits: key and salt). The key comes from a file, or\n" +
			"from standard input with --key-file -, and is never stored, logged or printed. The log is found by the manifest\n" +
			"identity of the database or named with --wal. A page that fails its check is written as zeros, listed, and makes\n" +
			"the copy incomplete. Exit 0 on success (failed pages included, they are printed), 1 when the key does not fit or\n" +
			"on another error, 2 for a usage error, 4 when an input no longer matches the evidence.",
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if wal != "" && noWAL {
				return usageErrorf("--wal and --no-wal exclude each other")
			}
			key, err := readKeyFile(d.In, keyFile)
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
			in, bsib, err := pairBackupSiblings(ctx, d, c, dbrecover.Inputs{DB: args[0], WAL: wal, NoSiblings: noWAL})
			if err != nil {
				return err
			}
			res, err := dbrecover.ResolveSiblings(c, in)
			if err != nil {
				return err
			}
			sum, err := examine.DecryptDatabase(ctx, c, res.DB, res.WAL, logSearch(res, bsib), key)
			if len(sum.Artifacts) == 0 && err != nil {
				return err
			}
			return errors.Join(err, printDecrypted(d.Out, sum, res, bsib, opts.json))
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&casePath, "case", "", "path to the case directory")
	fl.StringVar(&keyFile, "key-file", "", "file that holds the key as hexadecimal digits (- reads standard input)")
	fl.StringVar(&wal, "wal", "", "artifact id of the write-ahead log to use instead of the one found by name")
	fl.BoolVar(&noWAL, "no-wal", false, "decrypt the database alone: changes that are only in its log are then missing")
	_ = cmd.MarkFlagRequired("case")
	_ = cmd.MarkFlagRequired("key-file")
	return cmd
}

// logSearch says in a word how the search for the write-ahead log ended. For a file of an iOS backup its Manifest.db
// decides: a log it lists and the case lacks, or a backup that names nothing, is not "none".
func logSearch(res dbrecover.Resolved, bsib *backupSiblingsJSON) string {
	if res.WAL == "" && bsib != nil {
		switch {
		case !bsib.Named:
			return "undecided"
		case bsib.WALListedNotHeld:
			return "listed-not-held"
		}
	}
	return string(res.Siblings.WAL.Status)
}

func readKeyFile(stdin io.Reader, name string) (sqlcipher.Key, error) {
	b, err := readSecretFile(stdin, name, "--key-file", sqlcipher.MaxKeyFile)
	if err != nil {
		return sqlcipher.Key{}, err
	}
	return sqlcipher.ParseKey(b)
}

// readSecretFile reads a file that holds a secret, or standard input for "-", up to one byte more than limit. No error
// quotes what the file holds, or its name: that may be the secret, typed in the wrong place.
func readSecretFile(stdin io.Reader, name, flag string, limit int64) ([]byte, error) {
	bare := func(err error) error {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return usageErrorf("%s: %w", flag, err)
	}
	r := stdin
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return nil, bare(err)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, bare(err)
	}
	return b, nil
}

func printDecrypted(w io.Writer, sum examine.Summary, res dbrecover.Resolved, bsib *backupSiblingsJSON, asJSON bool) error {
	if asJSON {
		out := sqliteDecryptJSON{
			AnalysisID: sum.AnalysisID, Artifacts: []decryptedJSON{},
			Log: siblingJSON("write-ahead log", res.Siblings.WAL), Journal: siblingJSON("rollback journal", res.Siblings.Journal),
			BackupSiblings: bsib,
		}
		for _, a := range sum.Artifacts {
			d := a.Source.Derived
			out.Artifacts = append(out.Artifacts, decryptedJSON{
				ID: a.ID, Path: a.Path, SHA256: a.SHA256, Size: a.Size, Parent: d.ParentID,
				Incomplete: a.Incomplete, Error: a.Error, Decryption: *d.Decryption,
			})
		}
		return writeJSON(w, out)
	}
	fmt.Fprintf(w, "analysis %s\n", printable(sum.AnalysisID))
	for _, a := range sum.Artifacts {
		x := a.Source.Derived.Decryption
		fmt.Fprintf(w, "%s  %s  %d bytes  sha256 %s\n", printable(a.ID), printable(a.Path), a.Size, printable(a.SHA256))
		fmt.Fprintf(w, "  decrypted %s of %s (%s): %d pages, %d empty, %d failed their check\n",
			x.Role, printable(a.Source.Derived.ParentID), printable(x.Profile), x.Pages, x.ZeroPages, x.FailedPages)
		if a.Incomplete {
			fmt.Fprintf(w, "  INCOMPLETE: %s\n", printable(a.Error))
		}
	}
	printBackupSiblings(w, bsib)
	fmt.Fprintln(w, res.Siblings.WAL.Text("write-ahead log"))
	if j := res.Siblings.Journal; j.ArtifactID != "" {
		fmt.Fprintf(w, "%s: a rollback journal is not decrypted; the copy may show a transaction that was never finished\n", j.Text("rollback journal"))
	}
	return nil
}
