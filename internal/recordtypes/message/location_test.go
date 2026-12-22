package message_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func TestNewLocation(t *testing.T) {
	for name, tc := range map[string]struct {
		lat, lon any
		state    string
	}{
		"both":                {52.52, 13.405, ""},
		"integers":            {int64(-90), int64(180), ""},
		"zero is a place":     {0.0, 0.0, ""},
		"none":                {nil, nil, message.CoordinatesMissing},
		"latitude only":       {1.0, nil, message.CoordinatesPartial},
		"longitude only":      {nil, 1.0, message.CoordinatesPartial},
		"latitude too far":    {90.0001, 1.0, message.CoordinatesInvalid},
		"longitude too far":   {1.0, int64(-181), message.CoordinatesInvalid},
		"NaN":                 {math.NaN(), 1.0, message.CoordinatesInvalid},
		"infinity":            {1.0, math.Inf(-1), message.CoordinatesInvalid},
		"text":                {"52.52", 13.405, message.CoordinatesInvalid},
		"one bad, one absent": {math.NaN(), nil, message.CoordinatesInvalid},
	} {
		l := message.NewLocation(message.LocationShared, tc.lat, tc.lon)
		if l.State != tc.state || (l.Latitude != nil) != (tc.state == "") || (l.Longitude != nil) != (tc.state == "") {
			t.Errorf("%s: %+v", name, l)
		}
	}
	// never swapped, never rounded
	l := message.NewLocation(message.LocationShared, 12.3456789012345, -98.7654321098765)
	if *l.Latitude != 12.3456789012345 || *l.Longitude != -98.7654321098765 {
		t.Errorf("%v %v", *l.Latitude, *l.Longitude)
	}
	for v, want := range map[any]bool{15.5: true, int64(0): true, -1.0: false, math.Inf(1): false, "5": false, nil: false} {
		l := message.Location{}
		if l.SetAccuracy(v); (l.AccuracyM != nil) != want {
			t.Errorf("accuracy %v: %v", v, l.AccuracyM)
		}
	}
}

func TestLocationsContract(t *testing.T) {
	for name, tc := range map[string]struct {
		item map[string]any
		want string // "" when accepted
	}{
		"both":         {map[string]any{"kind": "shared", "latitude": json.Number("90"), "longitude": -180.0}, ""},
		"state":        {map[string]any{"kind": "live", "coordinate_state": "missing"}, ""},
		"no kind":      {map[string]any{"latitude": 1.0, "longitude": 1.0}, "kind"},
		"other kind":   {map[string]any{"kind": "device", "latitude": 1.0, "longitude": 1.0}, "kind"},
		"one":          {map[string]any{"kind": "shared", "latitude": 1.0}, "one coordinate"},
		"one, state":   {map[string]any{"kind": "shared", "latitude": 1.0, "coordinate_state": "partial"}, "one coordinate"},
		"both, state":  {map[string]any{"kind": "shared", "latitude": 1.0, "longitude": 1.0, "coordinate_state": "invalid"}, "coordinate_state"},
		"nothing":      {map[string]any{"kind": "shared"}, "neither"},
		"out of range": {map[string]any{"kind": "shared", "latitude": json.Number("90.5"), "longitude": 1.0}, "latitude"},
		"text":         {map[string]any{"kind": "shared", "latitude": "1", "longitude": 1.0}, "latitude"},
		"bad accuracy": {map[string]any{"kind": "shared", "latitude": 1.0, "longitude": 1.0, "accuracy_m": -1.0}, "accuracy_m"},
		"empty name":   {map[string]any{"kind": "shared", "latitude": 1.0, "longitude": 1.0, "name": ""}, "name"},
	} {
		p := minimal().Payload()
		p["locations"] = []any{tc.item}
		err := message.Validate(p)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLocationsRoundTrip(t *testing.T) {
	m := minimal()
	m.Locations = []message.Location{
		message.NewLocation(message.LocationShared, int64(0), 13.405),
		message.NewLocation(message.LocationLiveFinal, 1.5, nil),
	}
	b, err := json.Marshal(m.Payload())
	if err != nil {
		t.Fatal(err)
	}
	got, err := message.Decode(message.PayloadVersion, b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Locations, m.Locations) {
		t.Errorf("%+v", got.Locations)
	}
}
