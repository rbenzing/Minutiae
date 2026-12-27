package photometa

import (
	"context"
	"fmt"
	"io"
	"math/bits"
	"strconv"
)

const (
	maxTiles     = 1 << 10 // a picture of 200 megapixels has about 800 tiles of 512 x 512
	maxLocations = 1 << 16 // bytes of the list of places, which is read again for each tile
	maxProps     = 1 << 8  // properties of a file
)

// Extent is a part of a file.
type Extent struct{ Off, Size int64 }

// Picture is how the main picture of a HEIC file is stored: HEVC pictures of one size, the tiles, side by side in rows from
// the top left. What the tiles have beyond Width and Height is no part of the picture.
type Picture struct {
	Width, Height         int64 // of the picture before Turns
	Columns               int64
	TileWidth, TileHeight int64
	Codec                 string   // the codecs parameter (RFC 6381) for Config
	Config                []byte   // the decoder configuration, the content of the hvcC box
	Turns                 []string // done in this order to show it: "rotate-N", N quarter turns against the clock; "mirror-0" top to bottom, "mirror-1" left to right
	Tiles                 []Extent // the coded data, rows from the top
	Colour                *Colour  // what to tell the decoder of the colours; nil when the stream states them, or ColourKnown is false
	ColourKnown           bool     // false when they are stated in a way that is not read
}

// PictureError says why the picture of a HEIC file cannot be shown.
type PictureError struct{ Problem }

func (e *PictureError) Error() string {
	return fmt.Sprintf("photometa: the picture cannot be read: %s: %s", e.Where, e.Reason)
}

// ReadPicture finds the main picture of the HEIC file r of size bytes. It decodes nothing. Its error is ErrNotMedia for
// another format, a PictureError, the context's, or a failing read.
func ReadPicture(ctx context.Context, r io.ReaderAt, size int64) (Picture, error) {
	f := &file{ctx: ctx, r: r, size: size}
	head := f.upTo(0, 12)
	if f.err == nil && (len(head) < 12 || string(head[4:8]) != "ftyp" || !heifBrands[string(head[8:12])]) {
		return Picture{}, ErrNotMedia
	}
	p, ok := f.picture()
	switch {
	case f.err != nil:
		return Picture{}, f.err
	case !ok && len(f.m.Problems) > 0:
		return Picture{}, &PictureError{f.m.Problems[len(f.m.Problems)-1]}
	case !ok:
		return Picture{}, &PictureError{Problem{"heif", Malformed}}
	}
	return p, nil
}

// children are the first boxes of each type in b, after skip bytes of its content.
func (f *file) children(where string, b box, skip int64) map[string]*box {
	out := map[string]*box{}
	f.boxes(where, b.off+skip, b.size-skip, func(x box) bool {
		if out[x.typ] == nil {
			out[x.typ] = &x
		}
		return true
	})
	return out
}

// refuse is a Problem that leaves no picture.
func (f *file) refuse(where, reason string) (Picture, bool) {
	f.problem(where, reason)
	return Picture{}, false
}

func (f *file) picture() (Picture, bool) {
	meta := f.children("boxes", box{size: f.size}, 0)["meta"]
	if meta == nil {
		return f.refuse("heif", Malformed)
	}
	parts := f.children("heif", *meta, 4)
	if l := parts["iloc"]; l != nil && l.size > maxLocations {
		return f.refuse("heif-locations", TooLarge)
	}
	if parts["iinf"] == nil || parts["iprp"] == nil {
		return f.refuse("heif-items", Malformed)
	}
	h := f.content("heif-main", parts["pitm"], 6)
	if h == nil {
		return Picture{}, false
	}
	main := be16(h[4:])
	if h[0] != 0 {
		if len(h) < 8 {
			return f.refuse("heif-main", Malformed)
		}
		main = be32(h[4:])
	}
	kinds := f.itemKinds(*parts["iinf"])
	props, ok := f.properties(*parts["iprp"])
	if !ok {
		return Picture{}, false
	}
	whole, ok := f.shape(props, main)
	if !ok {
		return Picture{}, false
	}
	p := Picture{Width: whole.w, Height: whole.h, Columns: 1, Turns: whole.turns}
	tiles, tile := []int64{main}, whole
	switch kinds[main] {
	case "hvc1":
	case "grid":
		if tiles, ok = f.grid(&p, parts, main); !ok {
			return Picture{}, false
		}
		if tile, ok = f.shape(props, tiles[0]); !ok {
			return Picture{}, false
		}
	default:
		return f.refuse("heif-main", Unsupported)
	}
	p.TileWidth, p.TileHeight = tile.w, tile.h
	rows := int64(len(tiles)) / p.Columns
	if p.Width < 1 || p.Height < 1 || tile.w < 1 || tile.h < 1 || p.Columns*tile.w < p.Width || rows*tile.h < p.Height {
		return f.refuse("heif-size", Malformed)
	}
	if tile.config == nil {
		return f.refuse("heif-codec", Malformed)
	}
	if p.Config = f.content("heif-codec", tile.config, 23); p.Config == nil {
		return Picture{}, false
	}
	p.Codec = codecOf(p.Config)
	p.colour(whole.colour, tile.colour)
	total := int64(0)
	for _, id := range tiles {
		x, ok := f.shape(props, id)
		if !ok {
			return Picture{}, false
		}
		if kinds[id] != "hvc1" || x.w != tile.w || x.h != tile.h || x.config == nil || *x.config != *tile.config || id != main && len(x.turns) > 0 {
			return f.refuse("heif-tiles", Unsupported) // not all alike
		}
		off, size, ok := f.locate(parts["iloc"], parts["idat"], id)
		if !ok {
			return Picture{}, false
		}
		if total += size; size < 1 || total > f.size { // tiles that share their data would make a small file endless
			return f.refuse("heif-tiles", Malformed)
		}
		p.Tiles = append(p.Tiles, Extent{off, size})
	}
	return p, f.err == nil
}

// itemKinds are the types of the items by id.
func (f *file) itemKinds(iinf box) map[int64]string {
	out := map[int64]string{}
	h := f.exactly("heif-items", iinf.off, 6)
	if h == nil {
		return out
	}
	skip := int64(6)
	if h[0] != 0 {
		skip = 8
	}
	f.boxes("heif-items", iinf.off+skip, iinf.size-skip, func(b box) bool {
		e := f.upTo(b.off, min(b.size, 14))
		switch {
		case b.typ != "infe" || len(e) < 12 || e[0] < 2:
		case e[0] == 2:
			out[be16(e[4:])] = string(e[8:12])
		case len(e) == 14:
			out[be32(e[4:])] = string(e[10:14])
		}
		return true
	})
	return out
}

// property is a use of a property by an item.
type property struct {
	no        int64 // from 1
	necessary bool
}

type properties struct {
	all   []box
	of    map[int64][]property
	begin map[int64][]byte // of the properties read so far, by number: many items name the same one, many times
}

// start is the first n bytes of property no, which are read once. An n larger than before is not asked for.
func (f *file) start(p properties, no, n int64) []byte {
	const where = "heif-properties"
	if b, ok := p.begin[no]; ok {
		return b
	}
	x := p.all[no-1]
	if x.size < n {
		f.problem(where, Malformed)
		return nil
	}
	b := f.exactly(where, x.off, n)
	if b != nil {
		p.begin[no] = b
	}
	return b
}

// properties reads which properties the items have.
func (f *file) properties(iprp box) (out properties, ok bool) {
	const where = "heif-properties"
	parts := f.children(where, iprp, 0)
	b := f.content(where, parts["ipma"], 8)
	if b == nil || parts["ipco"] == nil {
		f.problem(where, Malformed)
		return out, false
	}
	f.boxes(where, parts["ipco"].off, parts["ipco"].size, func(x box) bool {
		if len(out.all) == maxProps {
			f.problem(where, TooMany)
			return false
		}
		out.all = append(out.all, x)
		return true
	})
	idW, noW := int64(2), int64(1)
	if b[0] > 0 {
		idW = 4
	}
	if b[3]&1 != 0 {
		noW = 2
	}
	c := &cursor{b: b[8:]}
	out.of, out.begin = map[int64][]property{}, map[int64][]byte{}
	for range min(be32(b[4:]), int64(len(b))) { // an item takes a byte or more
		id, n := c.uint(idW), c.uint(1)
		var uses []property
		for range n {
			v, top := c.uint(noW), int64(1)<<(8*noW-1)
			uses = append(uses, property{v &^ top, v&top != 0})
		}
		if c.bad {
			f.problem(where, Malformed)
			return out, false
		}
		out.of[id] = uses
	}
	return out, true
}

// shape is what the properties of an item say of its picture.
type shape struct {
	w, h   int64
	config *box
	colour []byte // the start of the box that states numbers, not a profile
	turns  []string
}

func (f *file) shape(p properties, id int64) (out shape, ok bool) {
	const where = "heif-properties"
	for _, use := range p.of[id] {
		if use.no == 0 {
			continue // none
		}
		if use.no > int64(len(p.all)) {
			f.problem(where, Malformed)
			return out, false
		}
		b := &p.all[use.no-1]
		switch b.typ {
		case "hvcC":
			out.config = b
		case "ispe":
			v := f.start(p, use.no, 12)
			if v == nil {
				return out, false
			}
			out.w, out.h = be32(v[4:]), be32(v[8:])
		case "irot", "imir":
			v := f.start(p, use.no, 1)
			if v == nil {
				return out, false
			}
			if b.typ == "irot" {
				out.turns = append(out.turns, "rotate-"+strconv.Itoa(int(v[0]&3)))
			} else {
				out.turns = append(out.turns, "mirror-"+strconv.Itoa(int(v[0]&1)))
			}
		case "colr":
			v := f.start(p, use.no, min(b.size, colourBytes))
			if v == nil {
				return out, false
			}
			if len(v) >= 4 && string(v[:4]) == "nclx" {
				out.colour = v
			}
		case "pixi", "pasp":
		default:
			if use.necessary {
				f.problem(where, Unsupported)
				return out, false
			}
		}
	}
	return out, true
}

// grid reads the item main, a picture made of tiles, into p and returns the ids of the tiles.
func (f *file) grid(p *Picture, parts map[string]*box, main int64) ([]int64, bool) {
	const where = "heif-grid"
	off, size, ok := f.locate(parts["iloc"], parts["idat"], main)
	if !ok {
		return nil, false
	}
	b := f.exactly(where, off, min(size, 12))
	wide := int64(2)
	if len(b) > 1 && b[1]&1 != 0 {
		wide = 4
	}
	if int64(len(b)) < 4+2*wide {
		f.problem(where, Malformed)
		return nil, false
	}
	rows, c := int64(b[2])+1, &cursor{b: b[4:]}
	p.Columns, p.Width, p.Height = int64(b[3])+1, c.uint(wide), c.uint(wide)
	if rows*p.Columns > maxTiles {
		f.problem(where, TooMany)
		return nil, false
	}
	iref := parts["iref"]
	if iref == nil {
		f.problem(where, Malformed)
		return nil, false
	}
	v := f.content(where, iref, 4)
	if v == nil {
		return nil, false
	}
	idW := int64(2)
	if v[0] != 0 {
		idW = 4
	}
	var tiles []int64
	found := false
	f.boxes(where, iref.off+4, iref.size-4, func(x box) bool {
		if x.typ != "dimg" {
			return true
		}
		c := &cursor{b: f.upTo(x.off, x.size)}
		if c.uint(idW) != main {
			return true
		}
		found = true
		if n := c.uint(2); n == rows*p.Columns {
			for range n {
				tiles = append(tiles, c.uint(idW))
			}
		}
		if c.bad {
			tiles = nil
		}
		return false
	})
	if !found || len(tiles) == 0 {
		f.problem(where, Malformed)
		return nil, false
	}
	return tiles, true
}

// codecOf is the codecs parameter of a decoder configuration of 23 bytes or more (ISO/IEC 14496-15, annex E).
func codecOf(c []byte) string {
	space := []string{"", "A", "B", "C"}[c[1]>>6]
	tier := "L"
	if c[1]&0x20 != 0 {
		tier = "H"
	}
	flags := bits.Reverse32(uint32(c[2])<<24 | uint32(c[3])<<16 | uint32(c[4])<<8 | uint32(c[5]))
	limits := c[6:12]
	for len(limits) > 0 && limits[len(limits)-1] == 0 {
		limits = limits[:len(limits)-1]
	}
	out := fmt.Sprintf("hvc1.%s%d.%x.%s%d", space, c[1]&31, flags, tier, c[12])
	for _, x := range limits {
		out += fmt.Sprintf(".%x", x)
	}
	return out
}
