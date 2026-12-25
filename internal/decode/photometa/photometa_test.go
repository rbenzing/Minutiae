package photometa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ---- builders: small encoders of the forms the decoder reads ----

type val struct {
	tag, typ uint16
	count    uint32
	data     []byte
}

func ascii(tag uint16, s string) val {
	return val{tag, typeASCII, uint32(len(s) + 1), []byte(s + "\x00")}
}

func ratios(bo binary.AppendByteOrder, tag uint16, n ...uint32) val {
	var b []byte
	for _, x := range n {
		b = bo.AppendUint32(b, x)
	}
	return val{tag, typeRational, uint32(len(n) / 2), b}
}

// dir writes a directory that starts at off, its long values after it.
func dir(bo binary.AppendByteOrder, off uint32, vals ...val) []byte {
	b := bo.AppendUint16(nil, uint16(len(vals)))
	rest := off + 2 + 12*uint32(len(vals)) + 4
	var tail []byte
	for _, v := range vals {
		b = bo.AppendUint32(bo.AppendUint16(bo.AppendUint16(b, v.tag), v.typ), v.count)
		if len(v.data) <= 4 {
			b = append(b, append(v.data, 0, 0, 0, 0)[:4]...)
			continue
		}
		b = bo.AppendUint32(b, rest+uint32(len(tail)))
		tail = append(tail, v.data...)
	}
	return append(bo.AppendUint32(b, 0), tail...)
}

// block3 is a TIFF block with a main, a photo and a GPS directory.
func block3(bo binary.AppendByteOrder, main, photo, gps []val) []byte {
	head := "II*\x00"
	if bo == binary.AppendByteOrder(binary.BigEndian) {
		head = "MM\x00*"
	}
	long := func(tag uint16, v uint32) val { return val{tag, typeLong, 1, bo.AppendUint32(nil, v)} }
	with := func(a, b uint32) []byte {
		return dir(bo, 8, append(main[:len(main):len(main)], long(tagExifIFD, a), long(tagGPSIFD, b))...)
	}
	at := uint32(8 + len(with(0, 0)))
	p := dir(bo, at, photo...)
	g := dir(bo, at+uint32(len(p)), gps...)
	return bytes.Join([][]byte{bo.AppendUint32([]byte(head), 8), with(at, at+uint32(len(p))), p, g}, nil)
}

func sample(bo binary.AppendByteOrder) []byte {
	return block3(bo,
		[]val{ascii(tagMake, "Acme"), ascii(tagModel, "Phone 1"), ascii(tagSoftware, "v1"), ascii(tagDateTime, "2020:03:04 05:06:07")},
		[]val{ascii(tagOriginal, "2020:03:04 05:06:01"), ascii(tagOffsetOrig, "-03:00"), ascii(tagSubSecOrig, "123")},
		[]val{
			ascii(gpsLatRef, "S"), ratios(bo, gpsLat, 33, 1, 27, 1, 1234, 100), ascii(gpsLonRef, "W"), ratios(bo, gpsLon, 70, 1, 40, 1, 0, 1),
			{gpsAltRef, typeByte, 1, []byte{1}},
			ratios(bo, gpsAlt, 25, 10), ratios(bo, gpsTime, 8, 1, 6, 1, 0, 1), ascii(gpsDate, "2020:03:04"),
		})
}

func jpegOf(exif []byte) []byte {
	b := []byte("\xff\xd8\xff\xe0\x00\x04ab\xff\xe1")
	b = binary.BigEndian.AppendUint16(b, uint16(len(exif)+8))
	return append(append(append(b, exifHeader...), exif...), "\xff\xda\x00\x02picture"...)
}

func pngOf(exif []byte) []byte {
	chunk := func(typ string, d []byte) []byte {
		return append(append(append(binary.BigEndian.AppendUint32(nil, uint32(len(d))), typ...), d...), 0, 0, 0, 0)
	}
	return bytes.Join([][]byte{[]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", make([]byte, 13)), chunk("IDAT", []byte("pic")), chunk("eXIf", exif), chunk("IEND", nil)}, nil)
}

func bx(typ string, parts ...[]byte) []byte {
	d := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(d)+8)), typ...), d...)
}

func u16(v ...uint16) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, x)
	}
	return b
}

func u32(v ...uint32) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

// heifOf puts the Exif item in the file (method 0) or in the idat box (method 1).
func heifOf(exif []byte, method uint16) []byte {
	item := append(u32(6), append([]byte(exifHeader), exif...)...)
	make1 := func(off uint32) []byte {
		infe := func(id uint16, typ string) []byte {
			return bx("infe", u32(2<<24), u16(id, 0), []byte(typ), []byte("\x00"))
		}
		iinf := bx("iinf", u32(0), u16(2), infe(1, "hvc1"), infe(2, "Exif"))
		loc := func(id, m uint16, off, n uint32) []byte { return append(u16(id, m, 0, 1), u32(off, n)...) }
		iloc := bx("iloc", u32(1<<24), []byte{0x44, 0}, u16(2), loc(1, 0, 0, 1), loc(2, method, off, uint32(len(item))))
		parts := [][]byte{u32(0), bx("hdlr", make([]byte, 24)), iinf, iloc}
		if method == 1 {
			parts = append(parts, bx("idat", item))
		}
		return append(bx("ftyp", []byte("heic\x00\x00\x00\x00")), bx("meta", parts...)...)
	}
	if method == 1 {
		return make1(0)
	}
	return append(make1(uint32(len(make1(0))+8)), bx("mdat", item)...)
}

func hdlr(typ string) []byte { return bx("hdlr", u32(0, 0), []byte(typ), make([]byte, 13)) }

func movieOf(handler string, extra ...[]byte) []byte {
	mvhd := bx("mvhd", u32(0, 3_666_000_000, 3_666_000_000, 1000, 2500), make([]byte, 80))
	moov := append([][]byte{mvhd, bx("trak", bx("tkhd", make([]byte, 84)), bx("mdia", bx("mdhd", make([]byte, 24)), hdlr(handler)))}, extra...)
	return bytes.Join([][]byte{bx("ftyp", []byte("qt  \x00\x00\x00\x00")), bx("mdat", []byte("frames")), bx("moov", moov...)}, nil)
}

func keysOf(full bool, kv ...string) []byte {
	var names, values [][]byte
	names = append(names, u32(0, uint32(len(kv)/2)))
	for i := 0; i < len(kv); i += 2 {
		pair := kv[i : i+2]
		names = append(names, bx("mdta", []byte(pair[0])))
		values = append(values, bx(string(u32(uint32(i/2+1))), bx("data", u32(1, 0), []byte(pair[1]))))
	}
	parts := [][]byte{hdlr("mdta"), bx("keys", names...), bx("ilst", values...)}
	if full {
		parts = append([][]byte{u32(0)}, parts...)
	}
	return bx("meta", parts...)
}

func read(t *testing.T, b []byte) Meta {
	t.Helper()
	m, err := Read(context.Background(), bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestExifIsReadFromEveryContainer(t *testing.T) {
	for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		x := sample(bo)
		for name, c := range map[string]struct {
			format string
			data   []byte
		}{
			"jpeg": {JPEG, jpegOf(x)}, "png": {PNG, pngOf(x)}, "tiff": {TIFF, x}, "heif in the file": {HEIF, heifOf(x, 0)}, "heif in idat": {HEIF, heifOf(x, 1)},
		} {
			m := read(t, c.data)
			if m.Format != c.format || len(m.Problems) > 0 || m.Make != "Acme" || m.Model != "Phone 1" || m.Software != "v1" ||
				m.Original != (Stamp{"2020:03:04 05:06:01", "123", "-03:00"}) || m.Modified.Text != "2020:03:04 05:06:07" || m.GPS == nil {
				t.Errorf("%s, %v: %+v", name, bo, m)
				continue
			}
			g := m.GPS
			if g.LatRef != "S" || g.LonRef != "W" || !reflect.DeepEqual(g.Lat, []Rational{{33, 1}, {27, 1}, {1234, 100}}) || !g.LatStored || !g.LonStored ||
				g.AltitudeRef != 1 || *g.Altitude != (Rational{25, 10}) || g.Date != "2020:03:04" || len(g.Time) != 3 {
				t.Errorf("%s, %v: gps %+v", name, bo, g)
			}
		}
	}
}

func TestMovieMetadata(t *testing.T) {
	place := bx("\xa9xyz", u16(18, 0x15c7), []byte("+37.4219-122.0840/"))
	for _, full := range []bool{false, true} {
		m := read(t, movieOf("vide", bx("udta", place, u32(0)), keysOf(full,
			"com.apple.quicktime.location.ISO6709", "+37.4219-122.0840+010.5/", "com.apple.quicktime.creationdate", "2020-03-04T05:06:01-0300",
			"com.apple.quicktime.make", "Acme", "com.android.model", "Phone 1", "com.example.other", "x")))
		v := m.Video
		if m.Format != MP4 || len(m.Problems) > 0 || v == nil || !v.HasVideo || v.Created != 3_666_000_000 || *v.DurationMS != 2500 ||
			v.CreationDate != "2020-03-04T05:06:01-0300" || m.Make != "Acme" || m.Model != "Phone 1" ||
			!reflect.DeepEqual(v.Locations, []Place{{"udta", "+37.4219-122.0840/"}, {"keys", "+37.4219-122.0840+010.5/"}}) {
			t.Errorf("version field %v: %+v %+v", full, m, v)
		}
	}
	if m := read(t, movieOf("soun")); m.Video.HasVideo {
		t.Error("a sound recording is said to hold pictures")
	}
}

func TestDamageIsAProblemNeverSilence(t *testing.T) {
	x := sample(binary.LittleEndian)
	jpg, heic, mov := jpegOf(x), heifOf(x, 0), movieOf("vide")
	patch := func(b []byte, old, repl string) []byte {
		if !bytes.Contains(b, []byte(old)) {
			t.Fatalf("no %q to patch", old)
		}
		return bytes.Replace(b, []byte(old), []byte(repl), 1)
	}
	big := binary.LittleEndian.AppendUint16([]byte("II*\x00\x08\x00\x00\x00"), 0xFFFF)
	for name, c := range map[string]struct {
		data   []byte
		reason string
	}{
		"jpeg cut in the exif":          {jpg[:60], Truncated},
		"jpeg cut before the picture":   {[]byte("\xff\xd8\xff\xe0\x00\x04ab"), Truncated},
		"jpeg without a marker":         {[]byte("\xff\xd8\xff\xe0\x00\x04abzzzzzz"), Malformed},
		"jpeg of endless segments":      {append([]byte("\xff\xd8"), bytes.Repeat([]byte("\xff\xe0\x00\x02"), 2000)...), TooMany},
		"png cut":                       {pngOf(nil)[:40], Truncated},
		"exif that is no tiff":          {jpegOf([]byte("garbage garbage")), Malformed},
		"directory past the end":        {patch(jpg, "II*\x00\x08\x00\x00\x00", "II*\x00\xff\xff\xff\x7f"), Truncated},
		"directory at itself":           {patch(jpg, "II*\x00\x08\x00\x00\x00", "II*\x00\x00\x00\x00\x00"), Malformed},
		"more entries than bytes":       {append(big, make([]byte, 64)...), Truncated},
		"heif cut in the exif":          {heic[:len(heic)-20], Truncated},
		"heif without its place":        {patch(heic, "iloc", "xxxx"), Malformed},
		"heif item in pieces":           {patch(heic, string(append(u16(2, 0, 0), u16(1)...)), string(u16(2, 0, 0, 0))), Unsupported},
		"movie cut before the header":   {mov[:26], Truncated},
		"movie without a header":        {mov[:30], Malformed},
		"movie of a tiny box":           {patch(mov, "\x00\x00\x00\x0emdat", "\x00\x00\x00\x03mdat"), Malformed},
		"movie of a huge box":           {patch(mov, "\x00\x00\x00\x0emdatframes", "\x00\x00\x00\x01mdat\xff\xff\xff\xff\xff\xff"), Malformed},
		"place longer than its box":     {movieOf("vide", bx("udta", bx("\xa9xyz", u16(99, 0), []byte("+1+1/")))), Malformed},
		"long text":                     {jpegOf(block3(binary.LittleEndian, []val{ascii(tagMake, strings.Repeat("a", 3000))}, nil, nil)), TooLarge},
		"zeros in the middle of a list": {patch(movieOf("vide", bx("udta", bx("\xa9xyz", u16(5, 0), []byte("+0+0/")))), "\x00\x00\x00\x19udta", string(make([]byte, 8))+"\x00\x00\x00\x19udta"), Malformed},
		"heif with an empty meta":       {append(bx("ftyp", []byte("heic\x00\x00\x00\x00")), bx("meta")...), Malformed},
		"heif that lost its items":      {append(bx("ftyp", []byte("heic\x00\x00\x00\x00")), bx("meta", u32(0), bx("iinf", u32(0), u16(3)))...), Malformed},
		"compressed movie header":       {append(bx("ftyp", []byte("qt  \x00\x00\x00\x00")), bx("moov", bx("cmov", u32(0)))...), Unsupported},
		"movie header of nothing":       {append(bx("ftyp", []byte("qt  \x00\x00\x00\x00")), bx("moov", bx("free", u32(0)))...), Malformed},
		"more places than are read":     {movieOf("vide", bx("udta", bytes.Repeat(bx("\xa9xyz", u16(5, 0), []byte("+0+0/")), 40))), TooMany},
		"text of another type":          {jpegOf(block3(binary.LittleEndian, []val{{tagMake, typeByte, 4, []byte("Acme")}}, nil, nil)), Malformed},
	} {
		m := read(t, c.data)
		found := false
		for _, p := range m.Problems {
			found = found || p.Reason == c.reason
		}
		if !found {
			t.Errorf("%s: problems %v, want %s", name, m.Problems, c.reason)
		}
	}
}

// A list of items that declares billions of pieces costs no more than its bytes.
func TestItemPiecesAreNotCounted(t *testing.T) {
	b := append(u32(2<<24), 0, 0) // version 2, every width 0
	b = append(b, u32(20_000)...)
	for i := range uint32(20_000) {
		b = append(append(append(b, u32(i+100)...), u16(0, 0)...), u16(0xFFFF)...)
	}
	heic := append(bx("ftyp", []byte("heic\x00\x00\x00\x00")), bx("meta", u32(0),
		bx("iinf", u32(0), u16(1), bx("infe", u32(2<<24), u16(1, 0), []byte("Exif\x00"))), bx("iloc", b))...)
	start := time.Now()
	if m := read(t, heic); len(m.Problems) == 0 {
		t.Error("an item without a place is no problem")
	}
	if d := time.Since(start); d > 300*time.Millisecond { // 0.8 s when each piece is read
		t.Errorf("took %v", d)
	}
}

func TestPlacesAreCapped(t *testing.T) {
	m := read(t, movieOf("vide", bx("udta", bytes.Repeat(bx("\xa9xyz", u16(5, 0), []byte("+0+0/")), 40))))
	if n := len(m.Video.Locations); n != 16 {
		t.Errorf("%d places kept, want 16", n)
	}
}

// Some raw files keep the capture date in the first directory.
func TestCaptureDateOfTheFirstDirectory(t *testing.T) {
	d := ascii(tagOriginal, "2020:03:04 05:06:01")
	if m := read(t, block3(binary.LittleEndian, []val{d}, nil, nil)); m.Original.Text != "2020:03:04 05:06:01" {
		t.Errorf("%+v", m)
	}
	if m := read(t, block3(binary.LittleEndian, []val{d}, []val{ascii(tagOriginal, "2021:01:01 00:00:00")}, nil)); m.Original.Text != "2021:01:01 00:00:00" {
		t.Errorf("the date of the Exif directory does not come first: %+v", m)
	}
}

// A damaged position leaves the date and the camera readable.
func TestDamageKeepsTheRest(t *testing.T) {
	bad := block3(binary.LittleEndian, []val{ascii(tagMake, "Acme")}, []val{ascii(tagOriginal, "2020:03:04 05:06:01")},
		[]val{ascii(gpsLatRef, "N"), {gpsLat, typeRational, 9, make([]byte, 72)}})
	m := read(t, jpegOf(bad))
	if m.Make != "Acme" || m.Original.Text == "" || m.GPS == nil || !m.GPS.LatStored || m.GPS.Lat != nil || len(m.Problems) != 1 {
		t.Errorf("%+v %+v", m, m.GPS)
	}
}

func TestNothingStatedIsNoProblem(t *testing.T) {
	for name, b := range map[string][]byte{
		"jpeg": []byte("\xff\xd8\xff\xe0\x00\x04ab\xff\xda\x00\x02pic"),
		"png":  bytes.Join([][]byte{[]byte("\x89PNG\r\n\x1a\n"), u32(0), []byte("IEND"), u32(0)}, nil),
		"heif": append(bx("ftyp", []byte("heic\x00\x00\x00\x00")), bx("meta", u32(0), hdlr("pict"), bx("iinf", u32(0), u16(0)))...),
	} {
		if m := read(t, b); len(m.Problems) > 0 || m.GPS != nil || m.Original.Text != "" {
			t.Errorf("%s: %+v", name, m)
		}
	}
}

type failing struct{ err error }

func (f failing) ReadAt([]byte, int64) (int, error) { return 0, f.err }

func TestReadErrors(t *testing.T) {
	if _, err := Read(context.Background(), strings.NewReader("SQLite format 3\x00"), 16); !errors.Is(err, ErrNotMedia) {
		t.Errorf("a database: %v", err)
	}
	if _, err := Read(context.Background(), strings.NewReader(""), 0); !errors.Is(err, ErrNotMedia) {
		t.Errorf("an empty file: %v", err)
	}
	if _, err := Read(context.Background(), failing{io.ErrClosedPipe}, 100); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("a failing read: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Read(ctx, bytes.NewReader(sample(binary.LittleEndian)), 100); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancel: %v", err)
	}
}

func TestDegrees(t *testing.T) {
	dms := func(n ...int64) (r []Rational) {
		for i := 0; i < len(n); i += 2 {
			pair := n[i : i+2]
			r = append(r, Rational{pair[0], pair[1]})
		}
		return r
	}
	for name, c := range map[string]struct {
		r          []Rational
		ref        string
		deg        float64
		signed, ok bool
	}{
		"north":              {dms(33, 1, 30, 1, 36, 1), "N", 33.51, true, true},
		"south":              {dms(33, 1, 30, 1, 36, 1), "S", -33.51, true, true},
		"decimal minutes":    {dms(33, 1, 3051, 100, 0, 1), "N", 33.5085, true, true},
		"zero":               {dms(0, 1, 0, 1, 0, 1), "N", 0, true, true},
		"zero south":         {dms(0, 1, 0, 1, 0, 1), "S", 0, true, true},
		"rounded up seconds": {dms(33, 1, 29, 1, 60, 1), "N", 33.5, true, true},
		"no letter":          {dms(33, 1, 30, 1, 36, 1), "", 33.51, false, true},
		"wrong letter":       {dms(33, 1, 30, 1, 36, 1), "E", 33.51, false, true},
		"no value":           {dms(0, 0, 0, 0, 0, 0), "N", 0, false, false},
		"61 minutes":         {dms(33, 1, 61, 1, 0, 1), "N", 0, false, false},
		"negative":           {dms(-33, 1, 30, 1, 0, 1), "N", 0, false, false},
		"two numbers":        {dms(33, 1, 30, 1), "N", 0, false, false},
	} {
		deg, signed, ok := Degrees(c.r, c.ref, "N", "S")
		if math.Abs(deg-c.deg) > 1e-9 || deg == 0 && math.Signbit(deg) || signed != c.signed || ok != c.ok {
			t.Errorf("%s: %v %v %v", name, deg, signed, ok)
		}
	}
}

func TestParsePlace(t *testing.T) {
	for s, want := range map[string][3]float64{
		"+37.4219-122.0840/":            {37.4219, -122.084, math.NaN()},
		"-33.4500-070.6667+0520.300/":   {-33.45, -70.6667, 520.3},
		"+0+0/":                         {0, 0, math.NaN()},
		"-0-0/":                         {0, 0, math.NaN()},
		"-00.0010+000.0010":             {-0.001, 0.001, math.NaN()},
		"+3725.314-12205.04-3/":         {37.4219, -122.084, -3},
		"+372518.84-1220502.4/":         {37.4219, -122.084, math.NaN()},
		"+37.4219-122.0840+1CRSWGS_84/": {37.4219, -122.084, 1},
	} {
		lat, lon, alt, ok := ParsePlace(s)
		a := math.NaN()
		if alt != nil {
			a = *alt
		}
		if !ok || lat == 0 && math.Signbit(lat) || lon == 0 && math.Signbit(lon) || math.Abs(lat-want[0]) > 1e-5 || math.Abs(lon-want[1]) > 1e-5 || math.IsNaN(a) != math.IsNaN(want[2]) || alt != nil && a != want[2] {
			t.Errorf("%s: %v %v %v %v", s, lat, lon, a, ok)
		}
	}
	for _, s := range []string{"", "/", "+", "37.4-122.0/", "+37.4/", "+37.4-122.0+1+2/", "+1e3+1/", "+nan+inf/", "+374.1-122/", "+3799.0-122/", "+37.4.1-122/", "+.5+1/"} {
		if lat, lon, _, ok := ParsePlace(s); ok {
			t.Errorf("%q is read as %v %v", s, lat, lon)
		}
	}
}

func FuzzRead(f *testing.F) {
	x := sample(binary.LittleEndian)
	for _, b := range [][]byte{jpegOf(x), pngOf(x), x, heifOf(x, 0), heifOf(x, 1), movieOf("vide", bx("udta", bx("\xa9xyz", u16(5, 0), []byte("+0+0/"))), keysOf(false, "com.apple.quicktime.make", "Acme"))} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Read(context.Background(), bytes.NewReader(b), int64(len(b)))
		if err != nil && !errors.Is(err, ErrNotMedia) {
			t.Fatal(err)
		}
		if m.GPS != nil {
			Degrees(m.GPS.Lat, m.GPS.LatRef, "N", "S")
		}
		if m.Video != nil {
			for _, p := range m.Video.Locations {
				ParsePlace(p.Text)
			}
		}
	})
}
