package cli

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/transport/serial"
)

// phonePort is a phone that answers AT commands on a serial port.
type phonePort struct {
	answers map[string]string
	pending string
	asked   []string
	onWrite func()
}

func (p *phonePort) Read(b []byte) (int, error) {
	n := copy(b, p.pending)
	p.pending = p.pending[n:]
	if n == 0 {
		time.Sleep(time.Millisecond)
	}
	return n, nil
}

func (p *phonePort) Write(b []byte) (int, error) {
	if p.onWrite != nil {
		p.onWrite()
	}
	p.asked = append(p.asked, string(b))
	p.pending += p.answers[string(b)]
	return len(b), nil
}
func (p *phonePort) SetDTR(bool) error { return nil }
func (p *phonePort) SetRTS(bool) error { return nil }
func (p *phonePort) Close() error      { return nil }

type phoneProvider struct {
	port *phonePort
	pid  string
	cfg  serial.Config
	err  error
}

func (f *phoneProvider) List() ([]serial.PortInfo, error) {
	if f.pid != "" {
		return []serial.PortInfo{{Name: "COM7", IsUSB: true, VID: "05c6", PID: f.pid}}, nil
	}
	return []serial.PortInfo{{Name: "COM7", IsUSB: true, VID: "04E8", PID: "6860"}}, nil
}

func (f *phoneProvider) Open(_ string, cfg serial.Config) (serial.Port, error) {
	f.cfg = cfg
	if f.err != nil {
		return nil, f.err
	}
	return f.port, nil
}

func newPhone() *phoneProvider {
	return &phoneProvider{port: &phonePort{answers: map[string]string{
		"AT\r": "\r\nOK\r\n", "AT+CGMI\r": "\r\nExample\x1b[2J\r\n\r\nOK\r\n", "AT+CGMM\r": "\r\nModel 1\r\nSecond line\r\n\r\nOK\r\n",
		"AT+CGMR\r": "\r\nERROR\r\n", "AT+CGSN\r": "\r\n490154203237518\r\n\r\nOK\r\n",
	}}}
}

func TestSerialIdentify(t *testing.T) {
	c, p := newCLICase(t), newPhone()
	audited := 0
	p.port.onWrite = func() {
		n := 0
		for _, e := range auditOf(t, c) {
			if e.Action == "device.modify" {
				n++
			}
		}
		if n == len(p.port.asked)+1 {
			audited++
		}
	}
	code, out := run(t, Deps{Serial: p}, "serial", "identify", "--port", "COM7", "--case", c, "--allow-device-write")
	for _, want := range []string{"Example", "Model 1", "Second line", "refused", "490154203237518"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if code != 0 || strings.Contains(out, "\x1b") || p.cfg.DTR || p.cfg.RTS {
		t.Errorf("code %d, control characters or modem lines: %+v\n%q", code, p.cfg, out)
	}
	if len(p.port.asked) != 5 || audited != 5 {
		t.Errorf("%d questions, %d audited before they were sent", len(p.port.asked), audited)
	}
	es := auditOf(t, c)
	start, _ := findAction(es, "acquire.start")
	if start.Details["type"] != "serial.identify" || start.Details["protocol"] != "at" {
		t.Errorf("acquire.start = %v", start.Details)
	}
	stats, ok := findAction(es, "acquire.stats")
	if id, _ := stats.Details["identity"].(map[string]any); !ok || id["imei"] != "490154203237518" {
		t.Errorf("acquire.stats = %v", stats.Details)
	}
	if _, ok := findAction(es, "acquire.end"); !ok {
		t.Error("no acquire.end")
	}
	if code, out := run(t, Deps{}, "case", "verify", "--case", c); code != 0 {
		t.Errorf("verify: %d %s", code, out)
	}
}

func TestSerialIdentifyJSON(t *testing.T) {
	code, out := run(t, Deps{Serial: newPhone(), Err: io.Discard}, "serial", "identify", "--port", "COM7", "--case", newCLICase(t), "--allow-device-write", "--json")
	if code != 0 || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"imei": "490154203237518"`) {
		t.Errorf("%d %s", code, out)
	}
}

func TestSerialIdentifyNeedsCaseAndPermission(t *testing.T) {
	c := newCLICase(t)
	for _, args := range [][]string{{"--case", c}, {"--allow-device-write"}, {"--case", c, "--dtr"}, {"--case", c, "--allow-device-write", "--baud", "0"}} {
		p := newPhone()
		code, _ := run(t, Deps{Serial: p}, append([]string{"serial", "identify", "--port", "COM7"}, args...)...)
		if code != ExitUsage || len(p.port.asked) != 0 || p.cfg.Baud != 0 {
			t.Errorf("%v: code %d, sent %q", args, code, p.port.asked)
		}
	}
	p := newPhone()
	if code, _ := run(t, Deps{Serial: p}, "serial", "identify", "--port", "COM7", "--allow-device-write", "--case", filepath.Join(t.TempDir(), "nope")); code == 0 || p.cfg.Baud != 0 {
		t.Errorf("a bad case touched the port: %d", code)
	}
}

func TestSerialIdentifyFailures(t *testing.T) {
	noModem := newPhone()
	noModem.port.answers = map[string]string{"AT\r": "\r\nERROR\r\n"}
	unfinished := newPhone()
	delete(unfinished.port.answers, "AT+CGMM\r")
	tooLong, tooLongAtOnce, talker := newPhone(), newPhone(), newPhone()
	tooLong.port.answers["AT+CGMM\r"] = strings.Repeat("x", 5000)
	tooLongAtOnce.port.answers["AT\r"] = strings.Repeat("x", 5000)
	talker.port.pending = strings.Repeat("log ", 20000)
	closed := newPhone()
	closed.err = errors.New("access denied")
	for _, tc := range []struct {
		name  string
		p     *phoneProvider
		code  int
		out   string
		stats bool
		cut   bool // the recording is flagged incomplete
	}{
		{"no modem", noModem, ExitDevice, "--dtr", true, false},
		{"unfinished", unfinished, ExitError, "Example", true, false},
		{"too long", tooLong, ExitError, "too-long", true, true},
		{"too long at once", tooLongAtOnce, ExitDevice, "--dtr", true, true},
		{"talks without end", talker, ExitDevice, "without a pause", true, true},
		{"not opened", closed, ExitError, "access denied", false, false},
	} {
		c := newCLICase(t)
		code, out := run(t, Deps{Serial: tc.p}, "serial", "identify", "--port", "COM7", "--case", c, "--allow-device-write")
		if code != tc.code || !strings.Contains(out, tc.out) {
			t.Errorf("%s: %d %s", tc.name, code, out)
		}
		m, err := os.ReadFile(filepath.Join(c, "manifest.jsonl"))
		if (err != nil && tc.stats) || strings.Contains(string(m), `"incomplete":true`) != tc.cut {
			t.Errorf("%s: incomplete should be %v: %s %v", tc.name, tc.cut, m, err)
		}
		es := auditOf(t, c)
		if _, ok := findAction(es, "acquire.error"); !ok {
			t.Errorf("%s: the failure is not audited", tc.name)
		}
		if s, ok := findAction(es, "acquire.stats"); ok != tc.stats {
			t.Errorf("%s: acquire.stats = %v", tc.name, fmt.Sprint(s.Details))
		}
		if code, out := run(t, Deps{}, "case", "verify", "--case", c); code != 0 {
			t.Errorf("%s: verify: %d %s", tc.name, code, out)
		}
	}
}

// le is a packet of a Qualcomm phone in emergency mode: its words, little-endian.
func le(w ...uint32) string {
	var b []byte
	for _, v := range w {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return string(b)
}

func newChip() *phoneProvider {
	hello := le(1, 48, 2, 1, 1024, 0, 0, 0, 0, 0, 0, 0)
	return &phoneProvider{pid: "9008", port: &phonePort{pending: hello, answers: map[string]string{
		le(2, 48, 2, 1, 0, 3, 0, 0, 0, 0, 0, 0): le(0xB, 8),
		le(0xD, 12, 1):                          le(0xE, 16, 1, 4),
		le(0xF, 12, 1):                          le(0x12345678),
		le(0xD, 12, 2):                          le(0xE, 16, 2, 8),
		le(0xF, 12, 2):                          le(0x00200031, 0x000460E1),
		le(0xD, 12, 3):                          le(4, 16, 0, 0x1f),
		le(0xC, 12, 0):                          hello,
	}}}
}

func TestSerialIdentifySahara(t *testing.T) {
	c, p := newCLICase(t), newChip()
	code, out := run(t, Deps{Serial: p}, "serial", "identify", "--protocol", "sahara", "--port", "COM7", "--case", c, "--allow-device-write")
	for _, want := range []string{"0x12345678", "0x000460e100200031", "0x000460e1", "0x0020", "0x0031", "(refused status 0x1f)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	es := auditOf(t, c)
	writes := 0
	for _, e := range es {
		if e.Action == "device.modify" {
			writes++
		}
	}
	if code != 0 || len(p.port.asked) != 7 || writes != 7 || strings.Contains(out, "note") {
		t.Errorf("code %d, %d packets, %d audited\n%s", code, len(p.port.asked), writes, out)
	}
	if start, _ := findAction(es, "acquire.start"); start.Details["protocol"] != "sahara" || (start.Details["kernel_echo"] == "possible") == (runtime.GOOS == "windows") {
		t.Errorf("acquire.start = %v", start.Details)
	}
	stats, _ := findAction(es, "acquire.stats")
	if id, _ := stats.Details["identity"].(map[string]any); id["serial"] != "0x12345678" || id["returned"] != true {
		t.Errorf("acquire.stats = %v", stats.Details)
	}
	if code, out := run(t, Deps{}, "case", "verify", "--case", c); code != 0 {
		t.Errorf("verify: %d %s", code, out)
	}
	code, out = run(t, Deps{Serial: newChip(), Err: io.Discard}, "serial", "identify", "--protocol", "sahara", "--port", "COM7", "--case", c, "--allow-device-write", "--json")
	if code != 0 || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"chip": "0x000460e1"`) {
		t.Errorf("%d %s", code, out)
	}
}

func TestSerialIdentifySaharaFailures(t *testing.T) {
	refused, odd, talker := newChip(), newChip(), newChip()
	refused.port.answers[le(2, 48, 2, 1, 0, 3, 0, 0, 0, 0, 0, 0)] = le(4, 16, 0, 0x18)
	odd.port.answers[le(0xD, 12, 2)] = le(0xE, 16, 2, 1<<31)
	talker.port.pending = strings.Repeat("log ", 20000)
	for _, tc := range []struct {
		name string
		p    *phoneProvider
		code int
		out  string
		sent int
		cut  bool
	}{
		{"refused", refused, ExitDevice, "0x18", 1, false},
		{"too long", odd, ExitError, "0x12345678", 4, false},
		{"something else", talker, ExitDevice, "something else", 0, true},
	} {
		c := newCLICase(t)
		code, out := run(t, Deps{Serial: tc.p}, "serial", "identify", "--protocol", "sahara", "--port", "COM7", "--case", c, "--allow-device-write")
		if code != tc.code || !strings.Contains(out, tc.out) || len(tc.p.port.asked) != tc.sent {
			t.Errorf("%s: %d, %d sent\n%s", tc.name, code, len(tc.p.port.asked), out)
		}
		m, err := os.ReadFile(filepath.Join(c, "manifest.jsonl"))
		if err != nil || strings.Contains(string(m), `"incomplete":true`) != tc.cut {
			t.Errorf("%s: incomplete should be %v: %s %v", tc.name, tc.cut, m, err)
		}
		if code, out := run(t, Deps{}, "case", "verify", "--case", c); code != 0 {
			t.Errorf("%s: verify: %d %s", tc.name, code, out)
		}
	}
}

// AT would spoil the one greeting of a phone in emergency mode.
func TestSerialIdentifyChecksTheProtocol(t *testing.T) {
	c := newCLICase(t)
	for _, args := range [][]string{nil, {"--protocol", "at"}, {"--protocol", "Sahara"}, {"--protocol", ""}} {
		p := newChip()
		code, out := run(t, Deps{Serial: p}, append([]string{"serial", "identify", "--port", "COM7", "--case", c, "--allow-device-write"}, args...)...)
		if code != ExitUsage || p.cfg.Baud != 0 || !strings.Contains(out, "sahara") {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
}

func TestSerialIdentifyATLeavesACrashedPhoneAlone(t *testing.T) {
	c, p := newCLICase(t), newChip()
	p.pid = "900e"
	code, out := run(t, Deps{Serial: p}, "serial", "identify", "--port", "COM7", "--case", c, "--allow-device-write")
	if code != ExitUsage || p.cfg.Baud != 0 || !strings.Contains(out, "crashed") {
		t.Errorf("%d %s", code, out)
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{`\\.\COM7`, `\\?\com7`} {
			p := newChip()
			if code, out := run(t, Deps{Serial: p}, "serial", "identify", "--port", name, "--case", c, "--allow-device-write"); code != ExitUsage || p.cfg.Baud != 0 {
				t.Errorf("%s: %d %s", name, code, out)
			}
		}
	}
	// A port that the system does not list: the Hello itself is the last barrier.
	p = newChip()
	code, out = run(t, Deps{Serial: p}, "serial", "identify", "--port", "COM8", "--case", c, "--allow-device-write")
	if code != ExitDevice || len(p.port.asked) != 0 || !strings.Contains(out, "warning") || !strings.Contains(out, "emergency") || strings.Contains(out, "--dtr") {
		t.Errorf("%d %s, sent %q", code, out, p.port.asked)
	}
}
