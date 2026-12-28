package draw

import "math"

// The size of a graph, in the units of the drawing. RowHeight is the room that the name of a spot has.
const (
	RingWidth  = 1000.0
	RingHeight = 760.0
	RowHeight  = 30.0
)

// MaxSpots is how many spots have room for their names.
const MaxSpots = 40

// Spot is the place of one address. Left says that its name stands to the left of it.
type Spot struct {
	X, Y float64
	Left bool
}

// Around are n places on a ring, the first at the top right, then with the clock. Each side has them at equal heights, so
// that no name lies over another for up to MaxSpots.
func Around(n int) []Spot {
	const edge, half = 40.0, RingHeight/2 - 40.0
	out := make([]Spot, n)
	right := (n + 1) / 2
	for i := range out {
		row, rows, left := i, right, i >= right
		if left {
			row, rows = n-1-i, n-right
		}
		y := RingHeight / 2
		if rows > 1 {
			y = edge + 2*half*float64(row)/float64(rows-1)
		}
		t := (y - RingHeight/2) / (half * 1.05)
		x := 260 * math.Sqrt(1-t*t)
		if left {
			x = -x
		}
		out[i] = Spot{X: RingWidth/2 + x, Y: y, Left: left}
	}
	return out
}

// Bend is the point that a line from a to b is drawn towards (the control point of a quadratic curve), so that it leaves the
// ring and passes the spots between them.
func Bend(a, b Spot) Spot {
	const inwards = 0.5
	return Spot{X: (a.X+b.X)/2*(1-inwards) + RingWidth/2*inwards, Y: (a.Y+b.Y)/2*(1-inwards) + RingHeight/2*inwards}
}

// Link joins two of n addresses, given by their numbers from 0, with a weight.
type Link struct {
	A, B   int
	Weight int64
}

// Order puts n addresses in an order for Around in which many of those who are linked are neighbours: after each comes the
// one with the heaviest link to it, else the first that is left. The same links give the same order.
func Order(n int, links []Link) []int {
	weight := make([]map[int]int64, n)
	for _, l := range links {
		if l.A == l.B || min(l.A, l.B) < 0 || max(l.A, l.B) >= n {
			continue
		}
		for _, e := range [][2]int{{l.A, l.B}, {l.B, l.A}} {
			if weight[e[0]] == nil {
				weight[e[0]] = map[int]int64{}
			}
			weight[e[0]][e[1]] += l.Weight
		}
	}
	out, placed := make([]int, 0, n), make([]bool, n)
	for len(out) < n {
		best := -1
		for i := range n {
			switch {
			case placed[i]:
			case best < 0, len(out) > 0 && weight[out[len(out)-1]][i] > weight[out[len(out)-1]][best]:
				best = i
			}
		}
		placed[best] = true
		out = append(out, best)
	}
	return out
}
