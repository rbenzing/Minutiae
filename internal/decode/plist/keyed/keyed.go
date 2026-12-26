// Package keyed reads NSKeyedArchiver archives along fixed paths through the decoded document instead of resolving all of
// it: plist.Unarchive refuses a dictionary whose keys are objects, which applications do store, and a path of fixed length
// cannot loop or expand.
package keyed

import (
	"errors"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/plist"
)

// The states of an archive that did not give everything.
const (
	StateUndecodable = "undecodable"    // not an archive
	StateBudget      = "budget"         // the host refused the memory: says nothing about the data
	StateOtherClass  = "unexpected"     // an archive of another class
	StateDamaged     = "partly-decoded" // what was read is there, something else in it could not be read
)

// meter is a plist.Budget that charges the host's view and remembers what is held, so that all of it is given back when
// the facts are copied out.
type meter struct {
	b   plist.Budget
	net int64
}

func (m *meter) Alloc(n int64) error {
	if err := m.b.Alloc(n); err != nil {
		return err
	}
	m.net += n
	return nil
}

func (m *meter) Free(n int64) {
	m.net -= n
	m.b.Free(n)
}

// Archive is a decoded archive.
type Archive struct {
	m    *meter
	objs []any

	// Damaged says that a part that should be there could not be read.
	Damaged bool
}

// Object is an instance of a class; Class is its name without the module.
type Object struct {
	Class string
	F     map[string]any
}

// Read decodes blob and gives its root to f, which says whether the root is what it expects.
func Read(blob []byte, bud plist.Budget, f func(a *Archive, root any) bool) (state string) {
	a := &Archive{m: &meter{b: bud}}
	defer func() { a.m.Free(a.m.net) }()
	v, rep, err := plist.DecodeReport(blob, a.m)
	if err != nil {
		if errors.Is(err, plist.ErrNoBudget) {
			return StateBudget
		}
		return StateUndecodable
	}
	doc, _ := v.(map[string]any)
	top, _ := doc["$top"].(map[string]any)
	root, isRoot := top["root"].(plist.UID)
	objs, isObjs := doc["$objects"].([]any)
	if doc["$archiver"] != "NSKeyedArchiver" || !isRoot || !isObjs {
		return StateUndecodable
	}
	a.objs, a.Damaged = objs, rep.DuplicateKeys > 0
	ok := f(a, a.Get(root))
	switch {
	case a.Damaged:
		return StateDamaged
	case !ok:
		return StateOtherClass
	}
	return ""
}

// Alloc charges n bytes to the budget until Read returns.
func (a *Archive) Alloc(n int64) error { return a.m.Alloc(n) }

// Get is the value v stands for: a plain value, an object, or nil for none. A reference to nothing is damage.
func (a *Archive) Get(v any) any {
	uid, ok := v.(plist.UID)
	if !ok {
		return v
	}
	if uid == 0 { // $null
		return nil
	}
	if uint64(uid) >= uint64(len(a.objs)) {
		a.Damaged = true
		return nil
	}
	f, ok := a.objs[uid].(map[string]any)
	if !ok {
		return a.objs[uid]
	}
	cu, _ := f["$class"].(plist.UID)
	if uint64(cu) >= uint64(len(a.objs)) {
		a.Damaged = true
		return nil
	}
	rec, _ := a.objs[cu].(map[string]any)
	name, _ := rec["$classname"].(string)
	if name == "" {
		a.Damaged = true
		return nil
	}
	return Object{Class: name[strings.LastIndexByte(name, '.')+1:], F: f}
}

// Object is Get for an instance of one of the classes; another value than none is damage.
func (a *Archive) Object(v any, classes ...string) (Object, bool) {
	v = a.Get(v)
	o, ok := v.(Object)
	if ok && slices.Contains(classes, o.Class) {
		return o, true
	}
	a.Damaged = a.Damaged || v != nil
	return Object{}, false
}

// Text is a string, "" for none.
func (a *Archive) Text(v any) string {
	switch x := a.Get(v).(type) {
	case nil:
		return ""
	case string:
		return x
	case Object:
		if x.Class == "NSString" || x.Class == "NSMutableString" {
			if s, ok := a.Get(x.F["NS.string"]).(string); ok {
				return s
			}
		}
	}
	a.Damaged = true // also a text with half a character pair, which has no form that is not altered
	return ""
}

// Data is a byte string, nil for none.
func (a *Archive) Data(v any) []byte {
	switch x := a.Get(v).(type) {
	case nil:
		return nil
	case []byte:
		return x
	case Object:
		if x.Class == "NSData" || x.Class == "NSMutableData" {
			if b, ok := a.Get(x.F["NS.data"]).([]byte); ok {
				return b
			}
		}
	}
	a.Damaged = true
	return nil
}

// Num is a number, or a truth value as 0 or 1; ok is false when there is none.
func (a *Archive) Num(v any) (int64, bool) {
	switch x := a.Get(v).(type) {
	case nil:
		return 0, false
	case int64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	a.Damaged = true // also a number above the largest signed one: none of the values read here can be
	return 0, false
}

// Flag is a truth value, false for none.
func (a *Archive) Flag(v any) bool {
	n, _ := a.Num(v)
	return n != 0
}

// Items are the entries of an array or a set.
func (a *Archive) Items(v any) []any {
	list, _ := a.List(v)
	return list
}

// List is Items that also says whether v is one: an empty list is not a list that cannot be read.
func (a *Archive) List(v any) ([]any, bool) {
	o, ok := a.Object(v, "NSArray", "NSMutableArray", "NSSet", "NSMutableSet", "NSOrderedSet")
	if !ok {
		a.Damaged = true
		return nil, false
	}
	list, ok := o.F["NS.objects"].([]any)
	a.Damaged = a.Damaged || !ok
	return list, ok
}

// Refs is the array o holds itself under key.
func (a *Archive) Refs(o Object, key string) []any {
	list, ok := o.F[key].([]any)
	a.Damaged = a.Damaged || !ok
	return list
}

// Pairs are the keys and values of a dictionary.
func (a *Archive) Pairs(o Object) (keys, vals []any) {
	keys, vals = a.Refs(o, "NS.keys"), a.Refs(o, "NS.objects")
	if len(keys) != len(vals) {
		a.Damaged = true
		return nil, nil
	}
	return keys, vals
}

// Date is an NSDate in seconds since 2001-01-01; ok is false when there is none.
func (a *Archive) Date(v any) (sec float64, ok bool) {
	if v = a.Get(v); v == nil {
		return 0, false
	}
	if o, isObj := v.(Object); isObj && o.Class == "NSDate" {
		switch x := a.Get(o.F["NS.time"]).(type) {
		case float64:
			return x, true
		case int64:
			return float64(x), true
		}
	}
	a.Damaged = true
	return 0, false
}
