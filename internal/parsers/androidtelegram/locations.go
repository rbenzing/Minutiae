package androidtelegram

import "github.com/rbenzing/minutiae/internal/recordtypes/message"

// locationsOf is the position raw.media (mediaSummary) states: a geo point, a live share, a venue, or the point a photo
// carries. A location medium that was not read whole has a location without coordinates; a photo without a point has none.
func locationsOf(raw map[string]any) []message.Location {
	m, _ := raw["media"].(map[string]any)
	at := func(k string) any {
		if s, bad := m[k+"_state"]; bad {
			return s // a stored value that is no coordinate (coordinate)
		}
		return m[k]
	}
	var l message.Location
	switch m["type"] {
	case "geo":
		l = message.NewLocation(message.LocationShared, at("lat"), at("long"))
	case "geo_live":
		l = message.NewLocation(message.LocationLive, at("lat"), at("long"))
	case "venue":
		l = message.NewLocation(message.LocationVenue, at("lat"), at("long"))
		l.Name, _ = m["title"].(string)
		l.Address, _ = m["address"].(string)
	case "photo":
		if at("geo_lat") == nil && at("geo_long") == nil {
			return nil
		}
		l = message.NewLocation(message.LocationPhoto, at("geo_lat"), at("geo_long"))
	default:
		return nil
	}
	return []message.Location{l}
}
