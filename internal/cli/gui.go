package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/browserpdf"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/gui"
)

// openWindow is a variable so that a test needs no browser.
var openWindow = browserpdf.Browser.Window

func newGUICmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gui",
		Short: "Look through a case in a window",
		Long: "Opens a window with the records, the timeline and the artifacts of a case, to read only: nothing in it changes\n" +
			"the case. The window is one of the Chrome, Edge or Chromium browser installed on this computer; its pages come from\n" +
			"this program, are open to that window alone and need no network. The command ends when the window is closed. Until\n" +
			"then the case is held, so no other command can use it.",
		Args: exactArgs(0),
	}
	path := caseFlag(cmd)
	browser := cmd.Flags().String("browser", "", "browser program (default: the installed Chrome, Edge or Chromium)")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if opts.json {
			return usageErrorf("gui has no --json output")
		}
		if cmd.Flags().Changed("browser") && *browser == "" {
			return usageErrorf("--browser needs the path of a program")
		}
		b, err := browserFor("gui", *browser)
		if err != nil {
			return err
		}
		c, err := openCase(*path)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		s, err := gui.New(c, d.Err)
		if err != nil {
			return err
		}
		fmt.Fprintf(d.Out, "case %s is open in a window; it is held until the window is closed (or Ctrl-C here)\n", printable(c.Meta.ID))
		err = s.Run(cmd.Context(), func(ctx context.Context, address string) error { return openWindow(b, ctx, address) })
		if cmd.Context().Err() != nil && errors.Is(err, context.Canceled) && !errors.Is(err, evidence.ErrIntegrity) {
			return nil // Ctrl-C is a way to end it
		}
		return err
	}
	return cmd
}
