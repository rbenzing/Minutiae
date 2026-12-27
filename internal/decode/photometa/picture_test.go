package photometa

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// n16 and n32 are u16 and u32 of counts.
func n16(v ...int) (out []byte) {
	for _, x := range v {
		out = append(out, u16(uint16(x))...) //nolint:gosec // small
	}
	return out
}

func n32(v ...int) (out []byte) {
	for _, x := range v {
		out = append(out, u32(uint32(x))...) //nolint:gosec // small
	}
	return out
}

// hvcc is a decoder configuration: Main profile, compatible with Main and Main 10, level 3.
var hvcc = append([]byte{1, 0x01, 0x60, 0, 0, 0, 0x90, 0, 0, 0, 0, 0, 90}, make([]byte, 10)...)

// grid is a HEIC file with a picture of w x h made of cols x rows tiles of 512, whose data are one byte each: the tiles
// are items 2 and up, the picture is item 1. more are properties of the picture, by index 3 and up.
type grid struct {
	cols, rows, w, h int
	tiles            int // the tiles that iref names
	more             [][]byte
	essential        byte
	tail             int    // bytes cut off the end
	same             bool   // every tile is all of the file
	config           []byte // of the decoder; hvcc when nil
	tileColour       []byte // a property that each tile names, repeat times
	repeat           int
}

func (g grid) bytes() []byte {
	infe := func(id int, typ string) []byte {
		return bx("infe", []byte{2, 0, 0, 0}, n16(id, 0), []byte(typ), []byte{0})
	}
	decoder := g.config
	if decoder == nil {
		decoder = hvcc
	}
	build := func(data int) []byte {
		items, locs := infe(1, "grid"), slices.Concat(n16(1, 1, 0, 1), n32(0, 8))
		assoc := slices.Concat(n16(1), []byte{byte(1 + len(g.more)), 2})
		for i := range g.more {
			assoc = append(assoc, byte(3+i)|g.essential)
		}
		ref := n16(1, g.tiles)
		for i := range g.tiles {
			id := 2 + i
			items = append(items, infe(id, "hvc1")...)
			if g.same {
				locs = slices.Concat(locs, n16(id, 0, 0, 1), n32(0, 0))
			} else {
				locs = slices.Concat(locs, n16(id, 0, 0, 1), n32(data+i, 1))
			}
			last := 3 + byte(len(g.more))
			assoc = slices.Concat(assoc, n16(id), []byte{byte(2 + g.repeat), 0x81, last}, bytes.Repeat([]byte{last + 1}, g.repeat))
			ref = append(ref, n16(id)...)
		}
		props := bx("ipco", slices.Concat(bx("hvcC", decoder), bx("ispe", n32(0, g.w, g.h)), bytes.Join(g.more, nil), bx("ispe", n32(0, 512, 512)), g.tileColour))
		meta := bx("meta", n32(0), bx("pitm", n32(0), n16(1)), bx("iinf", n32(0), n16(1+g.tiles), items),
			bx("iloc", []byte{1, 0, 0, 0, 0x44, 0}, n16(1+g.tiles), locs), bx("iref", n32(0), bx("dimg", ref)),
			bx("iprp", props, bx("ipma", n32(0, 1+g.tiles), assoc)), bx("idat", []byte{0, 0, byte(g.rows - 1), byte(g.cols - 1)}, n16(g.w, g.h)))
		return slices.Concat(bx("ftyp", []byte("heic"), n32(0)), meta)
	}
	out := slices.Concat(build(len(build(0))+8), bx("mdat", bytes.Repeat([]byte{7}, g.tiles)))
	return out[:len(out)-g.tail]
}

func picture(b []byte) (Picture, error) {
	return ReadPicture(context.Background(), bytes.NewReader(b), int64(len(b)))
}

func TestReadPictureGrid(t *testing.T) {
	b := grid{cols: 3, rows: 2, w: 1500, h: 1000, tiles: 6, more: [][]byte{bx("irot", []byte{3}), bx("imir", []byte{1})}, essential: 0x80}.bytes()
	p, err := picture(b)
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != 1500 || p.Height != 1000 || p.Columns != 3 || p.TileWidth != 512 || p.TileHeight != 512 || p.Codec != "hvc1.1.6.L90.90" || !bytes.Equal(p.Config, hvcc) {
		t.Errorf("%+v", p)
	}
	if !slices.Equal(p.Turns, []string{"rotate-3", "mirror-1"}) {
		t.Errorf("turns %v", p.Turns)
	}
	if len(p.Tiles) != 6 {
		t.Fatalf("%d tiles", len(p.Tiles))
	}
	for i, x := range p.Tiles {
		if x.Size != 1 || x.Off != int64(len(b)-6+i) {
			t.Errorf("tile %d is %+v of %d", i, x, len(b))
		}
	}
}

// The committed file was made by another program.
func TestReadPictureOfAnotherWriter(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "carve", "testdata", "objects", "heic.heic"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := picture(b)
	if err != nil || p.Width != 64 || p.Height != 48 || p.Columns != 1 || p.TileWidth != 64 || p.TileHeight != 64 || len(p.Tiles) != 1 || p.Tiles[0].Size > 108 || p.Codec != "hvc1.3.e.L30" {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestReadPictureRefuses(t *testing.T) {
	good := grid{cols: 2, rows: 1, w: 1000, h: 500, tiles: 2}
	with := func(change func(*grid)) []byte { g := good; change(&g); return g.bytes() }
	for name, x := range map[string]struct {
		b      []byte
		reason string
	}{
		"fewer tiles than the grid":      {with(func(g *grid) { g.tiles = 1 }), Malformed},
		"more tiles than the grid":       {with(func(g *grid) { g.tiles = 3 }), Malformed},
		"tiles that do not cover it":     {with(func(g *grid) { g.w = 1025 }), Malformed},
		"no width":                       {with(func(g *grid) { g.w = 0 }), Malformed},
		"a tile past the end":            {with(func(g *grid) { g.tail = 1 }), Truncated},
		"cut in the metadata":            {good.bytes()[:200], ""},
		"a necessary property not known": {with(func(g *grid) { g.more, g.essential = [][]byte{bx("clap", make([]byte, 32))}, 0x80 }), Unsupported},
		"too many tiles":                 {with(func(g *grid) { g.cols, g.rows, g.tiles, g.w, g.h = 64, 64, 64, 60000, 60000 }), TooMany},
		"tiles that share their data":    {with(func(g *grid) { g.same = true }), Malformed},
		"no metadata":                    {bx("ftyp", []byte("heic"), n32(0)), Malformed},
	} {
		_, err := picture(x.b)
		var p *PictureError
		if !errors.As(err, &p) || x.reason != "" && p.Reason != x.reason {
			t.Errorf("%s: %v, want %q", name, err, x.reason)
		}
	}
	if _, err := picture([]byte("\xff\xd8\xff\xe0 a JPEG file")); !errors.Is(err, ErrNotMedia) {
		t.Errorf("a JPEG: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadPicture(ctx, bytes.NewReader(good.bytes()), int64(len(good.bytes()))); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// counting is a file that counts what is read of it.
type counting struct {
	*bytes.Reader
	n *int
}

func (c counting) ReadAt(b []byte, off int64) (int, error) {
	n, err := c.Reader.ReadAt(b, off)
	*c.n += n
	return n, err
}

// A property that is long and named many times is not read again and again: a small file would take minutes.
func TestReadPictureReadsAPropertyOnce(t *testing.T) {
	g := grid{cols: 32, rows: 32, w: 16384, h: 16384, tiles: 1024, repeat: 120}
	least := 0
	for _, long := range []int{0, 1<<20 - 64} {
		g.tileColour = bx("colr", []byte("nclx"), n16(1, 13, 6), []byte{0x80}, make([]byte, long))
		b, n := g.bytes(), 0
		p, err := ReadPicture(context.Background(), counting{bytes.NewReader(b), &n}, int64(len(b)))
		if err != nil || len(p.Tiles) != 1024 || p.Colour == nil {
			t.Fatalf("%d tiles, %v", len(p.Tiles), err)
		}
		if long == 0 {
			least = n
		} else if n > least+1<<12 {
			t.Errorf("%d bytes read of a file of %d, %d when the property is short", n, len(b), least)
		}
	}
}

func FuzzReadPicture(f *testing.F) {
	f.Add(grid{cols: 3, rows: 2, w: 1500, h: 1000, tiles: 6, more: [][]byte{bx("irot", []byte{1})}}.bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := picture(b)
		if err != nil {
			return
		}
		if len(p.Tiles) == 0 || len(p.Tiles) > maxTiles || p.Width <= 0 || p.Height <= 0 {
			t.Errorf("%+v", p)
		}
		for _, x := range p.Tiles {
			if x.Off < 0 || x.Size <= 0 || x.Off > int64(len(b))-x.Size {
				t.Errorf("a tile outside the file: %+v of %d", x, len(b))
			}
		}
	})
}
