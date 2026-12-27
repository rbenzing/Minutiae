package gui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/photometa"
	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/media"
)

const tilesPerPage = 60

// tile is one record of the page of photos and videos.
type tile struct {
	line
	Files []shown
}

// media is the page of the photos and videos: the records of that type, each with the file it names.
func (s *Server) media(r *http.Request) (view, error) {
	const title = "Photos and videos"
	q, err := s.ask(r)
	l := list{Form: q.form, Later: q.page.Cursor != ""}
	if _, typed := q.form.values["type"]; typed {
		err = errors.Join(err, badField{"Type", "this page shows photos and videos only"})
	}
	if err != nil {
		return rejected("media", title, l, err)
	}
	q.filter.Types, q.page.Limit = []string{media.Type}, tilesPerPage
	res, err := s.r.List(r.Context(), q.filter, q.page)
	if err != nil {
		return rejected("media", title, l, err)
	}
	n, capped, err := s.r.Count(r.Context(), q.filter, countTo)
	if err != nil {
		return view{}, err
	}
	l.Count, l.Next = counted(n, capped, "record"), q.form.next(res.NextCursor)
	l.Notes = periodNotes(q)
	man, err := s.c.Manifest()
	if err != nil {
		return view{}, err
	}
	byID := index(man)
	err = s.r.EachOf(r.Context(), res.Rows, func(f records.Full) error {
		t := tile{line: line{ID: f.ID, Time: when(f.TS), State: f.State(), Summary: f.Summary}}
		of := filesOf(f.Payload)
		if len(of) == 0 {
			t.Files = []shown{{Reason: "The record does not name its file: it is not in the case, or was not found."}}
		}
		for _, x := range of {
			v := s.look(r, x, byID)
			v.Small = true
			t.Files = append(t.Files, v)
		}
		l.Tiles = append(l.Tiles, t)
		return nil
	})
	if err != nil {
		return view{}, err
	}
	return view{Title: title, Name: "media", Data: l}, nil
}

// Script says whether the page holds a file that the script draws or watches.
func (l list) Script() bool {
	return slices.ContainsFunc(l.Tiles, func(t tile) bool { return anyShown(t.Files) })
}

// maxReasoned is the size up to which a file is compared with its hash before its bytes are called damaged or of no known
// format: the page waits for that.
const maxReasoned = 64 << 20

// notShown is the reason for a file that is no picture, video or sound the window knows.
const notShown = "The window does not show files of this format."

// shown is a file of the case as a page shows it: as a picture, a player, or the reason why it is not shown.
type shown struct {
	ID, Name, Kind string // Kind is image, video, audio, heic, or "" when Reason says why there is nothing to see
	State, Reason  string
	Preview        string // the size of the JPEG picture inside the file, which is shown in its place
	Small          bool   // on a page of many: loaded when it comes into view, and a video or a sound when it is played
}

// Address is where the picture, the video or the sound is served.
func (x shown) Address() string {
	out := "/file?id=" + url.QueryEscape(x.ID)
	if x.Preview != "" {
		out += "&part=preview"
	}
	return out
}

// named is a file that a record names. ID is empty when the case does not hold it.
type named struct{ ID, Name string }

// filesOf are the files that the payload of a record names: the file it describes and its attachments. Another form of
// these fields names no file; the page shows the payload anyway.
func filesOf(payload []byte) []named {
	var p struct{ File, Attachments json.RawMessage }
	if json.Unmarshal(payload, &p) != nil {
		return nil
	}
	type ref struct {
		ID   string `json:"artifact_id"`
		Name string `json:"name"`
	}
	var file ref
	var attached []ref
	var out []named
	if json.Unmarshal(p.File, &file) == nil && file.ID != "" {
		out = append(out, named(file))
	}
	if json.Unmarshal(p.Attachments, &attached) == nil {
		for _, a := range attached {
			out = append(out, named(a))
		}
	}
	return out
}

// look is how the file x is shown. A file that is not what the manifest says is an integrity failure of the window, and
// the page that names it is shown with it.
func (s *Server) look(r *http.Request, x named, byID map[string]evidence.ManifestRecord) shown {
	out := shown{ID: x.ID, Name: x.Name}
	if x.ID == "" {
		out.Reason = "The case does not hold this file, or the record does not say which one it is."
		return out
	}
	f, a, err := s.c.OpenArtifact(x.ID)
	if errors.Is(err, evidence.ErrUnknownArtifact) {
		out.Reason = "The record names an artifact that the case does not hold."
		return out
	}
	var head []byte
	if err == nil {
		defer func() { _ = f.Close() }()
		head, err = headOf(f)
	}
	if err != nil {
		return s.unread(r, out, err)
	}
	out.State = artifactState(a, byID)
	if typ := mediaType(head); typ != "" {
		out.Kind, _, _ = strings.Cut(typ, "/")
	} else if isHEIC(head) {
		out.Kind = "heic"
		if _, err := photometa.ReadPicture(r.Context(), f, a.Size); err != nil {
			if out.Kind, out.Reason = "", heicReason(err); out.Reason == "" {
				return s.unread(r, out, err)
			}
		}
	} else if out.Reason = whyNot(head); out.Reason == noTIFF {
		p, err := photometa.ReadPreview(r.Context(), f, a.Size)
		switch {
		case err == nil:
			out.Kind, out.Reason, out.Preview = "image", "", fmt.Sprintf("%d x %d", p.Width, p.Height)
		case !errors.Is(err, photometa.ErrNoPreview) && !errors.Is(err, photometa.ErrNotMedia):
			return s.unread(r, out, err)
		}
	}
	if out.Reason == "" {
		return out // the bytes are checked when they are served
	}
	// a changed byte can look like damage or another format: the reason holds only for the bytes that were recorded
	if a.Size > maxReasoned {
		out.Reason += " It was not compared with its hash here."
	} else if err := s.verify(r.Context(), f, a); err != nil {
		return s.unread(r, out, err)
	}
	return out
}

// unread is out with the reason err, which stands also for the window when it is an integrity failure.
func (s *Server) unread(r *http.Request, out shown, err error) shown {
	v := s.failed(r, err)
	out.Kind, out.Reason = "", fmt.Sprintf("%s: %v", v.Title, v.Data)
	return out
}

const noTIFF = "This is a TIFF or raw camera picture without a JPEG picture inside that can be shown by itself: browsers do not show this format."

// whyNot is the reason why a file that begins with head is not shown.
func whyNot(head []byte) string {
	switch {
	case len(head) == 0:
		return "The file is empty."
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")), bytes.HasPrefix(head, []byte("II+\x00")), bytes.HasPrefix(head, []byte("MM\x00+")):
		return noTIFF
	case bytes.HasPrefix(head, []byte("#!AMR")), bytes.HasPrefix(head, []byte("caff\x00\x01")):
		return "This is a sound of a phone (AMR or CAF): browsers do not play this format."
	}
	return notShown
}

func anyShown(files []shown) bool {
	return slices.ContainsFunc(files, func(x shown) bool { return x.Kind != "" })
}

func isHEIC(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	switch string(head[8:12]) {
	case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1":
		return true
	}
	return false
}
