// Package mediafiles is the parser "media.files" 1.0.0: the date, camera and position that photo and video files state about
// themselves, on Android and iOS. It reads files in batches (parse.InputSpec.Batch) and writes one media record, with the source
// "file", for each file that states at least one of them. The decoding is that of internal/decode/photometa.
//
// A record says what the file says. Any program can write or change these values, and most services remove them when a photo is
// sent, so a file without them is counted and proves nothing.
package mediafiles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/photometa"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
)

// Identity of the parser.
const (
	Name    = "media.files"
	Version = "1.0.0"
)

// headBytes are enough to know every format.
const headBytes = 12

// Source is the source of its records.
const Source = "file"

// Parser is the media.files parser. It holds no state.
type Parser struct{}

var _ parse.Parser = Parser{}

// roots are the folders photos and videos are looked for in: the shared storage of Android under its names, in an image of the
// data partition and at the top of a memory card, and on iOS the camera roll, its copies from the cloud and of edits, and the
// attachments of messages.
func roots() []string {
	var out []string
	for _, dir := range []string{"data/media", "storage", "sdcard", "mnt", "media", "DCIM", "Pictures", "Movies", "Download"} {
		out = append(out, "android:/"+dir+"/**/")
	}
	for _, media := range []string{"ios:CameraRollDomain/Media/", "ios:MediaDomain/", "ios:HomeDomain/Media/"} {
		for _, dir := range []string{"DCIM/**/", "PhotoData/CPLAssets/**/", "PhotoData/Mutations/**/"} {
			out = append(out, media+dir)
		}
	}
	return append(out, "ios:MediaDomain/Library/SMS/Attachments/**/", "ios:HomeDomain/Library/SMS/Attachments/**/")
}

// endings of the file names; the format itself comes from the bytes.
func endings() []string {
	return []string{"jpg", "jpeg", "heic", "heif", "avif", "png", "dng", "tif", "tiff", "mp4", "mov", "m4v", "3gp"}
}

// Meta describes the parser.
func (Parser) Meta() parse.Meta {
	var globs []string
	for _, root := range roots() {
		for _, end := range endings() {
			globs = append(globs, root+"*."+end, root+"*."+strings.ToUpper(end))
		}
	}
	return parse.Meta{
		Name: Name, Version: Version, Title: "Date, camera and position in photo and video files",
		Platforms: []string{parse.PlatformAndroid, parse.PlatformIOS},
		Emits:     []parse.Emit{{Type: media.Type, PayloadVersion: media.PayloadVersion}},
		Inputs:    []parse.InputSpec{{Role: "file", Required: true, Globs: globs, Batch: parse.MaxBatch}},
	}
}

var errNilInput = errors.New("mediafiles: nil input or emitter")

// files are the files of the job in the order of their artifact ids.
func files(in *parse.Input) []parse.Artifact {
	return slices.SortedFunc(maps.Values(in.Artifacts), func(a, b parse.Artifact) int { return strings.Compare(a.ID, b.ID) })
}

// Probe: one file of a known format is enough.
func (Parser) Probe(ctx context.Context, in *parse.Input) (parse.Applicability, error) {
	if in == nil {
		return parse.Applicability{}, errNilInput
	}
	for _, a := range files(in) {
		if err := ctx.Err(); err != nil {
			return parse.Applicability{}, err
		}
		head := make([]byte, headBytes)
		n, err := a.R.ReadAt(head, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return parse.Applicability{}, err
		}
		if photometa.Known(head[:n]) {
			return parse.Applicability{Status: parse.Applicable}, nil
		}
	}
	return parse.Applicability{Status: parse.NotApplicable, Reason: "no photo or video format is recognised"}, nil
}

// Parse reads each file on its own: damage in one is a warning that names it, and never touches another.
func (Parser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	if in == nil || out == nil {
		return errNilInput
	}
	counts := map[string]int64{}
	defer func() {
		for k, n := range counts {
			out.Note(k, strconv.FormatInt(n, 10))
		}
	}()
	list := files(in)
	for i, a := range list {
		m, err := photometa.Read(ctx, a.R, a.Size)
		switch {
		case errors.Is(err, photometa.ErrNotMedia) && a.Incomplete && a.Size < headBytes:
			counts["damaged"]++
			if err := out.Warn(ctx, "file:artifact="+a.ID, fmt.Sprintf("media-file-damaged: only %d bytes were copied", a.Size)); err != nil {
				return err
			}
			continue
		case errors.Is(err, photometa.ErrNotMedia):
			counts["not_media"]++
			continue
		case err != nil:
			return err
		}
		if len(m.Problems) > 0 {
			counts["damaged"]++
			if err := out.Warn(ctx, "file:artifact="+a.ID, "media-file-damaged: "+problems(m)); err != nil {
				return err
			}
		}
		if m.Video != nil && !m.Video.HasVideo && len(m.Problems) == 0 {
			counts["no_picture_track"]++
			continue
		}
		rec, ok := record(a, m)
		if !ok {
			if len(m.Problems) == 0 { // of a damaged file it is not known
				counts["no_metadata"]++
			}
			continue
		}
		counts["with_metadata"]++
		if err := out.Emit(ctx, rec); err != nil {
			return err
		}
		out.Progress(int64(i+1), int64(len(list)))
	}
	return nil
}

func problems(m photometa.Meta) string {
	parts := make([]string, len(m.Problems))
	for i, p := range m.Problems {
		parts[i] = p.Where + " " + p.Reason
	}
	return strings.Join(parts, ", ")
}
