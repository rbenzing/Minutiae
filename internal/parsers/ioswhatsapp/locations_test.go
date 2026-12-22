package ioswhatsapp_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// positions are the locations of r as "kind coordinates".
func positions(t *testing.T, r records.Record) []string {
	t.Helper()
	b, err := json.Marshal(r.Payload)
	if err != nil {
		t.Fatal(err)
	}
	m, err := message.Decode(1, b)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range m.Locations {
		out = append(out, l.Kind+" "+locations.Coordinates(l))
	}
	return out
}

// A stored value that is no coordinate is invalid, never missing: missing says that the row holds none.
func TestIOSWhatsAppStoredValuesThatAreNoCoordinate(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	cases := []struct {
		lat, lon any
		want     string
	}{
		{52.5, -13.25, "shared latitude 52.5, longitude -13.25"},
		{int64(5), int64(6), "shared latitude 5, longitude 6"},
		{"52.52", "13.4", "shared no coordinates (invalid)"},
		{"52.52", 13.4, "shared no coordinates (invalid)"},
		{[]byte{1}, []byte{2}, "shared no coordinates (invalid)"},
		{nan, nan, "shared no coordinates (invalid)"},
		{nan, 1.0, "shared no coordinates (invalid)"},
		{inf, 1.0, "shared no coordinates (invalid)"},
		{nil, 1.0, "shared no coordinates (partial)"},
		{nil, nil, "shared no coordinates (missing)"},
	}
	db, wal := buildChat(nil, func(tb chatTables) {
		tb["ZWACHATSESSION"].put(1, map[string]any{"ZSESSIONTYPE": int64(0), "ZCONTACTJID": p1})
		for i, c := range cases {
			pk := int64(i + 1)
			tb["ZWAMESSAGE"].put(pk, map[string]any{"Z_ENT": int64(9), "ZCHATSESSION": int64(1), "ZISFROMME": int64(0), "ZMESSAGETYPE": int64(5), "ZMESSAGEDATE": goodDate, "ZMEDIAITEM": pk})
			tb["ZWAMEDIAITEM"].put(pk, map[string]any{"ZMESSAGE": pk, "ZLATITUDE": c.lat, "ZLONGITUDE": c.lon})
		}
	})
	recs, _ := runChat(t, db, wal)
	for i, c := range cases {
		if got := positions(t, recs[int64(i+1)]); !slices.Equal(got, []string{c.want}) {
			t.Errorf("%v, %v: %q, want %q", c.lat, c.lon, got, c.want)
		}
	}
}
