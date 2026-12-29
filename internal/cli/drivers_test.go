package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/hostdriver"
)

type fakeDrivers struct {
	devs []hostdriver.Driver
	bare []hostdriver.Driver
	err  error
	berr error
	wait chan struct{} // Ports waits for it
	file hostdriver.File
	ferr error
}

func (f fakeDrivers) Ports(string) ([]hostdriver.Driver, error) {
	if f.wait != nil {
		<-f.wait
	}
	return f.devs, f.err
}

func (f fakeDrivers) WithoutDriver() ([]hostdriver.Driver, error) { return f.bare, f.berr }

func (f fakeDrivers) File(string) (hostdriver.File, error) { return f.file, f.ferr }
func signed(s hostdriver.Status, by string) hostdriver.Signature {
	return hostdriver.Signature{Status: s, Signer: by}
}

const (
	qualcommZip = "440d493643ff54aa8145fdcd38029203a437c577797c774352f788390cfde36f"
	otherHash   = "1111111111111111111111111111111111111111111111111111111111111111"
)

func TestDriversList(t *testing.T) {
	d := fakeDrivers{devs: []hostdriver.Driver{
		{
			Port: "COM7", Name: "Qualcomm HS-USB\x1b[2J", Instance: "I1", HardwareID: `USB\VID_05C6&PID_9008`, Provider: "Qualcomm", Version: "1.0.4.1",
			File: &hostdriver.File{Path: `C:\q.sys`, SHA256: otherHash, Signature: signed(hostdriver.Valid, "Qualcomm Technologies")},
		},
	}, bare: []hostdriver.Driver{
		{Name: "MT65xx Preloader", Instance: "I2", HardwareID: `USB\VID_0E8D&PID_2000`, Problems: []string{"no driver is installed for it"}},
	}}
	code, out := run(t, Deps{Drivers: d}, "drivers", "list")
	for _, want := range []string{"COM7", "Qualcomm 1.0.4.1", "valid", "Qualcomm Technologies", otherHash, "no driver is installed for it", "MediaTek", "no official download found"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if code != 0 || strings.Contains(out, "\x1b") {
		t.Errorf("code %d, or a control character of a device reached the screen:\n%q", code, out)
	}
	if code, out := run(t, Deps{Drivers: fakeDrivers{}}, "drivers", "list"); code != 0 || !strings.Contains(out, "no serial ports") {
		t.Errorf("empty: %d %s", code, out)
	}
	if code, _ := run(t, Deps{Drivers: fakeDrivers{err: errors.New("boom")}}, "drivers", "list"); code != ExitError {
		t.Errorf("a failed list: code %d", code)
	}
	d.berr = errors.New("boom")
	if code, out := run(t, Deps{Drivers: d}, "drivers", "list"); code != ExitError || !strings.Contains(out, "COM7") {
		t.Errorf("a failed search for devices without a driver hides the ports: %d %s", code, out)
	}
	d.berr = nil
	if code, out := run(t, Deps{Drivers: d}, "drivers", "list", "--json"); code != 0 || !strings.Contains(out, `"hardware_id"`) {
		t.Errorf("json: %d %s", code, out)
	}
}

func TestDriversCheck(t *testing.T) {
	uncovered := signed(hostdriver.Valid, "Samsung")
	uncovered.Uncovered = true
	for _, tc := range []struct {
		name string
		hash string
		sig  hostdriver.Signature
		args []string
		code int
		want string
	}{
		{"published", qualcommZip, signed(hostdriver.None, ""), nil, 0, "Qualcomm published this file"},
		{"published, signature not judged", qualcommZip, signed(hostdriver.Unknown, ""), nil, 0, "Qualcomm published this file"},
		{"published, bad signature", qualcommZip, signed(hostdriver.Invalid, "X"), nil, ExitError, "do not use"},
		{"signed", otherHash, signed(hostdriver.Valid, "Samsung Electronics"), nil, 0, "signed by Samsung Electronics"},
		{"signed by nobody known", otherHash, signed(hostdriver.Valid, ""), nil, ExitError, "signer"},
		{"not signed", otherHash, signed(hostdriver.None, ""), nil, ExitError, "nothing shows who made"},
		{"signed, with data the signature does not cover", otherHash, uncovered, nil, ExitError, "does not cover"},
		{"published, with data the signature does not cover", qualcommZip, uncovered, nil, 0, "Qualcomm published this file"},
		{"untrusted", otherHash, signed(hostdriver.Untrusted, "X"), nil, ExitError, "do not use"},
		{"unknown", otherHash, signed(hostdriver.Unknown, ""), nil, ExitError, "nothing shows who made"},
		{"given hash equal", otherHash, signed(hostdriver.None, ""), []string{"--sha256", strings.ToUpper(otherHash)}, 0, "the hash you gave"},
		{"given hash differs", otherHash, signed(hostdriver.Valid, "Samsung"), []string{"--sha256", qualcommZip}, ExitError, "do not use"},
		{"given hash malformed", otherHash, signed(hostdriver.Valid, "Samsung"), []string{"--sha256", "abc"}, ExitUsage, "--sha256"},
		{"given hash empty", otherHash, signed(hostdriver.Valid, "Samsung"), []string{"--sha256", ""}, ExitUsage, "--sha256"},
	} {
		d := fakeDrivers{file: hostdriver.File{Path: "f", SHA256: tc.hash, Signature: tc.sig}}
		code, out := run(t, Deps{Drivers: d}, append([]string{"drivers", "check", "f"}, tc.args...)...)
		if code != tc.code || !strings.Contains(out, tc.want) {
			t.Errorf("%s: code %d, want %d with %q:\n%s", tc.name, code, tc.code, tc.want, out)
		}
		if tc.code == ExitUsage {
			continue
		}
		code, out = run(t, Deps{Drivers: d}, append([]string{"drivers", "check", "f", "--json"}, tc.args...)...)
		if code != tc.code || !strings.Contains(out, fmt.Sprintf(`"ok": %v`, tc.code == 0)) {
			t.Errorf("%s: json code %d:\n%s", tc.name, code, out)
		}
	}
	if code, _ := run(t, Deps{Drivers: fakeDrivers{ferr: errors.New("locked")}}, "drivers", "check", "f"); code != ExitError {
		t.Errorf("a file that cannot be read: code %d", code)
	}
}

func TestDriverLookupEnds(t *testing.T) {
	wait := make(chan struct{})
	defer close(wait)
	d := fakeDrivers{wait: wait}
	if _, err := hostDriver(t.Context(), d, "COM3", time.Millisecond); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Errorf("a lookup that hangs: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := hostDriver(ctx, d, "COM3", time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped lookup: %v", err)
	}
}

func TestSerialConsoleRecordsTheHostDriver(t *testing.T) {
	port := func(s hostdriver.Signature) hostdriver.Driver {
		return hostdriver.Driver{Port: "/dev/ttyUSB0", Provider: "FTDI", Version: "2.12", File: &hostdriver.File{Path: "ft.sys", SHA256: otherHash, Signature: s}}
	}
	for _, tc := range []struct {
		name  string
		d     hostdriver.Checker
		err   string // in host_driver_error, "" = host_driver is recorded
		warns bool
	}{
		{"valid", fakeDrivers{devs: []hostdriver.Driver{port(signed(hostdriver.Valid, "FTDI"))}}, "", false},
		{"not signed", fakeDrivers{devs: []hostdriver.Driver{port(signed(hostdriver.None, ""))}}, "", true},
		{"file unknown", fakeDrivers{devs: []hostdriver.Driver{{Port: "/dev/ttyUSB0", Problems: []string{"locked"}}}}, "", true},
		{"other port", fakeDrivers{devs: []hostdriver.Driver{{Port: "COM1"}}}, "no driver found", true},
		{"two of one name", fakeDrivers{devs: []hostdriver.Driver{port(signed(hostdriver.Valid, "")), port(signed(hostdriver.None, ""))}}, "more than one", true},
		{"failed", fakeDrivers{err: errors.New("boom")}, "boom", true},
		{"unsupported", fakeDrivers{err: hostdriver.ErrUnsupported}, "Windows only", false},
		{"none", nil, "not looked up", false},
	} {
		c := newCLICase(t)
		code, out := run(t, Deps{Serial: &cliFakeProvider{}, Drivers: tc.d}, "serial", "console", "--port", "/dev/ttyUSB0", "--case", c)
		if code != 0 || !strings.Contains(out, "U-Boot") {
			t.Errorf("%s: a driver never blocks the capture: %d %s", tc.name, code, out)
		}
		if strings.Contains(out, "warning: host driver") != tc.warns {
			t.Errorf("%s: warning = %v, want %v:\n%s", tc.name, !tc.warns, tc.warns, out)
		}
		e, _ := findAction(auditOf(t, c), "acquire.start")
		if tc.err != "" {
			if !strings.Contains(fmt.Sprint(e.Details["host_driver_error"]), tc.err) || e.Details["host_driver"] != nil {
				t.Errorf("%s: details = %v", tc.name, e.Details)
			}
			continue
		}
		if hd, ok := e.Details["host_driver"].(map[string]any); !ok || hd["port"] != "/dev/ttyUSB0" {
			t.Errorf("%s: details = %v", tc.name, e.Details)
		}
	}
}
