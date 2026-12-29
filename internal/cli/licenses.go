package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/thirdparty"
)

const (
	license   = "AGPL-3.0-or-later"
	sourceURL = "https://github.com/rbenzing/Minutiae"
)

func newLicensesCmd(d Deps, opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "licenses",
		Short: "Print the license of Minutiae and those of the software and data in it",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			if opts.json {
				return writeJSON(d.Out, map[string]string{"license": license, "source": sourceURL, "notices": thirdparty.Notices()})
			}
			_, err := fmt.Fprintf(d.Out, `Minutiae is free software under the GNU Affero General Public License, version 3 or, at your option, any later
version (%s). It comes without any warranty. The source and the license text: %s

%s`, license, sourceURL, thirdparty.Notices())
			return err
		},
	}
}
