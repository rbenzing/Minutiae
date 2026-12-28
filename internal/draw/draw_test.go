package draw

import (
	"errors"
	"math"
	"slices"
	"testing"
)

func view(t *testing.T, lat, lon, span string) View {
	t.Helper()
	v, err := ParseView(lat, lon, span)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseView(t *testing.T) {
	if v := view(t, "", "", ""); v != World {
		t.Errorf("no view asked for: %+v", v)
	}
	for _, bad := range [][3]string{
		{"x", "0", "1"},
		{"0", "x", "1"},
		{"0", "0", "x"},
		{"0", "0", ""},
		{"", "", "5"},
		{"NaN", "0", "1"},
		{"0", "NaN", "1"},
		{"0", "0", "NaN"},
		{"Inf", "0", "1"},
		{"0", "-Inf", "1"},
		{"0", "0", "Inf"},
		{"91", "0", "1"},
		{"0", "181", "1"},
		{"0", "0", "181"},
		{"0", "0", "0"},
		{"0", "0", "-1"},
		{"0", "0", "0.00001"},
	} {
		if _, err := ParseView(bad[0], bad[1], bad[2]); !errors.Is(err, ErrView) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// a view does not go past a pole
	if v := view(t, "89", "10", "20"); v.Lat != 80 {
		t.Errorf("at the pole: %+v", v)
	}
}

func TestMovesStayViews(t *testing.T) {
	for _, v := range []View{World, view(t, "0", "179.9", "2"), view(t, "-90", "-180", "0.001"), view(t, "60", "0", "90")} {
		for i, w := range []View{v.Nearer(), v.Farther(), v.North(), v.South(), v.East(), v.West()} {
			lat, lon, span := w.Texts()
			if got, err := ParseView(lat, lon, span); err != nil || got != w {
				t.Errorf("move %d of %+v: %+v read as %+v, %v", i, v, w, got, err)
			}
		}
	}
	if World.Farther() != World || World.North() != World {
		t.Error("the world has more around it")
	}
	v := World
	for range 100 {
		v = v.Nearer()
	}
	if v.Span != MinSpan {
		t.Errorf("the nearest view: %+v", v)
	}
	if east := view(t, "0", "179", "2").East(); east.Lon > -175 {
		t.Errorf("east of 179: %+v", east)
	}
}

// Every place of the world is in the view of the whole world, at the place that the numbers say.
func TestAt(t *testing.T) {
	for _, c := range []struct{ lat, lon, x, y float64 }{
		{0, 0, Width / 2, Height / 2}, {90, 0, Width / 2, 0}, {-90, 0, Width / 2, Height}, {0, -180, 0, Height / 2}, {0, 180, 0, Height / 2}, {45, 90, Width * 3 / 4, Height / 4},
	} {
		if x, y, in := World.At(c.lat, c.lon); !in || x != c.x || y != c.y {
			t.Errorf("%v, %v: %v %v %v", c.lat, c.lon, x, y, in)
		}
	}
	v := view(t, "0", "180", "10") // both sides of 180 degrees
	x1, _, in1 := v.At(0, 179)
	x2, _, in2 := v.At(0, -179)
	if !in1 || !in2 || x2-x1 != 2*Height/10 {
		t.Errorf("across 180 degrees: %v %v %v %v", x1, in1, x2, in2)
	}
	if _, _, in := v.At(0, 0); in {
		t.Error("the other side of the world is in view")
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, _, in := World.At(bad, 0); in {
			t.Errorf("latitude %v is in view", bad)
		}
		if _, _, in := World.At(0, bad); in {
			t.Errorf("longitude %v is in view", bad)
		}
	}
}

// A pole is in every view that goes up to it, however near.
func TestThePolesAreInView(t *testing.T) {
	for _, pole := range []float64{90, -90} {
		for span := 180.0; span > MinSpan; span /= 1.37 {
			v := View{pole, 12.3456789, span}.normal()
			if x, y, in := v.At(pole, 50); !in && v.lonSpan() == 360 {
				t.Errorf("%v is not in %+v: %v %v", pole, v, x, y)
			}
			if x, y, in := v.At(pole, v.Lon); !in || x < 0 || x > Width || y < 0 || y > Height {
				t.Errorf("%v is not in %+v: %v %v", pole, v, x, y)
			}
		}
	}
	v := World
	for range 12 {
		v = v.Nearer()
		for range 20 {
			v = v.North()
		}
		if _, _, in := v.At(90, v.Lon); !in {
			t.Errorf("as far north as it goes, %+v has no pole", v)
		}
	}
}

// scattered are n points all over the world, the same every time, some at one place.
func scattered(n int) []Point {
	out := make([]Point, n)
	for i := range out {
		out[i] = Point{Lat: math.Mod(float64(i)*37.7, 180) - 90, Lon: math.Mod(float64(i)*101.3, 360) - 180, NotLive: i%3 == 0}
		if i%5 == 0 {
			out[i].Lat, out[i].Lon = 52.5, 13.4
		}
	}
	return out
}

func TestEveryPointIsInOneCircle(t *testing.T) {
	points := append(scattered(5000), Point{Lat: 90}, Point{Lat: -90, Lon: 180}, Point{Lon: -180}, Point{})
	for _, v := range []View{World, view(t, "52", "13", "20"), view(t, "0", "180", "60"), view(t, "-90", "0", "1")} {
		seen, inView, notLive := map[int]int{}, 0, 0
		for _, p := range points {
			if _, _, in := v.At(p.Lat, p.Lon); in {
				inView++
			}
		}
		circles := Cluster(v, points)
		for i, c := range circles {
			for _, p := range c.Points {
				seen[p]++
				if points[p].NotLive {
					notLive++
				}
			}
			notLive -= c.NotLive
			if c.X < 0 || c.X > Width || c.Y < 0 || c.Y > Height {
				t.Errorf("%+v: a circle outside: %v %v", v, c.X, c.Y)
			}
			for _, o := range circles[:i] {
				if math.Hypot(c.X-o.X, c.Y-o.Y) < c.R+o.R {
					t.Errorf("%+v: two circles lie over each other", v)
				}
			}
		}
		if len(seen) != inView || notLive != 0 {
			t.Errorf("%+v: %d points in circles, %d in view, not live differ by %d", v, len(seen), inView, notLive)
		}
		for p, n := range seen {
			if n != 1 {
				t.Errorf("point %d is in %d circles", p, n)
			}
		}
	}
	if len(Cluster(World, nil)) != 0 {
		t.Error("a circle of nothing")
	}
}

// A circle leads nearer until its places cannot be told apart, and always comes to that end.
func TestNearerEnds(t *testing.T) {
	points := append(scattered(3000), Point{Lat: 52.5000001, Lon: 13.4}, Point{Lat: 90}, Point{Lat: -90, Lon: 180}, Point{Lat: -89.99999, Lon: -77})
	for start := range Cluster(World, points) {
		v, want := World, start
		for step := 0; ; step++ {
			c := Cluster(v, points)[want]
			next, more := c.Nearer(v, points)
			if !more {
				break
			}
			if next.Span >= v.Span || step > 30 {
				t.Fatalf("circle %d: from %+v to %+v", start, v, next)
			}
			for _, p := range c.Points {
				if _, _, in := next.At(points[p].Lat, points[p].Lon); !in && next.Span != v.Nearer().Span {
					t.Errorf("point %d of the circle is not in %+v", p, next)
				}
			}
			v, want = next, 0
			if len(Cluster(v, points)) == 0 {
				t.Fatalf("nothing in %+v", v)
			}
		}
	}
	one := []Point{{Lat: 10, Lon: 20}}
	next, more := Cluster(World, one)[0].Nearer(World, one)
	if !more || next.Lat != 10 || next.Lon != 20 {
		t.Errorf("one place: %+v %v", next, more)
	}
	if _, more := Cluster(next, one)[0].Nearer(next, one); more {
		t.Error("one place leads nearer twice")
	}
	edge := []Point{{Lon: 179.999}, {Lon: -179.999}} // 2 thousandths of a degree apart, across 180
	v := view(t, "0", "180", "20")
	for range 2 { // the first step stops where there is still a map
		v, more = Cluster(v, edge)[0].Nearer(v, edge)
		if !more || v.Span > 1 {
			t.Fatalf("across 180 degrees: %+v %v", v, more)
		}
	}
	if len(Cluster(v, edge)) != 2 {
		t.Errorf("across 180 degrees the places are not apart: %+v", v)
	}
}

func TestGrid(t *testing.T) {
	for _, v := range []View{World, view(t, "52.5", "13.4", "0.001"), view(t, "0", "180", "7"), view(t, "89.9", "0", "0.1"), view(t, "60", "0", "90")} {
		var across, down int
		for _, l := range Grid(v) {
			if l.Latitude {
				down++
			} else {
				across++
			}
			if l.At < 0 || l.At > max(Width, Height) || l.Label == "" {
				t.Errorf("%+v: %+v", v, l)
			}
		}
		if across < 2 || across > 13 || down < 2 || down > 10 {
			t.Errorf("%+v: %d lines from north to south, %d from west to east", v, across, down)
		}
	}
	var labels []string
	for _, l := range Grid(view(t, "0", "180", "7")) {
		labels = append(labels, l.Label)
	}
	for _, want := range []string{"180°", "178° E", "178° W", "0°", "2° N", "2° S"} {
		if !slices.Contains(labels, want) {
			t.Errorf("no line %s: %q", want, labels)
		}
	}
}

// The bar is as long as the distance it names: 1 degree of latitude is 111.2 km, and one of longitude half of that at 60.
func TestScale(t *testing.T) {
	for _, v := range []View{view(t, "0", "0", "10"), view(t, "60", "0", "1"), view(t, "-45", "170", "0.001")} {
		width, km, ok := Scale(v)
		if !ok || width <= 0 || width > Width/3 {
			t.Fatalf("%+v: %v %v %v", v, width, km, ok)
		}
		x1, _, _ := v.At(v.Lat, v.Lon)
		degrees := km / (111.195 * math.Cos(v.Lat*math.Pi/180))
		x2, _, _ := v.At(v.Lat, v.Lon+degrees)
		if math.Abs((x2-x1)/width-1) > 0.01 {
			t.Errorf("%+v: %v km is %v long, the bar %v", v, km, x2-x1, width)
		}
	}
	// at the upper and the lower side it is off by no more than a fifth, or there is none
	bars := 0
	for lat := -90.0; lat <= 90; lat += 2.5 {
		for span := 180.0; span > MinSpan; span /= 2 {
			v := View{lat, 0, span}.normal()
			if _, _, ok := Scale(v); !ok {
				continue
			}
			bars++
			for _, side := range []float64{v.Lat - v.Span/2, v.Lat + v.Span/2} {
				if off := math.Cos(side*math.Pi/180) / math.Cos(v.Lat*math.Pi/180); off < 0.799 || off > 1.201 {
					t.Errorf("%+v: at %v the bar is %.2f of what it says", v, side, off)
				}
			}
		}
	}
	if bars < 500 {
		t.Errorf("only %d views have a scale", bars)
	}
}

// The coast is whole, and lies where the coast is.
func TestCoast(t *testing.T) {
	lines, err := readCoast(coastFile)
	if err != nil {
		t.Fatal(err)
	}
	near := func(lat, lon float64) float64 {
		best := math.Inf(1)
		for _, l := range lines {
			for _, p := range l {
				best = min(best, math.Hypot(p.Lat-lat, (p.Lon-lon)*math.Cos(lat*math.Pi/180)))
			}
		}
		return best
	}
	for name, p := range map[string][2]float64{"Gibraltar": {36.1, -5.35}, "Cape Horn": {-55.98, -67.27}, "Cape of Good Hope": {-34.36, 18.47}, "North Cape": {71.17, 25.78}} {
		if d := near(p[0], p[1]); d > 1.5 {
			t.Errorf("%s is %.2f degrees from a coast", name, d)
		}
	}
	if d := near(47, 100); d < 5 {
		t.Errorf("a coast in the middle of Asia, %v degrees away", d)
	}
	if Coast(World) == "" || Coast(view(t, "36", "-5", "10")) == "" {
		t.Error("no coast is drawn")
	}
	if Coast(view(t, "36.1", "-5.3", "0.5")) != "" {
		t.Error("a coarse coast is drawn in a near view")
	}
	if Coast(view(t, "47", "100", "3")) != "" {
		t.Error("a coast is drawn in the middle of Asia")
	}
	for _, bad := range [][]byte{{1}, {2, 0, 1, 0, 1, 0}, {0xff, 0xff}, {0, 0}} {
		if _, err := readCoast(bad); err == nil {
			t.Errorf("%v is a coast", bad)
		}
	}
}

func FuzzView(f *testing.F) {
	f.Add("0", "0", "180", 1.0, 2.0)
	f.Add("-90", "180", "0.0005", -90.0, 180.0)
	f.Add("89.9999", "-179.9999", "44", 1e300, -1e300)
	f.Fuzz(func(t *testing.T, lat, lon, span string, plat, plon float64) {
		v, err := ParseView(lat, lon, span)
		if err != nil {
			return
		}
		points := []Point{{Lat: plat, Lon: plon}, {Lat: v.Lat, Lon: v.Lon}}
		n := 0
		for _, c := range Cluster(v, points) {
			n += len(c.Points)
			if next, more := c.Nearer(v, points); more && next.Span >= v.Span {
				t.Errorf("%+v does not come nearer: %+v", v, next)
			}
		}
		if n < 1 {
			t.Errorf("the middle of %+v is not in it", v)
		}
		if g := Grid(v); len(g) == 0 || len(g) > 40 {
			t.Errorf("%+v: %d lines", v, len(g))
		}
		Scale(v)
		Coast(v)
		USA(v, Cluster(v, points))
	})
}

func TestAround(t *testing.T) {
	for n := range 41 {
		spots := Around(n)
		if len(spots) != n || !slices.Equal(spots, Around(n)) {
			t.Fatalf("%d spots for %d", len(spots), n)
		}
		for i, a := range spots {
			if a.X < 0 || a.X > RingWidth || a.Y < 0 || a.Y > RingHeight {
				t.Errorf("%d: spot %d is outside: %+v", n, i, a)
			}
			for _, b := range spots[:i] {
				if a.Left == b.Left && math.Abs(a.Y-b.Y) < RowHeight {
					t.Errorf("%d: the names of two spots lie over each other: %+v %+v", n, a, b)
				}
			}
		}
	}
}

// A line between two spots of a side does not touch the spots between them: it would look like two links.
func TestBendPassesTheSpotsBetween(t *testing.T) {
	for _, n := range []int{5, 12, MaxSpots} {
		spots := Around(n)
		for i := range spots {
			for j := range i {
				a, b := spots[i], spots[j]
				c := Bend(a, b)
				for step := 0.0; step <= 1; step += 0.01 {
					x := (1-step)*(1-step)*a.X + 2*step*(1-step)*c.X + step*step*b.X
					y := (1-step)*(1-step)*a.Y + 2*step*(1-step)*c.Y + step*step*b.Y
					for k, s := range spots {
						if k != i && k != j && math.Hypot(x-s.X, y-s.Y) < 10 {
							t.Fatalf("of %d: the line from %d to %d touches %d", n, j, i, k)
						}
					}
				}
			}
		}
	}
}

// The order keeps everyone once, is always the same, and puts those who are linked beside each other.
func TestOrder(t *testing.T) {
	links := []Link{{0, 3, 9}, {3, 5, 8}, {1, 4, 7}, {2, 2, 5}, {7, 1, 1}}
	got := Order(6, links)
	if want := []int{0, 3, 5, 1, 4, 2}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
	if !slices.Equal(Order(2, nil), []int{0, 1}) || len(Order(0, links)) != 0 {
		t.Error("without links")
	}
}
