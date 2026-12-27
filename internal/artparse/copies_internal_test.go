package artparse

import (
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
)

// The list of keychain items is written by this tool: it is no file of the device and never carries the name of one.
func TestKeychainListHasNoLogicalPath(t *testing.T) {
	m := evidence.ManifestRecord{ID: "k", Source: evidence.Source{Kind: evidence.KindDecrypt, Derived: &evidence.Derivation{
		ParentID: "copy", Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSKeychain, Role: evidence.DecryptedKeychain, Database: "manifest"},
	}}}
	if id := namingID(m); id != "" {
		t.Errorf("it is named after artifact %q", id)
	}
	if why := WhyNoLogical(m, Env{}); !strings.Contains(why, "keychain") {
		t.Errorf("reason %q", why)
	}
}
