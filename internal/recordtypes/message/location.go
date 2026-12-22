package message

import (
	"errors"
	"fmt"
	"math"
)

// Kinds of location: what the app stored the position as. None says where the device was.
const (
	LocationShared    = "shared"     // a position sent as a message
	LocationLive      = "live"       // the position of a live share
	LocationLiveFinal = "live_final" // the last position of a live share
	LocationVenue     = "venue"      // a named place
	LocationPhoto     = "photo"      // the position an app keeps with a photo
	LocationUnknown   = "unknown"
)

// Why a location has no coordinates.
const (
	CoordinatesMissing = "missing" // neither was read
	CoordinatesPartial = "partial" // only one of the two was read
	CoordinatesInvalid = "invalid" // a stored value is no coordinate: not finite, out of range or no number
)

// Location is a position a message holds, as its app stored it: both coordinates, or neither and State. 0, 0 is kept as any
// other: it is a place, and also what a program writes for none.
type Location struct {
	Kind                string
	Latitude, Longitude *float64 // degrees
	State               string   // set only without coordinates
	AccuracyM           *float64 // metres
	Name, Address       string
}

// NewLocation makes the location of two stored values: nil for a value that was not read, else a number, or anything else for
// a value that is none.
func NewLocation(kind string, latitude, longitude any) Location {
	l := Location{Kind: kind}
	lat, latOK := degrees(latitude, 90)
	lon, lonOK := degrees(longitude, 180)
	switch {
	case latitude == nil && longitude == nil:
		l.State = CoordinatesMissing
	case latitude != nil && !latOK || longitude != nil && !lonOK:
		l.State = CoordinatesInvalid
	case latitude == nil || longitude == nil:
		l.State = CoordinatesPartial
	default:
		l.Latitude, l.Longitude = &lat, &lon
	}
	return l
}

func degrees(v any, limit float64) (float64, bool) {
	var x float64
	switch n := v.(type) {
	case float64:
		x = n
	case int64:
		x = float64(n)
	default:
		return 0, false
	}
	return x, math.Abs(x) <= limit // false for NaN
}

// SetAccuracy keeps a stored accuracy that is finite and not negative.
func (l *Location) SetAccuracy(v any) {
	if x, ok := degrees(v, math.MaxFloat64); ok && x >= 0 {
		l.AccuracyM = &x
	}
}

func (l Location) payload() map[string]any {
	e := map[string]any{"kind": l.Kind}
	putFloat(e, "latitude", l.Latitude)
	putFloat(e, "longitude", l.Longitude)
	put(e, "coordinate_state", l.State)
	putFloat(e, "accuracy_m", l.AccuracyM)
	put(e, "name", l.Name)
	put(e, "address", l.Address)
	return e
}

func putFloat(m map[string]any, key string, v *float64) {
	if v != nil {
		m[key] = *v
	}
}

func locationOf(m map[string]any) Location {
	return Location{
		Kind: str(m, "kind"), Latitude: floatPtr(m, "latitude"), Longitude: floatPtr(m, "longitude"), State: str(m, "coordinate_state"),
		AccuracyM: floatPtr(m, "accuracy_m"), Name: str(m, "name"), Address: str(m, "address"),
	}
}

func floatPtr(m map[string]any, key string) *float64 {
	if x, ok := number(m[key]); ok {
		return &x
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
	switch {
	case n == 1:
		return errors.New("one coordinate without the other")
	case n == 2 && state:
		return errors.New("coordinate_state with coordinates")
	case n == 0 && !state:
		return errors.New("neither coordinates nor coordinate_state")
	}
	return nil
}

// number reads a value the schema's number check accepted (common.KNumber).
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case interface{ Float64() (float64, error) }: // json.Number
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}
