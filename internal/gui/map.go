package gui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"github.com/rbenzing/minutiae/internal/draw"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/locations"
	"github.com/rbenzing/minutiae/internal/present"
	"github.com/rbenzing/minutiae/internal/records"
)

// maxPlaces is how many positions a map holds (a variable only for the test): past it there is no map, never a part of one.
var maxPlaces = 1_000_000

// place is one position: the no-th of its record.
type place struct {
	record int64
	no     int
}

// places are the positions of the records a question selects, in the order of the records.
type places struct {
	on      []place      // those with coordinates
	points  []draw.Point // where they are, like on
	off     []place      // those without
	notLive int          // of on
	totals  locations.Totals
}

func (s *Server) readPlaces(ctx context.Context, f records.Filter) (*places, error) {
	var out places
	var last int64
	no := 0
	var err error
	out.totals, err = locations.Each(ctx, s.r, f, func(full records.Full, l locations.Location) error {
		if len(out.on)+len(out.off) >= maxPlaces {
			return badField{"Map", "there are more than " + present.Count(int64(maxPlaces)) + " positions; ask for fewer, such as those of a shorter period"}
		}
		if full.ID != last {
			last, no = full.ID, 0
		}
		p := place{full.ID, no}
		no++
		if l.Latitude == nil || l.Longitude == nil || l.State != "" {
			out.off = append(out.off, p)
			return nil
		}
		notLive := full.State() != "live"
		if notLive {
			out.notLive++
		}
		out.on = append(out.on, p)
		out.points = append(out.points, draw.Point{Lat: *l.Latitude, Lon: *l.Longitude, NotLive: notLive})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// circle is a circle of the map with its address and what it says.
type circle struct {
	draw.Circle
	Count, Says, To string
	NotLiveSays     string // below a circle of several: how many are not live
	On              bool   // its positions are in the list below
}

// Class says how a circle is drawn: hollow when none of its positions is live, with a broken ring when some are not.
func (c circle) Class() string {
	out := "circle"
	switch c.NotLive {
	case 0:
	case len(c.Points):
		out += " gone"
	default:
		out += " mixed"
	}
	return out
}

// Outer is the radius of the ring that marks a chosen circle, Below how far under its middle its second number stands.
func (c circle) Outer() float64 { return c.R + 5 }

// Below is described with Outer.
func (c circle) Below() float64 { return c.R + 12 }

// placed is a row of the list of positions.
type placed struct {
	line
	Position, Accuracy, Name string
}

type mapPage struct {
	part
	Form                                                       form
	Circles                                                    []circle
	Grid                                                       []draw.GridLine
	Coast, Bar, Middle                                         string
	BarEnd                                                     float64
	Nearer, Farther, North, South, East, West, World, USA, Off string
	Note, Count, List                                          string
	Notes                                                      []string
	Places                                                     []placed
	Shown                                                      bool // the question was understood
	TooNear                                                    bool // for the coarse coast
	Land                                                       draw.Land
	PastUSA                                                    bool // too near for the map of the United States
}

func (s *Server) mapped(r *http.Request) (view, error) {
	const title = "Map"
	d := mapPage{}
	refuse := func(err error) (view, error) {
		if !refused(err) { // damage of the case comes before what is wrong with the address
			return view{}, err
		}
		return view{Title: title, Name: "map", Data: mapPage{Form: d.Form}, Code: http.StatusBadRequest, Warning: err.Error()}, nil
	}
	q, err := s.ask(r)
	d.Form = q.form
	d.Form.Order = nil // the map has none
	kinds := locations.Types(nil)
	d.Form.Types = slices.DeleteFunc(d.Form.Types, func(c choice) bool { return c.Value != "" && !slices.Contains(kinds, c.Value) })
	if len(q.filter.Types) > 0 && !slices.Contains(kinds, q.filter.Types[0]) {
		err = errors.Join(err, badField{"Type", strconv.Quote(q.filter.Types[0]) + " holds no positions"})
	}
	v := r.URL.Query()
	where, viewErr := draw.ParseView(v.Get("lat"), v.Get("lon"), v.Get("span"))
	if viewErr != nil {
		err = errors.Join(err, badField{"Map", viewErr.Error()})
	}
	at := -1
	if x := v.Get("at"); x != "" {
		n, atErr := strconv.Atoi(x)
		if atErr != nil || n < 0 {
			err = errors.Join(err, badField{"Map", "the address names no circle"})
		}
		at = n
	}
	nowhere := v.Get("show") == "nowhere"
	if x := v.Get("show"); x != "" && !nowhere {
		err = errors.Join(err, badField{"Map", strconv.Quote(x) + " is no list of this page"})
	}
	if err != nil {
		return refuse(err)
	}
	read := func(ctx context.Context) (*places, error) { return s.readPlaces(ctx, q.filter) }
	var all *places
	if reflect.DeepEqual(q.filter, records.Filter{}) {
		all, err = s.allPlaces.get(r.Context(), read)
	} else {
		all, err = read(r.Context())
	}
	if err != nil {
		return refuse(err)
	}
	circles := draw.Cluster(where, all.points)
	if at >= len(circles) {
		return view{}, failure{http.StatusNotFound, "The map has no such circle here."}
	}
	d.Shown, d.Note = true, locations.Note
	d.draw(q.form, where, all, circles, at)
	d.Notes = append(d.Notes, periodNotes(q)...)
	list := all.off
	d.List = "Positions without a place on the map"
	if !nowhere {
		d.List = "Positions in this view"
		var in []int
		for i, c := range circles {
			if at < 0 || at == i {
				in = append(in, c.Points...)
			}
		}
		if at >= 0 {
			d.List = "Positions in the marked circle"
		}
		slices.Sort(in)
		list = make([]place, len(in))
		for i, p := range in {
			list[i] = all.on[p]
		}
	}
	d.List += ": " + present.Count(int64(len(list)))
	if d.part, err = pageOf(r, len(list), pageSize); err != nil {
		return view{}, err
	}
	if d.Places, err = s.placed(r.Context(), list[d.From:d.To]); err != nil {
		return view{}, err
	}
	return view{Title: title, Name: "map", Data: d}, nil
}

// draw fills in the drawing of the view where, and the numbers around it.
func (d *mapPage) draw(f form, where draw.View, all *places, circles []draw.Circle, at int) {
	to := func(v draw.View) string {
		lat, lon, span := v.Texts()
		return f.changed("lat", lat, "lon", lon, "span", span, "at", "", "page", "", "show", "")
	}
	inView := 0
	for i, c := range circles {
		inView += len(c.Points)
		x := circle{Circle: c, Count: present.Count(int64(len(c.Points))), Says: number(int64(len(c.Points)), "position"), On: i == at}
		if c.NotLive > 0 {
			gone := present.Count(int64(c.NotLive)) + " not live"
			x.Says += ", " + gone
			if len(c.Points) > 1 {
				x.NotLiveSays = "(" + present.Count(int64(c.NotLive)) + ")"
			}
		}
		if next, more := c.Nearer(where, all.points); more {
			x.To = to(next)
			x.Says += ": show nearer"
		} else {
			x.To = f.changed("at", strconv.Itoa(i), "page", "", "show", "") + "#places"
			x.Says += ": list"
		}
		d.Circles = append(d.Circles, x)
	}
	d.Grid, d.Coast, d.TooNear = draw.Grid(where), draw.Coast(where), where.Span < draw.CoastSpan
	d.Land, d.PastUSA = draw.USA(where, circles), where.Span < draw.USASpan
	if width, km, ok := draw.Scale(where); ok {
		d.BarEnd, d.Bar = width, distance(km)
	}
	lat, lon, _ := where.Texts()
	d.Middle = "Middle: latitude " + lat + ", longitude " + lon
	d.Nearer, d.Farther = to(where.Nearer()), to(where.Farther())
	d.North, d.South, d.East, d.West = to(where.North()), to(where.South()), to(where.East()), to(where.West())
	d.World = f.changed("lat", "", "lon", "", "span", "", "at", "", "page", "", "show", "")
	d.USA = to(draw.Country)
	d.Off = f.changed("show", "nowhere", "at", "", "page", "") + "#places"

	t := all.totals
	d.Count = number(int64(len(all.on)), "position")
	if all.notLive > 0 {
		d.Count += ", " + present.Count(int64(all.notLive)) + " of them not live"
	}
	d.Count += "; " + present.Count(int64(inView)) + " in this view"
	if len(all.off) == 0 {
		d.Off = ""
	} else {
		d.Notes = append(d.Notes, fmt.Sprintf("%s no place on the map: %s without coordinates, %s with only one, %s with values that are no coordinates.",
			has(len(all.off), "more position"), present.Count(t.Missing), present.Count(t.Partial), present.Count(t.Bad)))
	}
	if t.Zero > 0 {
		d.Notes = append(d.Notes, number(t.Zero, "position")+" of those on the map at exactly 0, 0: a place in the sea off Africa, which programs also write for none.")
	}
	if gaps := present.LocationGaps(t); gaps != "" {
		d.Notes = append(d.Notes, gaps)
	}
}

// has is n things with the verb: "1 position has", "2 positions have".
func has(n int, one string) string {
	if n == 1 {
		return number(1, one) + " has"
	}
	return number(int64(n), one) + " have"
}

func distance(km float64) string {
	if km < 1 {
		return strconv.FormatFloat(km*1000, 'f', 0, 64) + " m"
	}
	return present.Count(int64(km)) + " km"
}

// placed reads the records of these positions again, for the rows of the list.
func (s *Server) placed(ctx context.Context, list []place) ([]placed, error) {
	type found struct {
		row  line
		locs []locations.Location
	}
	byID := map[int64]found{}
	var rows []records.Row
	for _, p := range list {
		if _, dup := byID[p.record]; !dup {
			byID[p.record] = found{}
			rows = append(rows, records.Row{ID: p.record})
		}
	}
	err := s.r.EachOf(ctx, rows, func(f records.Full) error {
		var t locations.Totals
		locs, err := t.Add(f)
		if err != nil {
			return err
		}
		byID[f.ID] = found{line{ID: f.ID, Time: when(f.TS), Type: title(f.Type), State: f.State()}, locs}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]placed, 0, len(list))
	for _, p := range list {
		f := byID[p.record]
		if p.no >= len(f.locs) {
			return nil, fmt.Errorf("%w: record %d has not the positions it had when the map was made", evidence.ErrIntegrity, p.record)
		}
		l := f.locs[p.no]
		x := placed{line: f.row, Position: locations.Coordinates(l), Accuracy: locations.Degrees(l.AccuracyM), Name: person(l.Name, l.Address)}
		x.Kind = l.Kind
		out = append(out, x)
	}
	return out, nil
}
