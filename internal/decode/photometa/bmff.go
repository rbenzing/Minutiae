package photometa

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
)

const (
	maxBoxes = 1 << 12 // boxes read of one level
	maxKeys  = 1 << 8  // metadata keys of a movie
	maxPlace = 16      // positions of a movie
	toEnd    = -1
)

// heifBrands are the major brands of still pictures; a file that is a picture can hold a movie too.
var heifBrands = map[string]bool{
	"heic": true, "heix": true, "heim": true, "heis": true, "hevc": true, "hevx": true, "mif1": true, "msf1": true, "avif": true, "avis": true,
}

// box is one box: its type and where its content is.
type box struct {
	typ       string
	off, size int64
}

// boxes calls do for each box in [off, off+size) until it returns false.
func (f *file) boxes(where string, off, size int64, do func(box) bool) {
	end := off + size
	for n := 0; f.err == nil && off < end; n++ {
		if n == maxBoxes {
			f.problem(where, TooMany)
			return
		}
		h := f.upTo(off, min(16, end-off))
		if len(h) < 8 {
			if len(bytes.Trim(h, "\x00")) > 0 { // a list may end in zero padding
				f.cut(where)
			}
			return
		}
		b, head := box{typ: string(h[4:8])}, int64(8)
		total := be32(h)
		switch {
		case total == 0 && b.typ == "\x00\x00\x00\x00":
			// the zero that ends a QuickTime list; anything after it but padding is a hole in the list
			if rest := f.upTo(off, end-off); end-off > maxChunk || len(bytes.Trim(rest, "\x00")) > 0 {
				f.problem(where, Malformed)
			}
			return
		case total == 0:
			total = end - off
		case total == 1:
			if len(h) < 16 {
				f.cut(where)
				return
			}
			head = 16
			v := binary.BigEndian.Uint64(h[8:])
			if v > math.MaxInt64 {
				f.problem(where, Malformed)
				return
			}
			total = int64(v)
		}
		if total < head {
			f.problem(where, Malformed)
			return
		}
		cut := total > end-off
		b.off, b.size = off+head, min(total, end-off)-head
		if cut {
			f.problem(where, Truncated)
		}
		if !do(b) || cut {
			return
		}
		off += total
	}
}

func (f *file) bmff(brand string) {
	var moov, meta *box
	f.boxes("boxes", 0, f.size, func(b box) bool {
		switch {
		case b.typ == "moov" && moov == nil:
			moov = &b
		case b.typ == "meta" && meta == nil:
			meta = &b
		}
		return true
	})
	if heifBrands[brand] {
		f.m.Format = HEIF
		if meta != nil {
			f.heif(*meta)
		} else {
			f.problem("heif", Malformed)
		}
		return
	}
	f.m.Format, f.m.Video = MP4, &Video{}
	switch {
	case moov != nil:
		f.movie(*moov)
	case len(f.m.Problems) == 0:
		f.problem("movie", Malformed) // no header: a recording that was never finished
	}
}

// content reads a whole small box.
func (f *file) content(where string, b *box, least int64) []byte {
	if b == nil || b.size < least {
		f.problem(where, Malformed)
		return nil
	}
	return f.exactly(where, b.off, b.size)
}

// heif finds the item of type Exif and reads the TIFF structure in it.
func (f *file) heif(meta box) {
	parts := map[string]*box{}
	f.boxes("heif", meta.off+4, meta.size-4, func(b box) bool {
		if parts[b.typ] == nil {
			parts[b.typ] = &b
		}
		return true
	})
	if parts["iinf"] == nil { // a picture is an item, so a file without the list has lost it
		f.problem("heif-items", Malformed)
		return
	}
	id, ok := f.exifItem(*parts["iinf"])
	if !ok {
		return
	}
	off, size, ok := f.locate(parts["iloc"], parts["idat"], id)
	if !ok {
		return
	}
	h := f.exactly("exif", off, 4)
	if h == nil {
		return
	}
	skip := 4 + be32(h)
	if skip > size {
		f.problem("exif", Malformed)
		return
	}
	f.tiff(off+skip, size-skip)
}

// exifItem returns the id of the first item of type Exif.
func (f *file) exifItem(iinf box) (id int64, ok bool) {
	h := f.exactly("heif-items", iinf.off, 6)
	if h == nil {
		return 0, false
	}
	skip, declared, seen := int64(6), be16(h[4:]), int64(0) // version and flags, a 16-bit count
	if h[0] != 0 {
		if h = f.exactly("heif-items", iinf.off, 8); h == nil {
			return 0, false
		}
		skip, declared = 8, be32(h[4:])
	}
	f.boxes("heif-items", iinf.off+skip, iinf.size-skip, func(b box) bool {
		if b.typ != "infe" {
			return true
		}
		seen++
		e := f.upTo(b.off, min(b.size, 14))
		wide := 0
		switch {
		case len(e) < 12 || e[0] < 2: // an older version names no type
			return true
		case e[0] > 2:
			wide = 2
		}
		if len(e) < 12+wide || string(e[8+wide:12+wide]) != "Exif" {
			return true
		}
		id, ok = be16(e[4:]), true
		if wide > 0 {
			id = be32(e[4:])
		}
		return false
	})
	if !ok && seen < declared {
		f.problem("heif-items", Malformed)
	}
	return id, ok
}

// cursor reads numbers of declared widths from a buffer; bad is set when it ends.
type cursor struct {
	b   []byte
	bad bool
}

func (c *cursor) uint(width int64) int64 {
	if int64(len(c.b)) < width {
		c.bad = true
		return 0
	}
	var v uint64
	for _, x := range c.b[:width] {
		v = v<<8 | uint64(x)
	}
	c.b = c.b[width:]
	if v > math.MaxInt64 {
		c.bad = true
		return 0
	}
	return int64(v)
}

// skip passes over n bytes.
func (c *cursor) skip(n int64) {
	if n > int64(len(c.b)) {
		c.bad = true
		return
	}
	c.b = c.b[n:]
}

// locate returns where the item id is: in the file, or in the idat box.
func (f *file) locate(iloc, idat *box, id int64) (off, size int64, ok bool) {
	const where = "heif-locations"
	b := f.content(where, iloc, 8)
	if b == nil {
		return 0, 0, false
	}
	version := b[0]
	offW, lenW, baseW, idxW := int64(b[4]>>4), int64(b[4]&15), int64(b[5]>>4), int64(b[5]&15)
	idW := int64(2)
	switch {
	case version == 0:
		idxW = 0
	case version == 2:
		idW = 4
	case version > 2:
		f.problem(where, Unsupported)
		return 0, 0, false
	}
	for _, w := range []int64{offW, lenW, baseW, idxW} {
		if w != 0 && w != 4 && w != 8 {
			f.problem(where, Malformed)
			return 0, 0, false
		}
	}
	c := &cursor{b: b[6:]}
	items := c.uint(idW)
	for range min(items, int64(len(b))) { // an item takes a byte or more
		item, method := c.uint(idW), int64(0)
		if version > 0 {
			method = c.uint(2) & 15
		}
		ref, base, extents := c.uint(2), c.uint(baseW), c.uint(2)
		if item != id { // its pieces are passed over at once: with widths of 0 their number is bounded by nothing
			c.skip(extents * (idxW + offW + lenW))
			if c.bad {
				f.problem(where, Malformed)
				return 0, 0, false
			}
			continue
		}
		if !c.bad && (extents != 1 || ref != 0 || method > 1) {
			f.problem(where, Unsupported) // in pieces, in another file, or made from other items
			return 0, 0, false
		}
		c.skip(idxW)
		at, n := c.uint(offW), c.uint(lenW)
		if c.bad || base > math.MaxInt64-at {
			f.problem(where, Malformed)
			return 0, 0, false
		}
		at += base
		limit := f.size
		switch {
		case method == 1 && idat == nil:
			f.problem(where, Malformed)
			return 0, 0, false
		case method == 1:
			limit = idat.size
		}
		if at > limit || n > limit-at {
			f.problem("exif", Truncated)
			return 0, 0, false
		}
		if n == 0 {
			n = limit - at
		}
		if method == 1 {
			at += idat.off
		}
		return at, n, true
	}
	f.problem(where, Malformed) // the item has no place
	return 0, 0, false
}

func (f *file) movie(moov box) {
	v, header := f.m.Video, false
	f.boxes("movie", moov.off, moov.size, func(b box) bool {
		switch b.typ {
		case "mvhd":
			header = true
			f.movieHeader(b)
		case "cmov":
			header = true
			f.problem("movie", Unsupported) // the header is compressed
		case "trak":
			v.HasVideo = v.HasVideo || f.pictures(b)
		case "udta":
			f.boxes("movie-user", b.off, b.size, func(u box) bool {
				if u.typ == "\xa9xyz" {
					f.userPlace(u)
				}
				return true
			})
		case "meta":
			f.keys(b)
		}
		return true
	})
	if !header && len(f.m.Problems) == 0 {
		f.problem("movie", Malformed)
	}
}

func (f *file) place(from, text string) {
	if len(f.m.Video.Locations) == maxPlace {
		f.problem("movie-places", TooMany)
		return
	}
	f.m.Video.Locations = append(f.m.Video.Locations, Place{from, text})
}

func (f *file) movieHeader(b box) {
	h := f.exactly("movie-header", b.off, min(b.size, 32))
	if len(h) < 20 || h[0] > 1 || h[0] == 1 && len(h) < 32 {
		if h != nil {
			f.problem("movie-header", Malformed)
		}
		return
	}
	scale, length := uint64(be32(h[12:])), uint64(be32(h[16:])) //nolint:gosec // 32-bit values
	f.m.Video.Created = uint64(be32(h[4:]))                     //nolint:gosec // a 32-bit value
	none := uint64(math.MaxUint32)
	if h[0] == 1 {
		f.m.Video.Created = binary.BigEndian.Uint64(h[4:])
		scale, length, none = uint64(be32(h[20:])), binary.BigEndian.Uint64(h[24:]), math.MaxUint64 //nolint:gosec // a 32-bit value
	}
	if scale > 0 && length != none {
		if ms := float64(length) / float64(scale) * 1000; ms < 1<<53 {
			d := int64(ms)
			f.m.Video.DurationMS = &d
		}
	}
}

// pictures reports whether a track holds pictures.
func (f *file) pictures(trak box) (found bool) {
	f.boxes("movie-track", trak.off, trak.size, func(b box) bool {
		if b.typ != "mdia" {
			return true
		}
		f.boxes("movie-track", b.off, b.size, func(h box) bool {
			if h.typ != "hdlr" {
				return true
			}
			found = f.handler(h) == "vide"
			return false
		})
		return false
	})
	return found
}

func (f *file) handler(b box) string {
	h := f.upTo(b.off, min(b.size, 12))
	if len(h) < 12 {
		return ""
	}
	return string(h[8:12])
}

func (f *file) userPlace(b box) {
	h := f.exactly("movie-user", b.off, min(b.size, maxText))
	if len(h) < 4 {
		return
	}
	n := be16(h) // the length of the text, then its language
	if n > int64(len(h)-4) {
		f.problem("movie-user", Malformed)
		return
	}
	f.place("udta", strings.TrimRight(string(h[4:4+n]), "\x00 "))
}

// keys reads the metadata of a movie: a list of names, and values that say which name they belong to.
func (f *file) keys(meta box) {
	const where = "movie-keys"
	off, size := meta.off, meta.size
	if h := f.upTo(off, min(size, 8)); len(h) == 8 && string(h[4:]) != "hdlr" { // MP4 has a version here, QuickTime has not
		off, size = off+4, size-4
	}
	parts := map[string]*box{}
	f.boxes(where, off, size, func(b box) bool {
		if parts[b.typ] == nil {
			parts[b.typ] = &b
		}
		return true
	})
	if parts["hdlr"] == nil || f.handler(*parts["hdlr"]) != "mdta" || parts["keys"] == nil || parts["ilst"] == nil {
		return
	}
	names := []string{""} // counted from 1
	k := parts["keys"]
	f.boxes(where, k.off+8, k.size-8, func(b box) bool {
		if len(names) > maxKeys {
			f.problem(where, TooMany)
			return false
		}
		names = append(names, string(f.upTo(b.off, min(b.size, maxText))))
		return true
	})
	list := parts["ilst"]
	f.boxes(where, list.off, list.size, func(b box) bool {
		n := be32([]byte(b.typ))
		if n < 1 || n >= int64(len(names)) {
			return true
		}
		f.boxes(where, b.off, b.size, func(d box) bool {
			if d.typ == "data" {
				f.keyValue(names[n], d)
			}
			return d.typ != "data"
		})
		return true
	})
}

func (f *file) keyValue(name string, b box) {
	v := f.m.Video
	dst := map[string]*string{
		"com.apple.quicktime.make": &f.m.Make, "com.apple.quicktime.model": &f.m.Model, "com.apple.quicktime.software": &f.m.Software,
		"com.apple.quicktime.creationdate": &v.CreationDate, "com.apple.quicktime.location.ISO6709": nil,
		"com.android.manufacturer": &f.m.Make, "com.android.model": &f.m.Model,
	}
	to, ok := dst[name]
	if !ok || b.size <= 8 {
		return
	}
	if b.size-8 > maxText {
		f.problem("movie-keys", TooLarge)
	}
	h := f.exactly("movie-keys", b.off, min(b.size, 8+maxText))
	if h == nil {
		return
	}
	if be32(h) != 1 { // the value is not UTF-8 text
		f.problem("movie-keys", Unsupported)
		return
	}
	text := strings.Trim(string(h[8:]), "\x00 ")
	switch {
	case to == nil:
		f.place("keys", text)
	case *to == "":
		*to = text
	}
}
