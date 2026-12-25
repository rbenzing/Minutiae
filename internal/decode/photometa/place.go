package photometa

import (
	"strconv"
	"strings"
)

// Degrees returns the coordinate of a stored list of degrees, minutes and seconds under its hemisphere letter. signed is false
// when the letter is absent or neither of the two, ok when the numbers are no coordinate. The range is the caller's to check.
func Degrees(r []Rational, ref, positive, negative string) (deg float64, signed, ok bool) {
	if len(r) != 3 {
		return 0, false, false
	}
	unit := 1.0
	for i, x := range r {
		if x.Den <= 0 || x.Num < 0 {
			return 0, false, false
		}
		v := float64(x.Num) / float64(x.Den)
		if i > 0 && v > 60 { // 60 itself is what rounding writes
			return 0, false, false
		}
		deg += v / unit
		unit *= 60
	}
	switch ref {
	case positive:
		return deg, true, true
	case negative:
		return 0 - deg, true, true // not -deg, which makes a zero negative
	}
	return deg, false, true
}

// ParsePlace reads an ISO 6709 text: latitude, longitude and, when stated, the altitude, each with its sign. The number of
// digits before the point says whether a value is degrees, degrees and minutes, or degrees, minutes and seconds.
func ParsePlace(s string) (lat, lon float64, alt *float64, ok bool) {
	s = strings.TrimSuffix(s, "/")
	if i := strings.Index(s, "CRS"); i >= 0 {
		s = s[:i]
	}
	var parts []string
	for len(s) > 0 {
		if s[0] != '+' && s[0] != '-' {
			return 0, 0, nil, false
		}
		end := strings.IndexAny(s[1:], "+-") + 1
		if end == 0 {
			end = len(s)
		}
		parts, s = append(parts, s[:end]), s[end:]
	}
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, nil, false
	}
	lat, ok1 := angle(parts[0], 2)
	lon, ok2 := angle(parts[1], 3)
	if !ok1 || !ok2 {
		return 0, 0, nil, false
	}
	if len(parts) == 3 {
		a, ok := decimal(parts[2][1:])
		if !ok {
			return 0, 0, nil, false
		}
		if parts[2][0] == '-' {
			a = -a
		}
		alt = &a
	}
	return lat, lon, alt, true
}

// decimal reads digits with at most one point: no exponent, no "inf".
func decimal(s string) (float64, bool) {
	if s == "" || len(s) > 32 || strings.Trim(s, "0123456789.") != "" || strings.Count(s, ".") > 1 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func angle(s string, width int) (float64, bool) {
	digits, _, _ := strings.Cut(s[1:], ".")
	v, ok := decimal(s[1:])
	if !ok || digits == "" {
		return 0, false
	}
	switch n := len(digits); {
	case n <= width:
	case n == width+2 || n == width+4: // minutes, or minutes and seconds
		sum, _ := decimal(digits[:width])
		rest, unit := s[1+width:], 1.0
		if n == width+4 {
			m, _ := decimal(rest[:2])
			if m >= 60 {
				return 0, false
			}
			sum += m / 60
			unit, rest = 60, rest[2:]
		}
		last, _ := decimal(rest)
		if last > 60 {
			return 0, false
		}
		v = sum + last/60/unit
	default:
		return 0, false
	}
	if s[0] == '-' {
		v = 0 - v
	}
	return v, true
}
