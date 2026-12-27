package present

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/recordtypes/calendar"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/contact"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
	"github.com/rbenzing/minutiae/internal/recordtypes/web"
)

// A Layout names the fields of one record type that a reader wants first. It never decides what is shown: every record
// also carries its whole payload, so a field without a column is not lost.
type Layout struct {
	Title  string
	Fields []string
	// values are the values of Fields, "" where the source says nothing.
	values func(payloadV int, payload []byte) ([]string, error)
}

var layouts = map[string]Layout{
	message.Type: {"Messages", []string{"app", "direction", "kind", "people", "conversation", "subject", "attachments", "status", "read"}, messageValues},
	call.Type:    {"Calls", []string{"direction", "outcome", "address", "name", "duration", "service", "kind", "read"}, callValues},
	contact.Type: {"Contacts", []string{"name", "phones", "emails", "addresses", "organization", "accounts", "birthday", "urls", "handles"}, contactValues},
	calendar.Type: {"Calendar", []string{
		"title", "timing", "start date", "end date", "location", "organizer", "attendees", "status", "calendar", "recurrence",
	}, calendarValues},
	media.Type: {"Photos and videos", []string{
		"source", "name", "kind", "path", "in the trash", "hidden", "favorite", "position", "camera", "creator app", "album", "bytes", "file",
	}, mediaValues},
	web.VisitType:    {"Web visits", []string{"url", "title", "browser", "profile", "referrer"}, visitValues},
	web.SearchType:   {"Web searches", []string{"term", "engine", "url", "browser"}, searchValues},
	web.DownloadType: {"Downloads", []string{"url", "target path", "download state", "mime type", "bytes", "browser"}, downloadValues},
}

// LayoutOf is the layout of a record type; a type without one has no fields of its own (summary, body and payload say
// everything).
func LayoutOf(typ string) Layout {
	if l, ok := layouts[typ]; ok {
		return l
	}
	return Layout{Title: "Records of type " + typ}
}

// HasLayout reports whether the type has fields of its own.
func HasLayout(typ string) bool {
	_, ok := layouts[typ]
	return ok
}

// TypeOrder puts the types with a layout first, in the order a reader looks for them, then the others by name.
func TypeOrder(a, b string) int {
	order := []string{message.Type, call.Type, contact.Type, calendar.Type, media.Type, web.VisitType, web.SearchType, web.DownloadType}
	rank := func(s string) int {
		if i := slices.Index(order, s); i >= 0 {
			return i
		}
		return len(order)
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
}

func messageValues(v int, p []byte) ([]string, error) {
	m, err := message.Decode(v, p)
	if err != nil {
		return nil, err
	}
	people := joined(m.Participants, func(x message.Participant) string { return labelled(x.Role, person(x.Name, x.Address)) })
	if m.ParticipantsUnknown {
		people = strings.TrimPrefix(people+"\nnot known for this message", "\n")
	}
	thread := ""
	if m.Thread != nil {
		thread = cmp.Or(m.Thread.Title, m.Thread.ID)
	}
	files := joined(m.Attachments, func(x message.Attachment) string {
		s := cmp.Or(x.Name, x.SourceRef, "unnamed")
		if x.Mime != "" {
			s += " (" + x.Mime + ")"
		}
		if x.ArtifactID == "" { // not looked up, not found or not decided: the typed data does not say which
			return s + ", no file linked (see the stored data)"
		}
		s += ", artifact " + x.ArtifactID
		if x.ArtifactSHA256 != "" {
			s += ", sha256 " + x.ArtifactSHA256
		}
		return s
	})
	return []string{m.Channel, m.Direction, m.Kind, people, thread, m.Subject, files, m.Status, yesNo(m.Read)}, nil
}

func callValues(v int, p []byte) ([]string, error) {
	c, err := call.Decode(v, p)
	if err != nil {
		return nil, err
	}
	return []string{
		c.Direction, c.Outcome, cmp.Or(c.Address, c.AddressPresentation), c.NameCached, seconds(c.DurationS), c.Service, c.Kind, yesNo(c.Read),
	}, nil
}

func contactValues(v int, p []byte) ([]string, error) {
	c, err := contact.Decode(v, p)
	if err != nil {
		return nil, err
	}
	name, org := c.DisplayName, ""
	if n := c.Names; name == "" && n != nil {
		name = spaced(n.Prefix, n.Given, n.Middle, n.Family, n.Suffix)
		name = cmp.Or(name, n.Nickname)
	}
	if o := c.Organization; o != nil {
		org = strings.Join(slices.DeleteFunc([]string{o.Name, o.Department, o.Title}, func(s string) bool { return s == "" }), ", ")
	}
	value := func(x contact.Value) string { return labelled(cmp.Or(x.Label, x.Kind), x.Value) }
	return []string{
		name, joined(c.Phones, value), joined(c.Emails, value),
		joined(c.Addresses, func(x contact.Address) string {
			return labelled(x.Label, cmp.Or(x.Formatted, spaced(x.Street, x.City, x.Region, x.Postcode, x.Country)))
		}),
		org, joined(c.Accounts, func(x contact.Account) string { return labelled(x.Type, x.Name) }), c.Birthday,
		joined(c.URLs, value), joined(c.IMs, value),
	}, nil
}

func calendarValues(v int, p []byte) ([]string, error) {
	e, err := calendar.Decode(v, p)
	if err != nil {
		return nil, err
	}
	where, organizer, cal, rec := "", "", "", ""
	if l := e.Location; l != nil {
		where = spaced(l.Text, l.Address)
		if l.Latitude != nil && l.Longitude != nil {
			where = spaced(where, fmt.Sprintf("(latitude %v, longitude %v)", *l.Latitude, *l.Longitude))
		}
	}
	if o := e.Organizer; o != nil {
		organizer = person(o.Name, o.Address)
	}
	if c := e.Calendar; c != nil {
		cal = cmp.Or(c.Title, c.ID)
	}
	if r := e.Recurrence; r != nil {
		rec = spaced(r.RRule, r.RDate)
		if rec == "" {
			rec = "repeats (the rule is in the stored data)"
		}
	}
	people := joined(e.Attendees, func(x calendar.Attendee) string { return labelled(x.Status, person(x.Name, x.Address)) })
	if e.AttendeesTruncated {
		people += "\nthe list is cut: the stored data says how many there are"
	}
	return []string{e.Title, e.Timing, e.StartDate, e.EndDate, where, organizer, people, e.Status, cal, rec}, nil
}

// noFile is what the raw.file_state of a photo without a linked file means.
var noFile = map[string]string{
	"missing":              "the case holds no file at this path",
	"other-source":         "the file at this path is from another device or acquisition",
	"ambiguous":            "several files are at this path",
	"user-undecided":       "the file at this path may be another user's",
	"not-searchable":       "the stored path cannot be searched for",
	"no-path":              "no path is stored",
	"not-joined-recovered": "not looked for: the record is recovered",
}

// noPosition is what the raw.location_state of a photo without a position means.
var noPosition = map[string]string{
	"none-in-file":    "the file states none",
	"unknown-damaged": "not known: a part of the file could not be read",
	"none-recorded":   "the gallery holds none",
	"not-indexed":     "the gallery does not store positions",
}

func mediaValues(v int, p []byte) ([]string, error) {
	i, err := media.Decode(v, p)
	if err != nil {
		return nil, err
	}
	state := func(key string) string { s, _ := i.Raw[key].(string); return s }
	name, kind, size := i.Name, i.Kind, ""
	if i.OriginalName != "" && i.OriginalName != i.Name {
		name = strings.TrimPrefix(name+"\nat import: "+i.OriginalName, "\n")
	}
	if i.Subtype != "" {
		kind += " (" + strings.ReplaceAll(i.Subtype, "_", " ") + ")"
	}
	if i.Size != nil {
		size = strconv.FormatInt(*i.Size, 10)
	}
	where := ""
	switch l := i.Location; {
	case l != nil:
		where = locations.Coordinates(locations.Location{Latitude: l.Latitude, Longitude: l.Longitude, State: l.State})
	case state("location_state") != "":
		where = "none (" + cmp.Or(noPosition[state("location_state")], state("location_state")) + ")"
	}
	if i.Raw["location_conflict"] == true {
		where += "\nthe file also states another position: see the stored data"
	}
	if l := i.Location; l != nil && state("gps_status") == "V" {
		where += "\nthe file marks this position as not measured (GPS status V)"
	}
	source := map[string]string{"android_gallery": "Android gallery", "ios_photos": "iOS photo library", "file": "the file itself"}[i.Source]
	camera := strings.TrimSpace(i.CameraMake + " " + i.CameraModel)
	file := "no file linked (" + cmp.Or(noFile[state("file_state")], state("file_state"), "see the stored data") + ")"
	if f := i.File; f != nil {
		file = "artifact " + f.ArtifactID
		if i.Raw["file_incomplete"] == true {
			file += " (incomplete: only a part of the file was copied)"
		}
		if f.SHA256 != "" {
			file += ", sha256 " + f.SHA256
		}
	}
	from, hidden := i.Path, yesNo(i.Hidden)
	if state("store_state") == "successor-from-another-source" {
		from = strings.TrimPrefix(from+"\nfrom the gallery database that Android 11 replaced; the case holds the newer one from another source", "\n")
	}
	if i.Source == "android_gallery" && i.Hidden != nil && *i.Hidden {
		hidden += " (the gallery does not index it as a photo)" // no act of the user: a .nomedia folder is enough
	}
	return []string{cmp.Or(source, i.Source), name, kind, from, yesNo(i.Trashed), hidden, yesNo(i.Favorite), where, camera, i.CreatorApp, i.Album, size, file}, nil
}

func visitValues(v int, p []byte) ([]string, error) {
	x, err := web.DecodeVisit(v, p)
	if err != nil {
		return nil, err
	}
	ref := ""
	if x.Referrer != nil {
		ref = x.Referrer.URL
	}
	return []string{x.URL, x.Title, x.Browser, x.Profile, ref}, nil
}

func searchValues(v int, p []byte) ([]string, error) {
	x, err := web.DecodeSearch(v, p)
	if err != nil {
		return nil, err
	}
	return []string{x.Term, cmp.Or(x.Engine, x.EngineID), x.URL, x.Browser}, nil
}

func downloadValues(v int, p []byte) ([]string, error) {
	x, err := web.DecodeDownload(v, p)
	if err != nil {
		return nil, err
	}
	size := ""
	switch {
	case x.ReceivedBytes != nil && x.TotalBytes != nil:
		size = fmt.Sprintf("%d of %d", *x.ReceivedBytes, *x.TotalBytes)
	case x.TotalBytes != nil:
		size = fmt.Sprintf("%d in all", *x.TotalBytes)
	case x.ReceivedBytes != nil:
		size = fmt.Sprintf("%d received", *x.ReceivedBytes)
	}
	return []string{x.URL, cmp.Or(x.TargetPath, x.CurrentPath), x.State, x.Mime, size, x.Browser}, nil
}

func joined[T any](xs []T, f func(T) string) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return strings.Join(out, "\n")
}

func spaced(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " ")
}

func labelled(label, value string) string {
	if label == "" {
		return value
	}
	return label + ": " + value
}

func person(name, address string) string {
	if name != "" && address != "" {
		return name + " <" + address + ">"
	}
	return cmp.Or(name, address, "unnamed")
}

func yesNo(b *bool) string {
	if b == nil {
		return ""
	}
	if *b {
		return "yes"
	}
	return "no"
}

func seconds(s *float64) string {
	if s == nil {
		return ""
	}
	return strconv.FormatFloat(*s, 'f', -1, 64) + " s"
}
