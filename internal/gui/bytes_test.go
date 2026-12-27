package gui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/records/recordstest"
)

// The bytes of any artifact can be read, each at its offset and on exactly one page, and the page says whether the file
// was compared with its hash.
func TestBytesPages(t *testing.T) {
	c := recordstest.NewCase(t)
	data := make([]byte, 2*bytesPerPage+17)
	for i := range data {
		data[i] = byte(i * 7)
	}
	copy(data, "<script>alert(1)</script>\x00\xff")
	id := recordstest.AddArtifact(t, c, "a.bin", data).ID
	empty := recordstest.AddArtifact(t, c, "b.bin", nil).ID
	photo := recordstest.AddArtifact(t, c, "a.jpg", object(t, "jpeg-baseline.jpg")).ID
	r := note(id, "x", time.Unix(1e9, 0))
	r.Range = &records.Range{Offset: 4100, Length: 5}
	recordstest.Ingest(t, c, parser, []string{id}, []records.Record{r})
	row := regexp.MustCompile(`(?m)^0x([0-9a-f]{10})  ((?:[0-9a-f]{2} ){1,16}) *  (.+)$`)
	next := regexp.MustCompile(`<a rel="next" href="([^"]+)"`)
	err := opened(t, c, func(address string) {
		b := open(t, address)
		var got strings.Builder
		pages := 0
		for path := "/bytes?id=" + id; path != ""; pages++ {
			page := b.must(path)
			if strings.Contains(page, "<script") {
				t.Error("bytes became markup")
			}
			for _, m := range row.FindAllStringSubmatch(page, -1) {
				got.WriteString(m[2])
			}
			path = ""
			if m := next.FindStringSubmatch(page); m != nil {
				path = strings.ReplaceAll(m[1], "&amp;", "&")
			}
		}
		var want strings.Builder
		for _, x := range data {
			want.WriteString(hexOf(x))
		}
		if pages != 3 || got.String() != want.String() {
			t.Errorf("%d pages, %d of %d bytes", pages, got.Len()/3, len(data))
		}
		contains(t, "the first page", b.must("/bytes?id="+id), "&lt;script&gt;aler", "was not compared")
		contains(t, "an offset", b.must("/bytes?id="+id+"&at=0x1003"), "\n0x0000001000  ")
		contains(t, "an offset as the page prints it", b.must("/bytes?id="+id+"&at=0x0000001000"), "\n0x0000001000  ")
		contains(t, "an empty file", b.must("/bytes?id="+empty), "The file is empty")
		contains(t, "the artifact", b.must("/artifact?id="+id), "/bytes?id="+id)
		contains(t, "the record", b.must("/record?id=1"), "/bytes?at=4100&amp;id="+id)
		b.must("/file?id=" + photo)
		contains(t, "a file that was shown", b.must("/bytes?id="+photo), "had the SHA-256 of the manifest")
		for path, code := range map[string]int{
			"/bytes": 404, "/bytes?id=x": 404, "/bytes?id=" + id + "&at=-1": 400, "/bytes?id=" + id + "&at=x": 400,
			"/bytes?id=" + id + "&at=99999": 404, "/bytes?id=" + id + "&at=0000001000": 400, "/bytes?id=" + id + "&at=0b11": 400, "/bytes?id=" + id + "&at=1_0": 400, "/bytes?id=" + id + "&at=99999999999999999999": 400,
		} {
			if have, _ := b.get(path); have != code {
				t.Errorf("%s: %d, want %d", path, have, code)
			}
		}
	})
	if err != nil {
		t.Error(err)
	}
}

func hexOf(b byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[b>>4], digits[b&15], ' '})
}
