package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/ask"
	"github.com/rbenzing/minutiae/internal/browserpdf"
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
			"then the case is held, so no other command can use it.\n\n" +
			"With --model and --server the page Ask answers questions with a language model on this computer, as minutiae ask\n" +
			"does. Only then is something added to the case: the questions and answers, in its folder ai and its audit log.",
		Args: exactArgs(0),
	}
	path := caseFlag(cmd)
	browser := cmd.Flags().String("browser", "", "browser program (default: the installed Chrome, Edge or Chromium)")
	o := modelFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, _ []string) (err error) {
		if opts.json {
			return usageErrorf("gui has no --json output")
		}
		if cmd.Flags().Changed("browser") && *browser == "" {
			return usageErrorf("--browser needs the path of a program")
		}
		withModel := slices.ContainsFunc([]string{"model", "model-sha256", "server", "device"}, cmd.Flags().Changed)
		if withModel {
			if o.Model == "" || o.Server == "" {
				return usageErrorf("to ask questions, gui needs both --model and --server")
			}
			if err := checkHash(cmd.Context(), o); err != nil {
				return err
			}
		}
		b, err := browserFor("gui", *browser)
		if err != nil {
			return err
		}
		c, err := openCase(*path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, c.Close()) }()
		s, err := gui.New(c, d.Err)
		if err != nil {
			return err
		}
		if withModel {
			s.AskWith(func(ctx context.Context) (gui.Asker, func() error, error) {
				session, stop, err := startModel(ctx, io.Discard, c, *o)
				if err != nil {
					return nil, nil, err
				}
				return func(ctx context.Context, question string) (ask.Exchange, error) {
					x, _, err := session.Ask(ctx, question, writeJSON)
					return x, err
				}, stop, nil
			})
		}
		fmt.Fprintf(d.Out, "case %s is open in a window; it is held until the window is closed (or Ctrl-C here)\n", printable(c.Meta.ID))
		err = s.Run(cmd.Context(), func(ctx context.Context, address string) error { return openWindow(b, ctx, address) })
		if cmd.Context().Err() != nil { // Ctrl-C is a way to end it
			return besidesCancel(err)
		}
		return err
	}
	return cmd
}

// besidesCancel is err without the errors that only say that it was cancelled: what else went wrong stays.
func besidesCancel(err error) error {
	if !errors.Is(err, context.Canceled) {
		return err
	}
	var many interface{ Unwrap() []error }
	if !errors.As(err, &many) {
		return nil
	}
	var rest []error
	for _, e := range many.Unwrap() {
		rest = append(rest, besidesCancel(e))
	}
	return errors.Join(rest...)
}
