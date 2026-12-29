// Package hostdriver says which driver of the examiner's computer serves an attached phone or adapter, who signed it,
// and whether a downloaded driver file is one its maker published. It installs, downloads and runs nothing.
package hostdriver

import (
	"errors"
	"regexp"
	"strings"
)

// Status is what the operating system says about a signature.
type Status string

// Only Valid speaks for a file; Unknown is not a kind of fine.
const (
	Valid     Status = "valid"     // what the signature covers is as it was signed, and this computer trusts the signer
	Invalid   Status = "invalid"   // signed, and changed since, revoked or malformed
	Untrusted Status = "untrusted" // signed by somebody this computer has no reason to trust
	None      Status = "none"      // not signed, as far as this computer knows
	Unknown   Status = "unknown"   // could not be decided
)

// Signature of a file. By says where it is: "file" (inside) or "catalog" (in a list Windows keeps). A signature never
// covers the checksum of a program or the table that holds the signature: Uncovered says that this table has more in it
// than signatures. Only an equal hash says that every byte is the same.
type Signature struct {
	Status Status `json:"status"`
	Signer string `json:"signer,omitempty"`
	By     string `json:"by,omitempty"`
	Detail string `json:"detail,omitempty"`

	Uncovered bool `json:"uncovered_data,omitempty"`
}

// File is a driver file as it was when it was checked.
type File struct {
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Signature Signature `json:"signature"`
}

// Driver is an attached device and the driver that serves it. File is nil when it is not known; Problems says why.
type Driver struct {
	Port       string   `json:"port,omitempty"`
	Name       string   `json:"name,omitempty"`
	Instance   string   `json:"instance"`
	HardwareID string   `json:"hardware_id,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	Version    string   `json:"version,omitempty"`
	Date       string   `json:"date,omitempty"`
	INF        string   `json:"inf,omitempty"`
	Service    string   `json:"service,omitempty"`
	File       *File    `json:"file,omitempty"`
	Problems   []string `json:"problems,omitempty"`
}

// clean replaces what is not text in the names a device or a driver gave: JSON and the audit log hold text only.
func (d *Driver) clean() {
	changed := false
	for _, s := range []*string{&d.Port, &d.Name, &d.Instance, &d.HardwareID, &d.Provider, &d.Version, &d.Date, &d.INF, &d.Service} {
		if t := strings.ToValidUTF8(*s, "\uFFFD"); t != *s {
			*s, changed = t, true
		}
	}
	for i, p := range d.Problems {
		d.Problems[i] = strings.ToValidUTF8(p, "\uFFFD")
	}
	if changed {
		d.Problems = append(d.Problems, "a name holds something that is not text, shown as \uFFFD")
	}
}

// Checker reads the drivers of this computer.
type Checker interface {
	// Ports lists the attached serial ports and modems with their drivers: all of them, or the one of this name.
	Ports(name string) ([]Driver, error)
	// WithoutDriver lists the attached USB devices that have no driver.
	WithoutDriver() ([]Driver, error)
	// File hashes a file and checks its signature.
	File(path string) (File, error)
}

// System is the Checker of the operating system.
type System struct{}

// ErrUnsupported is returned where this program cannot read the drivers.
var ErrUnsupported = errors.New("drivers can be read on Windows only")

var (
	drivePath   = regexp.MustCompile(`^[A-Za-z]:\\`)
	serviceName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// imagePath is the file of a Windows service from its ImagePath, or false when its place is not known.
func imagePath(raw, service, windowsDir string) (string, bool) {
	if raw == "" {
		if !serviceName.MatchString(service) || strings.Contains(service, "..") {
			return "", false
		}
		return windowsDir + `\System32\drivers\` + service + ".sys", true
	}
	raw = strings.TrimPrefix(raw, `\??\`)
	for _, p := range []string{`\SystemRoot\`, `%SystemRoot%\`, `System32\`} {
		if len(raw) > len(p) && strings.EqualFold(raw[:len(p)], p) {
			if p == `System32\` {
				return windowsDir + `\` + raw, true
			}
			return windowsDir + `\` + raw[len(p):], true
		}
	}
	return raw, drivePath.MatchString(raw)
}
