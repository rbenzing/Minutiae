package artparse

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
)

// A copy is named by the encrypted database it belongs to, never by its own file name.
func TestDecryptedCopyIsNamedByItsParent(t *testing.T) {
	recs := map[string]evidence.ManifestRecord{}
	add := func(id string, src evidence.Source) evidence.ManifestRecord {
		r := evidence.ManifestRecord{ID: id, Path: "artifacts/D/run/" + id, Source: src}
		recs[id] = r
		return r
	}
	copyOf := func(parent, database, role string) evidence.Source {
		return evidence.Source{Kind: evidence.KindDecrypt, DeviceID: "D", Derived: &evidence.Derivation{ParentID: parent, Decryption: &evidence.Decryption{Role: role, Database: database}}}
	}
	add("db", evidence.Source{Kind: "file", DeviceID: "D", RemotePath: "/data/app/signal.db"})
	add("ex", evidence.Source{Kind: "extract", Derived: &evidence.Derivation{FSType: "apfs", FSPath: "/private/var/mobile/a/signal.sqlite"}})
	h := &Host{namers: []Namer{deviceFileNamer{}, extractNamer{}, recoveredNamer{}}}
	env := Env{DevicePlatform: map[string]string{"D": parse.PlatformAndroid}, record: func(id string) (evidence.ManifestRecord, bool) { r, ok := recs[id]; return r, ok }}
	for id, tc := range map[string]struct {
		src  evidence.Source
		want string
	}{
		"c1": {copyOf("db", "db", evidence.DecryptedDatabase), "android:/data/app/signal.db"},
		"c2": {copyOf("odd-name", "db", evidence.DecryptedLog), "android:/data/app/signal.db-wal"},
		"c3": {copyOf("ex", "ex", evidence.DecryptedDatabase), "ios:HomeDomain/a/signal.sqlite"},
		"c4": {copyOf("gone", "gone", evidence.DecryptedDatabase), ""},
		"c5": {copyOf("c5", "c5", evidence.DecryptedDatabase), ""}, // hostile: its own parent
		"c6": {evidence.Source{Kind: evidence.KindDecrypt}, ""},
	} {
		if c := h.name(add(id, tc.src), env); c.logical.Path != tc.want || c.named != (tc.want != "") {
			t.Errorf("%s: %q, want %q", id, c.logical.Path, tc.want)
		}
	}
	m := recs["c1"]
	if ok, why := Eligible(m, false, false); !ok {
		t.Errorf("a live copy is refused: %s", why)
	}
	if ok, _, excl := classify(m, false, false, true); ok || excl != exclRecovered {
		t.Error("a copy of a recovered database is taken as live")
	}
	if ok, _ := Eligible(evidence.ManifestRecord{Source: evidence.Source{Kind: evidence.KindDecrypt}}, true, true); ok {
		t.Error("a copy without a description is input")
	}
}
