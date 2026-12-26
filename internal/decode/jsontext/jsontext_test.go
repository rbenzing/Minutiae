package jsontext_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/jsontext"
)

func TestReadValues(t *testing.T) {
	for in, want := range map[string]any{
		`{"a":[1,-2,true,null,"x\u00e9\/\n"]}`: map[string]any{"a": []any{int64(1), int64(-2), true, nil, "xé/\n"}},
		" [ ]\r\n":                             []any{},
		`{}`:                                   map[string]any{},
		`[1.5e3,-0.25,-0]`:                     []any{jsontext.Number("1.5e3"), jsontext.Number("-0.25"), int64(0)},
		`340282366841710300949128275677188323290`: jsontext.Number("340282366841710300949128275677188323290"),
		`"\ud83d\ude00 😀"`:                        "😀 😀",
	} {
		got, altered, err := jsontext.Read([]byte(in), 4)
		if err != nil || altered || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v, altered %v, %v; want %#v", in, got, altered, err, want)
		}
	}
}

func TestReadRefuses(t *testing.T) {
	for in, want := range map[string]error{
		"": jsontext.ErrSyntax, "[": jsontext.ErrSyntax, "[1": jsontext.ErrSyntax, "[1,]": jsontext.ErrSyntax, "{": jsontext.ErrSyntax,
		`{"a"}`: jsontext.ErrSyntax, `{"a":1,}`: jsontext.ErrSyntax, `{1:2}`: jsontext.ErrSyntax, `"a`: jsontext.ErrSyntax, `"\u12"`: jsontext.ErrSyntax,
		`"\u+123"`: jsontext.ErrSyntax, `"\x"`: jsontext.ErrSyntax, "tru": jsontext.ErrSyntax, "[] x": jsontext.ErrSyntax, "-": jsontext.ErrSyntax,
		"01": jsontext.ErrSyntax, "+1": jsontext.ErrSyntax, "1.": jsontext.ErrSyntax, ".5": jsontext.ErrSyntax, "1e": jsontext.ErrSyntax, "\"\n\"": jsontext.ErrSyntax,
		`{"a":1,"\u0061":2}`:            jsontext.ErrRepeatedKey,
		`[[[[[1]]]]]`:                   jsontext.ErrDepth,
		strings.Repeat("[", 1<<20):      jsontext.ErrDepth,
		strings.Repeat(`{"a":`, 100000): jsontext.ErrDepth,
	} {
		if got, _, err := jsontext.Read([]byte(in), 4); !errors.Is(err, want) || got != nil {
			t.Errorf("%.20q: %v, %v; want %v", in, got, err, want)
		}
	}
	if _, _, err := jsontext.Read([]byte(`[[[[1]]]]`), 4); err != nil {
		t.Errorf("a value at the depth limit: %v", err)
	}
}

// Text that is no text is replaced, as in every decoder, but the caller is told: it is not what was stored.
func TestReadSaysWhenATextWasAltered(t *testing.T) {
	for in, want := range map[string]string{
		`"a\ud83d"`: "a\ufffd", `"\ude00\ud83d"`: "\ufffd\ufffd", `"\ud83dx"`: "\ufffdx", `"\ud83d\u0041"`: "\ufffdA", "\"a\xffb\"": "a\ufffdb",
	} {
		got, altered, err := jsontext.Read([]byte(in), 1)
		if err != nil || !altered || got != want {
			t.Errorf("%q: %q, altered %v, %v; want %q", in, got, altered, err, want)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{`{"a":[1,2.5,"x\ud83d\ude00"],"b":null}`, "[[1],{}]", `"\ud83d"`, "-1e-3", `{"a":1,"a":2}`, "\"\xff\""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		got, altered, err := jsontext.Read(b, 50)
		if !json.Valid(b) {
			if err == nil {
				t.Fatalf("%q is not JSON and was read as %#v", b, got)
			}
			return
		}
		if err != nil {
			if errors.Is(err, jsontext.ErrSyntax) {
				t.Fatalf("%q is JSON and was refused: %v", b, err)
			}
			return
		}
		d := json.NewDecoder(strings.NewReader(string(b)))
		d.UseNumber()
		var want any
		if err := d.Decode(&want); err != nil {
			t.Fatal(err)
		}
		if g := plain(got); !reflect.DeepEqual(g, noMinusZero(want)) {
			t.Fatalf("%q: %#v (altered %v), want %#v", b, g, altered, want)
		}
	})
}

// noMinusZero writes the whole number -0 as 0: it is the same number, and read as one.
func noMinusZero(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = noMinusZero(x)
		}
	case []any:
		for i, x := range v {
			v[i] = noMinusZero(x)
		}
	case json.Number:
		if v == "-0" {
			return json.Number("0")
		}
	}
	return v
}

// plain is v with its numbers as encoding/json keeps them: the text as written.
func plain(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = plain(x)
		}
		return v
	case []any:
		for i, x := range v {
			v[i] = plain(x)
		}
		return v
	case int64:
		return json.Number(strconv.FormatInt(v, 10))
	case jsontext.Number:
		return json.Number(v)
	}
	return v
}
