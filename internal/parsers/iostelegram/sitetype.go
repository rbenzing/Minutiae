package iostelegram

import (
	"fmt"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// siteElems reads the elements of f, an object array read at the site (container, f.Key): the first limit element
// objects, each with its state (siteTable.element, from its stored hash), and the array's count. An element the view
// cannot give (a refused charge, a seek past the step budget) stops the read with its error.
func siteElems(f postbox.Field, container string, s siteTable, limit int) (elems []postbox.Object, states []string, total int, err error) {
	total = f.Count
	for i := range min(total, limit) {
		el, err := f.Elem(i)
		if err != nil {
			return nil, nil, total, err
		}
		_, st := s.element(container, f.Key, el.Obj.Hash)
		elems, states = append(elems, el.Obj), append(states, st)
	}
	return elems, states, total, nil
}

// findTyped is the app's typed lookup of key (postbox FindTyped, design 4.6) as a field state: ok with the field for
// one copy of type t or several equal ones; absent ("" state) for none, a Nil copy alone included (NilFirst, facts.tsv
// lookup.nil); conflict for copies that differ or a Nil copy beside a value; undecided when the view cannot decide (a
// stopped or sealed object, a refused charge: a failure confined to this value). The flags are the copies FindTyped
// saw: mixed-type-key, nil-and-value, duplicate-key (copies of t that differ are duplicates too).
func findTyped(o postbox.Object, key string, t postbox.Type) (postbox.Field, string, postbox.Flag, bool) {
	f, found, err := o.FindTyped(key, t)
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

// done states value_flags on the entry when a key read saw any.
func (k *keyReader) done() {
	if n := flagNames(k.flags); n != "" {
		k.out["value_flags"] = n
	}
}

// siteBuild maps one element read as its site's class onto its entry.
type siteBuild func(el postbox.Object, k *keyReader)

// siteList is one site-typed array of an object: present false when its key is absent (NilFirst included); else the
// entries of its first elements and its count (state ""), or the state that bars it (conflict, undecided: the array
// key, or an element the view cannot give).
type siteList struct {
	items   []any
	total   int
	present bool
	state   string
}

// siteItems reads the array key of o at the site (container, key) and builds the entries of its first limit elements
// (design 6.3): {index, element_hash_state, ...build's keys, value_flags} for an element mapped as its site's class
// (match, unverified-rendering); {index, state, hash} with nothing of it mapped for element-hash-mismatch or no-site.
func siteItems(o postbox.Object, container, key string, s siteTable, limit int, build siteBuild) siteList {
	f, st, _, ok := findTyped(o, key, postbox.TObjectArray)
	if !ok {
		return siteList{state: st, present: st != ""}
	}
	elems, states, total, err := siteElems(f, container, s, limit)
	if err != nil {
		return siteList{state: fieldUndecided, present: true}
	}
	items := make([]any, 0, len(elems))
	for i, el := range elems {
		e := map[string]any{"index": int64(i)}
		if st := states[i]; st != elemMatch && st != elemUnverified {
			e["state"], e["hash"] = st, fmt.Sprintf("0x%08x", el.Hash)
			items = append(items, e)
			continue
		}
		e["element_hash_state"] = states[i]
		k := &keyReader{out: e}
		build(el, k)
		k.done()
		items = append(items, e)
	}
	return siteList{items: items, total: total, present: true}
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

// listLimit is how many elements of a list are read: limit, or every one when two attributes are compared (whole).
func listLimit(whole bool, limit int) int {
	if whole {
		return postbox.MaxElements
	}
	return limit
}

// siteAttrs maps the decoded attributes of class with build (whole: read every element, there being two or more to
// compare), never picking a copy (the 4I6 fix round 1 I4 rule): the first value, or the state that bars every value:
// undecided when an attribute of class was not decoded, else the first state build gives (conflict, undecided), else
// conflict when two values differ. ok is false when the entry holds no attribute of class.
func siteAttrs[V any](attrs []item, class string, build func(o postbox.Object, whole bool) (V, string)) (v V, state string, ok bool) {
	decoded := 0
	for _, it := range attrs {
		if it.Class == class {
			ok = true
			if it.State != stateDecoded {
				state = fieldUndecided
			} else {
				decoded++
			}
		}
	}
	if !ok || state != "" {
		return v, state, ok
	}
	var first string
	n := 0
	for _, it := range attrs {
		if it.Class != class {
			continue
		}
		got, bad := build(it.Obj, decoded > 1)
		if bad != "" {
			var none V
			return none, bad, true
		}
		if n == 0 {
			v = got
		}
		if decoded > 1 {
			// fmt prints maps in key order, so two values print alike exactly when they state the same
			if p := fmt.Sprint(got); n == 0 {
				first = p
			} else if p != first {
				var none V
				return none, fieldConflict, true
			}
		}
		n++
	}
	return v, "", true
}
