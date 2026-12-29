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
	s := serialSession{d: d, cfg: serial.DefaultConfig(), protocol: protocol.AT{}.Name()}
	var casePath string
	cmd := &cobra.Command{
		Use:   "identify",
		Short: "Ask the phone on a serial port for its maker, model, revision and IMEI (five fixed AT commands)",
		Long: `Asks the phone on a serial port who it is: AT, AT+CGMI, AT+CGMM, AT+CGMR and AT+CGSN, in this order and nothing else.
Asking means sending, so it needs --allow-device-write, and --case, where each command is audited before it is sent and
the whole exchange is kept. If the port does not answer AT with OK, nothing more is sent to it.

Made from the standard (3GPP TS 27.007); not yet tried on a real phone.`,
		Args: exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := s.cfg.Validate(); err != nil {
				return usageErrorf("%v", err)
			}
			if !s.allowWrite || casePath == "" {
				return usageErrorf("serial identify sends AT commands to the device: it needs --allow-device-write, and --case so that each is audited")
			}
			return s.runRecorded(cmd.Context(), casePath, "serial.identify", func(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string) error {
				return s.identify(ctx, p, rec, c, acq, opts.json)
			})
		},
	}
	s.flags(cmd, &casePath)
	cmd.Flags().BoolVar(&s.allowWrite, "allow-device-write", false, "send the five AT commands to the device (each is audited)")
	return cmd
}

// identify keeps and shows what the phone said, also when it stopped half way.
func (s serialSession) identify(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string, asJSON bool) error {
	id, err := protocol.DefaultAT().Identify(ctx, p, rec)
	cause := err
	if n := len(id.Answers); n > 0 && id.Answers[n-1].Result != protocol.ATTooLong && !errors.Is(err, protocol.ErrPortTalks) &&
		(errors.Is(err, protocol.ErrNoModem) || errors.Is(err, protocol.ErrATUnfinished)) {
		cause = nil // the phone fell silent, not we: the record is whole
	}
	ferr := rec.Finish(cause)
	_, aerr := c.Audit.Append("acquire.stats", s.port, map[string]any{"acquisition_id": acq, "identity": id})
	if errors.Is(err, protocol.ErrNoModem) && !s.cfg.DTR {
		err = fmt.Errorf("%w (some phones answer only with --dtr, which can reset other devices)", err)
	}
	var werr error
	if asJSON {
		werr = writeJSON(s.d.Out, id)
	} else {
		werr = printIdentity(s.d.Out, id)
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
