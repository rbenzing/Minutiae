package iostelegram

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// siteElems visits the first n elements of f, an object array read at the site (container, f.Key), in order: each
// element object with its state (siteTable.element in the array form, from its stored hash); it returns the array's
// count. Nothing is
// kept between two visits. An element the view cannot give (a refused charge, a seek past the step budget) stops the
// read with its error.
func siteElems(f postbox.Field, container string, s siteTable, n int, visit func(i int, el postbox.Object, state string)) (total int, err error) {
	total = f.Count
	for i := range min(total, n) {
		el, err := f.Elem(i)
		if err != nil {
			return total, err
		}
		_, st := s.element(container, f.Key, siteFormArray, el.Obj.Hash)
		visit(i, el.Obj, st)
	}
	return total, nil
}

// findTyped is the app's typed lookup of key (postbox FindTyped, design 4.6) as a field state: ok with the field for
// one copy of type t or several equal ones; absent ("" state) for none, a Nil copy alone included (NilFirst, facts.tsv
// lookup.nil); conflict for copies that differ or a Nil copy beside a value; undecided when the view cannot decide (a
// stopped or sealed object, a refused charge: a failure confined to this value). The flags are the copies FindTyped
// saw: mixed-type-key, nil-and-value, duplicate-key (copies of t that differ are duplicates too).
func findTyped(o postbox.Object, key string, t postbox.Type) (postbox.Field, string, postbox.Flag, bool) {
	f, found, err := o.FindTyped(key, t)
	return typedAnswer(f, found, err)
}

// typedAnswer is findTyped's answer for what o.FindTyped returned.
func typedAnswer(f postbox.Field, found postbox.Found, err error) (postbox.Field, string, postbox.Flag, bool) {
	fl := f.Flags & (postbox.FlagMixedTypeKey | postbox.FlagNilAndValue | postbox.FlagDuplicateKey)
	switch {
	case err != nil:
		return postbox.Field{}, fieldUndecided, fl, false
	case found == postbox.Unique || found == postbox.Agree:
		return f, "", fl, true
	case found == postbox.Absent || found == postbox.NilFirst:
		return postbox.Field{}, "", fl, false
	case found == postbox.Conflict:
		if fl&postbox.FlagNilAndValue == 0 {
			fl |= postbox.FlagDuplicateKey
		}
		return postbox.Field{}, fieldConflict, fl, false
	}
	return postbox.Field{}, fieldUndecided, fl, false // Undecided, UniquenessUndecided
}

// stageBFlagOrder names the flags a Stage B mapping states in value_flags, in the vocabulary's order.
var stageBFlagOrder = []struct {
	f    postbox.Flag
	name string
}{
	{postbox.FlagTrailingBytes, "trailing-bytes"},
	{postbox.FlagMixedTypeKey, "mixed-type-key"},
	{postbox.FlagNilAndValue, "nil-and-value"},
	{postbox.FlagDuplicateKey, "duplicate-key"},
}

// flagNames is the comma-joined names of fl, in the vocabulary's order ("" for none).
func flagNames(fl postbox.Flag) string {
	var out []string
	for _, n := range stageBFlagOrder {
		if fl&n.f != 0 {
			out = append(out, n.name)
		}
	}
	return strings.Join(out, ",")
}

// mergeFlagNames is the union of two value_flags names, in the vocabulary's order.
func mergeFlagNames(a, b string) string {
	names := strings.Split(a+","+b, ",")
	var fl postbox.Flag
	for _, n := range stageBFlagOrder {
		if slices.Contains(names, n.name) {
			fl |= n.f
		}
	}
	return flagNames(fl)
}

// keyReader reads the keys of one object onto one flat entry by the app's typed lookup: a key the view cannot give
// states <name>_state (conflict, undecided) and no value; the flags of every key read are gathered for value_flags.
type keyReader struct {
	out   map[string]any
	flags postbox.Flag
}

// get is key of type t, or false: absent states nothing, conflict and undecided state <name>_state.
func (k *keyReader) get(o postbox.Object, key string, t postbox.Type, name string) (postbox.Field, bool) {
	f, st, fl, ok := findTyped(o, key, t)
	k.flags |= fl
	if st != "" {
		k.out[name+"_state"] = st
	}
	return f, ok
}

// want is get, and <name>_state absent for a key with no copy of t (no copy, a Nil copy alone or copies of another
// type only; plan 4I6c design 6.6: an absent key is stated, never the app's default).
func (k *keyReader) want(o postbox.Object, key string, t postbox.Type, name string) (postbox.Field, bool) {
	f, st, fl, ok := findTyped(o, key, t)
	k.flags |= fl
	if !ok {
		if st == "" {
			st = fieldAbsent
		}
		k.out[name+"_state"] = st
	}
	return f, ok
}

// done states value_flags on the entry when a key read saw any.
func (k *keyReader) done() {
	if n := flagNames(k.flags); n != "" {
		k.out["value_flags"] = n
	}
}

// siteBuild maps one element read as its site's class onto its entry.
type siteBuild func(el postbox.Object, k *keyReader)

// siteList is one site-typed array of an object: present false when its key is absent (NilFirst included); else the
// entries of its first elements, its count and the digest of every entry read (state ""), or the state that bars it
// (conflict, undecided: the array key, or an element the view cannot give). flags are the copies the typed lookup of
// the array key saw (stated as <list>_value_flags).
type siteList struct {
	items   []any
	total   int
	present bool
	state   string
	digest  string
	flags   postbox.Flag
}

// siteItems reads the array key of o at the site (container, key) and builds the entries of its elements (design
// 6.3): {index, element_hash_state, ...build's keys, value_flags} for an element mapped as its site's class (match,
// unverified-rendering); {index, state, hash} with nothing of it mapped for element-hash-mismatch or no-site. Only the
// first limit entries are kept; whole reads every element (two copies of the attribute are to be compared), each
// entry past limit built, digested and dropped, so what is held stays the emitted entries.
func siteItems(o postbox.Object, container, key string, s siteTable, limit int, whole bool, build siteBuild) siteList {
	f, st, fl, ok := findTyped(o, key, postbox.TObjectArray)
	if !ok {
		return siteList{state: st, present: st != "", flags: fl}
	}
	n := limit
	if whole {
		n = f.Count
	}
	h := sha256.New()
	var items []any
	total, err := siteElems(f, container, s, n, func(i int, el postbox.Object, st string) {
		e := map[string]any{"index": int64(i)}
		if st != elemMatch && st != elemUnverified {
			e["state"], e["hash"] = st, fmt.Sprintf("0x%08x", el.Hash)
		} else {
			e["element_hash_state"] = st
			k := &keyReader{out: e}
			build(el, k)
			k.done()
		}
		// fmt prints maps in key order, so two entries print alike exactly when they state the same
		p := fmt.Sprint(e)
		_, _ = h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(p))))
		_, _ = h.Write([]byte(p))
		if i < limit {
			items = append(items, e)
		}
	})
	if err != nil {
		return siteList{state: fieldUndecided, present: true, flags: fl}
	}
	return siteList{items: items, total: total, present: true, flags: fl, digest: fmt.Sprintf("%d:%x", total, h.Sum(nil))}
}

// put states raw.<key>_total (0 included), raw.<key> (the first limit entries) when there is any and
// raw.<key>_truncated past limit, for a list that is present.
func (l siteList) put(raw map[string]any, key string, limit int) {
	if !l.present {
		return
	}
	raw[key+"_total"] = int64(l.total)
	if len(l.items) > 0 {
		raw[key] = l.items[:min(len(l.items), limit)]
	}
	if l.total > limit {
		raw[key+"_truncated"] = true
	}
}

// listFlags gathers the flags of the array keys of a raw list over every copy read and states them as
// raw.<list>_value_flags when there is any (beside a list or its state alike).
type listFlags map[string]postbox.Flag

// put states each list's flags.
func (lf listFlags) put(raw map[string]any) {
	for name, fl := range lf {
		if n := flagNames(fl); n != "" {
			raw[name+"_value_flags"] = n
		}
	}
}

// siteAttrs maps every decoded attribute of class with build, never picking a copy (the 4I6 fix round 1 I4 rule):
// build gives a copy's value, its digest and the state that bars it; whole asks it to read every element, there being
// two or more decoded copies to compare. The answer is the first value, or the state that bars every value: undecided
// when an attribute of class was not decoded, else the first state a build gives (conflict, undecided), else conflict
// when two digests differ. Every decoded copy is built (its array keys' flags are stated whatever the answer). ok is
// false when the entry holds no attribute of class.
func siteAttrs[V any](attrs []item, class string, build func(o postbox.Object, whole bool) (v V, digest, bad string)) (v V, state string, ok bool) {
	decoded, undecoded := 0, false
	for _, it := range attrs {
		if it.Class == class {
			ok = true
			if it.State == stateDecoded {
				decoded++
			} else {
				undecoded = true
			}
		}
	}
	compare := decoded > 1 && !undecoded
	var first, bad string
	n, differ := 0, false
	for _, it := range attrs {
		if it.Class != class || it.State != stateDecoded {
			continue
		}
		got, d, b := build(it.Obj, compare && bad == "")
		switch {
		case b != "":
			if bad == "" {
				bad = b
			}
		case n == 0:
			v, first = got, d
		case d != first:
			differ = true
		}
		if b == "" {
			n++
		}
	}
	var none V
	switch {
	case undecoded:
		return none, fieldUndecided, ok
	case bad != "":
		return none, bad, ok
	case differ:
		return none, fieldConflict, ok
	}
	return v, "", ok
}

// siteField is the object at key of o, read at the field site (container, key) (design 6.5): the app decodes it through
// a closure that builds the site's class whatever hash the field stores, so it is typed by its site and its stored hash
// is compared with the site's class, never trusted alone. The key is read through k.want (conflict and undecided state
// <name>_state, the flags gather in k; absent, or a copy of another type, is <name>_state absent). The stored hash
// against s.element in the field form: match and unverified-rendering state <name>_hash_state and give the object;
// element-hash-mismatch and no-site (no field row at the site: never mapped) state <name>_state and give nothing.
func siteField(o postbox.Object, container, key string, s siteTable, k *keyReader, name string) (postbox.Object, bool) {
	f, ok := k.want(o, key, postbox.TObject, name)
	if !ok {
		return postbox.Object{}, false
	}
	_, st := s.element(container, key, siteFormField, f.Obj.Hash)
	switch st {
	case elemMatch, elemUnverified:
		k.out[name+"_hash_state"] = st
		return f.Obj, true
	}
	k.out[name+"_state"] = st
	return postbox.Object{}, false
}
