package serial

import (
	"context"
	"errors"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/device"
)

func TestConfigValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	bad := []func(*Config){
		func(c *Config) { c.Baud = 0 },
		func(c *Config) { c.DataBits = 9 },
		func(c *Config) { c.Parity = "foo" },
		func(c *Config) { c.StopBits = "3" },
		func(c *Config) { c.Baud = -9600 },
		func(c *Config) { c.DataBits = 4 },
		func(c *Config) { c.ReadTimeout = 0 },
		func(c *Config) { c.ReadTimeout = -time.Millisecond },
	}
	for i, mutate := range bad {
		c := DefaultConfig()
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("case %d: invalid config accepted: %+v", i, c)
		}
	}
}

type fakeProvider struct{ ports []PortInfo }

func (f fakeProvider) List() ([]PortInfo, error)         { return f.ports, nil }
func (f fakeProvider) Open(string, Config) (Port, error) { return nil, nil }

func TestEnumeratorListsPortsAsDevices(t *testing.T) {
	e := Enumerator{P: fakeProvider{ports: []PortInfo{
		{Name: "COM7", IsUSB: true, VID: "05C6", PID: "9008", SerialNumber: "abc", Product: "Qualcomm HS-USB QDLoader 9008"},
	}}}
	if e.Kind() != device.KindSerial {
		t.Fatalf("kind = %s", e.Kind())
	}
	devs, err := e.List(context.Background())
	if err != nil || len(devs) != 1 || devs[0].ID() != "COM7" {
		t.Fatalf("devs=%v err=%v", devs, err)
	}
	info, err := devs[0].Info(context.Background())
	if err != nil || info.Model != "Qualcomm HS-USB QDLoader 9008" || info.Extra["vid"] != "05C6" || info.Extra["pid"] != "9008" {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestOpenModeNeverLeavesModemLinesToDriverDefault(t *testing.T) {
	m := openMode(DefaultConfig(), "windows")
	if m.InitialStatusBits == nil {
		t.Fatal("InitialStatusBits is nil: the driver would assert DTR and RTS on open")
	}
	if m.InitialStatusBits.DTR || m.InitialStatusBits.RTS {
		t.Fatalf("default config asserts modem lines: %+v", *m.InitialStatusBits)
	}
	c := DefaultConfig()
	c.DTR, c.RTS = true, true
	if m := openMode(c, "windows"); m.InitialStatusBits == nil || !m.InitialStatusBits.DTR || !m.InitialStatusBits.RTS {
		t.Fatalf("configured lines not passed: %+v", m.InitialStatusBits)
	}
	if m := openMode(c, "linux"); m.InitialStatusBits != nil {
		t.Fatal("the library would refuse a port without modem lines")
	}
}

// linePort is a port whose modem lines fail with err.
type linePort struct {
	Port
	err error
	set []bool
}

func (p *linePort) SetDTR(on bool) error { p.set = append(p.set, on); return p.err }
func (p *linePort) SetRTS(on bool) error { p.set = append(p.set, on); return p.err }

func TestSetLines(t *testing.T) {
	broken := errors.New("input/output error")
	for _, tc := range []struct {
		dtr, rts bool
		err      error
		ok       bool
	}{
		{false, false, nil, true},
		{true, false, nil, true},
		{false, false, syscall.EINVAL, true}, // a Qualcomm phone in emergency mode on Linux
		{false, false, syscall.ENOTTY, true},
		{true, false, syscall.EINVAL, false},
		{false, true, syscall.ENOTTY, false},
		{false, false, broken, false},
	} {
		p := &linePort{err: tc.err}
		err := setLines(p, Config{DTR: tc.dtr, RTS: tc.rts})
		if (err == nil) != tc.ok || (tc.ok && !slices.Equal(p.set, []bool{tc.dtr, tc.rts})) {
			t.Errorf("%+v: %v, set %v", tc, err, p.set)
		}
	}
}
