// Package draw works out where the shapes of the drawings in the case window stand (plan 9C): the circles, the grid, the
// scale and the coast of a map, and the places of the addresses of a graph. Numbers go in, and numbers and the names of the embedded map come out: it
// knows no case, no record and no text of one.
package draw

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// The size of a map, in the units of the drawing.
const (
	Width  = 1000.0
	Height = 500.0
)

const (
	// MinSpan is the height in degrees of the nearest view: about 55 m.
	MinSpan = 0.0005
	// Step is how many times higher the next farther view is.
	Step = 3
	// placeSpan is the view that shows one single place, about 13 km high: a circle leads to no nearer one at first, as this one
	// still has the map of the United States.
	placeSpan = 0.12
	cell      = 50.0    // the side of the squares whose points are one circle
	degreeKM  = 111.195 // a degree of latitude on a sphere of 6371 km
)

// ErrView says that three texts are no view of a map.
var ErrView = errors.New("this is no view of the map")

// View is a part of the world: its middle and its height, in degrees. Its longitudes are drawn narrower by the cosine of
// the middle, so that near the middle a distance is as long to the east as to the north.
type View struct{ Lat, Lon, Span float64 }

// World is the view of everything.
var World = View{Span: 180}

// ParseView reads a view, World when all three are empty.
func ParseView(lat, lon, span string) (View, error) {
	if lat == "" && lon == "" && span == "" {
		return World, nil
	}
	var v View
	for _, f := range []struct {
		text     string
		to       *float64
		from, up float64
	}{{lat, &v.Lat, -90, 90}, {lon, &v.Lon, -180, 180}, {span, &v.Span, MinSpan, 180}} {
		x, err := strconv.ParseFloat(f.text, 64)
		if err != nil || !(x >= f.from && x <= f.up) { // not a number is in no range
			return World, fmt.Errorf("%w: %q is not between %v and %v", ErrView, f.text, f.from, f.up)
		}
		*f.to = x
	}
	return v.normal(), nil
}

// Texts are the three values that ParseView reads as v.
func (v View) Texts() (lat, lon, span string) {
	text := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	return text(v.Lat), text(v.Lon), text(v.Span)
}

// normal is v inside the world, with a middle of at most 7 decimals.
func (v View) normal() View {
	round := func(f, digits float64) float64 { return math.Round(f*digits) / digits }
	v.Span = round(min(max(v.Span, MinSpan), 180), 1e6)
	v.Lat = round(min(max(v.Lat, v.Span/2-90), 90-v.Span/2), 1e7)
	v.Lon = round(wrap(v.Lon), 1e7)
	return v
}

// wrap is a longitude or a difference of two between -180 and 180, 180 itself excluded.
func wrap(d float64) float64 {
	if d >= -180 && d < 180 {
		return d
	}
	d = math.Mod(d+180, 360)
	if d < 0 {
		d += 360
	}
	return d - 180
}

// lonSpan is the width of v in degrees of longitude, never more than once around.
func (v View) lonSpan() float64 {
	return min(360, v.Span*(Width/Height)/math.Cos(v.Lat*math.Pi/180))
}

// Nearer, Farther, North, South, East and West are the views around v.
func (v View) Nearer() View { return View{v.Lat, v.Lon, v.Span / Step}.normal() }

// Farther is v with more around it.
func (v View) Farther() View { return View{v.Lat, v.Lon, v.Span * Step}.normal() }

// North is v moved up by a third of its height.
func (v View) North() View { return View{v.Lat + v.Span/3, v.Lon, v.Span}.normal() }

// South is v moved down by a third of its height.
func (v View) South() View { return View{v.Lat - v.Span/3, v.Lon, v.Span}.normal() }

// East is v moved right by a third of its width.
func (v View) East() View { return View{v.Lat, v.Lon + v.lonSpan()/3, v.Span}.normal() }

// West is v moved left by a third of its width.
func (v View) West() View { return View{v.Lat, v.Lon - v.lonSpan()/3, v.Span}.normal() }

// place is where a position is drawn, in view or not.
func (v View) place(lat, lon float64) (x, y float64) {
	return Width/2 + wrap(lon-v.Lon)*Width/v.lonSpan(), Height/2 - (lat-v.Lat)*Height/v.Span
}

// At is where a position is drawn, and whether it is in v. What is no position is in no view.
func (v View) At(lat, lon float64) (x, y float64, in bool) {
	if !(math.Abs(lat) <= 90 && math.Abs(lon) <= 180) {
		return 0, 0, false
	}
	const slip = 1e-6 // what the numbers of a pole at the edge of a view can be off by
	x, y = v.place(lat, lon)
	if x < -slip || x > Width+slip || y < -slip || y > Height+slip {
		return x, y, false
	}
	return min(max(x, 0), Width), min(max(y, 0), Height), true
}

// Point is a position. NotLive is counted in its circle.
type Point struct {
	Lat, Lon float64
	NotLive  bool
}

// Circle stands for the points that lie together in a view: their middle, and a radius that has room for their number.
type Circle struct {
	X, Y, R float64
	NotLive int
	Points  []int // their places in the list that Cluster was given, in its order

	sumX, sumY float64
}

func (c *Circle) settle() {
	n := float64(len(c.Points))
	c.X, c.Y = c.sumX/n, c.sumY/n
	digits := len(strconv.Itoa(len(c.Points)))
	c.R = 7 + 3.5*float64(digits+(digits-1)/3)
}

// Cluster gives every point in v to exactly one circle. No two circles lie over each other, and the same points give the
// same circles.
func Cluster(v View, points []Point) []Circle {
	const across, down = int(Width / cell), int(Height / cell)
	var cells [across * down]*Circle
	for i, p := range points {
		x, y, in := v.At(p.Lat, p.Lon)
		if !in {
			continue
		}
		at := min(int(y/cell), down-1)*across + min(int(x/cell), across-1)
		c := cells[at]
		if c == nil {
			c = &Circle{}
			cells[at] = c
		}
		c.Points = append(c.Points, i)
		c.sumX, c.sumY = c.sumX+x, c.sumY+y
		if p.NotLive {
			c.NotLive++
		}
	}
	var out []Circle
	for _, c := range cells {
		if c != nil {
			c.settle()
			out = append(out, *c)
		}
	}
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				a, b := &out[i], out[j]
				if math.Hypot(a.X-b.X, a.Y-b.Y) >= a.R+b.R {
					continue
				}
				a.Points = append(a.Points, b.Points...)
				a.sumX, a.sumY, a.NotLive = a.sumX+b.sumX, a.sumY+b.sumY, a.NotLive+b.NotLive
				a.settle()
				out = slices.Delete(out, j, j+1)
				j, merged = i, true
			}
		}
	}
	for i := range out {
		slices.Sort(out[i].Points)
	}
	return out
}

// Nearer is the view that shows the points of c, a circle of v, apart from each other, or the one of placeSpan on the way there. It is false when there is none: they
// are at one place, or too near each other for any view.
func (c Circle) Nearer(v View, points []Point) (View, bool) {
	south, north, west, east := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, i := range c.Points {
		p := points[i]
		d := wrap(p.Lon - v.Lon) // from the middle, as the points can lie on both sides of 180 degrees
		south, north, west, east = min(south, p.Lat), max(north, p.Lat), min(west, d), max(east, d)
	}
	lat, lon := (south+north)/2, v.Lon+(west+east)/2
	size := max(north-south, (east-west)*math.Cos(lat*math.Pi/180)*Height/Width)
	span := placeSpan
	if size > 0 {
		span = max(size*1.4, MinSpan)
	}
	if v.Span > placeSpan*1.5 {
		span = max(span, placeSpan)
	}
	switch {
	case span*1.5 < v.Span:
		return View{lat, lon, span}.normal(), true
	case size > 0 && v.Span > MinSpan:
		return View{lat, lon, v.Span / Step}.normal(), true
	}
	return v, false
}

// GridLine is a line of equal latitude, At from the top, or of equal longitude, At from the left.
type GridLine struct {
	Latitude bool
	At       float64
	Label    string
}

// steps are the distances of grid lines, in degrees, with the decimals their numbers need.
var steps = []struct {
	degrees  float64
	decimals int
}{
	{60, 0},
	{30, 0},
	{10, 0},
	{5, 0},
	{2, 0},
	{1, 0},
	{0.5, 1},
	{0.2, 1},
	{0.1, 1},
	{0.05, 2},
	{0.02, 2},
	{0.01, 2},
	{0.005, 3},
	{0.002, 3},
	{0.001, 3},
	{0.0005, 4},
	{0.0002, 4},
	{0.0001, 4},
}

// Grid is the lines of latitude and longitude in v.
func Grid(v View) []GridLine {
	var out []GridLine
	for _, latitude := range []bool{true, false} {
		middle, span, length := v.Lon, v.lonSpan(), Width
		if latitude {
			middle, span, length = v.Lat, v.Span, Height
		}
		step := steps[len(steps)-1]
		for _, s := range steps {
			if span/s.degrees >= 3 {
				step = s
				break
			}
		}
		for k := math.Ceil((middle - span/2) / step.degrees); k <= math.Floor((middle+span/2)/step.degrees); k++ {
			degrees := k * step.degrees
			l := GridLine{Latitude: latitude, At: length/2 + (degrees-middle)*length/span, Label: longitude(degrees, step.decimals)}
			if latitude {
				l.At = length - l.At
				l.Label = named(degrees, step.decimals, " N", " S")
			}
			if l.At >= 0 && l.At <= length {
				out = append(out, l)
			}
		}
	}
	return out
}

func longitude(d float64, decimals int) string {
	d = wrap(d)
	if d == -180 {
		return "180°"
	}
	return named(d, decimals, " E", " W")
}

func named(d float64, decimals int, above, below string) string {
	text := strconv.FormatFloat(math.Abs(d), 'f', decimals, 64) + "°"
	switch {
	case d > 0:
		return text + above
	case d < 0:
		return text + below
	}
	return "0°"
}

// Scale is the length of a bar in the middle of v and the distance it stands for, from west to east. At the upper and the
// lower side the bar is off by no more than a fifth: it is false for a view, large or near a pole, for which no bar is.
func Scale(v View) (width, km float64, ok bool) {
	lonKM := v.lonSpan() * degreeKM * math.Cos(v.Lat*math.Pi/180) // from the left side to the right
	middle := math.Cos(v.Lat * math.Pi / 180)
	off := func(lat float64) bool { return math.Abs(math.Cos(lat*math.Pi/180)/middle-1) > 0.2 }
	if v.lonSpan() == 360 || off(v.Lat-v.Span/2) || off(v.Lat+v.Span/2) {
		return 0, 0, false
	}
	most := lonKM / 4
	km = math.Pow(10, math.Floor(math.Log10(most)))
	for _, n := range []float64{5, 2} {
		if km*n <= most {
			km *= n
			break
		}
	}
	return km * Width / lonKM, km, true
}
