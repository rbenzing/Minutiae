package photometa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// jpegSized is the start of a JPEG picture of w x h with the frame type sof (0xC0 baseline, 0xC3 lossless), n bytes long:
// some metadata, a table of quantisation (cut short), the frame and the scan.
func jpegSized(sof byte, w, h uint16, n int) []byte {
	b := slices.Concat([]byte("\xff\xd8\xff\xe1\x00\x04ab\xff\xdb\x00\x03\x00\xff"), []byte{sof, 0, 11, 8}, u16(h, w), []byte("\x01\x01\x11\x00\xff\xda"))
	return append(b, make([]byte, n-len(b))...)
}

// num is a directory entry with one number.
func num(bo binary.AppendByteOrder, tag uint16, v uint32) []byte {
	return slices.Concat(bo.AppendUint16(nil, tag), bo.AppendUint16(nil, typeLong), bo.AppendUint32(nil, 1), bo.AppendUint32(nil, v))
}

// rawOf is a raw camera file: its first directory names a small preview, one of two further directories a large one, the
// other the raw data, which is a lossless JPEG. next is the directory after the first.
func rawOf(bo binary.AppendByteOrder, next uint32) (file, large []byte) {
	const small, big, raw, subs, dirs = 300, 400, 600, 100, 120
	ifd := func(next uint32, entries ...[]byte) []byte {
		return slices.Concat(bo.AppendUint16(nil, uint16(len(entries))), bytes.Join(entries, nil), bo.AppendUint32(nil, next)) //nolint:gosec // small
	}
	head := []byte("II*\x00")
	if bo == binary.AppendByteOrder(binary.BigEndian) {
		head = []byte("MM\x00*")
	}
	file = make([]byte, 700)
	copy(file, bo.AppendUint32(head, 8))
	sub := slices.Concat(bo.AppendUint16(nil, tagSubIFDs), bo.AppendUint16(nil, typeLong), bo.AppendUint32(nil, 2), bo.AppendUint32(nil, subs))
	copy(file[8:], ifd(next, num(bo, tagCompression, 6), sub, num(bo, tagJPEGOffset, small), num(bo, tagJPEGLength, 50)))
	copy(file[subs:], bo.AppendUint32(bo.AppendUint32(nil, dirs), dirs+60))
	copy(file[dirs:], ifd(0, num(bo, tagCompression, 7), num(bo, tagStrips, raw), num(bo, tagStripBytes, 100)))
	copy(file[dirs+60:], ifd(0, num(bo, tagCompression, 7), num(bo, tagStrips, big), num(bo, tagStripBytes, 150)))
	large = jpegSized(0xC0, 1024, 768, 150)
	copy(file[small:], jpegSized(0xC0, 160, 120, 50))
	copy(file[big:], large)
	copy(file[raw:], jpegSized(0xC3, 4000, 3000, 100))
	return file, large
}

func preview(b []byte) (Preview, error) {
	return ReadPreview(context.Background(), bytes.NewReader(b), int64(len(b)))
}

// The largest JPEG picture a browser can show is found in a raw file; the raw data, which is a JPEG of another kind, is not
// taken for it. A directory that leads back to itself ends.
func TestReadPreview(t *testing.T) {
	for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, next := range []uint32{0, 8, 120} {
			b, large := rawOf(bo, next)
			p, err := preview(b)
			if err != nil || p.Width != 1024 || p.Height != 768 || !bytes.Equal(b[p.Off:p.Off+p.Size], large) {
				t.Errorf("%v, next %d: %+v, %v", bo, next, p, err)
			}
		}
	}
}

// A picture whose tables are elsewhere in the file cannot be shown by itself: a smaller whole one is taken.
func TestReadPreviewTakesAWholePicture(t *testing.T) {
	b, large := rawOf(binary.LittleEndian, 0)
	at := bytes.Index(b, large)
	b[at+9] = 0xE2 // the table is now metadata
	if p, err := preview(b); err != nil || p.Width != 160 {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestReadPreviewFindsNone(t *testing.T) {
	good, _ := rawOf(binary.LittleEndian, 0)
	plain, err := os.ReadFile(filepath.Join("..", "..", "carve", "testdata", "objects", "tiff-le.tif"))
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"a plain TIFF": plain, "cut before the previews": good[:290], "a header alone": good[:8]} {
		if p, err := preview(b); !errors.Is(err, ErrNoPreview) {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
	if _, err := preview([]byte("\xff\xd8\xff\xe0 a JPEG file")); !errors.Is(err, ErrNotMedia) {
		t.Errorf("a JPEG: %v", err)
	}
	if _, err := ReadPreview(context.Background(), failing{io.ErrClosedPipe}, 100); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("a failing read: %v", err)
	}
}

func FuzzReadPreview(f *testing.F) {
	for _, bo := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		b, _ := rawOf(bo, 120)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := preview(b)
		if err == nil && (p.Off < 0 || p.Size <= 0 || p.Off > int64(len(b))-p.Size || p.Width <= 0 || p.Height <= 0) {
			t.Errorf("%+v of %d", p, len(b))
		}
	})
}
