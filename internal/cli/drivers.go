package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/hostdriver"
	"github.com/rbenzing/minutiae/internal/safetext"
)

func newDriversCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := newGroupCmd("drivers", "Drivers of this computer for phones and serial adapters: who signed them, are they the maker's")
	cmd.AddCommand(newDriversListCmd(d, opts), newDriversCheckCmd(d, opts))
	return cmd
}

func newDriversListCmd(d Deps, opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the attached serial ports with the driver that serves each, and USB devices without a driver",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			devs, err := d.Drivers.Ports("")
			if err != nil {
				return err
			}
			bare, bareErr := d.Drivers.WithoutDriver() // its failure hides no port
			devs = append(devs, bare...)
			if opts.json {
				return errors.Join(writeJSON(d.Out, devs), bareErr)
			}
			if len(devs) == 0 && bareErr == nil {
				fmt.Fprintln(d.Out, "no serial ports, and no USB device without a driver")
			}
			for _, v := range devs {
				printDriver(d.Out, v)
			}
			return bareErr
		},
	}
}

func printDriver(w io.Writer, v hostdriver.Driver) {
	port := v.Port
	if port == "" {
		port = "(no port)"
	}
	fmt.Fprintf(w, "%s  %s\n", safetext.Line(port), safetext.Line(v.Name))
	fmt.Fprintf(w, "  device     %s\n", safetext.Line(v.HardwareID))
	if v.Provider != "" || v.Version != "" {
		fmt.Fprintf(w, "  driver     %s %s (%s, %s)\n", safetext.Line(v.Provider), safetext.Line(v.Version), safetext.Line(v.Date), safetext.Line(v.INF))
	}
	if v.File != nil {
		fmt.Fprintf(w, "  file       %s\n  SHA-256    %s\n  signature  %s\n", safetext.Line(v.File.Path), v.File.SHA256, signatureText(v.File.Signature))
	}
	for _, p := range v.Problems {
		fmt.Fprintf(w, "  problem    %s\n", safetext.Line(p))
	}
	if s, ok := hostdriver.SourceOf(v.HardwareID); ok {
		fmt.Fprintf(w, "  maker      %s\n", strings.TrimSpace(s.Maker+" "+s.URL)+" ("+s.Note+")")
	}
}

func signatureText(s hostdriver.Signature) string {
	t := string(s.Status)
	if s.Signer != "" {
		t += ", signed by " + safetext.Line(s.Signer)
	}
	if s.Uncovered {
		t += "; the file carries data that the signature does not cover"
	}
	if s.Detail != "" {
		t += " (" + safetext.Line(s.Detail) + ")"
	}
	return t
}

// driverVerdict is the answer of `drivers check`.
type driverVerdict struct {
	File      hostdriver.File       `json:"file"`
	List      string                `json:"list"`
	Published *hostdriver.Published `json:"published"`
	Given     string                `json:"given_sha256,omitempty"`
	OK        bool                  `json:"ok"`
	Result    string                `json:"result"`
}

func newDriversCheckCmd(d Deps, opts *rootOptions) *cobra.Command {
	var given string
	cmd := &cobra.Command{
		Use:   "check FILE",
		Short: "Check a downloaded driver file: is it one its maker published, and who signed it (nothing is installed)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if b, err := hex.DecodeString(given); cmd.Flags().Changed("sha256") && (err != nil || len(b) != 32) {
				return usageErrorf("--sha256 must be 64 hexadecimal digits")
			}
			f, err := d.Drivers.File(args[0])
			if err != nil {
				return err
			}
			v := judgeDriver(f, given)
			if opts.json {
				err = writeJSON(d.Out, v)
			} else {
				err = printVerdict(d.Out, v)
			}
			if err != nil {
				return err
			}
			if !v.OK {
				return errors.New(v.Result)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&given, "sha256", "", "the SHA-256 the maker published for this file")
	return cmd
}

// judgeDriver never lets one good sign hide a bad one.
func judgeDriver(f hostdriver.File, given string) driverVerdict {
	v := driverVerdict{File: f, List: hostdriver.ListVersion, Given: strings.ToLower(given)}
	if p, ok := hostdriver.FindPublished(f.SHA256); ok {
		v.Published = &p
	}
	switch sig := f.Signature; {
	case given != "" && !strings.EqualFold(given, f.SHA256):
		v.Result = "do not use this file: its hash is not the one you gave"
	case sig.Status == hostdriver.Invalid || sig.Status == hostdriver.Untrusted:
		v.Result = "do not use this file: its signature is " + signatureText(sig)
	case v.Published != nil:
		v.OK, v.Result = true, v.Published.Maker+" published this file"
	case given != "":
		v.OK, v.Result = true, "this file has the hash you gave"
	case sig.Uncovered:
		v.Result = "the file carries data that the signature does not cover: use it only if its hash is the one the maker published (--sha256)"
	case sig.Status == hostdriver.Valid && sig.Signer != "":
		v.OK, v.Result = true, "signed by "+safetext.Line(sig.Signer)+", and what the signature covers is unchanged: use it only if that is the maker you expect"
	case sig.Status == hostdriver.Valid:
		v.Result = "the signature is valid, but the name of the signer could not be read"
	default:
		v.Result = "nothing shows who made this file"
	}
	return v
}

func printVerdict(w io.Writer, v driverVerdict) error {
	published := "not on the list " + v.List + ", which holds a few files only: this says nothing against it"
	if p := v.Published; p != nil {
		published = fmt.Sprintf("%s %s, %s, %s (%s)", p.Maker, p.Version, p.Name, p.Date, p.URL)
	}
	_, err := fmt.Fprintf(w, "file       %s (%d bytes)\nSHA-256    %s\npublished  %s\nsignature  %s\nresult     %s\n",
		safetext.Line(v.File.Path), v.File.Size, v.File.SHA256, published, signatureText(v.File.Signature), v.Result)
	return err
}

// driverLookupTime is how long a capture waits for the answer of Windows.
const driverLookupTime = 10 * time.Second

// hostDriver finds the driver that serves a port. It holds a capture up for no longer than limit: the caller records
// what is not known.
func hostDriver(ctx context.Context, c hostdriver.Checker, port string, limit time.Duration) (*hostdriver.Driver, error) {
	if c == nil {
		return nil, errNoDriverLookup
	}
	type answer struct {
		devs []hostdriver.Driver
		err  error
	}
	got := make(chan answer, 1) // Windows cannot be told to stop: a late answer is dropped
	go func() {
		devs, err := c.Ports(port)
		got <- answer{devs, err}
	}()
	late := time.NewTimer(limit)
	defer late.Stop()
	var devs []hostdriver.Driver
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-late.C:
		return nil, errors.New("no answer from the operating system in time")
	case a := <-got:
		if a.err != nil {
			return nil, a.err
		}
		devs = a.devs
	}
	var found *hostdriver.Driver
	for i, v := range devs {
		if v.Port == "" || (v.Port != port && (runtime.GOOS != "windows" || !strings.EqualFold(v.Port, port))) {
			continue
		}
		if found != nil {
			return nil, errors.New("more than one device has this port name")
		}
		found = &devs[i]
	}
	if found == nil {
		return nil, errors.New("no driver found for this port")
	}
	return found, nil
}

var errNoDriverLookup = errors.New("not looked up")

// recordHostDriver puts the driver of the port into details, and tells the examiner when it is not known to be good.
func recordHostDriver(ctx context.Context, d Deps, port string, details map[string]any) {
	v, err := hostDriver(ctx, d.Drivers, port, driverLookupTime)
	problem := ""
	switch {
	case errors.Is(err, hostdriver.ErrUnsupported), errors.Is(err, errNoDriverLookup):
		details["host_driver_error"] = err.Error()
	case err != nil:
		details["host_driver_error"] = err.Error()
		problem = "not known: " + err.Error()
	case v.File == nil:
		details["host_driver"] = v
		problem = "file not known: " + strings.Join(v.Problems, "; ")
	default:
		details["host_driver"] = v
		if v.File.Signature.Status != hostdriver.Valid || v.File.Signature.Uncovered {
			problem = "signature " + signatureText(v.File.Signature) + ": " + v.File.Path
		}
	}
	if problem != "" {
		fmt.Fprintf(d.Err, "warning: host driver of %s: %s\n", safetext.Line(port), safetext.Line(problem))
	}
}
