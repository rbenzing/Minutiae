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

// coastSpan is the height in degrees, about 220 km, of the nearest view with a coast: the lines are off by many
// kilometres, and nearer they would put a place on the wrong side of the water.
const coastSpan = 2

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

// Coast is the coast in v as the data of an SVG path, "" when none is in it or the view is too near for lines this coarse.
func Coast(v View) string {
	if v.Span < coastSpan {
		return ""
	}
	var out []byte
	number := func(f float64) { out = strconv.AppendFloat(out, f, 'f', 1, 64) }
	for _, line := range coast() {
		drawing := false
		x, y := v.place(line[0].Lat, line[0].Lon)
		for i, p := range line[1:] {
			x0, y0 := x, y
			x, y = v.place(p.Lat, p.Lon)
			around := math.Abs(wrap(p.Lon-v.Lon)-wrap(line[i].Lon-v.Lon)) > 180 // the line leaves on one side and enters on the other
			if around || max(x, x0) < 0 || min(x, x0) > Width || max(y, y0) < 0 || min(y, y0) > Height {
				drawing = false
				continue
			}
			if !drawing {
				out = append(out, 'M')
				number(x0)
				out = append(out, ' ')
				number(y0)
				drawing = true
			}
			out = append(out, 'L')
			number(x)
			out = append(out, ' ')
			number(y)
		}
	}
	return string(out)
}
