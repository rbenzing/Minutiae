package draw

import (
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed" // the map of the United States
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// usaFile is the map of the United States of its Census Bureau (public domain); tools/fixtures/usa.py makes it and says
// how it is written.
//
//go:embed usa.bin
var usaFile []byte

// The heights in degrees of the views that show the map of the United States, or a part of it.
const (
	// USASpan is the nearest one, about 11 km: a line can be off by 100 m, and nearer it would put a place on the wrong
	// side of a road.
	USASpan      = 0.1
	usaFar       = 60 // farther, the coarse coast is enough
	motorwaySpan = 30
	allMotorways = 10 // farther, only the interstates
	countySpan   = 5
	highwaySpan  = 3.2
	numberSpan   = 5
)

const (
	usaUnit  = 2000 // positions of the file in a degree
	maxTowns = 40   // names in one drawing
	maxRoads = 30   // numbers of roads in one drawing
)

// Country is the view of the United States without Alaska and the islands.
var Country = View{Lat: 38.5, Lon: -96, Span: 28}

// The kinds of lines, as in the file.
const (
	outline = iota
	state
	county
	motorway
	highway
	kinds
)

var errLand = errors.New("draw: the map of the United States is damaged")

// dot is a position of the file.
type dot struct{ x, y int32 }

func (d dot) at() (lat, lon float64) { return float64(d.y) / usaUnit, float64(d.x) / usaUnit }

type landLine struct {
	kind, road int
	low, high  dot // the corners around it
	dots       []dot
}

type town struct {
	dot
	name string
}

type land struct {
	roads []string // the numbers, from 1
	lines []landLine
	towns []town       // the largest first
	parts map[int]bool // of the coarse coast, that the outline replaces
}

// usa is read once. The file is part of the program, and a test reads it.
var usa = sync.OnceValue(func() *land {
	l, err := readLand(usaFile)
	if err != nil {
		panic(err)
	}
	return l
})

func readLand(file []byte) (*land, error) {
	z, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		return nil, errors.Join(errLand, err)
	}
	b, err := io.ReadAll(z) //nolint:gosec // a part of the program
	if err != nil {
		return nil, errors.Join(errLand, err)
	}
	bad := false
	// count is a number up to most
	count := func(most int) int {
		n, size := binary.Uvarint(b)
		if size <= 0 || n > uint64(most) { //nolint:gosec // never negative
			bad, b = true, nil
			return 0
		}
		b = b[size:]
		return int(n) //nolint:gosec // at most most
	}
	text := func() string {
		n := count(len(b))
		if bad || n > len(b) || !utf8.Valid(b[:n]) {
			bad = true
			return ""
		}
		s := string(b[:n])
		b = b[n:]
		return s
	}
	var last dot
	position := func() dot {
		for _, f := range []struct {
			to   *int32
			most int
		}{{&last.x, 180 * usaUnit}, {&last.y, 90 * usaUnit}} {
			n := count(4 * 180 * usaUnit)
			d := n >> 1
			if n&1 == 1 {
				d = -d - 1
			}
			if d += int(*f.to); d < -f.most || d > f.most {
				bad = true
				return dot{}
			}
			*f.to = int32(d) //nolint:gosec // a position
		}
		return last
	}
	l := &land{roads: []string{""}, parts: map[int]bool{}}
	for range count(len(b)) {
		l.roads = append(l.roads, text())
	}
	for range count(len(b)) {
		line := landLine{kind: count(kinds - 1), road: count(len(l.roads) - 1)}
		n := count(len(b))
		if bad || n < 2 || n > len(b)/2 {
			return nil, errLand
		}
		line.dots = make([]dot, n)
		for i := range line.dots {
			line.dots[i] = position()
		}
		line.low, line.high = line.dots[0], line.dots[0]
		for _, d := range line.dots {
			line.low = dot{min(line.low.x, d.x), min(line.low.y, d.y)}
			line.high = dot{max(line.high.x, d.x), max(line.high.y, d.y)}
		}
		l.lines = append(l.lines, line)
	}
	for range count(len(b)) {
		l.towns = append(l.towns, town{position(), text()})
	}
	part := 0
	for range count(len(b)) {
		part += count(1 << 16)
		l.parts[part] = true
	}
	if bad || len(b) > 0 {
		return nil, errLand
	}
	return l, nil
}

// Name is the name of a town, or the number of a road, and where it is written: X is its left end and Y its middle. A town
// has a dot at DotX, DotY.
type Name struct {
	X, Y, DotX, DotY float64
	Text             string
	Road             bool
}

// The room of a letter; the letters of the page are smaller.
const (
	nameWide = 6.6
	nameHigh = 13.0
)

type box struct{ left, top, right, bottom float64 }

func (n Name) box() box {
	return box{n.X, n.Y - nameHigh/2, n.X + n.wide(), n.Y + nameHigh/2}
}

func (n Name) wide() float64 { return nameWide * float64(utf8.RuneCountInString(n.Text)) }

func (b box) over(o box) bool {
	return b.left < o.right && o.left < b.right && b.top < o.bottom && o.top < b.bottom
}

func (b box) touches(c Circle) bool {
	return math.Hypot(c.X-min(max(c.X, b.left), b.right), c.Y-min(max(c.Y, b.top), b.bottom)) < c.R
}

// Land is what a view shows of the United States: lines as the data of SVG paths, "" for none, and names.
type Land struct {
	Outline, States, Counties, Motorways, Highways string
	Names                                          []Name
}

// Any says whether there is anything of the country in the view.
func (l Land) Any() bool {
	return l.Outline+l.States+l.Counties+l.Motorways+l.Highways != "" || len(l.Names) > 0
}

// USA is the map of the United States in v. Its names leave the circles free, and what finds no room has no name.
func USA(v View, circles []Circle) Land {
	if v.Span > usaFar || v.Span < USASpan {
		return Land{}
	}
	l := usa()
	least := [kinds]float64{usaFar, usaFar, countySpan, motorwaySpan, highwaySpan}
	var paths [kinds]path
	for i := range paths {
		paths[i].seen = map[[4]float64]bool{}
	}
	type numbered struct {
		x, y, long float64
	}
	numbers := map[int][]numbered{} // where the number of a road can stand: the middles of its lines
	for _, line := range l.lines {
		if v.Span > least[line.kind] || !v.holds(line.low, line.high) {
			continue
		}
		if line.kind == motorway && v.Span > allMotorways && !interstate(l.roads[line.road]) {
			continue
		}
		p := &paths[line.kind]
		p.begin()
		for i, d := range line.dots {
			lat, lon := d.at()
			p.to(v, lat, lon, i == len(line.dots)-1)
		}
		if line.road == 0 || v.Span > numberSpan {
			continue
		}
		lat, lon := line.dots[len(line.dots)/2].at()
		x, y, in := v.At(lat, lon)
		x1, y1 := v.place(line.low.at())
		x2, y2 := v.place(line.high.at())
		if in {
			numbers[line.road] = append(numbers[line.road], numbered{x, y, math.Hypot(x2-x1, y2-y1)})
		}
	}
	out := Land{
		Outline: string(paths[outline].out), States: string(paths[state].out), Counties: string(paths[county].out),
		Motorways: string(paths[motorway].out), Highways: string(paths[highway].out),
	}
	free := func(b box) bool {
		return b.left >= 0 && b.right <= Width && b.top >= 0 && b.bottom <= Height &&
			!slices.ContainsFunc(circles, b.touches) && !slices.ContainsFunc(out.Names, func(n Name) bool { return b.over(n.box()) })
	}
	for _, t := range l.towns {
		if len(out.Names) == maxTowns {
			break
		}
		lat, lon := t.at()
		x, y, in := v.At(lat, lon)
		if !in {
			continue
		}
		n := Name{DotX: x, DotY: y, Text: t.name}
		const gap = 5
		for _, at := range [][2]float64{{x + gap, y}, {x - gap - n.wide(), y}, {x - n.wide()/2, y - gap - nameHigh/2}, {x - n.wide()/2, y + gap + nameHigh/2}} {
			if n.X, n.Y = at[0], at[1]; free(n.box()) {
				out.Names = append(out.Names, n)
				break
			}
		}
	}
	order := make([]int, 0, len(numbers))
	for road, at := range numbers {
		slices.SortStableFunc(at, func(a, b numbered) int { return cmp.Compare(b.long, a.long) })
		order = append(order, road)
	}
	class := func(road int) int {
		switch text := l.roads[road]; {
		case interstate(text):
			return 0
		case strings.HasPrefix(text, "US "):
			return 1
		}
		return 2
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(class(a)-class(b), cmp.Compare(numbers[b][0].long, numbers[a][0].long), a-b)
	})
	towns := len(out.Names)
	for _, road := range order {
		if len(out.Names)-towns == maxRoads {
			break
		}
		for _, at := range numbers[road] {
			n := Name{X: at.x, Y: at.y, Text: l.roads[road], Road: true}
			n.X -= n.wide() / 2
			if free(n.box()) {
				out.Names = append(out.Names, n)
				break
			}
		}
	}
	return out
}

func interstate(road string) bool { return strings.HasPrefix(road, "I-") }

// holds says whether a part of what lies between two corners can be in v.
func (v View) holds(low, high dot) bool {
	south, west := low.at()
	north, east := high.at()
	return south <= v.Lat+v.Span/2 && north >= v.Lat-v.Span/2 &&
		math.Abs(wrap((west+east)/2-v.Lon)) <= (east-west)/2+v.lonSpan()/2
}
