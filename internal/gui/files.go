package gui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
)

// mediaNames are the endings of the names of pictures, videos and sound. A file with one of them is listed as such even
// when its bytes are of no format the window knows: the reason is on the page.
var mediaNames = strings.Fields(`.jpg .jpeg .jpe .jfif .png .gif .webp .bmp .heic .heif .hif .avif .jxl .jp2 .tif .tiff .dng .cr2 .cr3 .nef .arw
	.raf .orf .rw2 .mp4 .m4v .mov .qt .3gp .3g2 .mkv .webm .avi .mpg .mpeg .wmv .flv .mp3 .m4a .aac .wav .ogg .oga .opus .flac .amr .awb .caf .wma .qcp`)

// isMedia says whether a is a picture, a video or a sound by its first bytes or its name. A file that cannot be opened
// could be one, and counts as one: its page says what is wrong.
func (s *Server) isMedia(ix *evidence.ManifestIndex, a evidence.ManifestRecord) bool {
	for _, name := range []string{a.Path, a.Source.RemotePath} {
		if slices.Contains(mediaNames, strings.ToLower(path.Ext(name))) {
			return true
		}
	}
	f, _, err := s.c.OpenArtifactIn(ix, a.ID)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	head, err := headOf(f)
	return err != nil || mediaType(head) != "" || isHEIC(head) || len(head) > 0 && whyNot(head) != notShown
}

// headOf is what the type of a file is read from.
func headOf(f io.ReaderAt) ([]byte, error) {
	b := make([]byte, headSize)
	n, err := f.ReadAt(b, 0)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return b[:n], err
}

// readMedia finds the pictures, videos and sounds among all artifacts, in the order of the manifest.
func (s *Server) readMedia(ctx context.Context) ([]evidence.ManifestRecord, error) {
	man, err := s.c.Manifest()
	if err != nil {
		return nil, err
	}
	ix := evidence.NewManifestIndex(man)
	var out []evidence.ManifestRecord
	for _, a := range man {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.isMedia(ix, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// files is the page of every picture, video and sound that the case holds, named by a record or not.
func (s *Server) files(r *http.Request) (view, error) {
	all, err := s.mediaFiles.get(r.Context(), s.readMedia)
	if err != nil {
		return view{}, err
	}
	p, err := pageOf(r, len(all), tilesPerPage)
	if err != nil {
		return view{}, err
	}
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	byID := index(man)
	d := struct {
		part
		Count string
		Files []shown
	}{part: p, Count: number(int64(len(all)), "file")}
	for _, a := range all[p.From:p.To] {
		x := s.look(r, named{a.ID, a.Path}, byID)
		x.Small = true
		d.Files = append(d.Files, x)
	}
	return view{Title: "All picture, video and sound files", Name: "files", Data: d}, nil
}

// once is a value that is read when it is first asked for: nothing changes it while the case is held. A reading that
// fails or is given up leaves nothing behind.
type once[T any] struct {
	reading chan struct{} // holds one: the request that reads
	have    bool
	value   T
}

func newOnce[T any]() once[T] { return once[T]{reading: make(chan struct{}, 1)} }

func (o *once[T]) get(ctx context.Context, read func(context.Context) (T, error)) (T, error) {
	var none T
	select {
	case o.reading <- struct{}{}:
		defer func() { <-o.reading }()
	case <-ctx.Done():
		return none, ctx.Err()
	}
	if !o.have {
		v, err := read(ctx)
		if err != nil {
			return none, err
		}
		o.value, o.have = v, true
	}
	return o.value, nil
}
