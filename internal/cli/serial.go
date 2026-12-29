package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rbenzing/minutiae/internal/device"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/protocol"
	"github.com/rbenzing/minutiae/internal/transport/serial"
)

func newSerialCmd(d Deps, opts *rootOptions) *cobra.Command {
	cmd := newGroupCmd("serial", "USB serial ports and console capture")
	cmd.AddCommand(newSerialListCmd(d, opts), newSerialConsoleCmd(d), newSerialIdentifyCmd(d, opts))
	return cmd
}

func newSerialListCmd(d Deps, opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List serial ports",
		Args:  exactArgs(0),
		RunE: func(_ *cobra.Command, _ []string) error {
			ports, err := d.Serial.List()
			if err != nil {
				return err
			}
			if opts.json {
				return writeJSON(d.Out, ports)
			}
			if len(ports) == 0 {
				fmt.Fprintln(d.Out, "no serial ports found")
			}
			for _, p := range ports {
				id := ""
				if p.IsUSB {
					id = p.VID + ":" + p.PID
				}
				fmt.Fprintf(d.Out, "%-16s %-10s %s\n", p.Name, id, p.Product)
			}
			return nil
		},
	}
}

func newSerialConsoleCmd(d Deps) *cobra.Command {
	s := serialSession{d: d, cfg: serial.DefaultConfig(), protocol: protocol.Raw{}.Name()}
	var casePath string
	cmd := &cobra.Command{
		Use:   "console",
		Short: "Open a raw console on a serial port (receive-only unless --allow-device-write)",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := s.cfg.Validate(); err != nil {
				return usageErrorf("%v", err)
			}
			if s.allowWrite && casePath == "" {
				return usageErrorf("--allow-device-write requires --case so that every write is audited")
			}
			if (s.cfg.DTR || s.cfg.RTS) && !s.allowWrite {
				return usageErrorf("--dtr and --rts drive the device's modem control lines and require --allow-device-write")
			}
			if casePath == "" {
				return s.runUnrecorded(cmd.Context())
			}
			return s.runRecorded(cmd.Context(), casePath, "serial.session", func(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, _ *evidence.Case, _ string) error {
				err := protocol.Raw{}.Run(ctx, p, s.io(rec))
				return errors.Join(err, rec.Finish(err))
			})
		},
	}
	s.flags(cmd, &casePath)
	cmd.Flags().BoolVar(&s.allowWrite, "allow-device-write", false, "send stdin to the device (every chunk is audited)")
	return cmd
}

// serialSession is one use of a serial port: `serial console` or `serial identify`.
type serialSession struct {
	d          Deps
	port       string
	cfg        serial.Config
	allowWrite bool
	protocol   string
}

// flags adds the port, its line settings and the case.
func (s *serialSession) flags(cmd *cobra.Command, casePath *string) {
	f := cmd.Flags()
	f.StringVar(&s.port, "port", "", "serial port (e.g. COM3, /dev/ttyUSB0)")
	f.IntVar(&s.cfg.Baud, "baud", s.cfg.Baud, "baud rate")
	f.IntVar(&s.cfg.DataBits, "data-bits", s.cfg.DataBits, "data bits (5-8)")
	f.StringVar(&s.cfg.Parity, "parity", s.cfg.Parity, "none, odd, even, mark or space")
	f.StringVar(&s.cfg.StopBits, "stop-bits", s.cfg.StopBits, "1, 1.5 or 2")
	f.StringVar(casePath, "case", "", "case directory to record the session into")
	f.BoolVar(&s.cfg.DTR, "dtr", false, "assert DTR after open (audited device modification; needs --allow-device-write)")
	f.BoolVar(&s.cfg.RTS, "rts", false, "assert RTS after open (audited device modification; needs --allow-device-write)")
	_ = cmd.MarkFlagRequired("port")
}

// open opens the port and announces the session only once it is open.
func (s serialSession) open() (serial.Port, error) {
	p, err := s.d.Serial.Open(s.port, s.cfg)
	if err != nil {
		return nil, err
	}
	mode := "receive-only"
	if s.allowWrite {
		mode = "WRITE ENABLED (audited)"
	}
	fmt.Fprintf(s.d.Err, "connected to %s at %d baud, %s; Ctrl-C to exit\n", s.port, s.cfg.Baud, mode)
	return p, nil
}

func (s serialSession) io(rec protocol.Recorder) protocol.IO {
	return protocol.IO{In: s.d.In, Out: s.d.Out, Rec: rec, AllowWrite: s.allowWrite}
}

// runUnrecorded is the console without --case: receive-only, modem lines off.
func (s serialSession) runUnrecorded(ctx context.Context) error {
	p, err := s.open()
	if err != nil {
		return err
	}
	defer func() { _ = p.Close() }()
	return protocol.Raw{}.Run(ctx, p, s.io(protocol.NopRecorder{}))
}

// runRecorded opens the case before the port, so a bad case never touches
// the device, and runs the whole port lifetime inside the acquisition: an
// open failure is recorded as acquire.error and the port is closed before
// acquire.end. talk uses the open port and finishes the recorder.
func (s serialSession) runRecorded(ctx context.Context, casePath, acqType string,
	talk func(ctx context.Context, p serial.Port, rec *protocol.CaseRecorder, c *evidence.Case, acq string) error,
) error {
	c, err := openCase(casePath)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	return device.RunAcquisition(c, s.port, acqType, s.details(ctx), func(acq string) (err error) {
		p, err := s.openAudited(c, acq)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, p.Close()) }()
		rec, err := protocol.NewCaseRecorder(c, s.port, acq)
		if err != nil {
			return err
		}
		return talk(ctx, p, rec, c, acq)
	})
}

// openAudited opens the port. Asserting DTR or RTS can reset a board or
// change a phone's boot mode, so it is audited as a device modification
// before the open and its outcome after.
func (s serialSession) openAudited(c *evidence.Case, acq string) (serial.Port, error) {
	if !s.cfg.DTR && !s.cfg.RTS {
		return s.open()
	}
	d := map[string]any{"operation": "serial.line_state", "acquisition_id": acq, "dtr": s.cfg.DTR, "rts": s.cfg.RTS}
	if _, err := c.Audit.Append("device.modify", s.port, d); err != nil {
		return nil, err
	}
	p, err := s.open()
	if err != nil {
		d["error"] = err.Error()
		_, aerr := c.Audit.Append("device.modify.error", s.port, d)
		return nil, errors.Join(err, aerr)
	}
	if _, err := c.Audit.Append("device.modify.done", s.port, d); err != nil {
		return nil, errors.Join(err, p.Close())
	}
	return p, nil
}

// details are the acquire.start details: line settings, how the host drives
// the port, and the USB identity of the adapter (empty when not found).
func (s serialSession) details(ctx context.Context) map[string]any {
	d := map[string]any{
		"port": s.port, "baud": s.cfg.Baud, "data_bits": s.cfg.DataBits, "parity": s.cfg.Parity,
		"stop_bits": s.cfg.StopBits, "allow_write": s.allowWrite, "protocol": s.protocol,
		"dtr": s.cfg.DTR, "rts": s.cfg.RTS, "read_timeout_ms": s.cfg.ReadTimeout.Milliseconds(), "host_os": runtime.GOOS,
		"vid": "", "pid": "", "usb_serial": "", "product": "",
	}
	if kernelEchoes {
		d["kernel_echo"] = "possible"
	}
	p, err := s.usb()
	if err != nil {
		d["port_lookup_error"] = err.Error()
	}
	d["vid"], d["pid"], d["usb_serial"], d["product"] = p.VID, p.PID, p.SerialNumber, p.Product
	recordHostDriver(ctx, s.d, s.port, d)
	return d
}

// kernelEchoes: except on Windows, a port is a terminal, and until it is set to raw just after the open, the kernel sends
// back to the device what it says. No program can close that gap, so acquire.start, written before the open, tells of it.
const kernelEchoes = runtime.GOOS != "windows"

// usb is what the system knows of the port, also if it was given by its long name (Windows) or by a link; nothing if it
// does not list it.
func (s serialSession) usb() (serial.PortInfo, error) {
	name := s.port
	if runtime.GOOS == "windows" {
		name = strings.TrimPrefix(strings.TrimPrefix(name, `\\.\`), `\\?\`)
	} else if to, err := filepath.EvalSymlinks(name); err == nil {
		name = to
	}
	ports, err := s.d.Serial.List()
	for _, p := range ports {
		if p.Name == name || (runtime.GOOS == "windows" && strings.EqualFold(p.Name, name)) {
			return p, err
		}
	}
	return serial.PortInfo{}, err
}
