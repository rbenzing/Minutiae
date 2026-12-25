package report

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/artparse"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/recordtypes/web"
)

var (
	ctx     = context.Background()
	created = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	parser  = records.Parser{Name: "test-parser", Version: "1"}
)

// hostile is text that would act if a page printed it raw, hide something, or run in a spreadsheet.
const hostile = "</td></dd></article><script>alert(1)</script><img src=x onerror=alert(1)><a href=\"javascript:alert(1)\">x</a>\" onmouseover=\"x\u202egpj.exe\x1b[2J{{.}}"

func mustCreate(t *testing.T, c *evidence.Case, o Options) (string, Result) {
	t.Helper()
	if o.Created.IsZero() {
		o.Created = created
	}
	dir := filepath.Join(t.TempDir(), "report")
	res, err := Create(ctx, c, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return dir, res
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel))) //nolint:gosec // the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// rowsOf reads a CSV file back as one map per row.
func rowsOf(t *testing.T, dir, rel string) []map[string]string {
	t.Helper()
	all, err := csv.NewReader(strings.NewReader(read(t, dir, rel))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]string
	for _, r := range all[1:] {
		m := map[string]string{}
		for i, v := range r {
			if _, dup := m[all[0][i]]; dup {
				t.Fatalf("%s has two columns %q", rel, all[0][i])
			}
			m[all[0][i]] = v
		}
		out = append(out, m)
	}
	return out
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, err := os.ReadFile(p) //nolint:gosec // the test's own folder
		if err != nil {
			return nil //nolint:nilerr // the lock file cannot be read while the case is open
		}
		sum := sha256.Sum256(b)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func auditActions(t *testing.T, c *evidence.Case) []string {
	t.Helper()
	es, err := c.ReadAudit()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if strings.HasPrefix(e.Action, "report.") {
			out = append(out, e.Action)
		}
	}
	return out
}

var typed = []string{"message", "call", "contact", "calendar_event", "media", "web_visit", "web_search", "download"}

// Every type gives the same records in its pages, in its table and in the counts; a type without a layout too.
func TestReportHoldsEveryRecord(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 4096))
	var recs []records.Record
	for i, typ := range append(slices.Clone(typed), "note") {
		p := recordstest.ValidPayload(typ)
		if p == nil {
			p = map[string]any{"k": "only in the payload"}
		}
		recs = append(recs, records.Record{
			Type: typ, ArtifactID: art.ID, SourcePath: "/data/a.db", Locator: "sqlite:table=t;row=" + strconv.Itoa(i), Summary: "summary of " + typ,
			Range: &records.Range{Offset: int64(i), Length: 5}, Time: &records.Time{T: created.Add(time.Duration(i) * time.Hour)}, Payload: p,
		})
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	dir, res := mustCreate(t, c, Options{})
	if res.Records != int64(len(recs)) {
		t.Errorf("%d records reported, want %d", res.Records, len(recs))
	}
	r, _ := records.NewReader(c)
	for i, rec := range recs {
		name := fileName(len(typed), rec.Type)
		rows := rowsOf(t, dir, "csv/"+name+".csv")
		if len(rows) != 1 {
			t.Fatalf("%s: %d rows", rec.Type, len(rows))
		}
		id, _ := strconv.ParseInt(rows[0]["id"], 10, 64)
		full, err := r.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for col, want := range map[string]string{
			"type": rec.Type, "summary": rec.Summary, "state": "live", "artifact": art.ID, "artifact sha256": art.SHA256, "source path": rec.SourcePath,
			"locator": rec.Locator, "offset": strconv.Itoa(i), "length": "5", "parser": parser.Name, "parser version": "1", "ingest": full.IngestID,
			"batch digest": full.Batch.Digest, "batch audit entry": strconv.FormatInt(full.Batch.AuditSeq, 10), "stored data": string(full.Payload),
			"provenance problems": "", "parser hash": noneRecorded, escapedColumn: "",
		} {
			if rows[0][col] != want {
				t.Errorf("%s: column %q is %q, want %q", rec.Type, col, rows[0][col], want)
			}
		}
		if full.Batch.AuditSeq == 0 {
			t.Error("the fixture has no batch audit entry")
		}
		html := read(t, dir, "records/"+name+"-0001.html")
		if strings.Count(html, "<article") != 1 || !strings.Contains(html, full.Batch.Digest) || !strings.Contains(html, "All stored data") {
			t.Errorf("%s: the page does not hold the record with its source and stored data", rec.Type)
		}
	}
	first := read(t, dir, "report.html")
	for _, want := range []string{notChecked, "Records in this report", "Messages", "Records of type note"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first page lacks %q", want)
		}
	}
	if strings.Contains(first, "no problem found") {
		t.Error("an unchecked report reads like a checked one")
	}
}

func TestReportPagesSplit(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recs := make([]records.Record, 2001)
	for i := range recs {
		recs[i] = records.Record{Type: "note", ArtifactID: art.ID, Summary: strconv.Itoa(i), Payload: map[string]any{}}
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	dir, _ := mustCreate(t, c, Options{})
	for i, want := range []struct {
		n                int
		says, prev, next string
	}{
		{1000, "records 1 to 1,000 of 2,001", "", "other-01-note-0002.html"},
		{1000, "records 1,001 to 2,000 of 2,001", "other-01-note-0001.html", "other-01-note-0003.html"},
		{1, "records 2,001 to 2,001 of 2,001", "other-01-note-0002.html", ""},
	} {
		html := read(t, dir, fmt.Sprintf("records/other-01-note-%04d.html", i+1))
		if n := strings.Count(html, "<article"); n != want.n || !strings.Contains(html, want.says) {
			t.Errorf("page %d: %d records, says %q: %v", i+1, n, want.says, strings.Contains(html, want.says))
		}
		for label, file := range map[string]string{"Previous page": want.prev, "Next page": want.next} {
			if got := strings.Contains(html, label); got != (file != "") || file != "" && !strings.Contains(html, `href="`+file+`"`) {
				t.Errorf("page %d: link %q to %q is wrong", i+1, label, file)
			}
		}
	}
	if n := len(rowsOf(t, dir, "csv/other-01-note.csv")); n != 2001 {
		t.Errorf("%d rows in the table", n)
	}
}

var (
	tagRE  = regexp.MustCompile(`<[a-zA-Z/!][^>]*>`)
	nameRE = regexp.MustCompile(`^</?([a-zA-Z0-9]+)`)
	linkRE = regexp.MustCompile(`^(\.\./)?[a-zA-Z0-9_/-]+\.(html|csv)(#r[0-9]+)?$`)
	attrRE = regexp.MustCompile(`\s([a-zA-Z-]+)="([^"]*)"`)
)

// checkInert fails unless every tag of html is one the templates write, with attributes the templates write and links
// to files of the report.
func checkInert(t *testing.T, name, html string) {
	t.Helper()
	tags := strings.Fields("html head meta title style body header h1 h2 h3 p nav a table thead tbody tr th td div article span dl dt dd details summary ul li bdo bdi")
	attrs := strings.Fields("lang charset content name http-equiv class href scope dir id")
	for _, tag := range tagRE.FindAllString(html, -1) {
		if strings.HasPrefix(tag, "<!DOCTYPE") {
			continue
		}
		m := nameRE.FindStringSubmatch(tag)
		if m == nil || !slices.Contains(tags, m[1]) {
			t.Fatalf("%s: a tag no template writes: %q", name, tag)
		}
		if strings.Contains(attrRE.ReplaceAllString(tag, ""), "=") {
			t.Fatalf("%s: an attribute without quotes: %q", name, tag)
		}
		for _, a := range attrRE.FindAllStringSubmatch(tag, -1) {
			if !slices.Contains(attrs, a[1]) || a[1] == "href" && !linkRE.MatchString(a[2]) {
				t.Fatalf("%s: an attribute no template writes: %q", name, tag)
			}
		}
	}
	for _, r := range html {
		if r == '\u202e' || r == '\x00' || r == '\x1b' {
			t.Fatalf("%s: holds the raw character %U", name, r)
		}
	}
}

// No text of a device, a file name or an examiner becomes markup, a script, a link, hidden text or a formula.
func TestReportHostileText(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recs := []records.Record{
		{Type: "message", ArtifactID: art.ID, SourcePath: hostile, Locator: "sqlite:" + hostile, Summary: hostile, Body: hostile, Payload: map[string]any{
			"channel": "sms", "direction": "in", "kind": "text", "subject": hostile,
			"participants": []any{map[string]any{"role": "from", "address": hostile, "name": "=HYPERLINK(\"http://x\")"}},
		}},
		{Type: "note", ArtifactID: art.ID, Summary: "=1+1", Body: "+15550100", Payload: map[string]any{hostile: hostile}},
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, recs)
	if _, err := c.Audit.Append("test.note", hostile, map[string]any{"x": hostile}); err != nil {
		t.Fatal(err)
	}
	v := evidence.VerifyReport{Problems: []string{hostile}, Notices: []string{hostile}}
	dir, _ := mustCreate(t, c, Options{Title: hostile, FilterText: []string{hostile}, Verify: &v})
	pages := 0
	for rel := range tree(t, dir) {
		if strings.HasSuffix(rel, ".html") {
			pages++
			html := read(t, dir, rel)
			checkInert(t, rel, html)
			if !strings.Contains(html, "default-src &#39;none&#39;") && !strings.Contains(html, "default-src 'none'") {
				t.Errorf("%s has no content policy", rel)
			}
		}
	}
	if pages != 6 { // overview, two types, artifacts, audit, the one address of the messages; no parse job, so no page of them
		t.Errorf("%d pages checked, want 6", pages)
	}
	if names := rowsOf(t, dir, "csv/comms-addresses.csv")[0]["names"]; !strings.HasPrefix(names, "'=HYPERLINK") {
		t.Errorf("the names cell of an address is not kept from being a formula: %q", names)
	}
	row := rowsOf(t, dir, "csv/"+fileName(1, recs[1].Type)+".csv")[0]
	if row["summary"] != "'=1+1" || row["body"] != "'+15550100" || row["stored data"] == "" {
		t.Errorf("formula cells: %q %q", row["summary"], row["body"])
	}
	if got := strings.Split(row[escapedColumn], ";"); !slices.Contains(got, "summary") || !slices.Contains(got, "body") {
		t.Errorf("%s = %q", escapedColumn, got)
	}
}

// Each layout puts every field of a full record where the reader looks for it.
func TestLayoutValues(t *testing.T) {
	ptr := func(n int64) *int64 { return &n }
	yes, dur, lat := true, 61.5, 1.5
	for typ, tc := range map[string]struct {
		payload map[string]any
		want    []string
	}{
		message.Type: {message.Message{
			Channel: "sms", Direction: "in", Kind: "text", Subject: "S", Status: "received", Read: &yes,
			Participants: []message.Participant{{Role: "from", Address: "+15550100", Name: "Ann"}, {Role: "to", Address: "+15550101"}},
			Thread:       &message.Thread{ID: "7", Title: "Family"},
			Attachments:  []message.Attachment{{Name: "a.jpg", Mime: "image/jpeg", ArtifactID: "art1", ArtifactSHA256: strings.Repeat("ab12", 16)}, {SourceRef: "content://x"}},
		}.Payload(), []string{
			"sms", "in", "text", "from: Ann <+15550100>\nto: +15550101", "Family", "S",
			"a.jpg (image/jpeg), artifact art1, sha256 ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12\ncontent://x, no file linked (see the stored data)", "received", "yes",
		}},
		call.Type: {call.Call{
			Direction: "in", Outcome: "answered", Address: "+15550100", NameCached: "Ann", DurationS: &dur, Service: "gsm", Kind: "voice", Read: &yes,
		}.Payload(), []string{"in", "answered", "+15550100", "Ann", "61.5 s", "gsm", "voice", "yes"}},
		contact.Type: {contact.Contact{
			Names: &contact.Names{Given: "Ann", Family: "Example"}, Organization: &contact.Organization{Name: "Org", Title: "Boss"},
			Phones: []contact.Value{{Value: "+15550100", Label: "home"}, {Value: "+15550101"}}, Emails: []contact.Value{{Value: "a@example.com", Kind: "work"}},
			Addresses: []contact.Address{{Street: "1 Road", City: "Town", Label: "home"}}, Accounts: []contact.Account{{Type: "t", Name: "n"}},
			Birthday: "1990-01-02", URLs: []contact.Value{{Value: "http://example.com"}}, IMs: []contact.Value{{Value: "ann"}},
		}.Payload(), []string{
			"Ann Example", "home: +15550100\n+15550101", "work: a@example.com", "home: 1 Road Town", "Org, Boss", "t: n", "1990-01-02", "http://example.com", "ann",
		}},
		calendar.Type: {calendar.Event{
			Source: "android", Timing: calendar.TimingAllDay, Title: "T", Status: "confirmed", StartDate: "2026-01-02", EndDate: "2026-01-03",
			Location: &calendar.Location{Text: "Here", Latitude: &lat, Longitude: &lat}, Organizer: &calendar.Person{Address: "o@example.com"},
			Attendees: []calendar.Attendee{{Address: "a@example.com", Name: "Ann", Status: "accepted"}}, AttendeesTotal: ptr(1),
			Calendar: &calendar.CalendarRef{ID: "1", Title: "Home"}, Recurrence: &calendar.Recurrence{RRule: "FREQ=DAILY"},
		}.Payload(), []string{
			"T", "all_day", "2026-01-02", "2026-01-03", "Here (latitude 1.5, longitude 1.5)", "o@example.com", "accepted: Ann <a@example.com>", "confirmed", "Home", "FREQ=DAILY",
		}},
		media.Type: {media.Item{
			Source: "ios_photos", Kind: media.KindImage, Subtype: "live_photo", Path: "DCIM/100APPLE/IMG_1.HEIC", Name: "IMG_1.HEIC",
			OriginalName: "Holiday.HEIC", Size: ptr(9), Favorite: &yes, Hidden: new(bool), Trashed: &yes, CreatorApp: "com.example.camera", CameraMake: "Acme", CameraModel: "Phone 1",
			Location: &media.Location{Latitude: &lat, Longitude: &lat}, File: &media.File{ArtifactID: "art1", SHA256: strings.Repeat("ab12", 16)},
			Deleted: map[string]any{"source": "ZTRASHEDSTATE"},
		}.Payload(), []string{
			"iOS photo library", "IMG_1.HEIC\nat import: Holiday.HEIC", "image (live photo)", "DCIM/100APPLE/IMG_1.HEIC", "yes", "no", "yes", "latitude 1.5, longitude 1.5",
			"Acme Phone 1", "com.example.camera", "", "9", "artifact art1, sha256 ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12ab12",
		}},
		web.VisitType: {web.Visit{
			URL: "http://example.com", Browser: "chrome", Title: "T", Profile: "P", Referrer: &web.Referrer{URL: "http://r"},
		}.Payload(), []string{"http://example.com", "T", "chrome", "P", "http://r"}},
		web.SearchType: {web.Search{Term: "x y", Engine: "e", URL: "http://s", Browser: "chrome"}.Payload(), []string{"x y", "e", "http://s", "chrome"}},
		web.DownloadType: {web.Download{
			URL: "http://d", TargetPath: "/t", State: "complete", Mime: "a/b", TotalBytes: ptr(9), ReceivedBytes: ptr(4), Browser: "chrome",
		}.Payload(), []string{"http://d", "/t", "complete", "a/b", "4 of 9", "chrome"}},
	} {
		info, _ := records.LookupType(typ)
		b, err := json.Marshal(tc.payload)
		if err != nil {
			t.Fatal(err)
		}
		l := layoutOf(typ)
		got, err := l.values(info.PayloadVersion, b)
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		if len(l.fields) != len(got) || !slices.Equal(got, tc.want) {
			t.Errorf("%s %v:\n got %q\nwant %q", typ, l.fields, got, tc.want)
		}
	}
	if len(layouts) != len(typed) {
		t.Errorf("%d layouts, %d tested", len(layouts), len(typed))
	}
}

func FuzzCell(f *testing.F) {
	number := regexp.MustCompile(`\A-[0-9]+(\.[0-9]+)?\z`)
	for _, s := range []string{"", "=1", "-5", "-1.5", "-1.5+1", "-1.", "-5+1", "+1", "@x", "\t=1", "\r=1", "a\x00", "＝1", "\n=1", "\u3164", hostile} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c := cell(s)
		if c != "" && strings.ContainsRune("=+@\t\r\n", rune(c[0])) || strings.HasPrefix(c, "-") && !number.MatchString(c) {
			t.Errorf("cell(%q) = %q can run as a formula", s, c)
		}
		if strings.ContainsAny(c, "\x00\x1b\u202e\u3164") {
			t.Errorf("cell(%q) = %q holds a hidden character", s, c)
		}
	})
}

func FuzzRecordPage(f *testing.F) {
	f.Add(hostile, hostile)
	f.Add("'><style>", "<!--")
	f.Add("\u05d3 <b> 5", "\u0645 +1 \u202e5<b>")
	f.Fuzz(func(t *testing.T, a, b string) {
		var sb strings.Builder
		it := item{
			State: a, Summary: a, Body: b, Unreadable: b, Problems: []string{a}, Altered: []string{b}, Payload: b, Fields: []field{{"f", a}}, Source: []field{{"s", b}},
		}
		if err := templates.ExecuteTemplate(&sb, "record", it); err != nil {
			t.Fatal(err)
		}
		checkInert(t, "record", sb.String())
	})
}

// Whatever qualifies a record or the case is said in words, on the first page and next to the record.
func TestReportStates(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	conf := 50
	one := func(id, s string) []records.Record {
		return []records.Record{{Type: "note", ArtifactID: id, Summary: s, Payload: map[string]any{}}}
	}
	recordstest.Ingest(t, c, parser, []string{art.ID}, one(art.ID, "old run"))
	recordstest.Ingest(t, c, records.Parser{Name: parser.Name, Version: "2"}, []string{art.ID}, append(one(art.ID, "new run"), records.Record{
		Type: "note", ArtifactID: art.ID, Summary: "snap", Payload: map[string]any{"snapshot": map[string]any{"name": "s"}},
	}, records.Record{
		Type: "note", ArtifactID: art.ID, Summary: "rec", Deleted: true, Recovery: "carve", Confidence: &conf, Payload: map[string]any{},
	}))
	part := recordstest.AddIncompleteArtifact(t, c, "part.db", []byte("cut"))
	recordstest.Ingest(t, c, parser, []string{part.ID}, one(part.ID, "partial"))
	job := artparse.JobStart{AnalysisID: "an", Job: 1, Parser: artparse.AuditParser{Name: "p", Version: "1"}, Bundle: map[string]artparse.BundleMember{"main": {ArtifactID: art.ID, LogicalPath: "/x/y.db"}}}
	for _, e := range []struct {
		action  string
		details map[string]any
	}{
		{artparse.ActionParseJobStart, job.Details()},
		{artparse.ActionParseJobEnd, artparse.JobEnd{AnalysisID: "an", Job: 1, Outcome: "unparsed", Reason: "unsupported-schema"}.Details()},
		{artparse.ActionParseJobStart, artparse.JobStart{AnalysisID: "an", Job: 2}.Details()},
	} {
		if _, err := c.Audit.Append(e.action, "", e.details); err != nil {
			t.Fatal(err)
		}
	}
	dir, _ := mustCreate(t, c, Options{Filter: records.Filter{IncludeSuperseded: true}, FilterText: []string{"--all-runs true"}})
	states := map[string]string{}
	newRun := ""
	for _, r := range rowsOf(t, dir, "csv/other-01-note.csv") {
		states[r["summary"]] = r["state"]
		if r["summary"] == "new run" {
			newRun = r["ingest"]
		}
		if r["payload version"] != "1" {
			t.Errorf("payload version %q", r["payload version"])
		}
	}
	for s, want := range map[string]string{
		"old run": "superseded by a later run", "new run": "live", "snap": "from a snapshot", "partial": "from an incomplete artifact",
		"rec": "deleted; recovered (method carve, confidence 50 of 100)",
	} {
		if states[s] != want {
			t.Errorf("state of %q is %q, want %q", s, states[s], want)
		}
	}
	for _, r := range rowsOf(t, dir, "csv/other-01-note.csv") {
		want := noneRecorded
		if r["summary"] == "old run" {
			want = newRun
		}
		if r["superseded by"] != want || r["ingest outcome"] != "complete" {
			t.Errorf("%q: superseded by %q, want %q; ingest outcome %q", r["summary"], r["superseded by"], want, r["ingest outcome"])
		}
	}
	jobs := rowsOf(t, dir, "csv/jobs.csv")
	if len(jobs) != 2 || jobs[0]["outcome"] != "unparsed" || jobs[0]["reason"] != "unsupported-schema" || jobs[1]["outcome"] != notFinished {
		t.Errorf("parse jobs: %v", jobs)
	}
	first := read(t, dir, "report.html")
	for _, want := range []string{"Artifact " + part.ID, "2 did not end complete", "--all-runs true", "unparsed: 1"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first page lacks %q", want)
		}
	}
	// the default filter leaves the superseded record out and says so
	dir, res := mustCreate(t, c, Options{})
	if first := read(t, dir, "report.html"); res.Records != 4 || !strings.Contains(first, "1 of 5 stored") {
		t.Errorf("%d records; the first page must say that 1 of 5 is left out", res.Records)
	}
}

// A payload the layout cannot read is named and kept.
func TestItemUnreadablePayloadIsKept(t *testing.T) {
	it := itemOf(records.Full{Row: records.Row{ID: 1, Type: "message", PayloadV: 99}, Payload: []byte(`{"x":1}`)})
	if it.Unreadable == "" || it.Payload != `{"x":1}` || len(it.Fields) != len(layoutOf("message").fields) {
		t.Errorf("%+v", it)
	}
	if len(it.row()) != len(recordCols)+len(it.Fields)+len(sourceNames)+len(recordEndCols) {
		t.Error("the row does not match the columns")
	}
}

func TestReportVerifyResult(t *testing.T) {
	c := recordstest.NewCase(t)
	ok, bad := evidence.VerifyReport{ArtifactsChecked: 3, Notices: []string{"a notice"}}, evidence.VerifyReport{}
	for i := range maxFindings + 5 {
		bad.AddProblem("problem %d", i)
	}
	dir, _ := mustCreate(t, c, Options{Verify: &ok})
	if h := read(t, dir, "report.html"); !strings.Contains(h, "no problem found: 3 artifacts") || !strings.Contains(h, "a notice") {
		t.Error("a clean check is not reported")
	}
	dir, _ = mustCreate(t, c, Options{Verify: &bad})
	h := read(t, dir, "report.html")
	if !strings.Contains(h, "THE INTEGRITY CHECK FAILED: 205 problem(s)") || !strings.Contains(h, "problem 199") || !strings.Contains(h, "5 more not listed here") {
		t.Error("a failed check is not reported whole")
	}
}

// An empty case, or a filter that matches nothing, gives a valid report that says what that means.
func TestReportEmpty(t *testing.T) {
	c := recordstest.NewCase(t)
	dir, res := mustCreate(t, c, Options{})
	h := read(t, dir, "report.html")
	checkInert(t, "report.html", h)
	if res.Records != 0 || !strings.Contains(h, "it does not say the device held none") || !strings.Contains(h, "the audit log holds no parse job") {
		t.Error("the empty report does not say what it means")
	}
}

func TestReportSumsAndCustody(t *testing.T) {
	c := recordstest.NewCase(t)
	recordstest.AddArtifact(t, c, "a.db", []byte("abc"))
	recordstest.AddIncompleteArtifact(t, c, "b.db", []byte("ab"))
	before := tree(t, c.Dir)
	dir, res := mustCreate(t, c, Options{})
	after := tree(t, c.Dir)
	for rel, sum := range before {
		if rel != "audit.jsonl" && after[rel] != sum {
			t.Errorf("case file %s changed", rel)
		}
	}
	if !maps.EqualFunc(before, after, func(string, string) bool { return true }) {
		t.Error("the case has other files than before")
	}
	files := tree(t, dir)
	sums := read(t, dir, sumsName)
	if files[sumsName] != res.SumsSHA256 || len(files) != res.Files || strings.Count(sums, "\n") != len(files)-1 {
		t.Errorf("%d files, result %+v", len(files), res)
	}
	for rel, sum := range files {
		if rel != sumsName && !strings.Contains(sums, sum+"  "+rel+"\n") {
			t.Errorf("%s is not in the hash list with its hash", rel)
		}
	}
	man, _ := c.Manifest()
	arts := rowsOf(t, dir, "csv/artifacts.csv")
	if len(arts) != len(man) {
		t.Fatalf("%d artifacts, want %d", len(arts), len(man))
	}
	for i, m := range man {
		if arts[i]["id"] != m.ID || arts[i]["sha256"] != m.SHA256 || arts[i]["md5"] != m.MD5 || m.Incomplete != strings.HasPrefix(arts[i]["state"], "INCOMPLETE") {
			t.Errorf("artifact row %v", arts[i])
		}
	}
	es, _ := c.ReadAudit()
	log := rowsOf(t, dir, "csv/audit.csv")
	if len(log) != len(es)-1 { // all but the entry that closes the report
		t.Fatalf("%d audit rows of %d entries", len(log), len(es))
	}
	for i, r := range log {
		if r["hash"] != es[i].Hash || r["entry"] != strconv.FormatInt(es[i].Seq, 10) || r["action"] != es[i].Action {
			t.Errorf("audit row %v", r)
		}
	}
	if got := auditActions(t, c); !slices.Equal(got, []string{ActionCreate, ActionDone}) {
		t.Errorf("audit: %v", got)
	}
	if es[len(es)-1].Details["sums_sha256"] != res.SumsSHA256 {
		t.Error("the closing entry does not hold the hash of the list")
	}
	if rep, err := c.Verify(); err != nil || !rep.OK() {
		t.Errorf("verify after the report: %v %v", rep.Problems, err)
	}
}

type failing struct{ io.WriteCloser }

func (failing) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// A report that does not finish is marked, the audit log says so, and nothing looks whole.
func TestReportFailureIsMarked(t *testing.T) {
	setup := func(t *testing.T) (*evidence.Case, string) {
		c := recordstest.NewCase(t)
		art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
		recordstest.Ingest(t, c, parser, []string{art.ID}, recordstest.Records(art.ID, 30, 1))
		return c, filepath.Join(t.TempDir(), "report")
	}
	check := func(t *testing.T, c *evidence.Case, dir string, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("no error")
		}
		if got := read(t, dir, markName); got != markText {
			t.Errorf("mark: %q", got)
		}
		if _, err := os.Stat(filepath.Join(dir, sumsName)); err == nil {
			t.Error("an unfinished report has a hash list")
		}
		if got := auditActions(t, c); !slices.Equal(got, []string{ActionCreate, ActionFailed}) {
			t.Errorf("audit: %v", got)
		}
		if err := os.RemoveAll(dir); err != nil { // fails on Windows when a file was left open
			t.Errorf("a file was left open: %v", err)
		}
	}
	for _, at := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprintf("write error in file %d", at), func(t *testing.T) {
			c, dir := setup(t)
			n := 0
			_, err := Create(ctx, c, dir, Options{Created: created, open: func(name string) (io.WriteCloser, error) {
				w, err := createExclusive(name)
				if n++; n == at {
					return failing{w}, err
				}
				return w, err
			}})
			check(t, c, dir, err)
		})
	}
	t.Run("cancelled half way", func(t *testing.T) {
		c, dir := setup(t)
		cctx, cancel := context.WithCancel(ctx)
		n := 0
		_, err := Create(cctx, c, dir, Options{Created: created, open: func(name string) (io.WriteCloser, error) {
			if n++; n == 3 {
				cancel()
			}
			return createExclusive(name)
		}})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
		check(t, c, dir, err)
	})
}

func TestReportRefusals(t *testing.T) {
	c := recordstest.NewCase(t)
	if _, err := Create(ctx, c, filepath.Join(c.Dir, "report"), Options{Created: created}); !errors.Is(err, ErrInsideCase) {
		t.Errorf("inside the case: %v", err)
	}
	if got := auditActions(t, c); len(got) != 0 {
		t.Errorf("a refusal was audited as an act: %v", got)
	}
	dir := t.TempDir() // exists
	if _, err := Create(ctx, c, dir, Options{Created: created}); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing folder: %v", err)
	}
	if left := tree(t, dir); len(left) != 0 {
		t.Errorf("files written into an existing folder: %v", left)
	}
	// an audit log that takes no entry: nothing is written
	if err := c.Audit.Close(); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(t.TempDir(), "report")
	if _, err := Create(ctx, c, dir, Options{Created: created}); err == nil {
		t.Error("a report without an audit entry")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder was made before the audit entry")
	}
}

// A type name of a hostile database is no path and no two of them share a file.
func TestFileName(t *testing.T) {
	a, b := fileName(7, "../../evil<script>"), fileName(8, "../../evil<script|")
	if a != "other-08-------evil-script-" || b != "other-09-------evil-script-" {
		t.Errorf("%q and %q", a, b)
	}
	if got := fileName(3, "message"); got != "message" {
		t.Error(got)
	}
}

func TestFolderRefusesNames(t *testing.T) {
	f, err := newFolder(filepath.Join(t.TempDir(), "r"), createExclusive)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"../x", "/x", "a/../../x", `a\x`, "", "./x"} {
		if o, err := f.create(rel); err == nil {
			_ = o.Close()
			t.Errorf("%q was created", rel)
		}
	}
	if o, err := f.create("a/x"); err != nil || o.Close() != nil {
		t.Fatal(err)
	}
	if _, err := f.create("a/x"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second file of one name: %v", err)
	}
}

// Two reports of one state differ only in what the first report's own audit entries add.
func TestReportDeterministic(t *testing.T) {
	c := recordstest.NewCase(t)
	art := recordstest.AddArtifact(t, c, "a.db", make([]byte, 1<<20))
	recordstest.Ingest(t, c, parser, []string{art.ID}, recordstest.Records(art.ID, 50, 1))
	a, _ := mustCreate(t, c, Options{})
	b, _ := mustCreate(t, c, Options{})
	fa, fb := tree(t, a), tree(t, b)
	for rel := range fa {
		own := rel == "report.html" || rel == sumsName || strings.Contains(rel, "audit")
		if !own && fa[rel] != fb[rel] {
			t.Errorf("%s differs", rel)
		}
	}
	if len(fa) != len(fb) {
		t.Errorf("%d files, then %d", len(fa), len(fb))
	}
}

func TestCount(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -5: "-5", -1000: "-1,000", -100: "-100"} {
		if got := count(n); got != want {
			t.Errorf("count(%d) = %q, want %q", n, got, want)
		}
	}
}

// A photo without a position or a linked file says so, with the reason the parser gives; what is not known is left empty.
func TestPhotoWithoutPositionOrFile(t *testing.T) {
	b, err := json.Marshal(media.Item{Source: "android_gallery", Kind: media.KindVideo, Path: "/a.mp4", Raw: map[string]any{"location_state": "not-indexed", "file_state": "missing"}}.Payload())
	if err != nil {
		t.Fatal(err)
	}
	got, err := layoutOf(media.Type).values(media.PayloadVersion, b)
	want := []string{"Android gallery", "", "video", "/a.mp4", "", "", "", "none (the gallery does not store positions)", "", "", "", "", "no file linked (the case holds no file at this path)"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v\n got %q\nwant %q", err, got, want)
	}
	yes := true
	b, err = json.Marshal(media.Item{
		Source: "android_gallery", Kind: media.KindImage, Path: "/a.jpg", Hidden: &yes, File: &media.File{ArtifactID: "art1", SHA256: strings.Repeat("ab", 32)},
		Raw: map[string]any{"file_state": "linked", "file_incomplete": true, "store_state": "successor-from-another-source"},
	}.Payload())
	if err != nil {
		t.Fatal(err)
	}
	got, err = layoutOf(media.Type).values(media.PayloadVersion, b)
	want = []string{
		"Android gallery", "", "image", "/a.jpg\nfrom the gallery database that Android 11 replaced; the case holds the newer one from another source", "",
		"yes (the gallery does not index it as a photo)", "", "", "", "", "", "", "artifact art1 (incomplete: only a part of the file was copied), sha256 " + strings.Repeat("ab", 32),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v\n got %q\nwant %q", err, got, want)
	}
}

// What a photo file states about itself is told apart from what a gallery says, and a second position is not passed over.
func TestPhotoFileIsNamedAsTheSource(t *testing.T) {
	lat := 1.5
	for _, c := range []struct {
		item  media.Item
		where string
	}{
		{media.Item{Raw: map[string]any{"location_state": "none-in-file"}}, "none (the file states none)"},
		{media.Item{Raw: map[string]any{"location_state": "unknown-damaged"}}, "none (not known: a part of the file could not be read)"},
		{
			media.Item{Location: &media.Location{Latitude: &lat, Longitude: &lat}, Raw: map[string]any{"gps_status": "V"}},
			"latitude 1.5, longitude 1.5\nthe file marks this position as not measured (GPS status V)",
		},
		{
			media.Item{Location: &media.Location{Latitude: &lat, Longitude: &lat}, Raw: map[string]any{"location_conflict": true}},
			"latitude 1.5, longitude 1.5\nthe file also states another position: see the stored data",
		},
	} {
		c.item.Source, c.item.Kind = "file", media.KindImage
		b, err := json.Marshal(c.item.Payload())
		if err != nil {
			t.Fatal(err)
		}
		got, err := layoutOf(media.Type).values(media.PayloadVersion, b)
		if err != nil || got[0] != "the file itself" || got[7] != c.where {
			t.Errorf("%v: source %q, position %q, want %q", err, got[0], got[7], c.where)
		}
	}
}
