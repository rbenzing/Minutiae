package iostelegram_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

const (
	metaFile = ".com.apple.mobile_container_manager.metadata.plist"
	idKey    = "MCMMetadataIdentifier"
	idTG     = "group.ph.telegra.Telegraph"
)

func xmlDict(inner string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` + inner + `</dict></plist>`)
}

func xmlID(id string) []byte { return xmlDict("<key>" + idKey + "</key><string>" + id + "</string>") }

// binID is a binary property list {MCMMetadataIdentifier: id}, id shorter than 256 bytes.
func binID(id string) []byte {
	obj := func(s string) []byte {
		if len(s) < 15 {
			return append([]byte{0x50 | byte(len(s))}, s...)
		}
		return append([]byte{0x5F, 0x10, byte(len(s))}, s...)
	}
	objs := [][]byte{{0xD1, 1, 2}, obj(idKey), obj(id)}
	b := []byte("bplist00")
	offs := make([]byte, len(objs))
	for i, o := range objs {
		offs[i] = byte(len(b))
		b = append(b, o...)
	}
	table := len(b)
	b = append(b, offs...)
	return append(b, 0, 0, 0, 0, 0, 0, 1, 1, 0, 0, 0, 0, 0, 0, 0, byte(len(objs)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, byte(table))
}

// metaArt is one file beside the store: its content, its device and its logical path.
type metaArt struct {
	data          []byte
	device, where string
}

// countingLookup counts the Find calls of a Lookuper.
type countingLookup struct {
	parse.Lookuper
	finds int
}

func (c *countingLookup) Find(g string) []parse.Artifact { c.finds++; return c.Lookuper.Find(g) }

// labelRun bundles tgios-main (with its -wal) at remote/logical with the extra files and parses it; it returns the
// notes, the error, the Probe answer and the Find calls made.
func labelRun(t *testing.T, remote, logical string, extra ...metaArt) (notes map[string]string, ap parse.Applicability, finds int, err error) {
	t.Helper()
	h := parsertest.NewHarness(t)
	b := bundleOf(h, variantFiles(t, "tgios-main", true), remote, logical)
	for i, x := range extra {
		rp := "private/var/mobile/extra-" + string(rune('a'+i)) // a distinct case path per file; the logical path is x.where
		src := evidence.Source{Kind: "file", DeviceID: x.device, RemotePath: "/" + rp}
		m, err := h.Case.Capture(x.device, "acq1", rp, src, func(w io.Writer) error {
			_, err := w.Write(x.data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		b.Others["extra"+string(rune('a'+i))] = h.IOSArtifact(m, x.data, x.where)
	}
	p := iostelegram.Parser{}
	ap, err = p.Probe(context.Background(), b.Input(h, p, true))
	if err != nil {
		t.Fatal(err)
	}
	in := b.Input(h, p, false)
	cl := &countingLookup{Lookuper: in.Lookup}
	in.Lookup = cl
	res := h.RunLenient(p, in)
	return res.Notes, ap, cl.finds, res.Err
}

// TestTelegramIOSAppLabel (plan P11, rulings B3, PL2, Q10): every lookup outcome and plist case. The label comes from
// one Find at <container>/<metadata> of the primary's own source, in the 4I2 vocabulary; the domain place looks up
// nothing; Probe and Parse decide the same with and without the file.
func TestTelegramIOSAppLabel(t *testing.T) {
	want := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	metaAt := agRoot + testUUID + "/" + metaFile
	one := func(data []byte) []metaArt { return []metaArt{{data, "IOS1", metaAt}} }
	big := xmlDict("<key>" + idKey + "</key><string>" + idTG + "</string><key>pad</key><string>" + strings.Repeat("A", 70<<10) + "</string>")
	noMeta := func(why string) map[string]string {
		return want("app", "unknown", "app_state", "no-container-metadata", "container_meta_error", why)
	}
	for _, c := range []struct {
		name  string
		extra []metaArt
		want  map[string]string
	}{
		{"xml", one(xmlID(idTG)), want("app", "telegram", "app_basis", "container_metadata")},
		{"binary", one(binID(idTG)), want("app", "telegram", "app_basis", "container_metadata")},
		{"other identifier", one(xmlID("group.com.example.shared")), want("app", "unknown", "app_state", "metadata-other-identifier", "container_identifier", "group.com.example.shared")},
		{"wrong case", one(xmlID(strings.ToLower(idTG))), want("app", "unknown", "app_state", "metadata-other-identifier", "container_identifier", strings.ToLower(idTG))},
		{"no identifier", one(xmlDict("<key>Other</key><string>" + idTG + "</string>")), want("app", "unknown", "app_state", "metadata-no-identifier")},
		{"not a string", one(xmlDict("<key>" + idKey + "</key><integer>5</integer>")), want("app", "unknown", "app_state", "metadata-no-identifier")},
		{"garbage", one([]byte("this is not a property list")), want("app", "unknown", "app_state", "metadata-unreadable", "container_meta_error", "undecodable")},
		{"70 KiB", one(big), want("app", "unknown", "app_state", "metadata-unreadable", "container_meta_error", "too-large")},
		{"missing", nil, noMeta("missing")},
		{"beside the store, not the container", []metaArt{{xmlID(idTG), "IOS1", agRoot + testUUID + "/telegram-data/" + metaFile}}, noMeta("missing")},
		{"another container", []metaArt{{xmlID(idTG), "IOS1", agRoot + "OTHER-UUID/" + metaFile}}, noMeta("missing")},
		{"other source", []metaArt{{xmlID(idTG), "IOS2", metaAt}}, noMeta("other-source")},
		{"ambiguous", []metaArt{{xmlID(idTG), "IOS1", metaAt}, {xmlID(idTG), "IOS1", metaAt}}, noMeta("ambiguous")},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes, ap, finds, err := labelRun(t, appRemote, appLogical, c.extra...)
			if err != nil || ap.Status != parse.Applicable || finds != 1 {
				t.Fatalf("Parse %v, Probe %+v, %d Find calls (want 1)", err, ap, finds)
			}
			for _, k := range []string{"app", "app_basis", "app_state", "container_meta_error", "container_identifier"} {
				if notes[k] != c.want[k] {
					t.Errorf("note %s = %q, want %q", k, notes[k], c.want[k])
				}
			}
			if _, ok := notes["app_label"]; ok {
				t.Error("an app_label note (struck by ruling B3)")
			}
		})
	}

	// a container id that is no glob element: no Find is made
	ugly := testUUID + "x**y"
	r, l := appPath(ugly, "9876543210")
	notes, _, finds, err := labelRun(t, r, l, metaArt{xmlID(idTG), "IOS1", agRoot + ugly + "/" + metaFile})
	if err != nil || finds != 0 || notes["container_meta_error"] != "lookup-refused" || notes["app_state"] != "no-container-metadata" {
		t.Errorf("refused lookup: %v, %d Find calls, notes %v", err, finds, notes)
	}

	// the backup domain names the app and nothing is looked up, even beside a metadata file naming another app
	dom := "ios:AppDomainGroup-group.ph.telegra.Telegraph/telegram-data/account-9876543210/postbox/db/db_sqlite"
	notes, ap, finds, err := labelRun(t, "/backup/db_sqlite", dom, metaArt{xmlID("group.com.example.shared"), "IOS1", "ios:AppDomainGroup-group.ph.telegra.Telegraph/" + metaFile})
	if err != nil || finds != 0 || notes["app"] != "telegram" || notes["app_basis"] != "backup_domain" || notes["place"] != "backup_domain" || ap.Status != parse.Applicable {
		t.Errorf("domain: %v, %d Find calls, notes %v, Probe %+v", err, finds, notes, ap)
	}

	// the label never gates (Q10): Probe and Parse decide the same with and without the file, also for a refused store
	for _, v := range []string{"tgios-main", "tgios-v24"} {
		var outcomes []string
		for _, extra := range [][]metaArt{nil, one(xmlID(idTG)), one([]byte("garbage"))} {
			h := parsertest.NewHarness(t)
			b := bundleOf(h, variantFiles(t, v, false), appRemote, appLogical)
			for i, x := range extra {
				m, err := h.Case.Capture("IOS1", "acq1", "private/var/mobile/meta"+string(rune('a'+i)), evidence.Source{Kind: "file", DeviceID: "IOS1", RemotePath: "/m"}, func(w io.Writer) error {
					_, err := w.Write(x.data)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				b.Others["meta"] = h.IOSArtifact(m, x.data, x.where)
			}
			p := iostelegram.Parser{}
			ap, err := p.Probe(context.Background(), b.Input(h, p, true))
			res := h.RunLenient(p, b.Input(h, p, false))
			outcomes = append(outcomes, ap.Status+"|"+ap.Reason+"|"+errString(err)+"|"+errString(res.Err)+"|"+string(rune('0'+len(res.Records))))
		}
		if outcomes[0] != outcomes[1] || outcomes[0] != outcomes[2] {
			t.Errorf("%s: outcomes differ with the metadata file: %q", v, outcomes)
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
