package draw

import (
	"bytes"
	"compress/gzip"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// away is how far a position is from the nearest line of these kinds, in degrees of latitude.
func (l *land) away(lat, lon float64, road string, kinds ...int) float64 {
	best := math.Inf(1)
	narrow := math.Cos(lat * math.Pi / 180)
	for _, line := range l.lines {
		if !slices.Contains(kinds, line.kind) || (road != "" && l.roads[line.road] != road) {
			continue
		}
		for i := range line.dots[1:] {
			ay, ax := line.dots[i].at()
			by, bx := line.dots[i+1].at()
			ax, bx, ay, by = (ax-lon)*narrow, (bx-lon)*narrow, ay-lat, by-lat
			dx, dy := bx-ax, by-ay
			u := min(1, max(0, -(ax*dx+ay*dy)/(dx*dx+dy*dy)))
			best = min(best, math.Hypot(ax+u*dx, ay+u*dy))
		}
	}
	return best
}

// The lines lie where well-known places say that they are.
func TestUSALiesWhereItIs(t *testing.T) {
	l, err := readLand(usaFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		lat, lon float64
		road     string
		kinds    []int
		most     float64
	}{
		{"Golden Gate Bridge", 37.8199, -122.4783, "US 101", []int{motorway, highway}, 0.002},
		{"George Washington Bridge", 40.8517, -73.9527, "I-95", []int{motorway}, 0.002},
		{"Monahans, named W I- 20 in the source", 31.575, -102.89, "I-20", []int{motorway}, 0.02},
		{"Honolulu, on H-1", 21.31, -157.85, "I-H1", []int{motorway}, 0.02},
		{"Four Corners", 36.99898, -109.04522, "", []int{state}, 0.002},
		{"Key West", 24.5465, -81.7975, "", []int{outline}, 0.01},
		{"Peace Arch", 49.0021, -122.7565, "", []int{outline}, 0.01},
	} {
		if d := l.away(c.lat, c.lon, c.road, c.kinds...); d > c.most {
			t.Errorf("%s is %.4f degrees from its line", c.name, d)
		}
	}
	if d := l.away(39.8, -98.6, "", outline); d < 5 {
		t.Errorf("the middle of the country is %.1f degrees from its outline", d)
	}
	if d := l.away(31.846, -102.368, "I-20", motorway, highway); d < 0.02 { // its business road passes the middle of Odessa
		t.Errorf("I-20 is %.4f degrees from the middle of Odessa: a business road has its number", d)
	}
	// a route in two branches has the letter of the branch, and no other road beside it has the number without one
	for _, c := range []struct {
		name     string
		lat, lon float64
		road     string
	}{
		{"Dallas", 32.77, -96.81, "I-35E"},
		{"Fort Worth", 32.75, -97.32, "I-35W"},
		{"Minneapolis", 44.95, -93.27, "I-35W"},
		{"Indianola", 33.45, -90.65, "US 49W"},
		{"Bardstown", 37.81, -85.467, "US 31E"},
		{"Barbourville", 36.866, -83.889, "US 25E"},
		{"Burnsville", 35.917, -82.30, "US 19E"},
	} {
		if d := l.away(c.lat, c.lon, c.road, motorway, highway); d > 0.04 {
			t.Errorf("%s is %.4f degrees from %s", c.name, d, c.road)
		}
		if d := l.away(c.lat, c.lon, c.road[:len(c.road)-1], motorway, highway); d < 0.07 {
			t.Errorf("%s is %.4f degrees from %s without its letter", c.name, d, c.road)
		}
	}
	for _, none := range []string{"I-20W", "I-480N", "US 101N", "US 90W", "US 50E"} { // a direction of travel, no branch
		if slices.Contains(l.roads, none) {
			t.Errorf("%s is the number of a road", none)
		}
	}
	for _, road := range l.roads[1:] {
		if !regexp.MustCompile(`^(I-H?|US |[A-Z]{2} )[A-Z]?\d{1,4}[A-Z]?$`).MatchString(road) {
			t.Errorf("%q is no number of a road", road)
		}
	}
	for name, p := range map[string][2]float64{"New York": {40.7, -73.9}, "San Francisco": {37.77, -122.42}, "Honolulu": {21.3, -157.8}, "Anchorage": {61.2, -149.3}, "San Juan": {18.4, -66.1}, "Nashville": {36.2, -86.8}, "New Orleans": {29.95, -90.07}, "Corpus Christi": {27.8, -97.4}, "Augusta": {33.4, -82.1}, "Athens": {33.95, -83.4}, "Ventura": {34.28, -119.25}} {
		i := slices.IndexFunc(l.towns, func(t town) bool { return t.name == name })
		if i < 0 {
			t.Errorf("no town %s", name)
			continue
		}
		if lat, lon := l.towns[i].at(); math.Hypot(lat-p[0], lon-p[1]) > 0.15 {
			t.Errorf("%s is at %v %v", name, lat, lon)
		}
	}
	if l.towns[0].name != "New York" {
		t.Errorf("the largest town is %s", l.towns[0].name)
	}
}

// How much is drawn depends on how near the view is; nearer than the lines are good for, there are none.
func TestUSAByView(t *testing.T) {
	for _, c := range []struct {
		name, lat, lon, span string
		want                 string // O outline, S states, C counties, M motorways, H highways, T names of towns, R numbers of roads
	}{
		{"the world", "", "", "", ""},
		{"the country", "38.5", "-96", "28", "OSMT"},
		{"a state", "40", "-89", "3", "SCMHTR"},
		{"a town", "39.74", "-104.99", "0.1", "MHTR"},
		{"too near", "39.74", "-104.99", "0.099", ""},
		{"Europe", "50", "10", "20", ""},
	} {
		m := USA(view(t, c.lat, c.lon, c.span), nil)
		var got string
		for _, p := range []struct{ sign, path string }{{"O", m.Outline}, {"S", m.States}, {"C", m.Counties}, {"M", m.Motorways}, {"H", m.Highways}} {
			if p.path != "" {
				got += p.sign
			}
		}
		for i, road := range []bool{false, true} {
			if slices.ContainsFunc(m.Names, func(n Name) bool { return n.Road == road }) {
				got += string("TR"[i])
			}
		}
		if c.name == "a town" { // whether a county ends in it does not matter
			got = strings.ReplaceAll(got, "C", "")
		}
		if c.name == "a state" {
			got = strings.ReplaceAll(got, "O", "")
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if m.Any() != (c.want != "") {
			t.Errorf("%s: any is %v", c.name, m.Any())
		}
	}
	if m := USA(view(t, "52", "179.9", "5"), nil); m.Outline == "" { // the Aleutian Islands lie on both sides
		t.Error("nothing at 180 degrees")
	}
}

// No name lies over another, over a circle or outside, and the larger town comes first.
func TestNamesHaveRoom(t *testing.T) {
	for _, at := range [][3]string{{"38.5", "-96", "28"}, {"40.7", "-74", "3"}, {"40.7", "-74", "0.35"}, {"34", "-118", "1"}, {"61", "-150", "9"}} {
		v := view(t, at[0], at[1], at[2])
		circles := Cluster(v, []Point{{Lat: v.Lat, Lon: v.Lon}, {Lat: v.Lat + v.Span/5, Lon: v.Lon}, {Lat: v.Lat, Lon: v.Lon - v.Span/3}, {Lat: v.Lat, Lon: v.Lon - v.Span/3, NotLive: true}})
		names := USA(v, circles).Names
		if len(names) < 5 {
			t.Errorf("%v: %d names", at, len(names))
		}
		for i, n := range names {
			b := n.box()
			if b.left < 0 || b.right > Width || b.top < 0 || b.bottom > Height {
				t.Errorf("%v: %s is outside", at, n.Text)
			}
			for _, c := range circles {
				under := box{c.X - 10, c.Y + c.R, c.X + 10, c.Y + c.R + 15} // how many are not live stands here
				if b.touches(c) || (c.NotLive > 0 && b.over(under)) {
					t.Errorf("%v: %s lies over a circle", at, n.Text)
				}
			}
			for _, o := range names[:i] {
				if b.over(o.box()) {
					t.Errorf("%v: %s lies over %s", at, n.Text, o.Text)
				}
			}
			for j, o := range names {
				if i != j && !o.Road && b.left < o.DotX && o.DotX < b.right && b.top < o.DotY && o.DotY < b.bottom {
					t.Errorf("%v: %s lies over the dot of %s", at, n.Text, o.Text)
				}
			}
		}
	}
	if names := USA(view(t, "38.5", "-96", "28"), nil).Names; names[0].Text != "New York" || !slices.ContainsFunc(names, func(n Name) bool { return n.Text == "Chicago" }) {
		t.Errorf("the towns of the country: %+v", names)
	}
}

// A road with a number has it in the view of a town, also when a town stands on the middle of its longest line. From far there
// are the interstates alone: crumbs of town motorways say nothing.
func TestRoadsByView(t *testing.T) {
	names := USA(view(t, "39.74", "-104.99", "0.3"), nil).Names
	for _, want := range []string{"I-25", "I-70"} {
		if !slices.ContainsFunc(names, func(n Name) bool { return n.Road && n.Text == want }) {
			t.Errorf("Denver has no %s", want)
		}
	}
	far, near := USA(view(t, "38.5", "-96", "28"), nil).Motorways, USA(view(t, "38.5", "-96", "9"), nil).Motorways
	if far == "" || near == "" || len(far) > 300_000 {
		t.Errorf("motorways: %d bytes from far, %d from near", len(far), len(near))
	}
}

// A road that is alone in a view has its number, also where the middle of its line is outside.
func TestRoadThroughAnEmptyViewHasItsNumber(t *testing.T) {
	for want, at := range map[string][3]string{
		"I-15": {"44.529", "-112.266", "0.15"}, "I-40": {"34.727", "-116.243", "0.25"}, "US 395": {"44.275", "-118.974", "0.15"}, "I-10": {"30.892", "-102.191", "0.1"},
	} {
		if names := USA(view(t, at[0], at[1], at[2]), nil).Names; !slices.ContainsFunc(names, func(n Name) bool { return n.Road && n.Text == want }) {
			t.Errorf("%s has no number in %v: %+v", want, at, names)
		}
	}
}

// The first step from the world to one place, or to places close together, shows the map; from there it goes on.
func TestFirstStepShowsTheLand(t *testing.T) {
	for name, points := range map[string][]Point{
		"one place": {{Lat: 39.74, Lon: -104.99}}, "a street": {{Lat: 39.74, Lon: -104.99}, {Lat: 39.741, Lon: -104.991}},
	} {
		v, more := Cluster(World, points)[0].Nearer(World, points)
		if !more || !USA(v, nil).Any() {
			t.Errorf("%s: %+v shows no map", name, v)
		}
		if next, more := Cluster(v, points)[0].Nearer(v, points); more != (len(points) > 1) || (more && next.Span >= USASpan) {
			t.Errorf("%s: then %+v, %v", name, next, more)
		}
	}
}

// What the drawing leaves out as drawn before, or as too small, leaves no gap: it passes the towns that lie on a road.
func TestRoadsAreDrawnWhole(t *testing.T) {
	for _, span := range []string{"28", "9", "3", "0.5"} {
		for name, p := range map[string][2]float64{
			"Ozona": {30.71, -101.20}, "Junction": {30.50, -99.77}, "Kerrville": {30.07, -99.11}, "Van Horn": {31.04, -104.83}, "Pecos": {31.40, -103.50}, "Monahans": {31.575, -102.89},
			"Ritzville": {47.12, -118.38}, "Barstow": {34.9, -117.0}, "Elko": {40.84, -115.77}, "Tucumcari": {35.16, -103.72},
		} {
			v := view(t, strconv.FormatFloat(p[0], 'f', -1, 64), strconv.FormatFloat(p[1], 'f', -1, 64), span)
			x, y, _ := v.At(p[0], p[1])
			most := 2 + 0.01*Height/v.Span
			if d := fromPath(t, USA(v, nil).Motorways, x, y); d > most {
				t.Errorf("%s in a view of %s: the road passes %.1f away, at most %.1f", name, span, d, most)
			}
		}
	}
}

// fromPath is how far a point is from the lines of a path.
func fromPath(t *testing.T, path string, x, y float64) float64 {
	t.Helper()
	best, x0, y0 := math.Inf(1), 0.0, 0.0
	for _, m := range regexp.MustCompile(`([ML])(\S+?) ([^ML]+)`).FindAllStringSubmatch(path, -1) {
		x1, err1 := strconv.ParseFloat(m[2], 64)
		y1, err2 := strconv.ParseFloat(m[3], 64)
		if err1 != nil || err2 != nil {
			t.Fatal(m)
		}
		if dx, dy := x1-x0, y1-y0; m[1] == "L" && dx*dx+dy*dy > 0 {
			u := min(1, max(0, ((x-x0)*dx+(y-y0)*dy)/(dx*dx+dy*dy)))
			best = min(best, math.Hypot(x0+u*dx-x, y0+u*dy-y))
		}
		x0, y0 = x1, y1
	}
	return best
}

// A drawing stays small enough for a page, however much there is.
func TestUSAIsBounded(t *testing.T) {
	most := 0
	for _, span := range []string{"60", "30", "28", "9.4", "5", "3.2", "3.1", "1.05", "0.35", "0.1"} {
		for _, p := range [][2]string{{"38.5", "-96"}, {"40.7", "-74"}, {"34", "-118"}, {"41.9", "-87.7"}, {"32.8", "-97"}, {"58", "-135"}, {"37.2", "-84.6"}} {
			m := USA(view(t, p[0], p[1], span), nil)
			most = max(most, len(m.Outline)+len(m.States)+len(m.Counties)+len(m.Motorways)+len(m.Highways))
		}
	}
	if t.Logf("the largest drawing has %d bytes", most); most > 1_000_000 {
		t.Errorf("a drawing of %d bytes", most)
	}
}

// Where the fine outline is drawn the coarse coast is not, and elsewhere it stays.
func TestCoastBesideTheOutline(t *testing.T) {
	florida, cuba := view(t, "28.5", "-81", "2.5"), view(t, "21.5", "-79", "3")
	if Coast(florida) != "" {
		t.Error("Florida has two coasts")
	}
	if Coast(cuba) == "" {
		t.Error("Cuba has no coast")
	}
	if Coast(view(t, "54.55", "-130.52", "2")) == "" { // by Prince Rupert, near the border and no part of the country
		t.Error("British Columbia has no coast")
	}
	if Coast(view(t, "53", "-5", "10")) == "" {
		t.Error("Ireland has no coast")
	}
}

func TestDamagedLandIsRefused(t *testing.T) {
	z, err := gzip.NewReader(bytes.NewReader(usaFile))
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if _, err := raw.ReadFrom(z); err != nil { //nolint:gosec // our own file
		t.Fatal(err)
	}
	pack := func(b []byte) []byte {
		var out bytes.Buffer
		w := gzip.NewWriter(&out)
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	for name, bad := range map[string][]byte{
		"no gzip": {1, 2}, "cut gzip": usaFile[:1000], "nothing": pack(nil), "cut": pack(raw.Bytes()[:raw.Len()/2]), "more": pack(append(raw.Bytes(), 0)),
		"many roads": pack([]byte{0xff, 0xff, 0xff, 0xff, 0x0f}), "bad kind": pack([]byte{0, 1, 9, 0, 2, 0, 0, 0, 0, 0, 0}),
		"bad road": pack([]byte{0, 1, 0, 5, 2, 0, 0, 0, 0, 0, 0}), "one point": pack([]byte{0, 1, 0, 0, 1, 0, 0, 0, 0}),
		"many points": pack([]byte{0, 1, 0, 0, 0xff, 0xff, 0xff, 0xff, 0x0f}), "no position": pack([]byte{0, 1, 0, 0, 2, 0xfe, 0xff, 0xff, 0x0f, 0, 0, 0, 0, 0}),
	} {
		if _, err := readLand(bad); err == nil {
			t.Errorf("%s: it was read", name)
		}
	}
}
