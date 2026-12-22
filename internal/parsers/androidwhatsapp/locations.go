package androidwhatsapp

import "github.com/rbenzing/minutiae/internal/recordtypes/message"

// locationsOf is the position of a location message from the raw.location readLocation or readLegacyFeatures made, and the last
// position of a live share when the row holds one. A location message whose row was not read has a location without
// coordinates, never none.
func locationsOf(f *msgFacts) []message.Location {
	label, ok := f.Type.label()
	if !ok || f.LegacySys || label != "location" && label != "live_location" {
		return nil
	}
	kind := message.LocationShared
	if label == "live_location" {
		kind = message.LocationLive
	}
	loc, _ := f.Raw["location"].(map[string]any)
	l := message.NewLocation(kind, loc["latitude"], loc["longitude"])
	l.Name, _ = loc["place_name"].(string)
	l.Address, _ = loc["place_address"].(string)
	out := []message.Location{l}
	if lat, lon := loc["live_location_final_latitude"], loc["live_location_final_longitude"]; lat != nil || lon != nil {
		out = append(out, message.NewLocation(message.LocationLiveFinal, lat, lon))
	}
	return out
}
