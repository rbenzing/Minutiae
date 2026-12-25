package photometa

const (
	maxSegments = 1 << 10 // JPEG segments before the picture
	maxChunks   = 1 << 16 // PNG chunks
	exifHeader  = "Exif\x00\x00"
)

// jpeg reads the first APP1 segment that holds Exif data; the segments end where the picture starts.
func (f *file) jpeg() {
	off := int64(2)
	for n := 0; f.err == nil; n++ {
		if n == maxSegments {
			f.problem("jpeg", TooMany)
			return
		}
		h := f.upTo(off, 4)
		if len(h) >= 2 && h[0] == 0xFF && h[1] == 0xFF { // a fill byte
			off++
			continue
		}
		if len(h) >= 2 && h[0] == 0xFF && (h[1] == 0xDA || h[1] == 0xD9) { // the picture, or the end
			return
		}
		if len(h) >= 2 && h[0] == 0xFF && (h[1] == 0x01 || h[1] >= 0xD0 && h[1] <= 0xD7) { // no length
			off += 2
			continue
		}
		if len(h) < 4 {
			f.cut("jpeg")
			return
		}
		size := be16(h[2:])
		if h[0] != 0xFF || size < 2 {
			f.problem("jpeg", Malformed)
			return
		}
		if h[1] == 0xE1 && string(f.upTo(off+4, min(size-2, 6))) == exifHeader {
			if off+2+size > f.size {
				f.problem("exif", Truncated)
			}
			f.tiff(off+10, size-8)
			return
		}
		off += 2 + size
	}
}

func (f *file) cut(where string) {
	if f.err == nil {
		f.problem(where, Truncated)
	}
}

// png reads the eXIf chunk, which may be before or after the picture.
func (f *file) png() {
	off := int64(8)
	for n := 0; f.err == nil; n++ {
		if n == maxChunks {
			f.problem("png", TooMany)
			return
		}
		h := f.upTo(off, 8)
		if len(h) < 8 {
			f.cut("png")
			return
		}
		size := be32(h)
		switch string(h[4:]) {
		case "IEND":
			return
		case "eXIf":
			if off+8+size > f.size {
				f.problem("exif", Truncated)
			}
			f.tiff(off+8, size)
			return
		}
		off += 12 + size
	}
}
