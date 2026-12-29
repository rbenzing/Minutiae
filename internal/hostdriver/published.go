package hostdriver

import (
	"regexp"
	"strings"
)

// ListVersion names the list of published files. A changed list gets a new one.
const ListVersion = "drivers-1"

// Published is a driver file whose hash its maker published.
type Published struct {
	Maker   string `json:"maker"`
	Version string `json:"version"`
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
	URL     string `json:"url"`
	Date    string `json:"date"`
}

const (
	qualcommURL = "https://github.com/qualcomm/qcom-usb-kernel-drivers/releases"
	qualcommTag = qualcommURL + "/tag/release-win-v1.00.95.10"
)

// published holds only hashes read from the page of the maker, never one we computed.
var published = []Published{
	{"Qualcomm", "1.00.95.10", "qud-win-v1.00.95.10_64bit_signed.zip", "440d493643ff54aa8145fdcd38029203a437c577797c774352f788390cfde36f", qualcommTag, "2026-12-16"},
	{"Qualcomm", "1.00.95.10", "qcom_usb_kernel_drivers_x64.exe", "06b5b9aca87806e423730c37fddf92b01128a9307993a117bf9f2ed2104df559", qualcommTag, "2026-12-16"},
	{"Qualcomm", "1.00.95.10", "qcom_usb_kernel_drivers_arm64.exe", "4a9b1921f8b35de390a6f18782df6c197862ab9fca3ce3630d973d5c5b9dd277", qualcommTag, "2026-12-16"},
}

// FindPublished returns the published file with this SHA-256.
func FindPublished(sha256 string) (Published, bool) {
	for _, p := range published {
		if strings.EqualFold(p.SHA256, sha256) {
			return p, true
		}
	}
	return Published{}, false
}

// Source is where the maker of a device publishes its driver, and what is known about its hashes.
type Source struct {
	Maker string `json:"maker"`
	URL   string `json:"url,omitempty"`
	Note  string `json:"note"`
}

var (
	vendorID = regexp.MustCompile(`(?i)\bVID_([0-9A-F]{4})\b`)
	sources  = map[string]Source{
		"05C6": {"Qualcomm", qualcommURL, "the maker publishes a SHA-256 for each file"},
		"04E8": {"Samsung", "https://developer.samsung.com/android-usb-driver", "no published hash found: rely on the signature"},
		"0E8D": {"MediaTek", "", "no official download found; the driver that comes with Windows may be enough"},
		"0403": {"FTDI", "https://ftdichip.com/drivers/vcp-drivers/", "not known whether hashes are published: rely on the signature"},
		"10C4": {"Silicon Labs", "https://www.silabs.com/software-and-tools/usb-to-uart-bridge-vcp-drivers", "not known whether hashes are published: rely on the signature"},
	}
)

// SourceOf returns the source for the device with this Windows hardware ID, from the vendor ID in it. The vendor ID is
// what the device says of itself.
func SourceOf(hardwareID string) (Source, bool) {
	m := vendorID.FindStringSubmatch(hardwareID)
	if m == nil {
		return Source{}, false
	}
	s, ok := sources[strings.ToUpper(m[1])]
	return s, ok
}
