package hashsets

import (
	"bytes"
	"context"
	"crypto/md5"  //nolint:gosec // the hash the manifest stores
	"crypto/sha1" //nolint:gosec // the hash reference sets hold
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rbenzing/minutiae/internal/evidence"
)

func s256(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func s1(s string) string   { h := sha1.Sum([]byte(s)); return hex.EncodeToString(h[:]) } //nolint:gosec // see the import
func m5(s string) string   { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }  //nolint:gosec // see the import

// art is a complete artifact that holds text.
func art(id, text string) evidence.ManifestRecord {
	return evidence.ManifestRecord{ID: id, Path: "artifacts/" + id, Size: int64(len(text)), SHA256: s256(text), MD5: m5(text), Source: evidence.Source{Kind: "file"}}
}

func src(role Role, text string) Source {
	return Source{Name: "set.txt", Role: role, R: strings.NewReader(text)}
}

func compare(t *testing.T, man []evidence.ManifestRecord, sets ...Source) Result {
	t.Helper()
	res, err := Compare(context.Background(), man, sets)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestCompareFormats(t *testing.T) {
	man := []evidence.ManifestRecord{art("a", "one"), art("b", "two")}
	for name, tc := range map[string]struct {
		text, by, entry string
		line            int64
	}{
		"bare sha256":      {s256("one") + "\n", BySHA256, "", 1},
		"no last newline":  {s256("one"), BySHA256, "", 1},
		"upper case":       {strings.ToUpper(s256("one")) + "\r\n", BySHA256, "", 1},
		"sum output":       {"# a comment\n\n" + s256("one") + "  my file.jpg\n", BySHA256, "my file.jpg", 3},
		"sum binary":       {s256("one") + " *x.jpg\n", BySHA256, "x.jpg", 1},
		"sum escaped name": {"\\" + s256("one") + "  a\\nb\n", BySHA256, "a\\nb", 1},
		"bare md5":         {"\ufeff" + m5("one") + "\n", ByMD5, "", 1},
		"mixed":            {s1("x") + "\n" + m5("zz") + "\n" + s256("one") + "\n", BySHA256, "", 3},
		"nsrl text": {
			`"SHA-1","MD5","CRC32","FileName","FileSize","ProductCode","OpSystemCode","SpecialCode"` + "\n" +
				`"` + strings.ToUpper(s1("one")) + `","` + strings.ToUpper(m5("one")) + `","00000000","a, ""b"".dll",3,1,"0",""` + "\n",
			ByMD5, `a, "b".dll`, 2,
		},
		"view export":      {"sha256,md5,file_name\n" + s256("q") + "," + m5("q") + ",q\n" + s256("one") + "," + m5("one") + ",one.so\n", BySHA256, "one.so", 3},
		"empty sha256":     {"sha256,md5\n," + m5("one") + "\n", ByMD5, "", 2},
		"quotes in a name": {s256("one") + `  x,"a""b""c",d.txt` + "\n", BySHA256, `x,"a""b""c",d.txt`, 1},
		"header in a name": {s256("one") + "  sums,md5\n" + s256("q") + "\n", BySHA256, "sums,md5", 1},
		"name not in UTF8": {s256("one") + "  a\xff\n", BySHA256, "a\ufffd", 1},
	} {
		t.Run(name, func(t *testing.T) {
			res := compare(t, man, src(Known, tc.text))
			if len(res.Matches) != 1 {
				t.Fatalf("matches %+v", res.Matches)
			}
			m := res.Matches[0]
			if m.Artifact.ID != "a" || m.By != tc.by || m.Name != tc.entry || m.Line != tc.line || m.Entries != 1 {
				t.Errorf("match %+v", m)
			}
			if len(res.Unmatched) != 1 || res.Unmatched[0].ID != "b" || res.Known != 1 || res.Notable != 0 {
				t.Errorf("result %+v", res)
			}
			s := res.Sets[0]
			if s.SHA256 != s256(tc.text) || s.Size != int64(len(tc.text)) || s.Entries != s.WithSHA256+s.MD5Only+s.SHA1Only {
				t.Errorf("set %+v", s)
			}
		})
	}
}

func TestCompareRefusesABadSetWhole(t *testing.T) {
	good := s256("one") + "\n"
	many := good + strings.Repeat("nonsense\n", 30)
	for name, tc := range map[string]struct{ text, want string }{
		"empty":             {"", "no entry"},
		"only comments":     {"# x\n\n", "no entry"},
		"header only":       {"sha256\n", "no entry"},
		"word":              {good + "hello\n", "line 2: "},
		"wrong length":      {good + s256("one")[:63] + "\n", "line 2: "},
		"not hex":           {"z" + s256("one")[1:] + "\n", "line 1: "},
		"tagged output":     {"SHA256 (x) = " + good, "line 1: "},
		"cell not hex":      {"sha256\nzz\n", "line 2: "},
		"cell wrong hash":   {"sha256\n" + m5("one") + "\n", "line 2: "},
		"row, no digest":    {"sha256,md5\n,\n", "line 2: "},
		"row too short":     {"name,md5\nx\n", "line 2: "},
		"column twice":      {"md5,MD5\n", "twice"},
		"many":              {many, "line 21: "},
		"many counted":      {many, "and 10 more"},
		"sha1 only":         {s1("one") + "\n", "SHA-1"},
		"long line":         {good + strings.Repeat("a", maxLine+1), "line 2: "},
		"CR line ends":      {s256("q") + "  q\r" + s256("one") + "  one\r", "line 1: a carriage return"},
		"one stray CR":      {good + s256("q") + "  q\r" + good, "line 2: a carriage return"},
		"CR in a comment":   {good + "# x\r" + good, "line 2: a carriage return"},
		"quote not closed":  {"md5,name,sha256\n" + m5("one") + ",\"abc," + s256("q") + "\n", "line 2: a quote"},
		"text after quote":  {"name,md5\n\"a\"b," + m5("one") + "\n", "line 2: a quote"},
		"header quote":      {"md5,\"sha256\n" + m5("one") + "\n", "line 1: a quote"},
		"hash cell missing": {"md5,sha256\n" + m5("one") + "\n", "line 2: "},
		"too many cells":    {"md5,name,sha256\n" + m5("one") + ",a,," + s256("q") + "\n", "line 2: "},
		"UTF-16":            {"\xff\xfea\x00", "UTF-16"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := Compare(context.Background(), []evidence.ManifestRecord{art("a", "one")}, []Source{src(Known, tc.text)})
			if !errors.Is(err, ErrBadSet) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "set.txt") {
				t.Fatalf("err %v", err)
			}
			if len(res.Sets) != 0 || len(res.Unmatched) != 0 {
				t.Errorf("a refused set gave a result: %+v", res)
			}
		})
	}
}

// An entry that holds SHA-256 is decided by it: an equal MD5 alone is a collision, not a match.
func TestCompareMD5NeverOverrulesSHA256(t *testing.T) {
	man := []evidence.ManifestRecord{art("a", "one")}
	res := compare(t, man, src(Notable, "sha256,md5\n"+s256("other")+","+m5("one")+"\n"))
	if len(res.Matches) != 0 || res.Sets[0].MD5Conflicts != 1 || len(res.Unmatched) != 1 {
		t.Fatalf("result %+v", res)
	}
	// the strongest hash names the match, and every entry is counted
	res = compare(t, man, src(Notable, m5("one")+"  weak\n"+s256("one")+"  strong\n"+s256("one")+"  again\n"))
	if m := res.Matches[0]; len(res.Matches) != 1 || m.By != BySHA256 || m.Name != "strong" || m.Line != 2 || m.Entries != 3 {
		t.Fatalf("match %+v", res.Matches)
	}
	if s := res.Sets[0]; s.Matched != 1 || s.MatchedByMD5 != 0 {
		t.Fatalf("set %+v", s)
	}
}

func TestCompareCountsWhatItCannotCompare(t *testing.T) {
	res := compare(t, []evidence.ManifestRecord{art("a", "one")}, src(Known, s1("one")+"\n"+m5("one")+"\n"))
	if s := res.Sets[0]; s.SHA1Only != 1 || s.MD5Only != 1 || s.Entries != 2 || s.Matched != 1 || s.MatchedByMD5 != 1 {
		t.Fatalf("set %+v", s)
	}
}

func TestCompareStatesAndUndecided(t *testing.T) {
	cut := art("cut", "cut")
	cut.Incomplete = true
	carved := art("carved", "carved")
	carved.Source = evidence.Source{Kind: evidence.KindCarve, Derived: &evidence.Derivation{Recovery: &evidence.Recovery{Class: evidence.ClassCarved}}}
	gaps := art("gaps", "gaps")
	gaps.Source = evidence.Source{Kind: "extract", Derived: &evidence.Derivation{AcquisitionGaps: &evidence.AcquisitionGapNote{}}}
	enc := art("enc", "enc")
	enc.Source = evidence.Source{Kind: "extract", Derived: &evidence.Derivation{Encrypted: true}}
	backup := art("backup", "backup")
	backup.Source.Kind = "backup"
	parent := art("parent", "parent")
	parent.Source = evidence.Source{Kind: "extract", Derived: &evidence.Derivation{ParentIncomplete: true}}
	copied := art("copied", "copied")
	copied.Source = evidence.Source{Kind: evidence.KindDecrypt, Derived: &evidence.Derivation{Decryption: &evidence.Decryption{}}}
	fromBackup := art("frombackup", "frombackup")
	fromBackup.Source = evidence.Source{Kind: evidence.KindDecrypt, Derived: &evidence.Derivation{Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSBackup, Role: evidence.DecryptedFile}}}
	list := art("list", "list")
	list.Source = evidence.Source{Kind: evidence.KindDecrypt, Derived: &evidence.Derivation{Decryption: &evidence.Decryption{Scheme: evidence.SchemeIOSKeychain, Role: evidence.DecryptedKeychain}}}
	man := []evidence.ManifestRecord{art("whole", "whole"), cut, carved, gaps, enc, art("empty", ""), backup, parent, copied, list, fromBackup}
	res := compare(t, man, src(Known, s256("nothing")+"\n"))
	want := []struct {
		state     string
		undecided bool
	}{
		{"complete", false},
		{"INCOMPLETE", true},
		{"recovered (carved)", true},
		{"acquisition gaps", true},
		{"encrypted", true},
		{"complete, empty file", false},
		{"backup file, encryption not checked", true},
		{"complete, from an incomplete image", false},
		{"decrypted copy, not the hash of the original file", true},
		{"complete, list written by this tool, no file of the device", false},
		{"complete, decrypted from a backup", false},
	}
	if len(res.Unmatched) != len(want) || res.Undecided != 6 || res.Artifacts != 11 {
		t.Fatalf("result %+v", res)
	}
	for i, w := range want {
		if a := res.Unmatched[i]; a.State != w.state || a.Undecided != w.undecided {
			t.Errorf("artifact %s: %q undecided %v", a.ID, a.State, a.Undecided)
		}
	}
	// a match of a part of a file is a match of the bytes held, and keeps its state
	res = compare(t, man, src(Known, s256("cut")+"\n"))
	if m := res.Matches; len(m) != 1 || m[0].Artifact.State != "INCOMPLETE" || res.Undecided != 5 {
		t.Fatalf("result %+v", res)
	}
}

func TestCompareSeveralSets(t *testing.T) {
	man := []evidence.ManifestRecord{art("a", "one"), art("b", "two"), art("b2", "two"), art("c", "three")}
	res := compare(t, man, src(Known, s256("one")+"\n"+s256("two")+"\n"), src(Notable, s256("two")+"\n"), src(Known, s256("one")+"\n"))
	if res.Sets[0].Role != Notable || res.Notable != 2 || res.Known != 3 || len(res.Unmatched) != 1 || res.Unmatched[0].ID != "c" {
		t.Fatalf("result %+v", res)
	}
	var got []string
	for _, m := range res.Matches {
		got = append(got, fmt.Sprintf("%d%s", m.Set, m.Artifact.ID))
	}
	if s := strings.Join(got, " "); s != "0b 0b2 1a 1b 1b2 2a" {
		t.Fatalf("order %s", s)
	}
}

func TestCompareRefusesABadManifest(t *testing.T) {
	short, dup, noMD5 := art("a", "one"), art("a", "two"), art("c", "x")
	short.SHA256 = "abc"
	noMD5.MD5 = ""
	for name, man := range map[string][]evidence.ManifestRecord{
		"sha256": {short}, "md5": {noMD5}, "duplicate id": {art("a", "one"), dup},
	} {
		if _, err := Compare(context.Background(), man, []Source{src(Known, s256("one")+"\n")}); !errors.Is(err, evidence.ErrIntegrity) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

type failReader struct{ err error }

func (f failReader) Read([]byte) (int, error) { return 0, f.err }

func TestCompareReadErrorIsNoShortSet(t *testing.T) {
	boom := errors.New("boom")
	r := io.MultiReader(strings.NewReader(s256("one")+"\n"), failReader{boom})
	if _, err := Compare(context.Background(), nil, []Source{{Name: "x", Role: Known, R: r}}); !errors.Is(err, boom) || errors.Is(err, ErrBadSet) {
		t.Fatalf("err %v", err)
	}
}

func TestCompareHonoursACancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Compare(ctx, nil, []Source{src(Known, s256("one")+"\n")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

// A cancel is seen in the middle of a list, and a list that names the hash of many equal artifacts on every line costs no
// more than any other.
func TestCompareWorkIsPerLine(t *testing.T) {
	const arts, lines = 20_000, 200_000
	man := make([]evidence.ManifestRecord, arts)
	for i := range man {
		man[i] = art(fmt.Sprint(i), "")
	}
	row := []byte(s256("") + "," + m5("") + "\n" + s256("q") + "," + m5("") + "\n," + m5("") + "\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := Compare(ctx, man, []Source{{Name: "big", Role: Known, R: io.MultiReader(strings.NewReader("sha256,md5\n"), &repeat{line: row, n: lines})}})
	if err != nil {
		t.Fatal(err)
	}
	if s := res.Sets[0]; s.Matched != arts || s.MatchedByMD5 != 0 || s.MD5Conflicts != arts*lines || res.Matches[0].Entries != 2*lines || res.Matches[0].Line != 2 {
		t.Fatalf("set %+v match %+v", s, res.Matches[0])
	}

	ctx, stop := context.WithCancel(context.Background())
	rest := &repeat{line: row, n: lines}
	r := io.MultiReader(strings.NewReader("sha256,md5\n"), &repeat{line: row, n: 10_000}, readerFunc(func([]byte) (int, error) { stop(); return 0, io.EOF }), rest)
	if _, err := Compare(ctx, man, []Source{{Name: "big", Role: Known, R: r}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if rest.n < lines/2 {
		t.Errorf("only %d of %d rows were left when the cancel was seen", rest.n, lines)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// repeat gives line n times without holding them.
type repeat struct {
	line []byte
	n    int
	rest []byte
}

func (r *repeat) Read(p []byte) (int, error) {
	if len(r.rest) == 0 {
		if r.n == 0 {
			return 0, io.EOF
		}
		r.n--
		r.rest = r.line
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// Memory follows the case, not the list.
func TestCompareMemoryDoesNotFollowTheList(t *testing.T) {
	const lines = 300_000
	line := []byte(`"` + s1("x") + `","` + m5("x") + `","00000000","a ""b"".dll",3,1,"0",""` + "\n")
	r := io.MultiReader(strings.NewReader("SHA-1,MD5,CRC32,FileName,FileSize,ProductCode,OpSystemCode,SpecialCode\n"), &repeat{line: line, n: lines})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	res := compare(t, []evidence.ManifestRecord{art("a", "one")}, Source{Name: "big", Role: Known, R: r})
	runtime.ReadMemStats(&after)
	if res.Sets[0].Entries != lines {
		t.Fatalf("set %+v", res.Sets[0])
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 4<<20 {
		t.Errorf("%d bytes allocated for %d lines", got, lines)
	}
}

func FuzzCompare(f *testing.F) {
	f.Add([]byte(s256("one") + "  x\n"))
	f.Add([]byte("sha256,md5,name\n" + s256("one") + "," + m5("one") + ",\"a\"\"b\"\n"))
	f.Add([]byte("\"\",\"\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		res, err := Compare(context.Background(), []evidence.ManifestRecord{art("a", "one")}, []Source{{Name: "f", Role: Known, R: bytes.NewReader(b)}})
		if err != nil {
			if !errors.Is(err, ErrBadSet) {
				t.Fatal(err)
			}
			return
		}
		if s := res.Sets[0]; s.Entries == 0 || s.Entries != s.WithSHA256+s.MD5Only+s.SHA1Only || s.Size != int64(len(b)) || len(res.Matches)+len(res.Unmatched) != 1 {
			t.Fatalf("result %+v", res)
		}
	})
}
