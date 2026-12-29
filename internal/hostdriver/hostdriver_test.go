package hostdriver

import (
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
)

func TestImagePathForms(t *testing.T) {
	const win = `C:\Windows`
	for _, tc := range []struct{ raw, service, want string }{
		{`\SystemRoot\System32\drivers\usbser.sys`, "usbser", `C:\Windows\System32\drivers\usbser.sys`},
		{`\systemroot\System32\DriverStore\FileRepository\q.inf_amd64_1\q.sys`, "q", `C:\Windows\System32\DriverStore\FileRepository\q.inf_amd64_1\q.sys`},
		{`System32\drivers\ftser2k.sys`, "FTSER2K", `C:\Windows\System32\drivers\ftser2k.sys`},
		{`%SystemRoot%\System32\drivers\a.sys`, "a", `C:\Windows\System32\drivers\a.sys`},
		{`\??\D:\vendor\b.sys`, "b", `D:\vendor\b.sys`},
		{`D:\vendor\b.sys`, "b", `D:\vendor\b.sys`},
		{``, "silabser", `C:\Windows\System32\drivers\silabser.sys`},
	} {
		if got, ok := imagePath(tc.raw, tc.service, win); !ok || got != tc.want {
			t.Errorf("imagePath(%q) = %q %v, want %q", tc.raw, got, ok, tc.want)
		}
	}
	// A path whose place is not known is not guessed; a service name is never a way out of the driver folder.
	for _, tc := range [][2]string{{`\Device\HarddiskVolume3\x.sys`, "x"}, {`\\server\share\x.sys`, "x"}, {``, `..\..\x`}, {``, ``}} {
		if got, ok := imagePath(tc[0], tc[1], win); ok {
			t.Errorf("imagePath(%q, %q) = %q, want unknown", tc[0], tc[1], got)
		}
	}
}

func TestPublishedListIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range published {
		if b, err := hex.DecodeString(p.SHA256); err != nil || len(b) != 32 || p.SHA256 != strings.ToLower(p.SHA256) || seen[p.SHA256] {
			t.Errorf("%s: hash %q is malformed or twice in the list", p.Name, p.SHA256)
		}
		seen[p.SHA256] = true
		if u, err := url.Parse(p.URL); err != nil || u.Scheme != "https" || p.Maker == "" || p.Version == "" || p.Name == "" || p.Date == "" {
			t.Errorf("entry %+v is incomplete", p)
		}
		if got, ok := FindPublished(strings.ToUpper(p.SHA256)); !ok || got != p {
			t.Errorf("FindPublished does not find %s", p.Name)
		}
	}
	if len(seen) == 0 {
		t.Fatal("empty list")
	}
	if _, ok := FindPublished(strings.Repeat("0", 64)); ok {
		t.Error("a hash that nobody published was found")
	}
}

func TestSourceOf(t *testing.T) {
	for id, maker := range map[string]string{
		`USB\VID_05C6&PID_9008&REV_0000`: "Qualcomm", `usb\vid_0e8d&pid_2000`: "MediaTek",
		`USB\VID_04E8&PID_6860&MI_01`: "Samsung", `FTDIBUS\COMPORT&VID_0403&PID_6001`: "FTDI",
	} {
		s, ok := SourceOf(id)
		if !ok || s.Maker != maker || (s.URL == "" && s.Note == "") {
			t.Errorf("SourceOf(%q) = %+v %v, want %s", id, s, ok, maker)
		}
	}
	for _, id := range []string{"", `PCI\VEN_8086&DEV_1234`, `USB\VID_FFFF&PID_9008`, `USB\VID_05C`} {
		if s, ok := SourceOf(id); ok {
			t.Errorf("SourceOf(%q) = %+v, want none", id, s)
		}
	}
}
