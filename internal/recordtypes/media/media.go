// Package media defines the payload of the "media" record type, version 1: one photo or video as a gallery database, or
// the file itself, describes it. Item.Payload builds it, Validate is the validator the records writer runs (installed at
// init), Decode reads a stored one and Summary makes the record summary. It is a pure package: it imports only
// internal/records (SetValidator, in init, and the Time data type) and internal/recordtypes/common.
//
// Source and kind are required; everything else is absent when it is not known, never empty and never a default: an absent
// favorite, hidden, trashed or pending is unknown, not false. Texts are the stored ones. Unknown fields of a stored payload are
// ignored by Decode; the provenance objects deleted, recovery and snapshot are not.
//
// Times. Record.Time is the time the source gives for the taking of the item, and absent when it gives none: no other time takes
// its place. Record.Times holds Added, Modified, Trashed and GPSFix. A planned date, such as the expiry of a trashed item, is no
// event and is no time of a record. UTCOffsetS is the stored offset of the zone, stated and never applied.
//
// Trash. An item its app keeps in the trash is trashed and also carries deleted, so it is never live.
//
// Location is the position stored with the item: both coordinates, or neither and why. That a source stores none is no
// location, and the parser says why in raw. A position does not show where the device or a person was.
package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// Type is the record type name and PayloadVersion the payload version this package writes and reads.
const (
	Type           = "media"
	PayloadVersion = 1
)

// Kinds of an item.
const (
	KindImage   = "image"
	KindVideo   = "video"
	KindUnknown = "unknown"
)

// Kinds of Record.Times.
const (
	Added    = "added"    // when the item was entered in the source, not when it was made
	Modified = "modified" // the last change the source states
	Trashed  = "trashed"  // when it was moved to the trash
	GPSFix   = "gps_fix"  // when the position in the file was measured, which can be before the photo
)

const (
	maxUTCOffset = 24 * 60 * 60 // seconds, either way
	summaryName  = 120          // bytes of the name in a summary
)

// ErrUnsupportedPayloadVersion is returned by Decode for a payload version this package does not read.
var ErrUnsupportedPayloadVersion = errors.New("media: unsupported payload version")

// Location is a stored position: both coordinates in degrees, or neither and State ("partial" or "invalid").
type Location struct {
	Latitude, Longitude *float64
	State               string
}

// File is the artifact of the case that holds the item.
type File struct{ ArtifactID, SHA256 string }

// Item is the typed form of a media payload. A zero value means "not known" and is absent from the payload.
type Item struct {
	Source, Kind, Subtype               string
	Path, Name, OriginalName, Mime, UTI string
	Size, Width, Height, DurationMS     *int64
	Favorite, Hidden, Trashed, Pending  *bool
	CreatorApp, Album                   string
	CameraMake, CameraModel, Software   string // as the file states them
	UTCOffsetS                          *int64
	Location                            *Location
	File                                *File
	SourceID                            string
	TruncatedFields                     []string
	Deleted, Recovery, Snapshot, Raw    map[string]any
}

func (i *Item) texts() map[string]*string {
	return map[string]*string{
		"source": &i.Source, "kind": &i.Kind, "subtype": &i.Subtype, "path": &i.Path, "name": &i.Name,
		"original_name": &i.OriginalName, "mime": &i.Mime, "uti": &i.UTI, "creator_app": &i.CreatorApp, "album": &i.Album,
		"camera_make": &i.CameraMake, "camera_model": &i.CameraModel, "software": &i.Software,
		"source_id": &i.SourceID,
	}
}

func (i *Item) ints() map[string]**int64 {
	return map[string]**int64{
		"size": &i.Size, "width": &i.Width, "height": &i.Height, "duration_ms": &i.DurationMS, "utc_offset_s": &i.UTCOffsetS,
	}
}

func (i *Item) flags() map[string]**bool {
	return map[string]**bool{"favorite": &i.Favorite, "hidden": &i.Hidden, "trashed": &i.Trashed, "pending": &i.Pending}
}

func (i *Item) objects() map[string]*map[string]any {
	return map[string]*map[string]any{"deleted": &i.Deleted, "recovery": &i.Recovery, "snapshot": &i.Snapshot, "raw": &i.Raw}
}

// Payload returns the payload map in the canonical value types of the records package, without what is not known. The
// free-form objects are copied, so the payload never aliases the Item.
func (i Item) Payload() map[string]any {
	p := map[string]any{}
	for k, v := range i.texts() {
		if *v != "" {
			p[k] = *v
		}
	}
	for k, v := range i.ints() {
		if *v != nil {
			p[k] = **v
		}
	}
	for k, v := range i.flags() {
		if *v != nil {
			p[k] = **v
		}
	}
	for k, v := range i.objects() {
		if *v != nil {
			p[k] = common.CopyMap(*v)
		}
	}
	if l := i.Location; l != nil {
		m := map[string]any{}
		if l.Latitude != nil {
			m["latitude"] = *l.Latitude
		}
		if l.Longitude != nil {
			m["longitude"] = *l.Longitude
		}
		if l.State != "" {
			m["coordinate_state"] = l.State
		}
		p["location"] = m
	}
	if f := i.File; f != nil {
		m := map[string]any{"artifact_id": f.ArtifactID}
		if f.SHA256 != "" {
			m["sha256"] = f.SHA256
		}
		p["file"] = m
	}
	if len(i.TruncatedFields) > 0 {
		list := make([]any, len(i.TruncatedFields))
		for n, s := range i.TruncatedFields {
			list[n] = s
		}
		p["truncated_fields"] = list
	}
	return p
}

// The payload contract. The schema is an unexported package variable used only as the receiver of Validate (the purity
// rules accept nothing else).
var schema = common.Schema{
	Fields: append([]common.Field{
		{Name: "source", Kind: common.KToken, Required: true},
		{Name: "kind", Kind: common.KEnum, Required: true, Enum: []string{KindImage, KindVideo}},
		{Name: "subtype", Kind: common.KEnum, Enum: []string{"live_photo", "panorama", "screenshot", "slow_motion", "time_lapse", "screen_recording"}},
		{Name: "path", Kind: common.KString, NonEmpty: true},
		{Name: "name", Kind: common.KString, NonEmpty: true},
		{Name: "original_name", Kind: common.KString, NonEmpty: true},
		{Name: "mime", Kind: common.KString, NonEmpty: true},
		{Name: "uti", Kind: common.KString, NonEmpty: true},
		{Name: "size", Kind: common.KInt, Min: new(int64)},
		{Name: "width", Kind: common.KInt, Min: new(int64)},
		{Name: "height", Kind: common.KInt, Min: new(int64)},
		{Name: "duration_ms", Kind: common.KInt, Min: new(int64)},
		{Name: "favorite", Kind: common.KBool},
		{Name: "hidden", Kind: common.KBool},
		{Name: "trashed", Kind: common.KBool},
		{Name: "pending", Kind: common.KBool},
		{Name: "creator_app", Kind: common.KString, NonEmpty: true},
		{Name: "album", Kind: common.KString, NonEmpty: true},
		{Name: "camera_make", Kind: common.KString, NonEmpty: true},
		{Name: "camera_model", Kind: common.KString, NonEmpty: true},
		{Name: "software", Kind: common.KString, NonEmpty: true},
		{Name: "utc_offset_s", Kind: common.KInt},
		{Name: "location", Kind: common.KObject, Obj: &common.Schema{
			Fields: []common.Field{
				{Name: "latitude", Kind: common.KNumber},
				{Name: "longitude", Kind: common.KNumber},
				{Name: "coordinate_state", Kind: common.KEnum, Enum: []string{"partial", "invalid"}},
			},
			Cross: locationRules,
		}},
		{Name: "file", Kind: common.KObject, Obj: &common.Schema{Fields: []common.Field{
			{Name: "artifact_id", Kind: common.KString, Required: true, NonEmpty: true},
			{Name: "sha256", Kind: common.KHex64},
		}}},
		{Name: "source_id", Kind: common.KIDString},
		{Name: "truncated_fields", Kind: common.KStringArray},
	}, common.CommonFields()...),
	Cross: crossRules,
}

func crossRules(m map[string]any) error {
	if trashed, _ := m["trashed"].(bool); trashed {
		if _, ok := m["deleted"]; !ok {
			return errors.New("trashed requires deleted")
		}
	}
	if v, ok := m["utc_offset_s"]; ok {
		if x, ok := number(v); !ok || math.Abs(x) > maxUTCOffset {
			return errors.New("utc_offset_s is more than a day")
		}
	}
	return nil
}

// locationRules: both coordinates in range and no state, or no coordinate and a state.
func locationRules(m map[string]any) error {
	n := 0
	for _, c := range []struct {
		name  string
		limit float64
	}{{"latitude", 90}, {"longitude", 180}} {
		v, has := m[c.name]
		if !has {
			continue
		}
		n++
		if x, ok := number(v); !ok || math.Abs(x) > c.limit {
			return fmt.Errorf("%s is outside -%g..%g", c.name, c.limit, c.limit)
		}
	}
	_, state := m["coordinate_state"]
	if n == 1 || (n == 2) == state {
		return errors.New("a location has both coordinates and no coordinate_state, or neither and one")
	}
	return nil
}

// number reads a value the field check (common.KInt, common.KNumber) accepted.
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case interface{ Float64() (float64, error) }: // json.Number
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// Validate checks a media payload against the v1 contract. Its errors name field paths and never a payload value; unknown
// fields are allowed.
func Validate(payload map[string]any) error { return schema.Validate(payload) }

func init() { records.SetValidator(Type, Validate) }

// Decode reads a stored media payload of the given payload version. Only version 1 exists; any other value is
// ErrUnsupportedPayloadVersion. A payload that does not satisfy the contract is an error naming the path, never a value.
func Decode(payloadV int, payload []byte) (Item, error) {
	if payloadV != PayloadVersion {
		return Item{}, fmt.Errorf("%w: %d", ErrUnsupportedPayloadVersion, payloadV)
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return Item{}, errors.New("media: the payload is not a JSON object")
	}
	if len(bytes.TrimSpace(payload[dec.InputOffset():])) != 0 {
		return Item{}, errors.New("media: the payload holds more than one JSON value")
	}
	if err := Validate(m); err != nil {
		return Item{}, fmt.Errorf("media: %w", err)
	}
	return fromMap(m), nil
}

// fromMap extracts a validated payload; a value of an unexpected type is skipped rather than trusted.
func fromMap(m map[string]any) Item {
	var i Item
	for k, dst := range i.texts() {
		*dst, _ = m[k].(string)
	}
	if n, ok := m["source_id"].(json.Number); ok {
		i.SourceID = n.String()
	}
	for k, dst := range i.ints() {
		if n, ok := m[k].(json.Number); ok {
			if v, err := n.Int64(); err == nil {
				*dst = &v
			}
		}
	}
	for k, dst := range i.flags() {
		if v, ok := m[k].(bool); ok {
			*dst = &v
		}
	}
	for k, dst := range i.objects() {
		if v, ok := m[k].(map[string]any); ok {
			*dst = common.NormMap(v)
		}
	}
	if l, ok := m["location"].(map[string]any); ok {
		i.Location = &Location{Latitude: degrees(l["latitude"]), Longitude: degrees(l["longitude"])}
		i.Location.State, _ = l["coordinate_state"].(string)
	}
	if f, ok := m["file"].(map[string]any); ok {
		i.File = &File{}
		i.File.ArtifactID, _ = f["artifact_id"].(string)
		i.File.SHA256, _ = f["sha256"].(string)
	}
	list, _ := m["truncated_fields"].([]any)
	for _, v := range list {
		if s, ok := v.(string); ok {
			i.TruncatedFields = append(i.TruncatedFields, s)
		}
	}
	return i
}

func degrees(v any) *float64 {
	if x, ok := number(v); ok {
		return &x
	}
	return nil
}

// Live reports whether the item is a plain live one: it carries no recovery, snapshot or deleted provenance.
func (i Item) Live() bool { return common.IsLive(i.Recovery, i.Snapshot, i.Deleted) }

// Summary builds the record summary "<kind>[ <taken>][ <name>][ [trashed]][ [hidden]]", one line, through
// common.Summarize. The time is to the second and says when it is a local one. The name is the first known of the name, the name at import and the path.
func Summary(i Item, taken *records.Time) string {
	parts := []string{i.Kind}
	if taken != nil {
		second := *taken
		second.T = second.T.Truncate(time.Second)
		parts = append(parts, second.Display())
	}
	for _, name := range []string{i.Name, i.OriginalName, i.Path} {
		if s := common.Summarize(name, summaryName); s != "" {
			parts = append(parts, s)
			break
		}
	}
	if i.Trashed != nil && *i.Trashed {
		parts = append(parts, "[trashed]")
	}
	if i.Hidden != nil && *i.Hidden {
		parts = append(parts, "[hidden]")
	}
	return strings.Join(parts, " ")
}
