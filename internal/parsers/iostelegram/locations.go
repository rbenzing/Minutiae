package iostelegram

import "github.com/rbenzing/minutiae/internal/recordtypes/message"

// locationsOf is the position of every map among the listed media and media refs of a message (mapDetail), in that order. A
// map that was not decoded, or whose coordinates could not be read, has a location without coordinates.
func locationsOf(raw map[string]any) []message.Location {
	var out []message.Location
	for _, key := range []string{"media", "media_refs"} {
		list, _ := raw[key].([]any)
		for _, x := range list {
			e, _ := x.(map[string]any)
			if e["class"] != classMap {
				continue
			}
			kind := message.LocationShared
			name, _ := e["venue_title"].(string)
			address, _ := e["venue_address"].(string)
			if _, live := e["live_period"]; live {
				kind = message.LocationLive
			} else if name != "" || address != "" {
				kind = message.LocationVenue
			}
			lat, lon := e["latitude"], e["longitude"]
			if s := e["coordinate_state"]; s != nil {
				lat, lon = s, s // a stored value that is no coordinate (mapDetail)
			}
			l := message.NewLocation(kind, lat, lon)
			l.SetAccuracy(e["accuracy_m"])
			l.Name, l.Address = name, address
			out = append(out, l)
		}
	}
	return out
}
