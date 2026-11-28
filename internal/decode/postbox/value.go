package postbox

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
)

// Type is a PostboxEncoder value type (design section 4.5; PB/Coding.swift:264-279).
type Type uint8

// The 14 value types in wire order.
const (
	TInt32 Type = iota
	TInt64
	TBool
	TDouble
	TString
	TObject
	TInt32Array
	TInt64Array
	TObjectArray
	TObjectDictionary
	TBytes
	TNil
	TStringArray
	TBytesArray
)

// typeNames are the 14 names of the plan's facts (keys.tsv, plan P3), in wire order.
var typeNames = [...]string{
	"int32", "int64", "bool", "double", "string", "object", "int32array", "int64array",
	"objectarray", "objectdict", "bytes", "nil", "stringarray", "bytesarray",
}

// String is the type's name in the plan's facts; a byte above 13 is "type(N)".
func (t Type) String() string {
	if int(t) < len(typeNames) {
		return typeNames[t]
	}
	return "type(" + strconv.Itoa(int(t)) + ")"
}

// Flag is a fact about a field or object, never an error.
type Flag uint16

// Flags (design section 7).
const (
	// FlagDuplicateKey: the key occurs more than once in its object and every copy is
	// byte-equal (Agree); copies that differ are Conflict and return no value.
	FlagDuplicateKey Flag = 1 << iota
	// FlagBoolNonBinary: a Bool byte other than 0 or 1; Bool is true and Int holds the byte.
	FlagBoolNonBinary
	// FlagEmptyKey: the field's key is empty.
	FlagEmptyKey
	// FlagTrailingBytes: bytes follow the root field (on the root Object).
	FlagTrailingBytes
	// FlagEntryTailUnknown: bytes follow the custom tags of a message entry (on Entry.EFlags).
	FlagEntryTailUnknown
	// FlagMixedTypeKey: FindTyped passed a copy of the key whose type is neither the type asked
	// for nor Nil; the app's typed read skips such a copy (design section 4.6), so FindTyped
	// ignores it and states it.
	FlagMixedTypeKey
	// FlagNilAndValue: the key has a Nil copy and a copy of the type asked for; which one the
	// app reads depends on its cursor, so FindTyped returns Conflict (ruling A3).
	FlagNilAndValue
	// FlagDuplicateNamespace: a read-state namespace occurs twice in one t14 value (on
	// ReadStates.Flags).
	FlagDuplicateNamespace
)

// Opts carries the caller's budget, charged for every returned Field, and the seal: an object
// whose hash Sealed reports true is never walked (ruling B11). Sealed may be nil. Sealed must be
// pure for the life of the Value (the same hash always gets the same answer): the check asks it
// to decide what to walk and the view asks it again to decide what to expose, so a callback that
// changed its answer could expose a body the check never walked. Callers must pass a lookup in a fixed set (never state that changes while a Value is live).
type Opts struct {
	Budget Budget
	Sealed func(hash uint32) bool
}

// Found is the state of a key in an object (plan P5, ruling Q13).
type Found uint8

// Found states.
const (
	// Absent: the whole object was checked and holds no field with the key.
	Absent Found = iota
	// Unique: exactly one field with the key among the fields the view covers.
	Unique
	// Agree: two or more copies, every one byte-equal (type and value); the first is returned
	// with FlagDuplicateKey.
	Agree
	// Conflict: two or more copies that differ; no value is returned.
	Conflict
	// Undecided: the key is not among the fields the view covers, and the view does not cover
	// the whole object (the check stopped inside it), or the object is sealed.
	Undecided
	// UniquenessUndecided: the view does not cover the whole object (the check stopped inside
	// it) and the copies of the key it covers are one, or several byte-equal: a differing copy
	// may lie past the stop, so whether the key is unique is undecided (ledger ruling T2c1). No
	// value is returned and nothing is charged; a caller maps it as a conflict-undecided state.
	// Copies that differ before the stop are Conflict.
	UniquenessUndecided
	// NilFirst: FindTyped found a Nil copy of the key and no copy of the type asked for: the app's
	// typed lookup ends on the Nil copy as absent (PB/Coding.swift:979-981, facts.tsv lookup.nil).
	// No value is returned and nothing is charged. Find never returns it.
	NilFirst
)

var foundNames = [...]string{"absent", "unique", "agree", "conflict", "undecided", "uniqueness-undecided", "nil-first"}

// String names the state.
func (f Found) String() string {
	if int(f) < len(foundNames) {
		return foundNames[f]
	}
	return "found(" + strconv.Itoa(int(f)) + ")"
}

// Value is one checked value: the input, the caller's budget and seal, where the check stopped
// and what the returned Fields charged. It is not safe for concurrent use.
type Value struct {
	buf    []byte
	budget Budget
	sealed func(uint32) bool
	stop   int // the offset where the check stopped; len(buf) when it passed
	steps  int
	// seekSteps counts the element skips of Elem's seeks over the Value's life (at most MaxSteps).
	seekSteps int
	charged   int64
	cur       cursor
}

// cursor remembers where the last element Elem read begins, so reading an array in order costs
// one element skip per element; it is one position for the whole Value, not per object.
type cursor struct{ vo, idx, off int }

// Object is a view of one checked object. Fields are produced only by Find. A sealed object
// holds its hash and body length only and references nothing of its body. The field order is
// chosen for size (48 bytes on 64-bit).
type Object struct {
	Path   string
	Len    int // the body length
	v      *Value
	Hash   uint32
	body   int32 // offset of the body in the value
	Flags  Flag
	Sealed bool
}

// Field is one field (from Find) or array element (from Elem). Bytes is a sub-slice of the
// value with cap == len (String, Bytes and their elements); Int holds Int32, Int64 and the Bool
// byte; Count is an array's or dictionary's element count; Offset is where the field (its key
// length byte) or element begins. The field order is chosen for size (152 bytes on 64-bit).
type Field struct {
	Key    string
	Path   string
	Bytes  []byte
	Obj    Object
	Int    int64
	Float  float64
	Count  int
	Offset int
	v      *Value // set on an array or dictionary field, for Elem
	vo     int32  // offset of the array's count
	Type   Type
	Bool   bool
	Flags  Flag
}

// fixedSize is the size of the fixed-size values (0 for the others).
func fixedSize(t Type) int {
	switch t {
	case TInt32:
		return 4
	case TInt64, TDouble:
		return 8
	case TBool:
		return 1
	}
	return 0
}

// minElem is the smallest encoded element of an array or dictionary type.
func minElem(t Type) int {
	switch t {
	case TInt32Array, TStringArray, TBytesArray:
		return 4
	case TInt64Array, TObjectArray:
		return 8
	case TObjectDictionary:
		return 16
	}
	return 0
}

func i32(b []byte, off int) int32 { return int32(binary.LittleEndian.Uint32(b[off:])) } //nolint:gosec // G115: the wire int32

// need is ErrTruncated when fewer than n bytes lie in [off, end).
func need(off, end, n int) *Error {
	if end-off < n {
		return &Error{Err: ErrTruncated, Offset: off, Declared: int64(n), Remaining: int64(end - off)}
	}
	return nil
}

// readLen reads the int32 length at off and checks the bytes it declares against end.
func readLen(b []byte, off, end int) (int, *Error) {
	if e := need(off, end, 4); e != nil {
		return 0, e
	}
	n := i32(b, off)
	if n < 0 {
		return 0, &Error{Err: ErrNegativeLength, Offset: off}
	}
	if rem := end - off - 4; int(n) > rem {
		return 0, &Error{Err: ErrTruncated, Offset: off, Declared: int64(n), Remaining: int64(rem)}
	}
	return int(n), nil
}

// readCount reads the int32 count at off: refused above MaxElements or when its elements at
// their minimum size min cannot fit before end, before any element is read.
func readCount(b []byte, off, end, minSize int) (int, *Error) {
	if e := need(off, end, 4); e != nil {
		return 0, e
	}
	n := i32(b, off)
	if n < 0 {
		return 0, &Error{Err: ErrNegativeLength, Offset: off}
	}
	if rem := end - off - 4; n > MaxElements || int64(n)*int64(minSize) > int64(rem) {
		return 0, &Error{Err: ErrCount, Offset: off, Declared: int64(n), Remaining: int64(rem)}
	}
	return int(n), nil
}

// join prefixes a path component to the path below it: "a" and "x" give "a.x", "a" and "[3]"
// give "a[3]".
func join(comp, rest string) string {
	switch {
	case rest == "":
		return comp
	case rest[0] == '[':
		return comp + rest
	}
	return comp + "." + rest
}

func index(i int) string { return "[" + strconv.Itoa(i) + "]" }

// checker is the one walk of ReadRoot: it checks every bound and counts steps; it materialises
// nothing and remembers nothing per object. Paths are built only on the way out of an error.
type checker struct {
	b      []byte
	sealed func(uint32) bool
	steps  int
}

func (c *checker) step(off int) *Error {
	c.steps++
	if c.steps > MaxSteps {
		return &Error{Err: ErrSteps, Offset: off}
	}
	return nil
}

// body checks the fields of an object body in [off, end) at depth.
func (c *checker) body(off, end, depth int) *Error {
	for n := 1; off < end; n++ {
		if n > MaxFields {
			return &Error{Err: ErrCount, Offset: off}
		}
		if e := c.step(off); e != nil {
			return e
		}
		kl := int(c.b[off])
		if kl >= 0x80 {
			return &Error{Err: ErrBadKeyLength, Offset: off}
		}
		if e := need(off, end, kl+2); e != nil {
			return e
		}
		to := off + 1 + kl
		if t := c.b[to]; t > byte(TBytesArray) {
			return &Error{Err: ErrBadType, Offset: to}
		}
		next, e := c.value(Type(c.b[to]), to+1, end, depth)
		if e != nil {
			e.Path = join(string(c.b[off+1:to]), e.Path)
			return e
		}
		off = next
	}
	return nil
}

// object checks the object at off (hash, body length, body) whose bytes end by end, at depth;
// a sealed object is checked for its length only.
func (c *checker) object(off, end, depth int) (int, *Error) {
	if e := need(off, end, 8); e != nil {
		return 0, e
	}
	n, e := readLen(c.b, off+4, end)
	if e != nil {
		return 0, e
	}
	next := off + 8 + n
	if c.sealed != nil && c.sealed(binary.LittleEndian.Uint32(c.b[off:])) {
		return next, nil
	}
	if depth > MaxDepth {
		return 0, &Error{Err: ErrDepth, Offset: off}
	}
	return next, c.body(off+8, next, depth)
}

// value checks one value of type t at off within end; the depth is the enclosing object's.
func (c *checker) value(t Type, off, end, depth int) (int, *Error) {
	switch t {
	case TInt32, TInt64, TBool, TDouble:
		n := fixedSize(t)
		return off + n, need(off, end, n)
	case TNil:
		return off, nil
	case TString, TBytes:
		n, e := readLen(c.b, off, end)
		return off + 4 + n, e
	case TObject:
		return c.object(off, end, depth+1)
	case TInt32Array, TInt64Array:
		size := minElem(t)
		n, e := readCount(c.b, off, end, size)
		return off + 4 + n*size, e
	}
	n, e := readCount(c.b, off, end, minElem(t))
	if e != nil {
		return 0, e
	}
	p := off + 4
	for i := range n {
		if e := c.step(p); e != nil {
			e.Path = index(i)
			return 0, e
		}
		switch t {
		case TObjectArray:
			p, e = c.object(p, end, depth+1)
			if e != nil {
				e.Path = join(index(i), e.Path)
			}
		case TObjectDictionary:
			if p, e = c.object(p, end, depth+1); e != nil {
				e.Path = join(index(i)+":key", e.Path)
				break
			}
			if p, e = c.object(p, end, depth+1); e != nil {
				e.Path = join(index(i)+":value", e.Path)
			}
		default: // TStringArray, TBytesArray
			var m int
			m, e = readLen(c.b, p, end)
			p += 4 + m
			if e != nil {
				e.Path = index(i)
			}
		}
		if e != nil {
			return 0, e
		}
	}
	return p, nil
}

// ReadRoot checks the stored value v whole, once (design section 7, plan P5): the root must be
// the field "_" of type Object; every length, count, type byte, depth and step bound is checked
// and nothing is materialised. On a check error the Value and the root Object are still
// returned (when the root's header was read): the view covers the fields wholly before the stop.
// A recovered panic is ErrInternal.
func ReadRoot(v []byte, o Opts) (val *Value, root Object, err error) {
	if len(v) > MaxValue {
		return nil, Object{}, &Error{Err: ErrTooLarge}
	}
	if o.Budget == nil {
		return nil, Object{}, &Error{Err: ErrNoBudget}
	}
	defer func() {
		if r := recover(); r != nil {
			val, root, err = nil, Object{}, &Error{Err: ErrInternal}
		}
	}()
	if e := need(0, len(v), 3); e != nil {
		e.Path = "_"
		return nil, Object{}, e
	}
	if v[0] != 1 || v[1] != '_' || v[2] != byte(TObject) {
		return nil, Object{}, &Error{Err: ErrRoot, Path: "_"}
	}
	e := need(3, len(v), 8)
	var n int
	if e == nil {
		n, e = readLen(v, 7, len(v))
	}
	if e != nil {
		e.Path = "_"
		return nil, Object{}, e
	}
	val = &Value{buf: v, budget: o.Budget, sealed: o.Sealed, stop: len(v), cur: cursor{vo: -1}}
	root = Object{Path: "_", Len: n, Hash: binary.LittleEndian.Uint32(v[3:])}
	if 11+n < len(v) {
		root.Flags |= FlagTrailingBytes
	}
	if o.Sealed != nil && o.Sealed(root.Hash) {
		root.Sealed = true
		return val, root, nil
	}
	root.v, root.body = val, 11
	c := checker{b: v, sealed: o.Sealed}
	e = c.body(11, 11+n, 1)
	val.steps = c.steps
	if e != nil {
		val.stop = e.Offset
		e.Path = join("_", e.Path)
		return val, root, e
	}
	return val, root, nil
}

// Charged is what the Fields returned so far charged to the budget and Release has not freed.
func (v *Value) Charged() int64 {
	if v == nil {
		return 0
	}
	return v.charged
}

// Release frees exactly Charged() to the budget. Fields returned before stay readable, but
// their memory is no longer accounted.
func (v *Value) Release() {
	if v == nil || v.charged == 0 {
		return
	}
	v.budget.Free(v.charged)
	v.charged = 0
}

// charge charges one Field of path to the budget; a refusal is ErrNoBudget at off.
func (v *Value) charge(path string, off int) *Error {
	cost := FieldOverhead + int64(len(path))
	if v.budget.Alloc(cost) != nil {
		return &Error{Err: ErrNoBudget, Offset: off, Path: path}
	}
	v.charged += cost
	return nil
}

// object is the view of the checked object at off: a sealed one references nothing of its body.
func (v *Value) object(off int, path string) Object {
	o := Object{Path: path, Len: int(i32(v.buf, off+4)), Hash: binary.LittleEndian.Uint32(v.buf[off:])}
	if v.sealed != nil && v.sealed(o.Hash) {
		o.Sealed = true
		return o
	}
	o.v, o.body = v, int32(off+8) //nolint:gosec // G115: an offset below MaxValue
	return o
}

// fill sets f's value from the checked value of type f.Type at vo, ending at end.
func (v *Value) fill(f *Field, vo, end int) {
	b := v.buf
	switch f.Type {
	case TInt32:
		f.Int = int64(i32(b, vo))
	case TInt64:
		f.Int = int64(binary.LittleEndian.Uint64(b[vo:])) //nolint:gosec // G115: the wire int64
	case TBool:
		f.Int = int64(b[vo])
		f.Bool = b[vo] != 0
		if b[vo] > 1 {
			f.Flags |= FlagBoolNonBinary
		}
	case TDouble:
		f.Float = math.Float64frombits(binary.LittleEndian.Uint64(b[vo:]))
	case TString, TBytes:
		f.Bytes = b[vo+4 : end : end]
	case TObject:
		f.Obj = v.object(vo, f.Path)
	case TInt32Array, TInt64Array, TObjectArray, TObjectDictionary, TStringArray, TBytesArray:
		f.Count = int(i32(b, vo))
		f.v, f.vo = v, int32(vo) //nolint:gosec // G115: an offset below MaxValue
	}
}

// skipObject skips the object at off without walking its body.
func skipObject(b []byte, off, limit int) (int, bool) {
	if limit-off < 8 {
		return 0, false
	}
	n, e := readLen(b, off+4, limit)
	return off + 8 + n, e == nil
}

// skip skips one value of type t at off, every read bounded by limit; steps counts the elements
// it passes. It never walks an object body.
func skip(b []byte, t Type, off, limit int, steps *int) (int, bool) {
	switch t {
	case TInt32, TInt64, TBool, TDouble:
		n := fixedSize(t)
		return off + n, limit-off >= n
	case TNil:
		return off, true
	case TString, TBytes:
		n, e := readLen(b, off, limit)
		return off + 4 + n, e == nil
	case TObject:
		return skipObject(b, off, limit)
	case TInt32Array, TInt64Array:
		n, e := readCount(b, off, limit, minElem(t))
		return off + 4 + n*minElem(t), e == nil
	case TObjectArray, TObjectDictionary, TStringArray, TBytesArray:
	default:
		return 0, false
	}
	n, e := readCount(b, off, limit, minElem(t))
	if e != nil {
		return 0, false
	}
	p := off + 4
	for range n {
		// One step per element, a dictionary entry (key and value) being one, as the check counts.
		if *steps++; *steps > MaxSteps {
			return 0, false
		}
		var ok bool
		switch t {
		case TStringArray, TBytesArray:
			var m int
			m, e = readLen(b, p, limit)
			p, ok = p+4+m, e == nil
		case TObjectDictionary:
			if p, ok = skipObject(b, p, limit); ok {
				p, ok = skipObject(b, p, limit)
			}
		default:
			p, ok = skipObject(b, p, limit)
		}
		if !ok {
			return 0, false
		}
	}
	return p, true
}

// Find looks key up among the object's fields by rescanning their headers (plan P5): Absent,
// Unique, Agree (FlagDuplicateKey, the first copy returned), Conflict (no value), Undecided
// (the key is not among the fields wholly before the check's stop, and the object is not wholly
// before it; or the object is sealed or the zero Object) or UniquenessUndecided (the key is
// among them, its copies there agree, but the object is not wholly before the stop, so a
// differing copy may follow: no value, ledger ruling T2c1). A Unique or Agree field is charged
// FieldOverhead and its path's length; the error is ErrNoBudget on a refusal (or ErrInternal for
// a recovered panic, never expected).
func (o Object) Find(key string) (f Field, st Found, err error) {
	v := o.v
	if v == nil || o.Sealed {
		return Field{}, Undecided, nil
	}
	defer func() {
		if r := recover(); r != nil {
			f, st, err = Field{}, Undecided, &Error{Err: ErrInternal, Offset: int(o.body), Path: o.Path}
		}
	}()
	b := v.buf
	first, firstTo, firstEnd, copies := -1, 0, 0, 0
	conflict := false
	cut := o.scan(key, func(off, to, next int) {
		copies++
		if first < 0 {
			first, firstTo, firstEnd = off, to, next
		} else if !bytes.Equal(b[firstTo:firstEnd], b[to:next]) {
			conflict = true
		}
	})
	switch {
	case conflict:
		return Field{}, Conflict, nil
	case copies == 0 && cut:
		return Field{}, Undecided, nil
	case copies == 0:
		return Field{}, Absent, nil
	case cut:
		return Field{}, UniquenessUndecided, nil
	}
	return v.found(o.Path+"."+key, key, first, firstTo, firstEnd, copies)
}

// scan rescans the object's field headers (the object is not sealed and not the zero Object),
// calling visit with the field offset, the type byte's offset and the value's end for every
// field whose key is key. It reports whether the view stopped before the object's end (the
// check stopped inside it, or MaxSteps was passed).
func (o Object) scan(key string, visit func(off, to, next int)) (cut bool) {
	v := o.v
	b := v.buf
	start := int(o.body)
	end := start + o.Len
	limit := min(end, v.stop)
	steps := 0
	for off := start; off < end; {
		steps++
		if off >= limit || steps > MaxSteps {
			return true
		}
		kl := int(b[off])
		if kl >= 0x80 || limit-off < kl+2 {
			return true
		}
		to := off + 1 + kl
		next, ok := skip(b, Type(b[to]), to+1, limit, &steps)
		if !ok {
			return true
		}
		if kl == len(key) && string(b[off+1:to]) == key {
			visit(off, to, next)
		}
		off = next
	}
	return false
}

// found charges and fills the field at off (type byte at to, value ending at end) of copies
// equal copies: Unique for one, Agree with FlagDuplicateKey for more. A refusal is ErrNoBudget.
func (v *Value) found(path, key string, off, to, end, copies int) (Field, Found, error) {
	if e := v.charge(path, off); e != nil {
		return Field{}, Undecided, e
	}
	f := Field{Key: key, Path: path, Offset: off, Type: Type(v.buf[to])}
	v.fill(&f, to+1, end)
	if key == "" {
		f.Flags |= FlagEmptyKey
	}
	if copies > 1 {
		f.Flags |= FlagDuplicateKey
		return f, Agree, nil
	}
	return f, Unique, nil
}

// Elem reads element i of an Int32Array, Int64Array, ObjectArray, StringArray or BytesArray
// field (the element's Type is TInt32, TInt64, TObject, TString or TBytes; Offset is where it
// begins). It is charged FieldOverhead and its path's length (ErrNoBudget on a refusal).
// Dictionaries are checked and sealed but not exposed in Stage A: Elem of a dictionary, of a
// field that is not an array, or out of range is ErrInternal. Reading an array in order costs
// one element skip per element; skips count against MaxSteps per Value, and a read that would
// pass it is ErrSteps (see seek).
func (f Field) Elem(i int) (e Field, err error) {
	v := f.v
	misuse := &Error{Err: ErrInternal, Offset: f.Offset, Path: f.Path}
	if v == nil || f.Type == TObjectDictionary {
		return Field{}, misuse
	}
	defer func() {
		if r := recover(); r != nil {
			e, err = Field{}, misuse
		}
	}()
	b := v.buf
	vo := int(f.vo)
	if i < 0 || i >= int(i32(b, vo)) {
		return Field{}, misuse
	}
	var off, end int
	var et Type
	switch f.Type {
	case TInt32Array:
		off, et = vo+4+4*i, TInt32
	case TInt64Array:
		off, et = vo+4+8*i, TInt64
	case TObjectArray, TStringArray, TBytesArray:
		var se *Error
		if off, se = v.seek(f.Type, vo, i, f.Path); se != nil {
			return Field{}, se
		}
		switch f.Type {
		case TObjectArray:
			et = TObject
		case TStringArray:
			et = TString
		default:
			et = TBytes
		}
		if et != TObject {
			end = off + 4 + int(i32(b, off))
		}
	default:
		return Field{}, misuse
	}
	path := f.Path + index(i)
	if ce := v.charge(path, off); ce != nil {
		return Field{}, ce
	}
	e = Field{Path: path, Offset: off, Type: et}
	v.fill(&e, off, end)
	return e, nil
}

// seek is the offset of element i of the checked ObjectArray, StringArray or BytesArray whose
// count is at vo, starting from the cursor when it lies at or before i in the same array. Every
// element skipped is one step of the Value's seek budget (MaxSteps for the Value's life, Task 2
// review I3): once spent, a seek that must skip is ErrSteps at the element it reached, path
// path plus its index, so reads out of order (two arrays in lockstep, one in reverse) stay
// bounded.
func (v *Value) seek(t Type, vo, i int, path string) (int, *Error) {
	idx, off := 0, vo+4
	if v.cur.vo == vo && v.cur.idx <= i {
		idx, off = v.cur.idx, v.cur.off
	}
	for ; idx < i; idx++ {
		if v.seekSteps >= MaxSteps {
			v.cur = cursor{vo: vo, idx: idx, off: off}
			return 0, &Error{Err: ErrSteps, Offset: off, Path: path + index(idx)}
		}
		v.seekSteps++
		if t == TObjectArray {
			off += 8 + int(i32(v.buf, off+4))
		} else {
			off += 4 + int(i32(v.buf, off))
		}
	}
	v.cur = cursor{vo: vo, idx: i, off: off}
	return off, nil
}
