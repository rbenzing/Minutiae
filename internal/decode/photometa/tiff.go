package photometa

import (
	"bytes"
	"encoding/binary"
)

// The TIFF header and entry layout and these tags are those of the Android platform's published metadata reader.
const (
	tagMake         = 0x010F
	tagModel        = 0x0110
	tagSoftware     = 0x0131
	tagDateTime     = 0x0132
	tagExifIFD      = 0x8769
	tagGPSIFD       = 0x8825
	tagOriginal     = 0x9003
	tagDigitized    = 0x9004
	tagOffset       = 0x9010
	tagOffsetOrig   = 0x9011
	tagOffsetDigit  = 0x9012
	tagSubSec       = 0x9290
	tagSubSecOrig   = 0x9291
	tagSubSecDigit  = 0x9292
	gpsLatRef       = 1
	gpsLat          = 2
	gpsLonRef       = 3
	gpsLon          = 4
	gpsAltRef       = 5
	gpsAlt          = 6
	gpsTime         = 7
	gpsStatus       = 9
	gpsDate         = 29
	gpsHError       = 31
	maxEntries      = 1 << 10 // entries read of one directory
	typeByte        = 1
	typeASCII       = 2
	typeLong        = 4
	typeRational    = 5
	typeSRational   = 10
	typeIFD         = 13
	maxRationals    = 3
	tiffHeaderBytes = 8
)

// block is the TIFF structure in [base, base+size) of the file; its offsets count from base.
type block struct {
	f          *file
	base, size int64
	bo         binary.ByteOrder
}

// entry is one directory entry, its value not yet read.
type entry struct {
	tag, typ uint16
	count    int64
	inline   []byte // the four bytes that hold the value or its offset
	where    string
}

// tiff reads the first directory and the Exif and GPS directories it points at. No other pointer is followed, so there is no
// cycle.
func (f *file) tiff(base, size int64) {
	t := &block{f: f, base: base, size: min(size, f.size-base)}
	if size < tiffHeaderBytes {
		f.problem("exif", Malformed)
		return
	}
	h := t.at("exif", 0, tiffHeaderBytes)
	if h == nil {
		return
	}
	switch string(h[:4]) {
	case "II*\x00":
		t.bo = binary.LittleEndian
	case "MM\x00*":
		t.bo = binary.BigEndian
	default:
		f.problem("exif", Malformed)
		return
	}
	var exif, gps int64
	var first string // some raw files keep the capture date in the first directory
	t.each("exif-main", int64(t.bo.Uint32(h[4:])), func(e entry) {
		switch e.tag {
		case tagMake:
			t.text(e, &f.m.Make)
		case tagModel:
			t.text(e, &f.m.Model)
		case tagSoftware:
			t.text(e, &f.m.Software)
		case tagDateTime:
			t.text(e, &f.m.Modified.Text)
		case tagOriginal:
			t.text(e, &first)
		case tagExifIFD:
			exif = t.pointer(e)
		case tagGPSIFD:
			gps = t.pointer(e)
		}
	})
	if exif > 0 {
		t.each("exif-photo", exif, func(e entry) {
			for tag, dst := range map[uint16]*string{
				tagOriginal: &f.m.Original.Text, tagSubSecOrig: &f.m.Original.SubSec, tagOffsetOrig: &f.m.Original.Offset,
				tagDigitized: &f.m.Digitized.Text, tagSubSecDigit: &f.m.Digitized.SubSec, tagOffsetDigit: &f.m.Digitized.Offset,
				tagSubSec: &f.m.Modified.SubSec, tagOffset: &f.m.Modified.Offset,
			} {
				if e.tag == tag {
					t.text(e, dst)
				}
			}
		})
	}
	if f.m.Original.Text == "" {
		f.m.Original.Text = first
	}
	if gps > 0 {
		t.gps(gps)
	}
}

func (t *block) gps(off int64) {
	g := &GPS{}
	t.each("exif-gps", off, func(e entry) {
		switch e.tag {
		case gpsLatRef:
			t.text(e, &g.LatRef)
		case gpsLat:
			g.LatStored, g.Lat = true, t.rationals(e)
		case gpsLonRef:
			t.text(e, &g.LonRef)
		case gpsLon:
			g.LonStored, g.Lon = true, t.rationals(e)
		case gpsAltRef:
			g.AltitudeRef = -1
			if e.typ == typeByte && e.count == 1 && e.inline[0] <= 1 {
				g.AltitudeRef = int(e.inline[0])
			}
		case gpsAlt:
			g.Altitude = first(t.rationals(e))
		case gpsTime:
			g.Time = t.rationals(e)
		case gpsStatus:
			t.text(e, &g.Status)
		case gpsDate:
			t.text(e, &g.Date)
		case gpsHError:
			g.Error = first(t.rationals(e))
		}
	})
	t.f.m.GPS = g
}

func first(r []Rational) *Rational {
	if len(r) == 0 {
		return nil
	}
	return &r[0]
}

// at returns n bytes at the offset off of the block.
func (t *block) at(where string, off, n int64) []byte {
	if off < 0 || n > t.size || off > t.size-n {
		t.f.problem(where, Truncated)
		return nil
	}
	return t.f.exactly(where, t.base+off, n)
}

// each calls do for the entries of the directory at off; the first entry of a tag counts.
func (t *block) each(where string, off int64, do func(entry)) {
	if off < tiffHeaderBytes {
		t.f.problem(where, Malformed)
		return
	}
	h := t.at(where, off, 2)
	if h == nil {
		return
	}
	n := int64(t.bo.Uint16(h))
	if n > maxEntries {
		t.f.problem(where, TooMany)
		n = maxEntries
	}
	if have := (t.size - off - 2) / 12; n > have { // a cut directory: the entries that are there still count
		t.f.problem(where, Truncated)
		n = have
	}
	if n == 0 {
		return
	}
	b := t.at(where, off+2, 12*n)
	seen := map[uint16]bool{}
	for ; len(b) >= 12; b = b[12:] {
		e := entry{tag: t.bo.Uint16(b), typ: t.bo.Uint16(b[2:]), count: int64(t.bo.Uint32(b[4:])), inline: b[8:12], where: where}
		if !seen[e.tag] {
			seen[e.tag] = true
			do(e)
		}
	}
}

func (t *block) pointer(e entry) int64 {
	if e.typ != typeLong && e.typ != typeIFD || e.count != 1 {
		t.f.problem(e.where, Malformed)
		return 0
	}
	off := int64(t.bo.Uint32(e.inline))
	if off < tiffHeaderBytes {
		t.f.problem(e.where, Malformed)
	}
	return off
}

// value returns the first n bytes of the value of e, which is total bytes long.
func (t *block) value(e entry, total, n int64) []byte {
	if total <= 4 {
		return e.inline[:n]
	}
	return t.at(e.where, int64(t.bo.Uint32(e.inline)), n)
}

// text reads a text value up to its first NUL. Spaces around it are padding.
func (t *block) text(e entry, dst *string) {
	if e.typ != typeASCII {
		t.f.problem(e.where, Malformed)
		return
	}
	if e.count == 0 {
		return
	}
	n := e.count
	if n > maxText {
		t.f.problem(e.where, TooLarge)
		n = maxText
	}
	b := t.value(e, e.count, n)
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	*dst = string(bytes.Trim(b, " "))
}

// rationals reads one to three fractions, signed or not.
func (t *block) rationals(e entry) []Rational {
	if e.typ != typeRational && e.typ != typeSRational || e.count < 1 || e.count > maxRationals {
		t.f.problem(e.where, Malformed)
		return nil
	}
	b := t.value(e, 8*e.count, 8*e.count)
	var out []Rational
	for ; len(b) >= 8; b = b[8:] {
		num, den := t.bo.Uint32(b), t.bo.Uint32(b[4:])
		r := Rational{int64(num), int64(den)}
		if e.typ == typeSRational {
			r = Rational{int64(int32(num)), int64(int32(den))} //nolint:gosec // the stored value is a signed 32-bit number
		}
		out = append(out, r)
	}
	return out
}
