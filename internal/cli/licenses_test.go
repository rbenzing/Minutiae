package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/thirdparty"
)

func TestLicenses(t *testing.T) {
	code, out := run(t, Deps{}, "licenses")
	if code != 0 || !strings.Contains(out, "AGPL-3.0-or-later") || !strings.Contains(out, "https://github.com/rbenzing/Minutiae") ||
		!strings.HasSuffix(out, thirdparty.Notices()) {
		t.Errorf("licenses: exit %d, %d bytes, want the license, where the source is and every notice", code, len(out))
	}
	code, out = run(t, Deps{}, "licenses", "--json")
	var got struct {
		License string `json:"license"`
		Source  string `json:"source"`
		Notices string `json:"notices"`
	}
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || got.License != "AGPL-3.0-or-later" ||
		got.Source != "https://github.com/rbenzing/Minutiae" || got.Notices != thirdparty.Notices() {
		t.Errorf("licenses --json: exit %d, %v", code, err)
	}
}
