package present

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/recordtypes/web"
	"github.com/rbenzing/minutiae/internal/safetext"
)

// Text the parsers cut or altered is named next to the record, whatever the type and wherever the mark is.
func TestAlterations(t *testing.T) {
	for in, want := range map[string][]string{
		`{}`: nil,
		`{"body_truncated":true,"body_total_bytes":4194304,"body_flags":["truncated"]}`:                                       {"body cut: 4194304 bytes in the source"},
		`{"body_truncated":false,"attendees_total":3}`:                                                                        nil,
		`{"body_flags":["invalid_utf8","truncated"]}`:                                                                         {"body cut and altered"},
		`{"attendees_truncated":true,"attendees_total":900}`:                                                                  {"attendees cut: 900 in the source"},
		`{"truncated_fields":["location","title"],"raw":{"text_flags":"note,title"}}`:                                         {"location cut", "note altered or cut", "title cut, perhaps also altered"},
		`{"raw":{"text_flags":["title","url"],"url_truncated":true,"url_total_bytes":70000,"title_total_bytes":9}}`:           {"title cut, perhaps also altered: 9 bytes in the source", "url cut, perhaps also altered: 70000 bytes in the source"},
		`{"body_truncated":true,"body_total_bytes":9,"body_flags":["nul","truncated"]}`:                                       {"body cut and altered: 9 bytes in the source"},
		`{"raw":{"members_cut":true,"members_total":1001}}`:                                                                   {"members cut: 1001 in the source"},
		`{"raw":{"number_flags":["invalid_utf8"],"attach_path_flags":"truncated","parts":[{"value_flags":"nul,truncated"}]}}`: {"attach_path cut", "number altered", "parts[0].value cut and altered"},
		`{"raw":{"row_flags":["bad_serial"],"value_flags":"trailing-bytes","data_flags":3,"blob_flags":"","x_flags":[]}}`:     nil,
		`{"raw":{"total_bytes":5,"list":[{"name_total_bytes":7}]}}`:                                                           {"list[0].name cut: 7 bytes in the source"},
	} {
		if got := alterations([]byte(in)); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", in, got, want)
		}
	}
	m := map[string]any{}
	for i := range maxAlterations + 3 {
		m["f"+strconv.Itoa(1000+i)+"_truncated"] = true
	}
	b, _ := json.Marshal(m)
	if got := alterations(b); len(got) != maxAlterations+1 || got[maxAlterations] != "3 more: see the stored data" {
		t.Errorf("%d entries, the last %q", len(got), got[len(got)-1])
	}
	it := ItemOf(records.Full{Row: records.Row{Type: "note"}, Payload: []byte(`{"body_truncated":true}`)})
	var page strings.Builder
	if err := Templates().ExecuteTemplate(&page, "record", it); err != nil || !strings.Contains(page.String(), "body cut") {
		t.Errorf("the page does not say that the body is cut: %v", err)
	}
	if !slices.Contains(it.Altered, "body cut") {
		t.Error("the table does not say that the body is cut")
	}
}

// A list of image offsets the reader cut is never printed as if it were whole.
func TestImageOffsetsSayTheyAreCut(t *testing.T) {
	o := records.OffsetInfo{
		Image: []records.ImageExtent{{ImageOffset: 5, Length: 2}, {Hole: true, Length: 3}},
		Hops:  []records.OffsetHop{{Total: 300, Truncated: true}},
	}
	if got := imageOffsets(o); got != "5+2\nhole of 3 bytes\n300 in all, only the first 2 are listed" {
		t.Errorf("%q", got)
	}
	o.Hops[0] = records.OffsetHop{Total: 2}
	if got := imageOffsets(o); got != "5+2\nhole of 3 bytes" {
		t.Errorf("%q", got)
	}
}

// In right-to-left text a browser would show +1555 as 1555+, turn the groups of a number around and tear 5th apart, so
// these stand in a part that reads left to right; what it shows right is left alone. The order of these lines was measured
// in a browser.
func TestNumbersKeepTheirOrderInRightToLeftText(t *testing.T) {
	for in, want := range map[string]string{ // [a part], [a part]rtl and [a part]ltr with that mark
		"":              "",
		"to: +15550100": "to: +15550100", // left to right already
		// signs
		"דני: +15550000001":        "דני: [+15550000001]",
		"מ +500, מ +900":           "מ [+500], מ [+900]",
		"חום -5 או ב-7":            "חום [-5] או ב-7",
		"יתרה -₪50 (-5 מעלות)":     "יתרה [-₪50] ([-5] מעלות)",
		"יתרה:-500":                "יתרה:[-500]",
		"*100# קוד":                "[*100#] קוד",
		"اطلب ##002# او #100":      "اطلب [##002#] او [#100]",
		"السعر $5 او 50% او ٥٠٪":   "السعر [$5] او [50%] او [٥٠٪]",
		"קובץ /sdcard/x שלח @dani": "קובץ [/sdcard/x] שלח [@dani]",
		// numbers with spaces between them
		"דני 055 123-4567 (בית)":      "דני [055 123-4567] (בית)",
		"דני (055) 123-4567.":         "דני [(055) 123-4567].",
		"דני (+1 (555) 010-0001)":     "דני ([+1 (555) 010-0001])",
		"דני 055 123 4567 10:30":      "דני [055 123 4567 10:30]",
		"דני 055 123 4567, 24/7":      "דני [055 123 4567], 24/7",
		"דני 055 1234567/055 7654321": "דני [055 1234567/055 7654321]",
		"א 02-01-2026 055 123.4567":   "א [02-01-2026 055 123.4567]",
		"א 4580 1234 5678 0123":       "א [4580 1234 5678 0123]",
		"מחיר 100 000₪ או ₪100 000":   "מחיר [100 000₪] או [₪100 000]",
		"المبلغ 10 000 000,50":        "المبلغ [10 000 000,50]",
		"محمد +964 770 123 0456":      "محمد [+964 770 123 0456]",
		"محمد ٠٥٥ ١٢٣-٤٥٦٧":           "محمد [٠٥٥ ١٢٣-٤٥٦٧]",
		"א 1 2 3":                     "א [1 2 3]",
		// a pair of coordinates is one part, another list with commas is left to the browser
		"מיקום 32.0853, 34.7818":              "מיקום [32.0853, 34.7818]",
		"מיקום (32.0853, -34.7818), דני":      "מיקום ([32.0853, -34.7818]), דני",
		"מיקום -32.0853°, 34.7818° (בית)":     "מיקום [-32.0853°, 34.7818°] (בית)",
		"موقع 32.0853, 34.7818 هنا":           "موقع [32.0853, 34.7818] هنا",
		"At חיפה 32.0853, 34.7818":            "At חיפה [32.0853, 34.7818]rtl",
		"מחיר 12.50, 3 ילדים":                 "מחיר 12.50, 3 ילדים",
		"חיפה (latitude 32.5, longitude -34)": "חיפה (latitude 32.5, longitude -34)",
		// a hyphen after a letter of the Arabic script, the signs that are such letters included
		"محمد 2026-01-02":       "محمد [2026-01-02]",
		"محمد +٢٠١٢ <b>":        "محمد [+٢٠١٢] <b>",
		"1447 هـ 2026-01-02":    "1447 هـ [2026-01-02]",
		"هل هذا Ali؟ +15550100": "هل هذا Ali؟ [+15550100]",
		"هل Ali؛ +1 او Ali۔ +2": "هل Ali؛ [+1] او Ali۔ [+2]",
		// numbers with Latin letters or Latin text after them
		"כתובת 221B Baker Street 5, דני": "כתובת [221B Baker Street 5], דני",
		"תאריך 2 Jan 2026, 5 kg":         "תאריך [2 Jan 2026, 5 kg]",
		"ב 10:00AM - 11:00AM":            "ב [10:00AM - 11:00AM]",
		"קובץ 20260102-WA1.jpg כאן":      "קובץ [20260102-WA1.jpg] כאן",
		// a code of safetext
		"محمد \u202eevil one": `محمد [\u202eevil one]`,
		"محمد\u202e, 5":       `محمد[\u202e], 5`,
		// in a line that runs left to right a part keeps its place
		"Loan: דני +500, יוסי 900": "Loan: דני [+500]rtl, יוסי 900",
		"I told אבא @dani took it": "I told אבא [@dani took it]ltr",
		"at אבא 221B Baker, דני 5": "at אבא [221B Baker]ltr, דני 5",
		"Ali ٠١٢-٣٤ محمد":          "Ali [٠١٢-٣٤] محمد",
		// and a component of a path stays behind the folder before it
		"https://x.test/כתבה/12345":     "https://x.test/כתבה[/12345]ltr",
		"/sdcard/תמונות/20260102 (דני)": "/sdcard/תמונות[/20260102]ltr (דני)",
		`C:\תמונות\2026\5`:              `C:\תמונות[\2026\5]ltr`,
		"a דני\u202e5":                  `a דני[\u202e5]rtl`,
		"a דני /5":                      "a דני [/5]rtl",
		"a\n+5 שלום\nb שלום +5":         "a\n[+5] שלום\nb שלום [+5]rtl",
		// a browser shows these right
		"דני 500, יוסי 900":              "דני 500, יוסי 900",
		"מחיר 1,234 או 50% או $5 או ₪7!": "מחיר 1,234 או 50% או $5 או ₪7!",
		"דני ±5 או 5‰":                   "דני ±5 או 5‰",
		"בין 10:00 - 12:00 (2 ילדים)":    "בין 10:00 - 12:00 (2 ילדים)",
		"חג 2026-01-02":                  "חג 2026-01-02",
		"السعر ٣٫٥ او ٣،٥ او 3،5":        "السعر ٣٫٥ او ٣،٥ او 3،5",
		"السعر ١٬٢٣٤ او ١، ٢":            "السعر ١٬٢٣٤ او ١، ٢",
		"שלום dani83 +5":                 "שלום dani83 +5",
		"שלי iPhone 12 Pro":              "שלי iPhone 12 Pro",
		"שלום https://x.test/p/123":      "שלום https://x.test/p/123",
		"+5 to דני 6":                    "+5 to דני 6",
		"5th Avenue, דני":                "5th Avenue, דני",
		"ߊ ߁߂-5":                         "ߊ ߁߂-5", // digits written right to left
	} {
		var b strings.Builder
		for _, r := range runs(in) {
			if r.LTR {
				r.Text = "[" + r.Text + "]" + r.Mark
			}
			b.WriteString(r.Text)
		}
		if got := b.String(); got != want {
			t.Errorf("%q:\n got %s\nwant %s", in, got, want)
		}
	}
	var b strings.Builder
	want := `<bdi>a <bdo dir="ltr">٠-١</bdo> א <span class="rtl"><bdo dir="ltr">&#43;6</bdo></span>&lt;</bdi>`
	if err := Templates().ExecuteTemplate(&b, "inline", "a ٠-١ א +6<"); err != nil || b.String() != want {
		t.Errorf("%v\n got %s\nwant %s", err, b.String(), want)
	}
}

// A string of the stored data with right-to-left text is a text of its own: it cannot move the names and values around it.
func TestStoredDataKeepsItsOrder(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"b"}`: `{"a":"b"}`,
		`{"body":"דני +1","date":1,"name":"יוסי"}`: `{"body":"<bdi>דני <bdo dir="ltr">+1</bdo></bdi>","date":1,"name":"<bdi>יוסי</bdi>"}`,
		`["a\"א","\\","ב"]`:                        `["<bdi>a\"א</bdi>","\\","<bdi>ב</bdi>"]`,
		`"א`:                                       `"<bdi>א</bdi>`,
		`א"`:                                       `א"`,
		`"\`:                                       `"\`,
	} {
		var b strings.Builder
		if err := Templates().ExecuteTemplate(&b, "json", in); err != nil {
			t.Fatal(err)
		}
		if got := strings.NewReplacer("&#34;", `"`, "&#43;", "+").Replace(b.String()); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

// Each layout puts every field of a full record where the reader looks for it.
func TestLayoutValues(t *testing.T) {
	tested := 0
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
		tested++
		info, _ := records.LookupType(typ)
		b, err := json.Marshal(tc.payload)
		if err != nil {
			t.Fatal(err)
		}
		l := LayoutOf(typ)
		got, err := l.values(info.PayloadVersion, b)
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		if len(l.Fields) != len(got) || !slices.Equal(got, tc.want) {
			t.Errorf("%s %v:\n got %q\nwant %q", typ, l.Fields, got, tc.want)
		}
	}
	if len(layouts) != tested {
		t.Errorf("%d layouts, %d tested", len(layouts), tested)
	}
}

// A payload the layout cannot read is named and kept.
func TestItemUnreadablePayloadIsKept(t *testing.T) {
	it := ItemOf(records.Full{Row: records.Row{ID: 1, Type: "message", PayloadV: 99}, Payload: []byte(`{"x":1}`)})
	if it.Unreadable == "" || it.Payload != `{"x":1}` || len(it.Fields) != len(LayoutOf("message").Fields) {
		t.Errorf("%+v", it)
	}
}

func TestCount(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -5: "-5", -1000: "-1,000", -100: "-100"} {
		if got := Count(n); got != want {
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
	got, err := LayoutOf(media.Type).values(media.PayloadVersion, b)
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
	got, err = LayoutOf(media.Type).values(media.PayloadVersion, b)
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
		got, err := LayoutOf(media.Type).values(media.PayloadVersion, b)
		if err != nil || got[0] != "the file itself" || got[7] != c.where {
			t.Errorf("%v: source %q, position %q, want %q", err, got[0], got[7], c.where)
		}
	}
}

// Splitting a text for display loses and changes nothing.
func FuzzRuns(f *testing.F) {
	for _, s := range []string{"", `{"a":"א\"+1","b":"c\\"}`, "דני +1 (2) 3", "م\x00م 5", "<b>\x00\u202e</b> +1 \xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var b strings.Builder
		for _, r := range runs(s) {
			b.WriteString(r.Text)
		}
		if b.String() != safetext.Document(s) {
			t.Errorf("runs(%q) joined are %q", s, b.String())
		}
		b.Reset()
		for _, p := range jsonParts(s) {
			b.WriteString(p.Text)
		}
		if b.String() != s {
			t.Errorf("jsonParts(%q) joined are %q", s, b.String())
		}
	})
}
