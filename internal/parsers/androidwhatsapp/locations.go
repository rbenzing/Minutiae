package androidwhatsapp

import "github.com/rbenzing/minutiae/internal/recordtypes/message"

// locationsOf is the position of a location message from the raw.location readLocation or readLegacyFeatures made, and the last
// position of a live share when the row holds one. A location message whose row was not read has a location without
// coordinates, never none; a stored value that is no number (num) makes the coordinates invalid, not missing.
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
	prefix := "message_location."
	if f.Table != tblMessage {
		prefix = "" // the legacy row holds the columns itself
	}
	at := func(name string) any {
		if f.Unknown[prefix+name] == typeMismatch {
			return typeMismatch
		}
		return loc[name]
	}
	l := message.NewLocation(kind, at("latitude"), at("longitude"))
	l.Name, _ = loc["place_name"].(string)
	l.Address, _ = loc["place_address"].(string)
	out := []message.Location{l}
	if lat, lon := at("live_location_final_latitude"), at("live_location_final_longitude"); lat != nil || lon != nil {
		out = append(out, message.NewLocation(message.LocationLiveFinal, lat, lon))
	}
	return out
}
