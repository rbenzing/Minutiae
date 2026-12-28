package draw

import (
	_ "embed" // the coast lines
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"sync"
)

// coastFile is the coast of Natural Earth, 1:110 million (public domain); tools/fixtures/coast.py makes it.
//
//go:embed coast.bin
var coastFile []byte

// CoastSpan is the height in degrees, about 220 km, of the nearest view with a coast: the lines are off by many
// kilometres, and nearer they would put a place on the wrong side of the water.
const CoastSpan = 2

var errCoast = errors.New("draw: the coast lines are damaged")

// coast is read once. The file is part of the program, and a test reads it.
var coast = sync.OnceValue(func() [][]Point {
	lines, err := readCoast(coastFile)
	if err != nil {
		panic(err)
	}
	return lines
})

func readCoast(b []byte) ([][]Point, error) {
	var out [][]Point
	next := func() (int, bool) {
		if len(b) < 2 {
			return 0, false
		}
		n := int(int16(binary.LittleEndian.Uint16(b))) //nolint:gosec // the file holds signed numbers
		b = b[2:]
		return n, true
	}
	for len(b) > 0 {
		n, ok := next()
		if !ok || n < 2 || len(b) < 4*n {
			return nil, errCoast
		}
		line := make([]Point, n)
		for i := range line {
			lon, _ := next()
			lat, _ := next()
			if lon < -18000 || lon > 18000 || lat < -9000 || lat > 9000 {
				return nil, errCoast
			}
			line[i] = Point{Lat: float64(lat) / 100, Lon: float64(lon) / 100}
		}
		out = append(out, line)
	}
	return out, nil
}

// Coast is the coast in v as the data of an SVG path, "" when none is in it or the view is too near for lines this coarse. Where
// USA draws the finer outline, it leaves the coast out.
func Coast(v View) string {
	if v.Span < CoastSpan {
		return ""
	}
	var replaced map[int]bool
	if v.Span <= usaFar {
		replaced = usa().parts
	}
	var p path
	part := 0
	for _, line := range coast() {
		p.begin()
		p.to(v, line[0].Lat, line[0].Lon, true)
		for _, q := range line[1:] {
			if replaced[part] {
				p.begin()
			}
			p.to(v, q.Lat, q.Lon, true)
			part++
		}
	}
	return string(p.out)
}

// path writes lines as the data of an SVG path. What is not in the view is left out.
type path struct {
	out      []byte
	x, y, at float64 // the point before, and its longitude from the middle
	has      bool    // there is a point before
	drawing  bool    // and the pen is on it

	// seen, when it is there, are the parts drawn: positions are then rounded to half a unit, and what falls on a part drawn
	// before, such as the other side of a motorway, is left out.
	seen map[[4]float64]bool
}

// begin is the start of a line.
func (p *path) begin() { p.has, p.drawing = false, false }

// to goes on to a position. One that is not to be kept is left out when it is drawn at the place of the point before.
func (p *path) to(v View, lat, lon float64, keep bool) {
	x, y := v.place(lat, lon)
	if p.seen != nil {
		x, y = math.Round(2*x)/2, math.Round(2*y)/2
	}
	at := wrap(lon - v.Lon)
	x0, y0, at0, has := p.x, p.y, p.at, p.has
	if has && !keep && math.Hypot(x-x0, y-y0) < 0.7 {
		return
	}
	p.x, p.y, p.at, p.has = x, y, at, true
	if !has {
		return
	}
	around := math.Abs(at-at0) > 180 // the line leaves on one side and enters on the other
	if around || max(x, x0) < 0 || min(x, x0) > Width || max(y, y0) < 0 || min(y, y0) > Height {
		p.drawing = false
		return
	}
	if p.seen != nil {
		part := [4]float64{x0, y0, x, y}
		if x < x0 || (x == x0 && y < y0) {
			part = [4]float64{x, y, x0, y0}
		}
		if p.seen[part] || (x == x0 && y == y0) {
			p.drawing = false
			return
		}
		p.seen[part] = true
	}
	if !p.drawing {
		p.point('M', x0, y0)
		p.drawing = true
	}
	p.point('L', x, y)
}

func (p *path) point(sign byte, x, y float64) {
	p.out = append(p.out, sign)
	p.out = strconv.AppendFloat(p.out, math.Round(x*10)/10, 'f', -1, 64)
	p.out = append(p.out, ' ')
	p.out = strconv.AppendFloat(p.out, math.Round(y*10)/10, 'f', -1, 64)
}
