package photometa

import "bytes"

// Colour is how the numbers of a decoded picture are to be read as colours, in the words of a browser (the enumerations of
// WebCodecs). A part that the file leaves open is that of the HEIF format: sRGB, with the matrix of ITU-R BT.601.
type Colour struct {
	Primaries, Transfer, Matrix string
	Full                        bool // the numbers use the full range of a byte
}

// The codes are those of ITU-T H.273. 2 is "unspecified".
var (
	primariesOf = map[int64]string{1: "bt709", 2: "bt709", 5: "bt470bg", 6: "smpte170m", 9: "bt2020", 12: "smpte432"}
	transferOf  = map[int64]string{1: "bt709", 2: "iec61966-2-1", 6: "smpte170m", 8: "linear", 13: "iec61966-2-1", 16: "pq", 18: "hlg"}
	matrixOf    = map[int64]string{0: "rgb", 1: "bt709", 2: "smpte170m", 5: "bt470bg", 6: "smpte170m", 9: "bt2020-ncl"}
)

func colourOf(codes [3]int64, full bool) *Colour {
	c := &Colour{primariesOf[codes[0]], transferOf[codes[1]], matrixOf[codes[2]], full}
	if c.Primaries == "" || c.Transfer == "" || c.Matrix == "" {
		return nil
	}
	return c
}

// colourBytes is the size of a box that states colours as numbers.
const colourBytes = 11

// colour finds how the colours of p are stated: by the file, which outranks the stream, by the stream, or by neither.
func (p *Picture) colour(stated ...[]byte) {
	for _, v := range stated {
		if v == nil {
			continue
		}
		if len(v) == colourBytes {
			p.Colour = colourOf([3]int64{be16(v[4:]), be16(v[6:]), be16(v[8:])}, v[10]&0x80 != 0)
		}
		p.ColourKnown = p.Colour != nil
		return
	}
	s, ok := coloursOf(p.Config)
	switch {
	case !ok:
	case s.stated && s.codes[2] != 2:
		p.ColourKnown = true
	default:
		p.Colour = colourOf(s.codes, s.full)
		if !s.stated {
			p.Colour = colourOf([3]int64{2, 2, 2}, s.full)
		}
		p.ColourKnown = p.Colour != nil
	}
}

// streamColours is what an HEVC stream says of its colours.
type streamColours struct {
	stated, full bool
	codes        [3]int64 // primaries, transfer, matrix
}

// coloursOf reads the first sequence parameter set of a decoder configuration (ISO/IEC 14496-15) up to its colours. ok is
// false when it cannot be read.
func coloursOf(config []byte) (streamColours, bool) {
	const spsUnit = 33
	if len(config) < 23 {
		return streamColours{}, false
	}
	c := &cursor{b: config[23:]}
	for range config[22] {
		kind, n := c.uint(1)&63, c.uint(2)
		for range n {
			size := c.uint(2)
			if c.bad || size > int64(len(c.b)) {
				return streamColours{}, false
			}
			if kind == spsUnit {
				// a 3 after two zero bytes is there for the transport only
				return spsColours(&bitReader{b: bytes.ReplaceAll(c.b[:size], []byte{0, 0, 3}, []byte{0, 0})})
			}
			c.skip(size)
		}
	}
	return streamColours{}, false
}

// bitReader reads numbers of bits. Past the end, or a number out of all bounds, bad is set and every number is 0.
type bitReader struct {
	b   []byte
	at  int
	bad bool
}

func (r *bitReader) bits(n int) (v int64) {
	if n > 32 || r.bad || r.at+n > 8*len(r.b) {
		r.bad = true
		return 0
	}
	for range n {
		v = v<<1 | int64(r.b[r.at/8]>>(7-r.at%8)&1)
		r.at++
	}
	return v
}

func (r *bitReader) flag() bool { return r.bits(1) == 1 }

func (r *bitReader) skip(n int) {
	if r.at += n; r.at > 8*len(r.b) {
		r.bad = true
	}
}

// golomb reads an Exp-Golomb number; a signed one takes the same bits.
func (r *bitReader) golomb() int64 {
	zeros := 0
	for !r.flag() {
		if zeros++; r.bad || zeros > 31 {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.bits(zeros)
}

func (r *bitReader) golombs(n int) {
	for range n {
		r.golomb()
	}
}

// count reads how many of something follow, at most limit.
func (r *bitReader) count(limit int64) int {
	n := r.golomb()
	if n > limit {
		r.bad = true
		return 0
	}
	return int(n)
}

// spsColours reads the sequence parameter set r (ITU-T H.265, 7.3.2.2) with its header, up to the colours in its annex E.
func spsColours(r *bitReader) (out streamColours, ok bool) {
	r.skip(16 + 4)
	layers := int(r.bits(3)) // less one
	r.skip(1 + 96)           // the profile and level of the whole
	if layers > 0 {
		skip := 0
		for i := range 8 {
			profile, level := r.flag(), r.flag()
			if i < layers && profile {
				skip += 88
			}
			if i < layers && level {
				skip += 8
			}
		}
		r.skip(skip)
	}
	r.golomb()
	if r.golomb() == 3 { // 4:4:4
		r.skip(1)
	}
	r.golombs(2) // the size
	if r.flag() {
		r.golombs(4) // what is cut off
	}
	r.golombs(2) // the bits of a value
	order := int(r.golomb()) + 4
	if r.flag() {
		r.golombs(3 * layers)
	}
	r.golombs(3 + 6)
	if r.flag() { // lists of scales are used
		if stored := r.flag(); stored {
			r.scalingLists()
		}
	}
	r.skip(2)
	if r.flag() { // pcm
		r.skip(8)
		r.golombs(2)
		r.skip(1)
	}
	r.referenceSets()
	if r.flag() { // long-term references
		for range r.count(32) {
			r.skip(order + 1)
		}
	}
	r.skip(2)
	if !r.flag() || r.bad { // no annex E
		return out, !r.bad
	}
	if r.flag() && r.bits(8) == 255 { // the shape of a pixel
		r.skip(32)
	}
	if r.flag() {
		r.skip(1)
	}
	if r.flag() {
		r.skip(3)
		out.full, out.stated = r.flag(), r.flag()
		if out.stated {
			out.codes = [3]int64{r.bits(8), r.bits(8), r.bits(8)}
		}
	}
	if r.bad {
		return streamColours{}, false
	}
	return out, true
}

func (r *bitReader) scalingLists() {
	for size := range 4 {
		step := 1
		if size == 3 {
			step = 3
		}
		for m := 0; m < 6; m += step {
			switch {
			case !r.flag():
				r.golomb()
			default:
				if size > 1 {
					r.golomb()
				}
				r.golombs(min(64, 1<<(4+2*size)))
			}
		}
	}
}

func (r *bitReader) referenceSets() {
	pictures := 0 // of the set before
	for i := range r.count(64) {
		if i > 0 && r.flag() { // told by the set before
			r.skip(1)
			r.golomb()
			n := 0
			for range pictures + 1 {
				if used := r.flag(); used || r.flag() {
					n++
				}
			}
			pictures = n
		} else {
			pictures = r.count(16) + r.count(16)
			for range pictures {
				r.golomb()
				r.skip(1)
			}
		}
		if r.bad {
			return
		}
	}
}
