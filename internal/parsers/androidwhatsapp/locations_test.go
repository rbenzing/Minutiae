package androidwhatsapp_test

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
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
func TestWhatsAppStoredValuesThatAreNoCoordinate(t *testing.T) {
	const ddl = "create table message_location(message_row_id integer primary key, latitude real, longitude real, " +
		"live_location_final_latitude real, live_location_final_longitude real)"
	nan, inf := math.NaN(), math.Inf(1)
	cases := []struct {
		typ  int64
		row  []any // latitude, longitude, the final pair; nil for no row
		want []string
	}{
		{5, []any{52.5, -13.25, nil, nil}, []string{"shared latitude 52.5, longitude -13.25"}},
		{5, []any{int64(5), int64(6), nil, nil}, []string{"shared latitude 5, longitude 6"}},
		{5, []any{"52.52", "13.4", nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{"52.52", 13.4, nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{[]byte{1}, []byte{2}, nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{nan, nan, nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{nan, 1.0, nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{inf, 1.0, nil, nil}, []string{"shared no coordinates (invalid)"}},
		{5, []any{nil, 1.0, nil, nil}, []string{"shared no coordinates (partial)"}},
		{5, []any{nil, nil, nil, nil}, []string{"shared no coordinates (missing)"}},
		{5, nil, []string{"shared no coordinates (missing)"}},
		{16, []any{1.5, 2.5, "a", "b"}, []string{"live latitude 1.5, longitude 2.5", "live_final no coordinates (invalid)"}},
		{16, []any{1.5, 2.5, nan, nil}, []string{"live latitude 1.5, longitude 2.5", "live_final no coordinates (invalid)"}},
		{16, []any{1.5, 2.5, 3.5, 4.5}, []string{"live latitude 1.5, longitude 2.5", "live_final latitude 3.5, longitude 4.5"}},
		{16, []any{1.5, 2.5, nil, nil}, []string{"live latitude 1.5, longitude 2.5"}},
	}
	db, wal := buildDB(map[string]string{"message_location": ddl}, func(tb tables) {
		jidRow(tb, 1, "15550000001", "s.whatsapp.net", "15550000001@s.whatsapp.net")
		tb["chat"].Insert(1, nil, int64(1), nil)
		for i, c := range cases {
			id := int64(i + 1)
			msgRow(tb, id, 1, 0, nil, c.typ, goodTS, nil)
			if c.row != nil {
				tb["message_location"].Insert(id, append([]any{nil}, c.row...)...)
			}
		}
	})
	recs := byRowid(t, runBytes(t, db, wal, remoteLive))
	for i, c := range cases {
		if got := positions(t, recs["message/"+strconv.Itoa(i+1)]); !slices.Equal(got, c.want) {
			t.Errorf("%v: %q, want %q", c.row, got, c.want)
		}
	}
}
