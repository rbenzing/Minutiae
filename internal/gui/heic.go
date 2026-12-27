package gui

import (
	"crypto/sha256"
	_ "embed" // the script
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/photometa"
)

// drawScript is the one script of the window. It is in a page only when that shows a picture, a video or a sound, and the
// policy names it by its hash: no other script runs.
//
//go:embed templates/draw.js
var drawScript string

func scriptHash() string {
	h := sha256.Sum256([]byte(drawScript))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}

// script is drawScript for the page templates. It holds nothing of a case.
func script() template.JS { return template.JS(drawScript) } //nolint:gosec // a constant of this program

// heicParts is what the script is told of a picture. Everything in it is a number or from a fixed set of characters.
type heicParts struct {
	Width      int64       `json:"width"`
	Height     int64       `json:"height"`
	Columns    int64       `json:"columns"`
	TileWidth  int64       `json:"tileWidth"`
	TileHeight int64       `json:"tileHeight"`
	Codec      string      `json:"codec"`
	Config     []byte      `json:"config"`
	Turns      []string    `json:"turns"`
	Sizes      []int64     `json:"sizes"`  // of the tiles, in the order of their data
	Colour     *heicColour `json:"colour"` // null when the browser finds it in the data
	Known      bool        `json:"colourKnown"`
}

type heicColour struct {
	Primaries string `json:"primaries"`
	Transfer  string `json:"transfer"`
	Matrix    string `json:"matrix"`
	Full      bool   `json:"fullRange"`
}

// heicReason is the reason why the picture of a HEIC file cannot be read, "" when err is no fault of the file.
func heicReason(err error) string {
	var p *photometa.PictureError
	if errors.As(err, &p) {
		return fmt.Sprintf("This HEIC picture cannot be read (%s: %s).", p.Where, p.Reason)
	}
	return ""
}

// heic serves how the picture of a HEIC file is stored, or with data=yes the data of its tiles one after the other.
func (s *Server) heic(w http.ResponseWriter, r *http.Request) error {
	if err := understood(r, []string{"id", "data"}); err != nil {
		return err
	}
	data := r.URL.Query().Get("data")
	if data != "" && data != "yes" {
		return failure{http.StatusBadRequest, "The address does not say what to serve."}
	}
	f, a, unchanged, err := s.stored(r)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	p, err := photometa.ReadPicture(r.Context(), f, a.Size)
	if errors.Is(err, photometa.ErrNotMedia) {
		return failure{http.StatusUnsupportedMediaType, "This is no HEIC picture."}
	}
	if why := heicReason(err); why != "" {
		return failure{http.StatusUnsupportedMediaType, why}
	}
	if err != nil {
		return err
	}
	if data == "" {
		out := heicParts{p.Width, p.Height, p.Columns, p.TileWidth, p.TileHeight, p.Codec, p.Config, append([]string{}, p.Turns...), nil, (*heicColour)(p.Colour), p.ColourKnown}
		for _, x := range p.Tiles {
			out.Sizes = append(out.Sizes, x.Size)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out) // a window that is gone needs no answer
		return nil
	}
	total := int64(0)
	parts := make([]io.Reader, len(p.Tiles))
	for i, x := range p.Tiles {
		parts[i] = io.NewSectionReader(f, x.Off, x.Size)
		total += x.Size
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(total, 10)) // a cut answer is an error in the browser
	_, _ = io.Copy(w, io.MultiReader(parts...))
	s.sent(r, unchanged)
	return nil
}
