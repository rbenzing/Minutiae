package records

import (
	"fmt"
	"time"
)

// timeTextLayout has no zone: the suffix says what is known about it.
const timeTextLayout = "2006-01-02T15:04:05.999999"

// Display is t as text. A UTC time ends in Z; a local time whose zone is unknown (T is the wall clock) ends in ~local; a
// local time with a known offset is shown as that wall clock and ends in ~local+HH:MM.
func (t Time) Display() string {
	switch t.Basis {
	case BasisLocalUnknown:
		return t.T.UTC().Format(timeTextLayout) + "~local"
	case BasisLocalOffset:
		sign, o := "+", t.OffsetMin
		if o < 0 {
			sign, o = "-", -o
		}
		return t.T.In(time.FixedZone("", t.OffsetMin*60)).Format(timeTextLayout) + fmt.Sprintf("~local%s%02d:%02d", sign, o/60, o%60)
	}
	return t.T.UTC().Format(timeTextLayout) + "Z"
}
