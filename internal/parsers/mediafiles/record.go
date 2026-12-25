package mediafiles

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/photometa"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	maxText   = 1 << 10
	yearLimit = 2100 // a record time is before it
)

// builder collects one record.
type builder struct {
	item  media.Item
	raw   map[string]any
	times []records.NamedTime
}

// record makes the record of one file; ok is false when the file states no time, camera or position.
func record(a parse.Artifact, m photometa.Meta) (records.Record, bool) {
	b := &builder{raw: map[string]any{"format": m.Format}}
	size := a.Size
	b.item = media.Item{Source: Source, Kind: media.KindImage, Size: &size, File: &media.File{ArtifactID: a.ID, SHA256: a.SHA256}}
	if _, p, ok := strings.Cut(a.Logical, ":"); ok {
		b.item.Path = b.text("path", p)
		b.item.Name = b.text("name", p[strings.LastIndexByte(p, '/')+1:])
	}
	b.item.CameraMake, b.item.CameraModel = b.text("camera_make", m.Make), b.text("camera_model", m.Model)
	b.item.Software = b.text("software", m.Software)
	camera := b.item.CameraMake != "" || b.item.CameraModel != ""

	none := "none-in-file"
	if len(m.Problems) > 0 {
		none = "unknown-damaged" // it may be in the part that could not be read
	}
	var taken *records.Time
	if m.Video != nil {
		taken = b.video(m.Video)
	} else {
		taken = b.stamp("datetime_original", m.Original)
		if m.Original.Text == "" {
			b.raw["time_state"] = none
		}
		b.stamp("datetime_digitized", m.Digitized)
		b.named(media.Modified, b.stamp("datetime", m.Modified))
		b.position(m.GPS)
	}
	dated := false // a stored date counts, readable or not
	for _, k := range []string{"datetime_original", "datetime_digitized", "datetime", "creation_date", "movie_created"} {
		_, has := b.raw[k]
		dated = dated || has
	}
	if b.item.Location == nil {
		b.raw["location_state"] = none
		if !camera && !dated {
			return records.Record{}, false
		}
	}
	if a.Incomplete {
		b.raw["file_incomplete"] = true
	}
	if len(m.Problems) > 0 {
		b.raw["problems"] = problems(m)
	}
	b.item.Raw = b.raw
	return records.Record{
		Type: media.Type, ArtifactID: a.ID, Time: taken, Times: b.times, Summary: media.Summary(b.item, taken), Payload: b.item.Payload(),
	}, true
}

// text is a text of the file, cleaned; raw says what was changed.
func (b *builder) text(key, s string) string {
	t := common.CleanText([]byte(s), maxText)
	for k, v := range t.PayloadFields() {
		b.raw[key+strings.TrimPrefix(k, "body")] = v
	}
	return t.Text
}

func (b *builder) keep(key, s string) {
	if s != "" {
		b.raw[key] = b.text(key, s)
	}
}

func (b *builder) named(kind string, t *records.Time) {
	if t != nil {
		b.times = append(b.times, records.NamedTime{Kind: kind, Time: *t})
	}
}

// stamp reads an Exif date. Its own offset tag makes it a local time with a known offset; without one the zone is not known and
// nothing in the file is used to guess it.
func (b *builder) stamp(key string, s photometa.Stamp) *records.Time {
	b.keep(key, s.Text)
	b.keep(key+"_subsec", s.SubSec)
	b.keep(key+"_offset", s.Offset)
	if s.Text == "" {
		return nil
	}
	t, ok := wall(s.Text)
	if !ok {
		b.raw[key+"_state"] = "unreadable"
		return nil
	}
	if f := strings.TrimSpace(s.SubSec); f != "" && len(f) <= 9 && digits(f) {
		n, _ := strconv.Atoi((f + "00000000")[:9])
		t = t.Add(time.Duration(n))
	}
	at := &records.Time{T: t, Basis: records.BasisLocalUnknown}
	if s.Offset != "" {
		if off, ok := offset(s.Offset); ok {
			at = local(t, off)
		} else {
			b.raw[key+"_offset_state"] = "unreadable"
		}
	}
	return b.possible(key, at)
}

// possible is t when a record can have it: from 1970 to 2099, as an instant. A year before 1970 is a clock that was never set,
// or a scanned photo. One time the writer refuses would keep the whole batch from completing.
func (b *builder) possible(key string, t *records.Time) *records.Time {
	if y := t.T.UTC().Year(); y < 1970 || y >= yearLimit {
		b.raw[key+"_state"] = "out-of-range"
		return nil
	}
	return t
}

// local is the instant of a wall clock reading at off minutes east of UTC.
func local(t time.Time, off int) *records.Time {
	return &records.Time{T: t.Add(-time.Duration(off) * time.Minute), Basis: records.BasisLocalOffset, OffsetMin: off}
}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// wall reads "YYYY:MM:DD HH:MM:SS"; some programs write the date with dashes.
func wall(s string) (time.Time, bool) { return clock(strings.Replace(s, " ", "T", 1)) }

// clock reads "YYYY-MM-DDTHH:MM:SS", with dashes or colons in the date, as if it were UTC. A date or time that does not exist
// is none: time.Date would turn it into another one.
func clock(s string) (time.Time, bool) {
	if len(s) != 19 || s[4] != s[7] || s[4] != ':' && s[4] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return time.Time{}, false
	}
	var n [6]int
	for i, at := range [6][2]int{{0, 4}, {5, 7}, {8, 10}, {11, 13}, {14, 16}, {17, 19}} {
		if !digits(s[at[0]:at[1]]) {
			return time.Time{}, false
		}
		n[i], _ = strconv.Atoi(s[at[0]:at[1]])
	}
	t := time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.UTC)
	same := int(t.Month()) == n[1] && t.Day() == n[2] && t.Hour() == n[3] && t.Minute() == n[4] && t.Second() == n[5]
	return t, same
}

// offset reads "+HH:MM", "-HHMM" or "Z" as minutes.
func offset(s string) (int, bool) {
	if s == "Z" {
		return 0, true
	}
	d := strings.Replace(s, ":", "", 1)
	if len(d) != 5 || d[0] != '+' && d[0] != '-' || !digits(d[1:]) {
		return 0, false
	}
	h, _ := strconv.Atoi(d[1:3])
	m, _ := strconv.Atoi(d[3:])
	if h > 15 || m > 59 { // zones are within 14 hours of UTC
		return 0, false
	}
	if m += 60 * h; d[0] == '-' {
		m = -m
	}
	return m, true
}

func ratioText(r []photometa.Rational) string {
	parts := make([]string, len(r))
	for i, x := range r {
		parts[i] = strconv.FormatInt(x.Num, 10) + "/" + strconv.FormatInt(x.Den, 10)
	}
	return strings.Join(parts, " ")
}

// position takes the position of an Exif block. A coordinate without its hemisphere letter is not one: the sign is not known.
func (b *builder) position(g *photometa.GPS) {
	if g == nil {
		return
	}
	read := func(key string, stored bool, r []photometa.Rational, ref, pos, neg string) any {
		if !stored {
			return nil
		}
		b.keep(key, ratioText(r))
		b.keep(key+"_ref", ref)
		if len(r) == 0 { // the tag is there and its value could not be read
			b.raw["location_state"] = "unknown-damaged"
			return nil
		}
		deg, signed, ok := photometa.Degrees(r, strings.ToUpper(ref), pos, neg)
		switch {
		case !ok:
			return "no coordinate"
		case !signed:
			b.raw["location_state"] = "no-hemisphere"
			return nil
		}
		return deg
	}
	lat := read("gps_latitude", g.LatStored, g.Lat, g.LatRef, "N", "S")
	lon := read("gps_longitude", g.LonStored, g.Lon, g.LonRef, "E", "W")
	if g.LatStored || g.LonStored {
		b.locate(message.NewLocation(message.LocationPhoto, lat, lon))
	}
	b.keep("gps_status", g.Status)
	if v, ok := metres(g.Altitude); ok {
		switch g.AltitudeRef {
		case 0:
			b.raw["altitude_m"] = v
		case 1:
			b.raw["altitude_m"] = 0 - v
		default: // above or below what is not known
			b.keep("gps_altitude", ratioText([]photometa.Rational{*g.Altitude}))
			b.raw["altitude_state"] = "unknown-reference"
		}
	}
	if v, ok := metres(g.Error); ok {
		b.raw["position_error_m"] = v
	}
	b.keep("gps_date", g.Date)
	b.keep("gps_time", ratioText(g.Time))
	if t := fix(g); t != nil {
		b.named(media.GPSFix, b.possible("gps_fix", t))
	}
}

func (b *builder) locate(l message.Location) {
	b.item.Location = &media.Location{Latitude: l.Latitude, Longitude: l.Longitude, State: l.State}
	if l.State == message.CoordinatesMissing { // both are stored, and neither has its letter
		b.item.Location.State = message.CoordinatesPartial
	}
}

func metres(r *photometa.Rational) (float64, bool) {
	if r == nil || r.Den <= 0 || r.Num < 0 {
		return 0, false
	}
	return float64(r.Num) / float64(r.Den), true
}

// fix is the time of the position: date and time in UTC, both needed.
func fix(g *photometa.GPS) *records.Time {
	day, ok := clock(g.Date + "T00:00:00")
	if !ok || len(g.Time) != 3 {
		return nil
	}
	var secs float64
	for i, limit := range []float64{23, 59, 60} {
		v, ok := metres(&g.Time[i])
		if !ok || v > limit || i < 2 && v != math.Trunc(v) {
			return nil
		}
		secs = secs*60 + v
	}
	return &records.Time{T: day.Add(time.Duration(math.Round(secs*1e6)) * time.Microsecond)}
}

// video takes the facts of a movie. Its creation date key has an offset; the time of the movie header is UTC by definition.
func (b *builder) video(v *photometa.Video) *records.Time {
	b.item.Kind, b.item.DurationMS = media.KindVideo, v.DurationMS
	if !v.HasVideo { // a damaged file: what its tracks hold is not known
		b.item.Kind = media.KindUnknown
	}
	b.places(v.Locations)
	header := b.header(v.Created)
	b.keep("creation_date", v.CreationDate)
	if v.CreationDate != "" {
		if t, ok := zoned(v.CreationDate); ok {
			if t = b.possible("creation_date", t); t != nil {
				b.raw["time_source"] = "creation-date"
				return t
			}
		} else {
			b.raw["creation_date_state"] = "unreadable"
		}
	}
	if header != nil {
		b.raw["time_source"] = "movie-header"
	}
	return header
}

func (b *builder) header(created uint64) *records.Time {
	if created == 0 {
		return nil
	}
	b.raw["movie_created"] = strconv.FormatUint(created, 10)
	// out of range: a clock that was not set, or a count from 1970, which is not decided here
	return b.possible("movie_created", &records.Time{T: time.Date(1904, 1, 1, 0, 0, int(min(created, 1<<40)), 0, time.UTC)}) //nolint:gosec // at most 2^40
}

// zoned reads "2020-03-04T05:06:01-0300", with or without a colon in the offset.
func zoned(s string) (*records.Time, bool) {
	if len(s) < 20 {
		return nil, false
	}
	t, ok := clock(s[:19])
	off, zone := offset(s[19:])
	if !ok || !zone {
		return nil, false
	}
	return local(t, off), true
}

// places takes the first position that can be read, that of the metadata keys before that of the user data, and keeps all.
func (b *builder) places(list []photometa.Place) {
	if len(list) == 0 {
		return
	}
	var texts []any
	var best *message.Location
	for _, from := range []string{"keys", "udta"} {
		for _, p := range list {
			if p.From != from {
				continue
			}
			texts = append(texts, from+": "+b.text("location_text", p.Text))
			lat, lon, alt, ok := photometa.ParsePlace(p.Text)
			if !ok {
				continue
			}
			l := message.NewLocation(message.LocationPhoto, lat, lon)
			switch {
			case best == nil || best.Latitude == nil:
				best = &l
				delete(b.raw, "altitude_m") // that of a position that was no position
				if alt != nil {
					b.raw["altitude_m"] = *alt
				}
			case l.Latitude != nil && math.Abs(*l.Latitude-*best.Latitude)+math.Abs(*l.Longitude-*best.Longitude) > 0.001:
				b.raw["location_conflict"] = true
			}
		}
	}
	b.raw["location_texts"] = texts
	if best == nil {
		l := message.NewLocation(message.LocationPhoto, "unreadable", "unreadable")
		best = &l
	}
	b.locate(*best)
}
