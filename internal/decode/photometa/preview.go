package photometa

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
)

// The tags and values are those of the TIFF 6.0 specification and, for the further directories, of its supplement for page
// makers, which raw camera files follow.
const (
	tagCompression = 0x0103
	tagStrips      = 0x0111
	tagStripBytes  = 0x0117
	tagSubIFDs     = 0x014A
	tagJPEGOffset  = 0x0201
	tagJPEGLength  = 0x0202
	typeShort      = 3
	oldJPEG        = 6
	newJPEG        = 7
	maxDirs        = 32 // directories read of one file
)

// ErrNoPreview says that a TIFF file names no JPEG picture that is whole and of a kind browsers show.
var ErrNoPreview = errors.New("photometa: the file holds no JPEG picture")

// Preview is a JPEG picture inside a TIFF or raw camera file, with the size it states.
type Preview struct {
	Extent
	Width, Height int64
}

// ReadPreview finds the largest JPEG picture that the directories of the TIFF or raw camera file r of size bytes name. It
// decodes nothing. Its error is ErrNotMedia for another format, ErrNoPreview, the context's, or a failing read.
func ReadPreview(ctx context.Context, r io.ReaderAt, size int64) (Preview, error) {
	f := &file{ctx: ctx, r: r, size: size}
	t := &block{f: f, size: size}
	head := f.upTo(0, tiffHeaderBytes)
	if f.err != nil {
		return Preview{}, f.err
	}
	switch {
	case len(head) == tiffHeaderBytes && string(head[:4]) == "II*\x00":
		t.bo = binary.LittleEndian
	case len(head) == tiffHeaderBytes && string(head[:4]) == "MM\x00*":
		t.bo = binary.BigEndian
	default:
		return Preview{}, ErrNotMedia
	}
	var best Preview
	todo, seen := []int64{int64(t.bo.Uint32(head[4:]))}, map[int64]bool{0: true}
	for len(todo) > 0 && len(seen) <= maxDirs && f.err == nil {
		off := todo[0]
		todo = todo[1:]
		if seen[off] {
			continue
		}
		seen[off] = true
		x, more := t.jpegIn(off)
		todo = append(todo, more...)
		if x.Width*x.Height > best.Width*best.Height {
			best = x
		}
	}
	switch {
	case f.err != nil:
		return Preview{}, f.err
	case best.Size == 0:
		return Preview{}, ErrNoPreview
	}
	return best, nil
}

// jpegIn is the JPEG picture that the directory at off names, if any, and the directories it leads to.
func (t *block) jpegIn(off int64) (p Preview, more []int64) {
	const where = "preview"
	v := map[uint16]int64{}
	t.each(where, off, func(e entry) {
		switch e.tag {
		case tagSubIFDs:
			if n := min(e.count, maxDirs); n > 0 && (e.typ == typeLong || e.typ == typeIFD) {
				for b := t.value(e, 4*e.count, 4*n); len(b) >= 4; b = b[4:] {
					more = append(more, int64(t.bo.Uint32(b)))
				}
			}
		case tagCompression, tagStrips, tagStripBytes, tagJPEGOffset, tagJPEGLength:
			switch {
			case e.count != 1: // more than one piece is no picture that can be shown as it is stored
			case e.typ == typeShort:
				v[e.tag] = int64(t.bo.Uint16(e.inline))
			case e.typ == typeLong:
				v[e.tag] = int64(t.bo.Uint32(e.inline))
			}
		}
	})
	if h := t.f.upTo(off, 2); len(h) == 2 { // the directory after this one
		if b := t.f.upTo(off+2+12*int64(t.bo.Uint16(h)), 4); len(b) == 4 {
			more = append(more, int64(t.bo.Uint32(b)))
		}
	}
	at := Extent{v[tagJPEGOffset], v[tagJPEGLength]}
	if c := v[tagCompression]; at.Size == 0 && (c == oldJPEG || c == newJPEG) {
		at = Extent{v[tagStrips], v[tagStripBytes]}
	}
	if at.Size <= 0 || at.Off > t.size-at.Size {
		return Preview{}, more
	}
	p.Width, p.Height = t.f.jpegSize(at)
	if p.Width > 0 && p.Height > 0 {
		p.Extent = at
		return p, more
	}
	return Preview{}, more
}

// jpegSize is the size that the JPEG picture at x states, or zero when that is none of the kinds browsers show: baseline,
// extended or progressive, with 8 bits a value, and with its tables. The raw data of a camera can be a lossless JPEG, and a
// TIFF can keep the tables of its pictures elsewhere.
func (f *file) jpegSize(x Extent) (w, h int64) {
	if string(f.upTo(x.Off, min(2, x.Size))) != "\xff\xd8" {
		return 0, 0
	}
	pos, end, table := x.Off+2, x.Off+x.Size, false
	for range maxSegments {
		b := f.upTo(pos, min(9, end-pos))
		if len(b) < 9 || b[0] != 0xFF {
			return 0, 0
		}
		switch m := b[1]; {
		case m >= 0xC0 && m <= 0xC2:
			if b[4] != 8 {
				return 0, 0
			}
			w, h = be16(b[7:]), be16(b[5:])
		case m == 0xDA: // the picture itself
			if table {
				return w, h
			}
			return 0, 0
		case m >= 0xE0, m == 0xDB, m == 0xC4, m == 0xDD: // metadata and tables
			table = table || m == 0xDB
		default:
			return 0, 0
		}
		pos += 2 + max(2, be16(b[2:]))
	}
	return 0, 0
}
