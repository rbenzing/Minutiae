package postbox

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

// enc is the test-only PostboxEncoder: it builds the fields of one object body in the wire form
// of design section 4.5 (PB/Coding.swift:359-366 for a field, :368-695 for the values).
type enc struct{ b []byte }

func fields() *enc { return &enc{} }

func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func le64(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }

func cat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// lp is an int32 length and the bytes (String, Bytes and their array elements).
func lp(b []byte) []byte { return cat(le32(uint32(len(b))), b) }

// ob is an object: the type hash, the int32 body length and the body.
func ob(h uint32, body []byte) []byte { return cat(le32(h), le32(uint32(len(body))), body) }

// rootOf is a stored value: the field "_" of type Object holding the body (PB/Coding.swift:420-421).
func rootOf(h uint32, body []byte) []byte { return cat([]byte{1, '_', byte(TObject)}, ob(h, body)) }

// rootHdr is the size of the root field's header: key length, "_", type, hash and body length.
const rootHdr = 11

func (e *enc) raw(key string, t Type, val ...[]byte) *enc {
	e.b = append(e.b, byte(len(key)))
	e.b = append(e.b, key...)
	e.b = append(e.b, byte(t))
	for _, p := range val {
		e.b = append(e.b, p...)
	}
	return e
}

func (e *enc) i32(k string, v int32) *enc             { return e.raw(k, TInt32, le32(uint32(v))) }
func (e *enc) i64(k string, v int64) *enc             { return e.raw(k, TInt64, le64(uint64(v))) }
func (e *enc) boolean(k string, b byte) *enc          { return e.raw(k, TBool, []byte{b}) }
func (e *enc) dbl(k string, f float64) *enc           { return e.raw(k, TDouble, le64(math.Float64bits(f))) }
func (e *enc) str(k, s string) *enc                   { return e.raw(k, TString, lp([]byte(s))) }
func (e *enc) bin(k string, b []byte) *enc            { return e.raw(k, TBytes, lp(b)) }
func (e *enc) null(k string) *enc                     { return e.raw(k, TNil) }
func (e *enc) obj(k string, h uint32, body *enc) *enc { return e.raw(k, TObject, ob(h, body.b)) }

func (e *enc) i32s(k string, vs ...int32) *enc {
	e.raw(k, TInt32Array, le32(uint32(len(vs))))
	for _, v := range vs {
		e.b = append(e.b, le32(uint32(v))...)
	}
	return e
}

func (e *enc) i64s(k string, vs ...int64) *enc {
	e.raw(k, TInt64Array, le32(uint32(len(vs))))
	for _, v := range vs {
		e.b = append(e.b, le64(uint64(v))...)
	}
	return e
}

func (e *enc) objs(k string, h uint32, bodies ...*enc) *enc {
	e.raw(k, TObjectArray, le32(uint32(len(bodies))))
	for _, b := range bodies {
		e.b = append(e.b, ob(h, b.b)...)
	}
	return e
}

func (e *enc) strs(k string, ss ...string) *enc {
	e.raw(k, TStringArray, le32(uint32(len(ss))))
	for _, s := range ss {
		e.b = append(e.b, lp([]byte(s))...)
	}
	return e
}

func (e *enc) bins(k string, bs ...[]byte) *enc {
	e.raw(k, TBytesArray, le32(uint32(len(bs))))
	for _, b := range bs {
		e.b = append(e.b, lp(b)...)
	}
	return e
}

// dict writes an ObjectDictionary of len(pairs)/2 entries: key bodies under kh, value bodies under vh.
func (e *enc) dict(k string, kh, vh uint32, pairs ...*enc) *enc {
	e.raw(k, TObjectDictionary, le32(uint32(len(pairs)/2)))
	for i := 0; i+1 < len(pairs); i += 2 {
		e.b = append(e.b, ob(kh, pairs[i].b)...)
		e.b = append(e.b, ob(vh, pairs[i+1].b)...)
	}
	return e
}

func (e *enc) root(h uint32) []byte { return rootOf(h, e.b) }

// testBudget records what it holds; refuse makes every Alloc fail.
type testBudget struct {
	held   int64
	refuse bool
}

func (b *testBudget) Alloc(n int64) error {
	if b.refuse {
		return errors.New("refused")
	}
	b.held += n
	return nil
}

func (b *testBudget) Free(n int64) { b.held -= n }

func open() *testBudget { return &testBudget{} }

func opts() Opts { return Opts{Budget: open()} }

// wantErr asserts err wraps sentinel as an *Error at offset off with path path, and returns a
// copy of it.
func wantErr(t *testing.T, what string, err, sentinel error, off int, path string) Error {
	t.Helper()
	if !errors.Is(err, sentinel) {
		t.Fatalf("%s: err %v, want %v", what, err, sentinel)
	}
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("%s: %v is not an *Error", what, err)
	}
	if pe.Offset != off || pe.Path != path {
		t.Fatalf("%s: offset %d path %q, want %d %q", what, pe.Offset, pe.Path, off, path)
	}
	return *pe
}

// read is ReadRoot that must succeed.
func read(t *testing.T, v []byte, o Opts) (*Value, Object) {
	t.Helper()
	val, root, err := ReadRoot(v, o)
	if err != nil {
		t.Fatalf("ReadRoot: %v", err)
	}
	return val, root
}

// find is Find that must be Unique.
func find(t *testing.T, o Object, key string) Field {
	t.Helper()
	f, st, err := o.Find(key)
	if err != nil || st != Unique {
		t.Fatalf("Find(%q) in %q: %v, %v; want Unique", key, o.Path, st, err)
	}
	return f
}

// The writer's six hashes of design section 4.6, as typehashes.tsv rows TelegramUser (line 242),
// TelegramGroup (210), TelegramChannel (206), TelegramSecretChat (240), TelegramMediaAction (211)
// and TelegramMediaFile (215) pin them (tools/fixtures/schemas/telegram-ios/typehashes.tsv).
func TestPostboxTypeHashVectors(t *testing.T) {
	for name, want := range map[string]uint32{
		"TelegramUser":        0x9e68a52b,
		"TelegramGroup":       0x66a17d51,
		"TelegramChannel":     0x636b11da,
		"TelegramSecretChat":  0x21c96e5a,
		"TelegramMediaAction": 0xbc780781,
		"TelegramMediaFile":   0x27ae4838,
	} {
		if got := TypeHash(name); got != want {
			t.Errorf("TypeHash(%q) = %#08x, want %#08x", name, got, want)
		}
	}
}

// Design section 4.5 and plan P5: every one of the 14 types is read through Find, its elements
// through Elem.
func TestPostboxReadsEveryType(t *testing.T) {
	body := fields().i32("a", -5).i64("b", 1<<40).boolean("c", 1).dbl("d", 1.5).str("e", "hi").
		obj("f", 0x1234, fields().i32("x", 7)).i32s("g", 1, -2, 3).i64s("h", 4, -5).
		objs("i", 0x99, fields(), fields().i32("y", 9)).
		dict("j", 0x11, 0x22, fields().i32("k", 1), fields().i32("v", 2)).
		bin("k", []byte{1, 2}).null("l").strs("m", "p", "qq").bins("n", []byte{9})
	v := body.root(0xabcdef01)
	val, root := read(t, v, opts())
	if root.Hash != 0xabcdef01 || root.Path != "_" || root.Len != len(body.b) || root.Sealed || root.Flags != 0 {
		t.Fatalf("root = %+v", root)
	}
	names := []string{
		"int32", "int64", "bool", "double", "string", "object", "int32array", "int64array",
		"objectarray", "objectdict", "bytes", "nil", "stringarray", "bytesarray",
	}
	for i, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n"} {
		f := find(t, root, k)
		if f.Type != Type(i) || f.Type.String() != names[i] || f.Key != k || f.Path != "_."+k {
			t.Errorf("%s: type %v (%q) key %q path %q", k, f.Type, f.Type.String(), f.Key, f.Path)
		}
		if f.Offset < rootHdr || int(v[f.Offset]) != len(k) || string(v[f.Offset+1:f.Offset+1+len(k)]) != k {
			t.Errorf("%s: offset %d is not the field's start", k, f.Offset)
		}
	}
	if Type(14).String() == "" {
		t.Error("Type(14) has no name")
	}
	if f := find(t, root, "a"); f.Int != -5 {
		t.Errorf("a = %d", f.Int)
	}
	if f := find(t, root, "b"); f.Int != 1<<40 {
		t.Errorf("b = %d", f.Int)
	}
	if f := find(t, root, "c"); !f.Bool || f.Int != 1 || f.Flags != 0 {
		t.Errorf("c = %+v", f)
	}
	if f := find(t, root, "d"); f.Float != 1.5 {
		t.Errorf("d = %v", f.Float)
	}
	for k, want := range map[string]string{"e": "hi", "k": "\x01\x02"} {
		f := find(t, root, k)
		if string(f.Bytes) != want || cap(f.Bytes) != len(f.Bytes) {
			t.Errorf("%s = %q cap %d", k, f.Bytes, cap(f.Bytes))
		}
		if &f.Bytes[0] != &v[f.Offset+2+len(k)+4] {
			t.Errorf("%s: Bytes is not a sub-slice of the value", k)
		}
	}
	fo := find(t, root, "f")
	if fo.Obj.Hash != 0x1234 || fo.Obj.Len != 7 || fo.Obj.Sealed || fo.Obj.Path != "_.f" {
		t.Errorf("f.Obj = %+v", fo.Obj)
	}
	if x := find(t, fo.Obj, "x"); x.Int != 7 || x.Path != "_.f.x" {
		t.Errorf("f.x = %+v", x)
	}
	for k, want := range map[string]int{"g": 3, "h": 2, "i": 2, "j": 1, "m": 2, "n": 1} {
		if f := find(t, root, k); f.Count != want {
			t.Errorf("%s: Count %d, want %d", k, f.Count, want)
		}
	}
	elem := func(f Field, i int) Field {
		t.Helper()
		e, err := f.Elem(i)
		if err != nil {
			t.Fatalf("%s Elem(%d): %v", f.Path, i, err)
		}
		return e
	}
	g := find(t, root, "g")
	for i, want := range []int64{1, -2, 3} {
		if e := elem(g, i); e.Type != TInt32 || e.Int != want || e.Path != "_.g["+string(rune('0'+i))+"]" {
			t.Errorf("g[%d] = %+v", i, e)
		}
	}
	h := find(t, root, "h")
	if e := elem(h, 1); e.Type != TInt64 || e.Int != -5 {
		t.Errorf("h[1] = %+v", e)
	}
	i := find(t, root, "i")
	if e := elem(i, 0); e.Type != TObject || e.Obj.Hash != 0x99 || e.Obj.Len != 0 || e.Obj.Path != "_.i[0]" {
		t.Errorf("i[0] = %+v", e)
	}
	if e := elem(i, 1); find(t, e.Obj, "y").Int != 9 || find(t, e.Obj, "y").Path != "_.i[1].y" {
		t.Errorf("i[1].y wrong")
	}
	// Elements read out of order, and again.
	if e := elem(i, 0); e.Obj.Len != 0 {
		t.Errorf("i[0] again = %+v", e)
	}
	m := find(t, root, "m")
	if e := elem(m, 1); e.Type != TString || string(e.Bytes) != "qq" || cap(e.Bytes) != 2 || e.Path != "_.m[1]" {
		t.Errorf("m[1] = %+v", e)
	}
	if e := elem(m, 0); string(e.Bytes) != "p" {
		t.Errorf("m[0] = %+v", e)
	}
	if e := elem(find(t, root, "n"), 0); e.Type != TBytes || !bytes.Equal(e.Bytes, []byte{9}) {
		t.Errorf("n[0] = %+v", e)
	}
	// Dictionaries are checked but not exposed (Stage A); misuse is ErrInternal.
	if _, err := find(t, root, "j").Elem(0); !errors.Is(err, ErrInternal) {
		t.Errorf("j Elem: %v, want ErrInternal", err)
	}
	if _, err := g.Elem(3); !errors.Is(err, ErrInternal) {
		t.Errorf("g Elem(3): %v, want ErrInternal", err)
	}
	if _, err := g.Elem(-1); !errors.Is(err, ErrInternal) {
		t.Errorf("g Elem(-1): %v, want ErrInternal", err)
	}
	if _, err := find(t, root, "a").Elem(0); !errors.Is(err, ErrInternal) {
		t.Errorf("a Elem: %v, want ErrInternal", err)
	}
	if f := find(t, root, "l"); f.Type != TNil {
		t.Errorf("l = %+v", f)
	}
	val.Release()
}

// Design section 7 (error table) and section 14: every bound is a typed error with its offset
// and path.
func TestPostboxBoundsAreTypedErrors(t *testing.T) {
	o := opts()
	// Key length 0x80 in a nested object: at that byte, path of the parent object.
	inner := fields().i32("a", 1)
	inner.b = append(inner.b, 0x80, 'x', byte(TNil))
	v := fields().i32("z", 0).obj("o", 7, inner).root(1)
	_, _, err := ReadRoot(v, o)
	wantErr(t, "key 0x80", err, ErrBadKeyLength, rootHdr+7+3+8+7, "_.o")
	v = fields().null("").root(1)
	v[rootHdr] = 0xff
	_, _, err = ReadRoot(v, o)
	wantErr(t, "key 0xff at root", err, ErrBadKeyLength, rootHdr, "_")

	// Every type byte 14..255.
	for tb := 14; tb <= 255; tb++ {
		v := fields().i32("a", 1).raw("t", Type(tb)).root(1)
		_, _, err := ReadRoot(v, o)
		wantErr(t, "type byte", err, ErrBadType, rootHdr+7+2, "_")
	}

	// Negative lengths and counts.
	v = fields().raw("s", TString, le32(0xffffffff)).root(1)
	_, _, err = ReadRoot(v, o)
	wantErr(t, "negative string length", err, ErrNegativeLength, rootHdr+3, "_.s")
	v = fields().raw("c", TInt32Array, le32(0x80000000)).root(1)
	_, _, err = ReadRoot(v, o)
	wantErr(t, "negative count", err, ErrNegativeLength, rootHdr+3, "_.c")
	v = fields().raw("o", TObject, le32(1), le32(0xfffffffe)).root(1)
	_, _, err = ReadRoot(v, o)
	wantErr(t, "negative object length", err, ErrNegativeLength, rootHdr+3+4, "_.o")
	v = fields().raw("m", TStringArray, le32(1), le32(0xffffffff)).root(1)
	_, _, err = ReadRoot(v, o)
	wantErr(t, "negative element length", err, ErrNegativeLength, rootHdr+3+4, "_.m[0]")

	// A three-level sample cut at every field boundary.
	third := fields().str("s", "abc").i64("n", 2)
	second := fields().i32("x", 1).obj("d", 3, third).boolean("q", 0)
	sample := fields().i32("a", 1).obj("b", 2, second).strs("f", "u", "vw").root(9)
	if _, _, err := ReadRoot(sample, o); err != nil {
		t.Fatalf("sample: %v", err)
	}
	bounds := fieldBounds(sample)
	if len(bounds) != 8 {
		t.Fatalf("sample has %d field boundaries, want 8: %v", len(bounds), bounds)
	}
	for _, cut := range append([]int{0, 1, 2, 3, 7}, bounds...) {
		if cut == len(sample) {
			continue
		}
		_, _, err := ReadRoot(sample[:cut], o)
		pe := wantTruncated(t, "cut", cut, err)
		if cut >= rootHdr && (pe.Offset != 7 || pe.Path != "_" || pe.Declared != int64(len(sample)-rootHdr) || pe.Remaining != int64(cut-rootHdr)) {
			t.Errorf("cut %d: %+v", cut, pe)
		}
	}
	// The same cuts inside "b", with the root length made to fit: the error is b's length; a cut
	// inside "b.d" with b's length made to fit too: the error is d's length.
	bStart := rootHdr + 7
	bEnd := bStart + 11 + len(second.b)
	dStart := bStart + 11 + 7
	dEnd := dStart + 11 + len(third.b)
	inside := 0
	for _, cut := range bounds {
		if cut <= bStart || cut >= bEnd {
			continue
		}
		v := append([]byte(nil), sample[:cut]...)
		binary.LittleEndian.PutUint32(v[7:], uint32(cut-rootHdr))
		_, _, err := ReadRoot(v, o)
		pe := wantTruncated(t, "inner cut", cut, err)
		if pe.Path != "_.b" || pe.Offset != bStart+7 || pe.Declared != int64(len(second.b)) || pe.Remaining != int64(cut-bStart-11) {
			t.Errorf("inner cut %d: %+v", cut, pe)
		}
		if cut <= dStart || cut >= dEnd {
			continue
		}
		inside++
		binary.LittleEndian.PutUint32(v[bStart+7:], uint32(cut-bStart-11))
		_, _, err = ReadRoot(v, o)
		pe = wantTruncated(t, "inner cut in d", cut, err)
		if pe.Path != "_.b.d" || pe.Offset != dStart+7 || pe.Declared != int64(len(third.b)) || pe.Remaining != int64(cut-dStart-11) {
			t.Errorf("inner cut in d %d: %+v", cut, pe)
		}
	}
	if inside != 1 {
		t.Errorf("%d cuts inside d, want 1", inside)
	}

	// Counts: 2^31-1, MaxElements+1 and a count whose minimum element size overruns, each
	// refused before any element (the element would fail on its type byte).
	bad := ob(1, []byte{1, 'k', 0xff})
	for _, c := range []struct {
		what string
		val  []byte
		n    int64
	}{
		{"2^31-1", fields().raw("c", TObjectArray, le32(0x7fffffff), bad).root(1), 0x7fffffff},
		{"MaxElements+1", fields().raw("c", TObjectArray, le32(MaxElements+1), bad).root(1), MaxElements + 1},
		{"overrun objects", fields().raw("c", TObjectArray, le32(2), bad).root(1), 2},
		{"overrun int64", fields().raw("c", TInt64Array, le32(3), le64(1), le64(2)).root(1), 3},
		{"overrun dict", fields().raw("c", TObjectDictionary, le32(1), bad, le32(0)).root(1), 1},
		{"overrun strings", fields().raw("c", TStringArray, le32(2), le32(0)).root(1), 2},
	} {
		_, _, err := ReadRoot(c.val, o)
		pe := wantErr(t, c.what, err, ErrCount, rootHdr+3, "_.c")
		if pe.Declared != c.n {
			t.Errorf("%s: declared %d, want %d", c.what, pe.Declared, c.n)
		}
	}

	// MaxFields per object.
	many := fields()
	for range MaxFields {
		many.null("")
	}
	if _, _, err := ReadRoot(many.root(1), o); err != nil {
		t.Errorf("MaxFields fields: %v", err)
	}
	many.null("")
	_, _, err = ReadRoot(many.root(1), o)
	wantErr(t, "MaxFields+1", err, ErrCount, rootHdr+2*MaxFields, "_")

	// Depth: the root is depth 1, MaxDepth objects read, one more is ErrDepth.
	if _, _, err := ReadRoot(nest(MaxDepth), o); err != nil {
		t.Errorf("depth %d: %v", MaxDepth, err)
	}
	deep := nest(MaxDepth + 1)
	_, _, err = ReadRoot(deep, o)
	wantErr(t, "depth 33", err, ErrDepth, 3+MaxDepth*(8+3), "_"+strings.Repeat(".o", MaxDepth))

	// Size.
	_, _, err = ReadRoot(make([]byte, MaxValue+1), o)
	wantErr(t, "MaxValue+1", err, ErrTooLarge, 0, "")

	// The root must be the field "_" of type Object.
	for _, v := range [][]byte{
		cat([]byte{1, 'x', byte(TObject)}, ob(1, nil)),
		cat([]byte{1, '_', byte(TString)}, lp(nil)),
		cat([]byte{2, '_', '_', byte(TObject)}, ob(1, nil)),
		cat([]byte{0, byte(TObject)}, ob(1, nil)),
	} {
		_, _, err := ReadRoot(v, o)
		wantErr(t, "root", err, ErrRoot, 0, "_")
	}

	// No budget.
	_, _, err = ReadRoot(fields().root(1), Opts{})
	wantErr(t, "no budget", err, ErrNoBudget, 0, "")
}

// wantTruncated asserts ErrTruncated with a declared size above what remained.
func wantTruncated(t *testing.T, what string, cut int, err error) *Error {
	t.Helper()
	var pe *Error
	if !errors.Is(err, ErrTruncated) || !errors.As(err, &pe) {
		t.Fatalf("%s %d: %v, want ErrTruncated", what, cut, err)
	}
	if pe.Declared <= pe.Remaining || pe.Remaining < 0 || pe.Offset > cut {
		t.Errorf("%s %d: declared %d remaining %d offset %d", what, cut, pe.Declared, pe.Remaining, pe.Offset)
	}
	return pe
}

// fieldBounds lists the offsets where a field ends in v, at every level, by walking the
// test encoder's own layout (an independent walk: it knows only the types the sample uses).
func fieldBounds(v []byte) []int {
	var out []int
	var walk func(off, end int)
	walk = func(off, end int) {
		for off < end {
			kl := int(v[off])
			t := Type(v[off+1+kl])
			p := off + 2 + kl
			switch t {
			case TInt32:
				p += 4
			case TInt64:
				p += 8
			case TBool:
				p++
			case TString:
				p += 4 + int(binary.LittleEndian.Uint32(v[p:]))
			case TObject:
				n := int(binary.LittleEndian.Uint32(v[p+4:]))
				walk(p+8, p+8+n)
				p += 8 + n
			case TStringArray:
				c := int(binary.LittleEndian.Uint32(v[p:]))
				p += 4
				for range c {
					p += 4 + int(binary.LittleEndian.Uint32(v[p:]))
				}
			}
			out = append(out, p)
			off = p
		}
	}
	walk(rootHdr, len(v))
	return out
}

// nest is a value of n nested objects, the root included, each the field "o" of the one above.
func nest(n int) []byte {
	body := fields()
	for range n - 1 {
		body = fields().obj("o", 5, body)
	}
	return body.root(5)
}

// Plan P5, ruling Q13 and ledger ruling T2c1: a key is Absent, Unique, Agree (every copy
// byte-equal, stated), Conflict, or, when the check stopped before the view could see every
// field, Undecided (not seen) or UniquenessUndecided (seen, but a copy may lie past the stop).
func TestPostboxFindStates(t *testing.T) {
	_, root := read(t, fields().i32("a", 1).i32("b", 2).root(1), opts())
	if f, st, err := root.Find("z"); st != Absent || err != nil || f.Path != "" {
		t.Errorf("z: %v %v %+v", st, err, f)
	}
	if f := find(t, root, "a"); f.Int != 1 || f.Flags != 0 {
		t.Errorf("a = %+v", f)
	}
	_, root = read(t, fields().i32("a", 1).i32("b", 2).i32("a", 1).root(1), opts())
	f, st, err := root.Find("a")
	if st != Agree || err != nil || f.Int != 1 || f.Flags&FlagDuplicateKey == 0 {
		t.Errorf("equal copies: %v %v %+v", st, err, f)
	}
	_, root = read(t, fields().i32("a", 1).i32("b", 2).i32("a", 2).root(1), opts())
	if f, st, err := root.Find("a"); st != Conflict || err != nil || f.Type != 0 || f.Int != 0 {
		t.Errorf("different copies: %v %v %+v", st, err, f)
	}
	// Same value bytes, other type: a conflict.
	_, root = read(t, fields().i32("a", 1).raw("a", TString, le32(0)).root(1), opts())
	if _, st, _ := root.Find("a"); st != Conflict {
		t.Errorf("other type: %v", st)
	}

	// The check stopped after field 2 (ledger ruling T2c1): a key seen before the stop has an
	// undecided uniqueness (a differing copy may lie past it), returns no value and charges
	// nothing; copies that differ before the stop are a Conflict; every other key is undecided.
	v := fields().i32("a", 1).i32("b", 2).i32("d", 4).i32("d", 4).i32("e", 1).i32("e", 2).raw("t", 200).i32("c", 3).root(1)
	bud := open()
	_, root, err = ReadRoot(v, Opts{Budget: bud})
	wantErr(t, "stop", err, ErrBadType, rootHdr+6*7+2, "_")
	for _, k := range []string{"a", "b", "d"} {
		if f, st, err := root.Find(k); st != UniquenessUndecided || err != nil || f.Path != "" || f.Int != 0 {
			t.Errorf("%s before the stop: %v %v %+v, want UniquenessUndecided and no value", k, st, err, f)
		}
	}
	if _, st, _ := root.Find("e"); st != Conflict {
		t.Errorf("differing copies before the stop: %v, want Conflict", st)
	}
	if bud.held != 0 {
		t.Errorf("undecided finds charged %d", bud.held)
	}
	if UniquenessUndecided.String() != "uniqueness-undecided" {
		t.Errorf("name %q", UniquenessUndecided.String())
	}
	for _, k := range []string{"c", "t", "zz"} {
		if _, st, err := root.Find(k); st != Undecided || err != nil {
			t.Errorf("%s after the stop: %v %v, want Undecided", k, st, err)
		}
	}
	// A stop inside a nested object: the field holding it is not wholly before the stop.
	v = fields().i32("a", 1).obj("o", 2, fields().raw("x", 99)).i32("c", 3).root(1)
	_, root, err = ReadRoot(v, opts())
	wantErr(t, "nested stop", err, ErrBadType, rootHdr+7+3+8+2, "_.o")
	if _, st, _ := root.Find("a"); st != UniquenessUndecided {
		t.Errorf("a before a nested stop: %v, want UniquenessUndecided", st)
	}
	for _, k := range []string{"o", "c"} {
		if _, st, _ := root.Find(k); st != Undecided {
			t.Errorf("%s: %v, want Undecided", k, st)
		}
	}
	// The zero Object decides nothing.
	if _, st, err := (Object{}).Find("a"); st != Undecided || err != nil {
		t.Errorf("zero Object: %v %v", st, err)
	}
}

// Design section 7: flags are facts, never errors.
func TestPostboxFlags(t *testing.T) {
	_, root := read(t, fields().boolean("b", 2).boolean("f", 0).null("").root(1), opts())
	if f := find(t, root, "b"); !f.Bool || f.Int != 2 || f.Flags != FlagBoolNonBinary {
		t.Errorf("bool 2 = %+v", f)
	}
	if f := find(t, root, "f"); f.Bool || f.Int != 0 || f.Flags != 0 {
		t.Errorf("bool 0 = %+v", f)
	}
	if f := find(t, root, ""); f.Flags != FlagEmptyKey || f.Path != "_." {
		t.Errorf("empty key = %+v", f)
	}
	if root.Flags != 0 {
		t.Errorf("root flags %v", root.Flags)
	}
	v := append(fields().i32("a", 1).root(1), 0, 0, 7)
	_, root = read(t, v, opts())
	if root.Flags != FlagTrailingBytes {
		t.Errorf("trailing: root flags %v", root.Flags)
	}
	find(t, root, "a")
}

// sealedHash is the test's sealed class hash (ruling B11).
const sealedHash = 0x5ea1ed01

// Ruling B11 (design section 12): a sealed body is checked for its declared length only, never
// walked, and the view holds no reference to it, wherever the object sits.
func TestPostboxSealedBodyIsNeverWalked(t *testing.T) {
	seal := Opts{Budget: open(), Sealed: func(h uint32) bool { return h == sealedHash }}
	sealed := fields().raw("k", 0xff) // a body the check would refuse
	plain := fields().i32("p", 1)
	v := fields().obj("f", sealedHash, sealed).objs("a", sealedHash, sealed, sealed).
		dict("dk", sealedHash, 0x22, sealed, plain).dict("dv", 0x22, sealedHash, plain, sealed).
		obj("n", 0x33, plain).root(1)
	if _, _, err := ReadRoot(v, opts()); !errors.Is(err, ErrBadType) {
		t.Fatalf("unsealed: %v, want ErrBadType", err)
	}
	_, root := read(t, v, seal)
	check := func(what string, o Object) {
		t.Helper()
		if !o.Sealed || o.Hash != sealedHash || o.Len != len(sealed.b) || BodyOf(o) != nil {
			t.Errorf("%s: %+v, body %v", what, o, BodyOf(o))
		}
		if _, st, err := o.Find("k"); st != Undecided || err != nil {
			t.Errorf("%s: Find in a sealed body: %v %v", what, st, err)
		}
	}
	check("field", find(t, root, "f").Obj)
	a := find(t, root, "a")
	for i := range 2 {
		e, err := a.Elem(i)
		if err != nil {
			t.Fatal(err)
		}
		check("element", e.Obj)
	}
	if n := find(t, root, "n").Obj; n.Sealed || BodyOf(n) == nil {
		t.Errorf("plain object: %+v", n)
	}
	// A sealed root.
	_, root = read(t, sealed.root(sealedHash), seal)
	check("root", root)
	// A sealed body whose declared length runs past the end.
	v = fields().raw("f", TObject, le32(sealedHash), le32(100), sealed.b).root(1)
	_, _, err := ReadRoot(v, seal)
	pe := wantErr(t, "sealed past end", err, ErrTruncated, rootHdr+3+4, "_.f")
	if pe.Declared != 100 || pe.Remaining != int64(len(sealed.b)) {
		t.Errorf("sealed past end: %+v", pe)
	}
}

// Design section 7: termination. Every field takes two bytes and every element is a step, so the
// steps of a value are at most len/2 + elements; MaxSteps is the second guard.
func TestPostboxTerminates(t *testing.T) {
	empties := make([]*enc, MaxElements)
	for i := range empties {
		empties[i] = fields()
	}
	arr := fields().objs("x", 1, empties...).b
	body := fields()
	for range 11 {
		body.b = append(body.b, arr...)
	}
	_, _, err := ReadRoot(body.root(1), opts())
	if !errors.Is(err, ErrSteps) {
		t.Fatalf("11 x 100,000 objects: %v, want ErrSteps", err)
	}

	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a seeded generator of test values, not a secret
	for i := range 1000 {
		elems := 0
		v := randBody(r, 1, &elems).root(r.Uint32())
		val, root, err := ReadRoot(v, opts())
		if err != nil {
			t.Fatalf("random value %d: %v", i, err)
		}
		if s := StepsOf(val); s > len(v)/2+elems || root.Path != "_" {
			t.Fatalf("random value %d: %d steps, %d bytes, %d elements", i, s, len(v), elems)
		}
	}
}

// Task 2 review I3 (design section 7, termination): Elem's element seeks are counted against
// MaxSteps per Value, so reading two MaxElements arrays in lockstep, or one in reverse (each read
// a walk from element 0), ends with ErrSteps after at most MaxSteps skips, not about 5 x 10^9;
// reading each array in order still costs one skip per element and succeeds.
func TestPostboxElemSeekIsBounded(t *testing.T) {
	strs := make([]string, MaxElements)
	objs := make([]*enc, MaxElements)
	for i := range strs {
		strs[i], objs[i] = "s", fields()
	}
	v := fields().strs("a", strs...).objs("b", 3, objs...).root(1)

	val, root := read(t, v, opts())
	a, b := find(t, root, "a"), find(t, root, "b")
	for _, f := range []Field{a, b} {
		for i := range MaxElements {
			if _, err := f.Elem(i); err != nil {
				t.Fatalf("in order %s Elem(%d): %v", f.Path, i, err)
			}
		}
	}
	if s := ElemStepsOf(val); s > 2*MaxElements {
		t.Errorf("in-order reads took %d seek steps, want <= %d", s, 2*MaxElements)
	}

	lockstep := func(f, g Field) {
		t.Helper()
		for i := range MaxElements {
			for _, h := range []Field{f, g} {
				if _, err := h.Elem(i); err != nil {
					var pe *Error
					if !errors.Is(err, ErrSteps) || !errors.As(err, &pe) || !strings.HasPrefix(pe.Path, h.Path+"[") {
						t.Fatalf("lockstep %s Elem(%d): %v, want ErrSteps at an element", h.Path, i, err)
					}
					return
				}
			}
		}
		t.Fatal("lockstep reads of two MaxElements arrays never hit ErrSteps")
	}
	val, root = read(t, v, opts())
	lockstep(find(t, root, "a"), find(t, root, "b"))
	if s := ElemStepsOf(val); s > MaxSteps+1 {
		t.Errorf("lockstep took %d seek steps, want <= MaxSteps", s)
	}

	val, root = read(t, v, opts())
	b = find(t, root, "b")
	for i := MaxElements - 1; i >= 0; i-- {
		if _, err := b.Elem(i); err != nil {
			if !errors.Is(err, ErrSteps) {
				t.Fatalf("reverse Elem(%d): %v, want ErrSteps", i, err)
			}
			if s := ElemStepsOf(val); s > MaxSteps+1 {
				t.Errorf("reverse took %d seek steps", s)
			}
			return
		}
	}
	t.Fatal("reverse reads of a MaxElements array never hit ErrSteps")
}

// randBody is a random object body of up to 6 fields of any type, nested to depth 4; elems counts
// the array and dictionary elements written.
func randBody(r *rand.Rand, depth int, elems *int) *enc {
	e := fields()
	for range r.IntN(7) {
		k := string(rune('a' + r.IntN(5)))
		n := r.IntN(4)
		t := Type(r.IntN(14))
		if depth >= 4 && (t == TObject || t == TObjectArray || t == TObjectDictionary) {
			t = TNil
		}
		switch t {
		case TInt32:
			e.i32(k, r.Int32())
		case TInt64:
			e.i64(k, r.Int64())
		case TBool:
			e.boolean(k, byte(r.IntN(3)))
		case TDouble:
			e.dbl(k, r.Float64())
		case TString:
			e.str(k, strings.Repeat("s", n))
		case TObject:
			e.obj(k, r.Uint32(), randBody(r, depth+1, elems))
		case TInt32Array:
			e.i32s(k, make([]int32, n)...)
		case TInt64Array:
			e.i64s(k, make([]int64, n)...)
		case TObjectArray:
			bodies := make([]*enc, n)
			for j := range bodies {
				bodies[j] = randBody(r, depth+1, elems)
			}
			e.objs(k, r.Uint32(), bodies...)
		case TObjectDictionary:
			pairs := make([]*enc, 2*n)
			for j := range pairs {
				pairs[j] = randBody(r, depth+1, elems)
			}
			e.dict(k, r.Uint32(), r.Uint32(), pairs...)
		case TBytes:
			e.bin(k, make([]byte, n))
		case TNil:
			e.null(k)
		case TStringArray:
			e.strs(k, make([]string, n)...)
		case TBytesArray:
			e.bins(k, make([][]byte, n)...)
		}
		if t >= TInt32Array && t <= TObjectDictionary || t >= TStringArray {
			*elems += n
		}
	}
	return e
}

// Task 2 review (carried to Task 3, Minor 1): the check counts one step per dictionary entry and
// so must Find's skip. Six dictionaries of MaxElements entries (about 9.6 MB) pass the check with
// 600,006 steps; Find of the last key must decide Unique, not run past MaxSteps and answer
// Undecided on a fully checked object.
func TestPostboxFindCountsADictionaryEntryOnce(t *testing.T) {
	empty := fields()
	pairs := make([]*enc, 2*MaxElements)
	for i := range pairs {
		pairs[i] = empty
	}
	body := fields()
	for _, k := range []string{"a", "b", "c", "d", "e", "f"} {
		body.dict(k, 1, 2, pairs...)
	}
	body.i32("z", 7)
	_, root := read(t, body.root(1), opts())
	if f := find(t, root, "z"); f.Int != 7 {
		t.Errorf("z = %d", f.Int)
	}
}

// Task 2 review (carried to Task 3, Minor 2): Opts.Sealed must be pure for the life of the Value,
// because the check and the view each ask it (ruling B11). This asserts the package's own use
// stays within that contract: a callback that answers one hash differently across calls fails
// the test, so a change that made the view ask something the check never asked would show.
func TestPostboxSealedIsAskedPurely(t *testing.T) {
	answers := map[uint32]bool{}
	calls := 0
	seal := func(h uint32) bool {
		calls++
		want := h == sealedHash
		if got, ok := answers[h]; ok && got != want {
			t.Errorf("Sealed(%#x) answered differently", h)
		}
		answers[h] = want
		return want
	}
	v := fields().obj("f", sealedHash, fields().raw("k", 0xff)).obj("n", 0x33, fields().i32("p", 1)).root(1)
	_, root := read(t, v, Opts{Budget: open(), Sealed: seal})
	if f := find(t, root, "f"); !f.Obj.Sealed {
		t.Error("f not sealed")
	}
	if f := find(t, root, "n"); f.Obj.Sealed {
		t.Error("n sealed")
	}
	if calls == 0 || len(answers) != 3 {
		t.Errorf("calls %d, hashes %d", calls, len(answers))
	}
}
