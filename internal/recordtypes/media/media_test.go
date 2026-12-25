package media_test

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
)

func ptr[T any](v T) *T { return &v }

var hash = strings.Repeat("ab", 32)

func full() media.Item {
	return media.Item{
		Source: "ios_photos", Kind: media.KindImage, Subtype: "live_photo", Path: "DCIM/100APPLE/IMG_0001.HEIC", Name: "IMG_0001.HEIC",
		OriginalName: "IMG_0001.HEIC", Mime: "image/heic", UTI: "public.heic", Size: ptr(int64(0)), Width: ptr(int64(4032)),
		Height: ptr(int64(3024)), DurationMS: ptr(int64(1500)), Favorite: ptr(true), Hidden: ptr(false), Trashed: ptr(true),
		Pending: ptr(false), CreatorApp: "com.example.camera", Album: "Camera", CameraMake: "Acme", CameraModel: "Phone 1", Software: "os 14", UTCOffsetS: ptr(int64(-28800)),
		Location: &media.Location{Latitude: ptr(-33.5), Longitude: ptr(-70.25)},
		File:     &media.File{ArtifactID: "a1", SHA256: hash}, SourceID: "17", TruncatedFields: []string{"path"},
		Deleted: map[string]any{"source": "ZTRASHEDSTATE"}, Recovery: map[string]any{"relation": "absent-from-live"},
		Snapshot: map[string]any{"name": "s", "xid": json.Number("4")}, Raw: map[string]any{"ZKIND": json.Number("0")},
	}
}

func encode(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMediaPayloadRoundTrips(t *testing.T) {
	filled := reflect.ValueOf(full())
	for i := range filled.NumField() {
		if filled.Field(i).IsZero() {
			t.Errorf("full() leaves %s empty: its round trip is not tested", filled.Type().Field(i).Name)
		}
	}
	for name, want := range map[string]media.Item{
		"full":    full(),
		"minimal": {Source: "android_gallery", Kind: media.KindUnknown},
		"no coordinates": {
			Source: "android_gallery", Kind: media.KindVideo, Location: &media.Location{State: "invalid"},
		},
	} {
		p := want.Payload()
		if err := media.Validate(p); err != nil {
			t.Errorf("%s: Validate = %v", name, err)
			continue
		}
		got, err := media.Decode(media.PayloadVersion, encode(t, p))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Decode = %+v, %v\n want %+v", name, got, err, want)
		}
	}
	if p := (media.Item{Source: "x", Kind: media.KindImage}).Payload(); len(p) != 2 {
		t.Errorf("unknown values are written: %v", p)
	}
}

const v1Fixture = `{"source":"android_gallery","kind":"video","path":"/storage/emulated/0/DCIM/a.mp4","mime":"video/mp4","size":12,` +
	`"duration_ms":2000,"hidden":true,"location":{"latitude":0,"longitude":0},"file":{"artifact_id":"a9"},"source_id":5,"later":{"x":1}}`

func TestMediaDecodesTheCommittedV1Payload(t *testing.T) {
	got, err := media.Decode(1, []byte(v1Fixture))
	want := media.Item{
		Source: "android_gallery", Kind: "video", Path: "/storage/emulated/0/DCIM/a.mp4", Mime: "video/mp4", Size: ptr(int64(12)),
		DurationMS: ptr(int64(2000)), Hidden: ptr(true), Location: &media.Location{Latitude: ptr(0.0), Longitude: ptr(0.0)},
		File: &media.File{ArtifactID: "a9"}, SourceID: "5",
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Decode = %+v, %v\n want %+v", got, err, want)
	}
	if !got.Live() {
		t.Error("a plain item is not live")
	}
	for _, v := range []int{0, 2} {
		if _, err := media.Decode(v, []byte(v1Fixture)); !errors.Is(err, media.ErrUnsupportedPayloadVersion) {
			t.Errorf("Decode(version %d) = %v", v, err)
		}
	}
	for _, bad := range []string{"", "null", "[]", v1Fixture + "{}", `{"source":"x"}`} {
		if _, err := media.Decode(1, []byte(bad)); err == nil {
			t.Errorf("Decode accepted %.20q", bad)
		}
	}
}

func TestMediaValidatorRefusesEachViolation(t *testing.T) {
	const secret = "SECRET"
	for name, change := range map[string]map[string]any{
		"no source":                   {"source": nil},
		"no kind":                     {"kind": nil},
		"kind outside the set":        {"kind": secret},
		"subtype outside the set":     {"subtype": secret},
		"empty path":                  {"path": ""},
		"negative size":               {"size": int64(-1)},
		"negative width":              {"width": int64(-1)},
		"negative duration":           {"duration_ms": int64(-1)},
		"favorite is no boolean":      {"favorite": int64(1)},
		"offset beyond a day":         {"utc_offset_s": int64(86401)},
		"offset beyond a day west":    {"utc_offset_s": int64(-86401)},
		"empty location":              {"location": map[string]any{}},
		"latitude alone":              {"location": map[string]any{"latitude": 1.0}},
		"longitude alone with state":  {"location": map[string]any{"longitude": 1.0, "coordinate_state": "partial"}},
		"latitude out of range":       {"location": map[string]any{"latitude": 90.5, "longitude": 1.0}},
		"longitude out of range":      {"location": map[string]any{"latitude": 1.0, "longitude": -180.5}},
		"state with coordinates":      {"location": map[string]any{"latitude": 1.0, "longitude": 1.0, "coordinate_state": "invalid"}},
		"state outside the set":       {"location": map[string]any{"coordinate_state": secret}},
		"empty file":                  {"file": map[string]any{}},
		"file without an artifact":    {"file": map[string]any{"sha256": hash}},
		"file hash of another form":   {"file": map[string]any{"artifact_id": "a", "sha256": secret}},
		"trashed but not deleted":     {"deleted": nil},
		"deleted without its source":  {"deleted": map[string]any{}},
		"truncated field is no text":  {"truncated_fields": []any{int64(1)}},
		"an identifier that is empty": {"source_id": ""},
	} {
		p := full().Payload()
		maps.Copy(p, change)
		for k, v := range change {
			if v == nil {
				delete(p, k)
			}
		}
		err := media.Validate(p)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error repeats a value of the payload: %v", name, err)
		}
	}
}

func TestMediaWithProvenanceIsNeverLive(t *testing.T) {
	for _, key := range []string{"deleted", "recovery", "snapshot"} {
		p := media.Item{Source: "x", Kind: media.KindImage}.Payload()
		p[key] = full().Payload()[key]
		got, err := media.Decode(1, encode(t, p))
		if err != nil || got.Live() {
			t.Errorf("%s: live %v, %v", key, got.Live(), err)
		}
	}
}

func TestMediaSummary(t *testing.T) {
	at := &records.Time{T: time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)}
	for _, c := range []struct {
		item media.Item
		at   *records.Time
		want string
	}{
		{full(), at, "image 2024-05-06T07:08:09Z IMG_0001.HEIC [trashed]"},
		{media.Item{Kind: "video", Path: "/a/b.mp4", Hidden: ptr(true)}, nil, "video /a/b.mp4 [hidden]"},
		{media.Item{Kind: "unknown", OriginalName: "o\n\u202e.jpg"}, nil, "unknown o <U+202E>.jpg"},
		{media.Item{Kind: "image"}, nil, "image"},
		// a local time is never shown as UTC
		{media.Item{Kind: "image"}, &records.Time{T: at.T, Basis: records.BasisLocalUnknown}, "image 2024-05-06T07:08:09~local"},
		{media.Item{Kind: "image"}, &records.Time{T: at.T.Add(5e8), Basis: records.BasisLocalOffset, OffsetMin: -300}, "image 2024-05-06T02:08:09~local-05:00"},
	} {
		if got := media.Summary(c.item, c.at); got != c.want {
			t.Errorf("Summary = %q, want %q", got, c.want)
		}
	}
	if got := media.Summary(media.Item{Kind: "image", Name: strings.Repeat("x", 5000)}, at); len(got) > 200 {
		t.Errorf("a long name gives a summary of %d bytes", len(got))
	}
}
