package gui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/photometa"
	"github.com/rbenzing/minutiae/internal/evidence"
)

const headSize = 64 // what the type of a file is read from

// mediaType is the type a browser is told for a file that begins with head, or "" for one that is not served: it could
// run, or no browser shows it. The name of a file has no say.
func mediaType(head []byte) string {
	at := func(off int, s string) bool { return len(head) >= off && bytes.HasPrefix(head[off:], []byte(s)) }
	switch {
	case at(0, "\xff\xd8\xff"):
		return "image/jpeg"
	case at(0, "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case at(0, "GIF87a"), at(0, "GIF89a"):
		return "image/gif"
	case at(0, "RIFF") && at(8, "WEBP"):
		return "image/webp"
	case at(0, "RIFF") && at(8, "WAVE"):
		return "audio/wav"
	case at(0, "BM") && at(6, "\x00\x00\x00\x00") && at(15, "\x00\x00\x00"): // two reserved fields, a small header size
		return "image/bmp"
	case at(0, "OggS\x00"):
		return "audio/ogg"
	case at(0, "ID3"), at(0, "\xff") && isMP3Frame(head):
		return "audio/mpeg"
	case at(0, "\xff\xf1"), at(0, "\xff\xf9"):
		return "audio/aac"
	case at(0, "fLaC"):
		return "audio/flac"
	case at(0, "\x1a\x45\xdf\xa3"):
		return "video/webm"
	case at(4, "ftyp") && len(head) >= 12:
		return brandType(string(head[8:12]))
	case at(4, "moov"), at(4, "wide"), at(4, "mdat"): // QuickTime before it had brands
		return "video/mp4"
	}
	return ""
}

// isMP3Frame says whether head begins with the header of a sound frame, layer III, with a bit rate and a sample rate.
func isMP3Frame(head []byte) bool {
	return len(head) >= 4 && head[0] == 0xFF && head[1]&0xE6 == 0xE2 && head[1]&0x18 != 0x08 &&
		head[2]>>4 != 0 && head[2]>>4 != 15 && head[2]>>2&3 != 3
}

// brandType is the type for the major brand of an ISO media file. QuickTime is served as MP4, which it is close enough to:
// browsers refuse its own type and play the file.
func brandType(brand string) string {
	switch {
	case brand == "avif", brand == "avis":
		return "image/avif"
	case strings.HasPrefix(brand, "3g"):
		return "video/3gpp"
	case strings.HasPrefix(brand, "M4A"), strings.HasPrefix(brand, "M4B"):
		return "audio/mp4"
	case slices.Contains([]string{"qt  ", "avc1", "dash", "MSNV", "M4V ", "M4VH", "M4VP", "mmp4", "f4v "}, brand),
		strings.HasPrefix(brand, "iso"), strings.HasPrefix(brand, "mp4"):
		return "video/mp4"
	}
	return ""
}

// checked is what is known of the bytes of one artifact: that they had the hash of the manifest while the file had this
// size and time.
type checked struct {
	mu   sync.Mutex // held while the file is read: requests for one file wait for one check
	ok   bool
	size int64
	time time.Time
}

func (s *Server) checkOf(a evidence.ManifestRecord) *checked {
	v, _ := s.checks.LoadOrStore(a.ID, &checked{})
	return v.(*checked) //nolint:errcheck,forcetypeassert // the map holds nothing else
}

// holds says whether f was checked and is as it was then. The caller holds mu.
func (c *checked) holds(f fs.File) bool {
	st, err := f.Stat()
	return err == nil && c.ok && c.size == st.Size() && c.time.Equal(st.ModTime())
}

// verify reads the whole of f, unless that was done and the file is as it was, and returns an integrity failure when its
// bytes are not those of the manifest.
func (s *Server) verify(ctx context.Context, f fs.File, a evidence.ManifestRecord) error {
	c := s.checkOf(a)
	c.mu.Lock()
	defer c.mu.Unlock()
	before, err := f.Stat()
	if err != nil {
		return err
	}
	if c.holds(f) {
		return nil
	}
	c.ok = false
	h := sha256.New()
	if _, err := io.Copy(h, reader{ctx, f}); err != nil {
		return fmt.Errorf("artifact %s: %w", a.ID, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != a.SHA256 {
		return fmt.Errorf("%w: artifact %s (%s): its bytes have the SHA-256 %s, the manifest says %s", evidence.ErrIntegrity, a.ID, a.Path, got, a.SHA256)
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("%w: artifact %s (%s) changed while it was read", evidence.ErrIntegrity, a.ID, a.Path)
	}
	c.ok, c.size, c.time = true, before.Size(), before.ModTime()
	return nil
}

// wasVerified says whether verify read f in this session, and the file is as it was then.
func (s *Server) wasVerified(f fs.File, a evidence.ManifestRecord) bool {
	c := s.checkOf(a)
	if !c.mu.TryLock() {
		return false // it is being read
	}
	defer c.mu.Unlock()
	return c.holds(f)
}

// reader ends when the request does: a file can take long to read.
type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// raw answers with what serve writes, or with its error as text.
func (s *Server) raw(serve func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := serve(w, r); err != nil {
			v := s.failed(r, err)
			if errors.Is(err, evidence.ErrIntegrity) {
				w.Header().Set("Minutiae-Integrity", "failure") // for the script, which is told no text of the case
			}
			http.Error(w, fmt.Sprintf("%s: %v", v.Title, v.Data), v.Code)
		}
	}
}

// stored opens the artifact that r names, after its hash was checked. Its function returns an integrity failure when the
// file changed since: when its size or time did, its bytes are compared again.
func (s *Server) stored(r *http.Request) (*os.File, evidence.ManifestRecord, func() error, error) {
	f, a, err := s.c.OpenArtifact(r.URL.Query().Get("id"))
	if errors.Is(err, evidence.ErrUnknownArtifact) {
		return nil, a, nil, failure{http.StatusNotFound, "The case holds no artifact with this id."}
	}
	if err != nil {
		return nil, a, nil, err
	}
	if err := s.verify(r.Context(), f, a); err != nil {
		_ = f.Close()
		return nil, a, nil, err
	}
	return f, a, func() error {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := s.verify(r.Context(), f, a); err != nil {
			return fmt.Errorf("%w: artifact %s (%s) changed while it was sent to the window: %w", evidence.ErrIntegrity, a.ID, a.Path, err)
		}
		return nil
	}, nil
}

// sent reports what unchanged says after an answer was sent. The window cannot take it back, but its result tells.
func (s *Server) sent(r *http.Request, unchanged func() error) {
	if err := unchanged(); err != nil {
		s.failed(r, err)
	}
}

// file serves the stored bytes of a picture, a video or a sound, whole or in parts, or with part=preview the JPEG picture
// inside a TIFF or raw camera file.
func (s *Server) file(w http.ResponseWriter, r *http.Request) error {
	if err := understood(r, []string{"id", "part"}); err != nil {
		return err
	}
	part := r.URL.Query().Get("part")
	if part != "" && part != "preview" {
		return failure{http.StatusBadRequest, "The address does not say what to serve."}
	}
	f, a, unchanged, err := s.stored(r)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var typ string
	var data io.ReadSeeker = f
	if part != "" {
		p, err := photometa.ReadPreview(r.Context(), f, a.Size)
		if errors.Is(err, photometa.ErrNoPreview) || errors.Is(err, photometa.ErrNotMedia) {
			return failure{http.StatusUnsupportedMediaType, "The file holds no JPEG picture for a preview."}
		}
		if err != nil {
			return err
		}
		typ, data = "image/jpeg", io.NewSectionReader(f, p.Off, p.Size)
	} else {
		head, err := headOf(f)
		if err != nil {
			return err
		}
		if typ = mediaType(head); typ == "" {
			return failure{http.StatusUnsupportedMediaType, notShown}
		}
	}
	w.Header().Set("Content-Type", typ)
	http.ServeContent(w, r, "", time.Time{}, data)
	s.sent(r, unchanged)
	return nil
}
