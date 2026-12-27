package photometa

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"testing"
)

// The parameter sets are of the encoder x265, made with the options their names say. What it was told is the oracle.
func TestColoursOfAStream(t *testing.T) {
	stated := func(full bool, p, tr, m int64) streamColours {
		return streamColours{stated: true, full: full, codes: [3]int64{p, tr, m}}
	}
	for name, x := range map[string]struct {
		sps  string
		want streamColours
	}{
		"plain":           {"4201010408000003009fa800000300003ca00a080f165ba924caf0168080000003008000000f04", streamColours{}},
		"many references": {"42010101600000030090000003000003003ca00a080f165999a4932bc05a020000030002000003003c10", streamColours{}},
		"scaling list":    {"4201010408000003009fa800000300003ca00a080f165ba924e5780b4040000003004000000782", streamColours{}},
		"colours":         {"42010101600000030090000003000003003ca00a080f165959a4932bc05b860683020000030002000003003c10", stated(true, 12, 13, 6)},
		"range only":      {"42010101600000030090000003000003003ca00a080f165959a4932bc05b020000030002000003003c10", streamColours{full: true}},
		"temporal layers": {"42010401600000030090000003000003003c0000a00a080f1659594aca565924caf0168080000003008000000f04", streamColours{}},
		"crop":            {"4201010408000003009fa800000300003ca00a480f9c9265ba924caf046808000003000800000300f040", streamColours{}},
		"with layers":     {"42010201600000030090000003000003003c0000a00a080f1659d8a3b1524995e02d408080410000030001000003001e08", stated(false, 2, 2, 1)},
	} {
		b, err := hex.DecodeString(x.sps)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := coloursOf(config(b))
		if !ok || got != x.want {
			t.Errorf("%s: %+v, %v, want %+v", name, got, ok, x.want)
		}
		for n := range b[:len(b)-14] { // cut before the colours: not known, never a guess
			if _, ok := coloursOf(config(b[:n])); ok {
				t.Errorf("%s: cut to %d bytes it is read", name, n)
			}
		}
	}
}

// config is a decoder configuration with one parameter set of another kind and the one given.
func config(sps []byte) []byte {
	b := slices.Concat(hvcc[:22], []byte{2, 0xA0, 0, 1, 0, 2, 0x40, 1, 0xA1, 0, 1})
	return append(binary.BigEndian.AppendUint16(b, uint16(len(sps))), sps...) //nolint:gosec // small
}

// What the file says of the colours outranks what the stream says, and without either they are those of the format.
func TestColoursOfAPicture(t *testing.T) {
	nclx := func(p, tr, m uint16, full byte) []byte {
		return bx("colr", []byte("nclx"), u16(p, tr, m), []byte{full})
	}
	srgb := Colour{"bt709", "iec61966-2-1", "smpte170m", false}
	for name, x := range map[string]struct {
		more [][]byte
		want Colour
	}{
		"none":        {nil, srgb},
		"a profile":   {[][]byte{bx("colr", []byte("prof"), make([]byte, 20))}, srgb},
		"stated":      {[][]byte{nclx(12, 13, 6, 0x80)}, Colour{"smpte432", "iec61966-2-1", "smpte170m", true}},
		"another":     {[][]byte{nclx(9, 16, 9, 0)}, Colour{"bt2020", "pq", "bt2020-ncl", false}},
		"unspecified": {[][]byte{nclx(2, 2, 2, 0x80)}, Colour{"bt709", "iec61966-2-1", "smpte170m", true}},
	} {
		sps, err := hex.DecodeString("4201010408000003009fa800000300003ca00a080f165ba924caf0168080000003008000000f04")
		if err != nil {
			t.Fatal(err)
		}
		p, err := picture(grid{cols: 2, rows: 1, w: 1000, h: 500, tiles: 2, more: x.more, config: config(sps)}.bytes())
		if err != nil || p.Colour == nil || *p.Colour != x.want || !p.ColourKnown {
			t.Errorf("%s: %+v, %v, %v, want %+v", name, p.Colour, p.ColourKnown, err, x.want)
		}
	}
	p, err := picture(grid{cols: 2, rows: 1, w: 1000, h: 500, tiles: 2, more: [][]byte{nclx(1, 1, 200, 0)}}.bytes())
	if err != nil || p.Colour != nil || p.ColourKnown {
		t.Errorf("a matrix not known: %+v, %v, %v", p.Colour, p.ColourKnown, err)
	}
	// the stream states its colours: the decoder reads them itself
	sps, err := hex.DecodeString("42010101600000030090000003000003003ca00a080f165959a4932bc05b860683020000030002000003003c10")
	if err != nil {
		t.Fatal(err)
	}
	p, err = picture(grid{cols: 2, rows: 1, w: 1000, h: 500, tiles: 2, config: config(sps)}.bytes())
	if err != nil || p.Colour != nil || !p.ColourKnown {
		t.Errorf("stated in the stream: %+v, %v, %v", p.Colour, p.ColourKnown, err)
	}
}

func FuzzColours(f *testing.F) {
	sps, _ := hex.DecodeString("42010201600000030090000003000003003c0000a00a080f1659d8a3b1524995e02d408080410000030001000003001e08")
	f.Add(config(sps))
	f.Fuzz(func(_ *testing.T, b []byte) { coloursOf(b) })
}
