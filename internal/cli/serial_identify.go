package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/protocol"
	"github.com/rbenzing/minutiae/internal/safetext"
	"github.com/rbenzing/minutiae/internal/transport/serial"
)

func newSerialIdentifyCmd(d Deps, opts *rootOptions) *cobra.Command {
	s := serialSession{d: d, cfg: serial.DefaultConfig()}
	var casePath string
	cmd := &cobra.Command{
		Use:   "identify",
		Short: "Ask the phone on a serial port who it is (AT commands, or Sahara for Qualcomm emergency mode)",
		Long: `Asks the phone on a serial port who it is. Asking means sending, so it needs --allow-device-write, and --case, where
each question is audited before it is sent and the whole exchange is kept.

--protocol at (a phone that runs): AT, AT+CGMI, AT+CGMM, AT+CGMR and AT+CGSN for maker, model, revision and IMEI, in this
order and nothing else. If the port does not answer AT with OK, nothing more is sent to it.

--protocol sahara (a Qualcomm phone in emergency mode, USB 05C6:9008): the serial number, the hardware ID and the key
hash of the chip. No program is loaded and no memory is read. Nothing is sent before the phone has said Hello, which it
does once: if another program has read it, start the mode again.

Both are made from documentation; not yet tried on a real phone.`,
		Args: exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := s.cfg.Validate(); err != nil {
				return usageErrorf("%v", err)
			}
			if !s.allowWrite || casePath == "" {
				return usageErrorf("serial identify sends questions to the device: it needs --allow-device-write, and --case so that each is audited")
			}
			identify := s.identify
			switch s.protocol {
			case protocol.AT{}.Name():
				if err := s.mayAskAT(); err != nil {
					return err
				}
			case protocol.Sahara{}.Name():
				if kernelEchoes {
					fmt.Fprintln(s.d.Err, "warning: this system may send the phone its own greeting back while the port is opened, which spoils it; if there is no answer, start the mode again and retry, or use Windows")
				}
				identify = s.identifySahara
			default:
				return usageErrorf("--protocol must be at or sahara, got %q", s.protocol)
			}
			return s.runRecorded(cmd.Context(), casePath, "serial.identify", func(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string) error {
				return identify(ctx, p, rec, c, acq, opts.json)
			})
		},
	}
	s.flags(cmd, &casePath)
	cmd.Flags().BoolVar(&s.allowWrite, "allow-device-write", false, "send the fixed questions to the device (each is audited)")
	cmd.Flags().StringVar(&s.protocol, "protocol", protocol.AT{}.Name(), "at, or sahara (Qualcomm emergency mode)")
	return cmd
}

// mayAskAT refuses a Qualcomm phone in emergency or crash mode by its USB ID, before the port is opened. A port that the
// system does not list is asked with a warning; protocol.AT then still stops at a Hello.
func (s serialSession) mayAskAT() error {
	p, err := s.usb()
	switch id := strings.ToUpper(p.VID + ":" + p.PID); {
	case id == "05C6:9008":
		return usageErrorf("%s is a Qualcomm phone in emergency mode, which AT commands would disturb: use --protocol sahara", s.port)
	case id == "05C6:900E":
		return usageErrorf("%s is a Qualcomm phone that has crashed and offers its memory, which any question would disturb", s.port)
	case p.Name == "":
		fmt.Fprintln(s.d.Err, safetext.Line(fmt.Sprintf("warning: what is on %s is not known, because the system does not list it (%v)", s.port, err)))
	}
	return nil
}

// identify keeps and shows what the phone said, also when it stopped half way.
func (s serialSession) identify(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string, asJSON bool) error {
	id, err := protocol.DefaultAT().Identify(ctx, p, rec)
	cause := err
	if n := len(id.Answers); n > 0 && id.Answers[n-1].Result != protocol.ATTooLong && !errors.Is(err, protocol.ErrPortTalks) &&
		(errors.Is(err, protocol.ErrNoModem) || errors.Is(err, protocol.ErrATUnfinished)) {
		cause = nil // the phone fell silent, not we: the record is whole
	}
	if errors.Is(err, protocol.ErrNoModem) && !s.cfg.DTR {
		err = fmt.Errorf("%w (some phones answer only with --dtr, which can reset other devices)", err)
	}
	return s.keep(rec, c, acq, asJSON, id, func(w io.Writer) error { return printIdentity(w, id) }, err, cause)
}

// identifySahara does the same for a Qualcomm phone in emergency mode.
func (s serialSession) identifySahara(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string, asJSON bool) error {
	id, err := protocol.DefaultSahara().Identify(ctx, p, rec)
	cause := err
	if errors.Is(err, protocol.ErrSilent) {
		cause = nil // the phone had nothing more to say: the record is whole
	}
	return s.keep(rec, c, acq, asJSON, id, func(w io.Writer) error { return printSahara(w, id) }, err, cause)
}

// keep closes the record, incomplete if cause is set, and audits and shows the identity.
func (s serialSession) keep(rec *protocol.CaseRecorder, c *evidence.Case, acq string, asJSON bool, id any, show func(io.Writer) error, err, cause error) error {
	ferr := rec.Finish(cause)
	_, aerr := c.Audit.Append("acquire.stats", s.port, map[string]any{"acquisition_id": acq, "identity": id})
	var werr error
	if asJSON {
		werr = writeJSON(s.d.Out, id)
	} else {
		werr = show(s.d.Out)
	}
	return errors.Join(err, ferr, aerr, werr)
}

var identityNames = map[string]string{"AT+CGMI": "maker", "AT+CGMM": "model", "AT+CGMR": "revision", "AT+CGSN": "serial number"}

func printIdentity(w io.Writer, id protocol.ATIdentity) error {
	var b strings.Builder
	for _, a := range id.Answers {
		name, ok := identityNames[a.Question]
		if !ok {
			continue
		}
		lines := a.Lines
		if a.Result != protocol.ATOK {
			lines = append(append([]string{}, lines...), strings.TrimSpace("("+a.Result+" "+a.Detail)+")")
		} else if len(lines) == 0 {
			lines = []string{"(empty answer)"}
		}
		for _, l := range lines {
			fmt.Fprintf(&b, "%-14s %s\n", name, safetext.Line(l))
			name = ""
		}
	}
	switch {
	case id.IMEI != "":
		fmt.Fprintf(&b, "%-14s %s (check digit right)\n", "IMEI", id.IMEI)
	case id.IMEINote != "":
		fmt.Fprintf(&b, "%-14s not known: %s\n", "IMEI", id.IMEINote)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// printSahara shows the values, and for a question without one what came instead.
func printSahara(w io.Writer, id protocol.SaharaIdentity) error {
	var b strings.Builder
	row := func(name, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-14s %s\n", name, v)
		}
	}
	if id.Version != 0 {
		row("protocol", fmt.Sprintf("Sahara version %d", id.Version))
	}
	row("chip serial", id.Serial)
	row("hardware ID", id.HardwareID)
	row("chip ID", id.Chip)
	row("maker ID", id.Maker)
	row("model ID", id.Model)
	row("key hash", id.KeyHash)
	for _, a := range id.Answers {
		if a.Result != protocol.SaharaOK {
			row(a.Name, strings.TrimSpace("("+a.Result+" "+a.Detail)+")")
		}
	}
	for _, n := range id.Notes {
		row("note", n)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
