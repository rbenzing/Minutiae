// Package photometa reads the date, camera and position that a photo or video file states about itself: the Exif data of JPEG,
// HEIF, PNG and TIFF files, and the movie header, position and metadata keys of MP4 and QuickTime files. It is a pure decoder:
// it reads an io.ReaderAt and imports only the standard library.
//
// The format comes from the bytes, never from a name. Values are returned as stored, with no zone, sign or date worked out that
// the file does not state. What is damaged, cut or over a bound is a Problem beside the values that could be read, so "states
// nothing" and "could not be read" are never the same answer.
//
// Bounds: no read is larger than maxChunk whatever the file declares, and every loop has a fixed cap.
package photometa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
)

// Formats.
const (
	JPEG = "jpeg"
	HEIF = "heif"
	PNG  = "png"
	TIFF = "tiff"
	MP4  = "mp4" // MP4, QuickTime and 3GP
)

// ErrNotMedia: the first bytes are of none of the formats.
var ErrNotMedia = errors.New("photometa: not a photo or video file")

// Reasons of a Problem.
const (
	Truncated   = "truncated"     // the file ends before the data it declares
	Malformed   = "malformed"     // a size, offset, type or count that cannot be
	TooMany     = "too-many"      // a loop reached its cap; what follows was not read
	TooLarge    = "too-large"     // a value is longer than what is read of it
	Unsupported = "not-supported" // a valid form that this package does not read
)

// Problem is a part of the file that could not be read.
type Problem struct{ Where, Reason string }

// Stamp is a date and time as stored: "YYYY:MM:DD HH:MM:SS", and in tags of their own the fraction and the zone offset.
type Stamp struct{ Text, SubSec, Offset string }

// Rational is a stored fraction. A denominator of 0 is kept: it is how many programs write "no value".
type Rational struct{ Num, Den int64 }

// GPS is the position data of an Exif block, as stored. An absent value is nil or empty.
type GPS struct {
	LatRef, LonRef       string     // N or S, E or W
	Lat, Lon             []Rational // degrees, minutes, seconds
	Altitude, Error      *Rational  // metres
	AltitudeRef          int        // 0 above sea level (also when not stated), 1 below, -1 another value
	Date                 string     // of the position, UTC: "YYYY:MM:DD"
	Time                 []Rational // of the position, UTC: hours, minutes, seconds
	Status               string     // "A" measured, "V" not
	LatStored, LonStored bool       // the tag is there, readable or not
}

// Video is what a movie states.
type Video struct {
	HasVideo     bool    // a track of pictures, not only sound
	Created      uint64  // seconds since 1904-01-01, 0 for none
	DurationMS   *int64  //
	CreationDate string  // the metadata key, ISO 8601 with an offset
	Locations    []Place // the positions, each as stored, in the order of the file, at most maxPlace
}

// Place is one stored position text (ISO 6709) and where it is.
type Place struct{ From, Text string }

// Meta is what a file states about itself.
type Meta struct {
	Format                        string
	Make, Model, Software         string
	Original, Digitized, Modified Stamp
	GPS                           *GPS
	Video                         *Video // of MP4 only
	Problems                      []Problem
}

const (
	maxChunk    = 1 << 20 // the largest single read
	maxText     = 1 << 10 // bytes read of a text value
	maxProblems = 16
)

// Read reads the metadata of the file r of size bytes. Its error is ErrNotMedia, the context's, or a failing read; damage in
// the file is in Meta.Problems.
func Read(ctx context.Context, r io.ReaderAt, size int64) (Meta, error) {
	f := &file{ctx: ctx, r: r, size: size}
	head := f.upTo(0, 12)
	switch {
	case f.err != nil:
	case len(head) >= 3 && string(head[:3]) == "\xff\xd8\xff":
		f.m.Format = JPEG
		f.jpeg()
	case len(head) >= 8 && string(head[:8]) == "\x89PNG\r\n\x1a\n":
		f.m.Format = PNG
		f.png()
	case len(head) >= 4 && (string(head[:4]) == "II*\x00" || string(head[:4]) == "MM\x00*"):
		f.m.Format = TIFF
		f.tiff(0, size)
	case len(head) == 12 && string(head[4:8]) == "ftyp":
		f.bmff(string(head[8:12]))
	default:
		return Meta{}, ErrNotMedia
	}
	if f.err != nil {
		return Meta{}, f.err
	}
	return f.m, nil
}

// Known reports whether the first bytes of a file (twelve are enough) are of one of the formats.
func Known(head []byte) bool {
	_, err := Read(context.Background(), bytes.NewReader(head), int64(len(head)))
	return err == nil
}

// file is one reading. The first failing read or a cancel is kept in err and ends every loop.
type file struct {
	ctx  context.Context
	r    io.ReaderAt
	size int64
	m    Meta
	err  error
}

func (f *file) problem(where, reason string) {
	p := Problem{where, reason}
	for _, have := range f.m.Problems {
		if have == p {
			return
		}
	}
	if len(f.m.Problems) < maxProblems {
		f.m.Problems = append(f.m.Problems, p)
	}
}

// upTo returns the bytes of [off, off+n) that the file has, at most maxChunk.
func (f *file) upTo(off, n int64) []byte {
	if f.err == nil {
		f.err = f.ctx.Err()
	}
	if f.err != nil || off < 0 || off >= f.size || n <= 0 {
		return nil
	}
	b := make([]byte, min(n, f.size-off, maxChunk))
	got, err := f.r.ReadAt(b, off)
	if err != nil && !errors.Is(err, io.EOF) {
		f.err = err
		return nil
	}
	return b[:got]
}

// exactly returns the n bytes at off, or nil and a Problem at where.
func (f *file) exactly(where string, off, n int64) []byte {
	if n > maxChunk {
		f.problem(where, TooLarge)
		return nil
	}
	b := f.upTo(off, n)
	if int64(len(b)) != n || n <= 0 {
		if f.err == nil {
			f.problem(where, Truncated)
		}
		return nil
	}
	return b
}

func be16(b []byte) int64 { return int64(binary.BigEndian.Uint16(b)) }
func be32(b []byte) int64 { return int64(binary.BigEndian.Uint32(b)) }
