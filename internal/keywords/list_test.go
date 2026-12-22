package keywords_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/keywords"
)

func parse(t *testing.T, in string, substring bool) (keywords.List, error) {
	t.Helper()
	return keywords.ParseList("list.txt", strings.NewReader(in), substring)
}

func TestParseListLinesAsAnEditorShowsThem(t *testing.T) {
	in := "\ufeffalpha\r\n\r\n  beta gamma \n#tag\n"
	l, err := parse(t, in, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []keywords.Entry{{Line: 1, Text: "alpha"}, {Line: 3, Text: "beta gamma"}, {Line: 4, Text: "#tag"}}
	if !reflect.DeepEqual(l.Terms, want) {
		t.Fatalf("terms %+v, want %+v", l.Terms, want)
	}
	sum := sha256.Sum256([]byte(in))
	if l.Name != "list.txt" || l.Lines != 4 || l.Size != int64(len(in)) || l.SHA256 != hex.EncodeToString(sum[:]) || l.Substring {
		t.Fatalf("list identity %+v", l)
	}
	if got := l.Records(); len(got) != 3 || got[1].Text != "beta gamma" || got[1].Substring {
		t.Fatalf("records terms %+v", got)
	}
}

func TestParseListRefusesNamingEveryBadLine(t *testing.T) {
	in := "ok\na\x00b\n\xff\n" + strings.Repeat("x", 300) + "\n"
	_, err := parse(t, in, false)
	if !errors.Is(err, keywords.ErrBadList) {
		t.Fatalf("err %v, want ErrBadList", err)
	}
	for _, w := range []string{"line 2:", "line 3:", "line 4:", "records search --scan"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%q does not name %q", err, w)
		}
	}
	if strings.Contains(err.Error(), "line 1:") {
		t.Errorf("a good line is named: %v", err)
	}
	_, err = parse(t, "fine\nab\n", true)
	if !errors.Is(err, keywords.ErrBadList) || !strings.Contains(err.Error(), "line 2:") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("a short substring term: %v", err)
	}
}

func TestParseListCapsTheNamedLines(t *testing.T) {
	_, err := parse(t, strings.Repeat("a\x00\n", 25), false)
	if !errors.Is(err, keywords.ErrBadList) || !strings.Contains(err.Error(), "line 20:") || strings.Contains(err.Error(), "line 21:") ||
		!strings.Contains(err.Error(), "and 5 more") {
		t.Fatalf("err %v", err)
	}
}

// failAfter yields n bytes of 'a' lines and then fails: a reader past the bound must never be read.
type failAfter struct{ n int }

func (f *failAfter) Read(p []byte) (int, error) {
	if f.n <= 0 {
		return 0, errors.New("read past the bound")
	}
	k := min(len(p), f.n)
	for i := range k {
		p[i] = 'a'
		if i%10 == 9 {
			p[i] = '\n'
		}
	}
	f.n -= k
	return k, nil
}

func TestParseListBounds(t *testing.T) {
	for _, in := range []string{"", " \n\t\n\r\n"} {
		if _, err := parse(t, in, false); !errors.Is(err, keywords.ErrBadList) || !strings.Contains(err.Error(), "no term") {
			t.Errorf("%q: %v", in, err)
		}
	}
	var b strings.Builder
	for i := range 1001 {
		b.WriteString("t")
		b.WriteString(strings.Repeat("x", i%7))
		b.WriteString("\n")
	}
	if _, err := parse(t, b.String(), false); !errors.Is(err, keywords.ErrBadList) || !strings.Contains(err.Error(), "1000") {
		t.Errorf("1001 terms: %v", err)
	}
	_, err := keywords.ParseList("big", &failAfter{n: keywords.MaxListBytes + 1}, false)
	if !errors.Is(err, keywords.ErrBadList) || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an oversized list: %v", err)
	}
}

func TestParseListReadErrorIsNotABadList(t *testing.T) {
	_, err := keywords.ParseList("x", io.MultiReader(strings.NewReader("a\n"), &failAfter{}), false)
	if err == nil || errors.Is(err, keywords.ErrBadList) {
		t.Fatalf("a read error: %v", err)
	}
}

func TestParseListKeepsDuplicates(t *testing.T) {
	l, err := parse(t, "x\nx\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []keywords.Entry{{Line: 1, Text: "x"}, {Line: 2, Text: "x"}}; !reflect.DeepEqual(l.Terms, want) {
		t.Fatalf("terms %+v", l.Terms)
	}
}
