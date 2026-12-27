package gui

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/evidence"
	"github.com/rbenzing/minutiae/internal/present"
)

const (
	bytesPerRow  = 16
	bytesPerPage = 256 * bytesPerRow
)

// bytesAt is the address of the page with the byte at off of an artifact.
func bytesAt(id string, off int64) string {
	return "/bytes?" + url.Values{"id": {id}, "at": {strconv.FormatInt(off, 10)}}.Encode()
}

// bytes shows stored bytes of any artifact. It does not hash the file first, which can be a whole device, and says so.
func (s *Server) bytes(r *http.Request) (view, error) {
	v := r.URL.Query()
	at := int64(0)
	if x := strings.TrimSpace(v.Get("at")); x != "" {
		n, err := strconv.ParseInt(x, 0, 64)
		if err != nil || n < 0 {
			return view{}, failure{http.StatusBadRequest, fmt.Sprintf("%q is no offset: write a number, such as 4096 or 0x1000.", x)}
		}
		at = n
	}
	f, a, err := s.c.OpenArtifact(v.Get("id"))
	if errors.Is(err, evidence.ErrUnknownArtifact) {
		return view{}, failure{http.StatusNotFound, "The case holds no artifact with this id."}
	}
	if err != nil {
		return view{}, err
	}
	defer func() { _ = f.Close() }()
	if at > 0 && at >= a.Size {
		return view{}, failure{http.StatusNotFound, "The file ends before this offset: it has " + number(a.Size, "byte") + "."}
	}
	d := struct {
		ID, Path, At, Size, Rows, Prev, Next string
		Compared                             bool
	}{ID: a.ID, Path: a.Path, At: v.Get("at"), Size: present.Count(a.Size), Compared: s.wasVerified(f, a)}
	from := at - at%bytesPerPage
	b := make([]byte, min(bytesPerPage, a.Size-from))
	if _, err := io.ReadFull(io.NewSectionReader(f, from, int64(len(b))), b); err != nil {
		return view{}, fmt.Errorf("artifact %s: the bytes at %d: %w", a.ID, from, err)
	}
	d.Rows = dump(b, from)
	if from > 0 {
		d.Prev = bytesAt(a.ID, from-bytesPerPage)
	}
	if end := from + bytesPerPage; end < a.Size {
		d.Next = bytesAt(a.ID, end)
	}
	return view{Title: "Bytes", Name: "bytes", Data: d}, nil
}

// dump is b, which begins at offset at of its file, as rows of the offset, the bytes and the ASCII characters among them.
func dump(b []byte, at int64) string {
	var out strings.Builder
	for i := 0; i < len(b); i += bytesPerRow {
		row := b[i:min(i+bytesPerRow, len(b))]
		text := make([]byte, len(row))
		for j, x := range row {
			text[j] = '.'
			if x >= 0x20 && x < 0x7f {
				text[j] = x
			}
		}
		fmt.Fprintf(&out, "%010x  %-*s  %s\n", at+int64(i), 3*bytesPerRow, fmt.Sprintf("% x ", row), text)
	}
	return out.String()
}
