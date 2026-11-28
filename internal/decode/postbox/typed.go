package postbox

import "bytes"

// FindTyped looks key up among the object's fields as the app's typed read does (design section
// 4.6; PB/Coding.swift:945-1050, facts.tsv lookup.typed and lookup.nil): a copy of the key whose
// type is neither t nor Nil is skipped by the app, so it is ignored here and stated with
// FlagMixedTypeKey. Of the remaining copies:
//
//   - a Nil copy and no copy of type t: NilFirst (the app's lookup ends on the Nil copy as absent);
//   - a Nil copy and a copy of type t: Conflict with FlagNilAndValue, since which one the app
//     reads depends on its cursor (ruling A3);
//   - one copy of type t: Unique; several byte-equal: Agree (FlagDuplicateKey); differing: Conflict;
//   - none: Absent.
//
// The stop and seal states are Find's: a key with no copy wholly before the check's stop is
// Undecided, one with copies there that do not already conflict is UniquenessUndecided, a sealed
// or zero Object is Undecided. A Unique or Agree field is charged as Find charges it; every other
// state returns only Key, Path and Flags and charges nothing. When t is TNil, Nil copies are the
// copies of type t. The error is ErrNoBudget on a refusal (or ErrInternal for a recovered panic,
// never expected).
func (o Object) FindTyped(key string, t Type) (f Field, st Found, err error) {
	path := o.Path + "." + key
	v := o.v
	if v == nil || o.Sealed {
		return Field{Key: key, Path: path}, Undecided, nil
	}
	defer func() {
		if r := recover(); r != nil {
			f, st, err = Field{}, Undecided, &Error{Err: ErrInternal, Offset: int(o.body), Path: o.Path}
		}
	}()
	b := v.buf
	first, firstTo, firstEnd, copies, nils := -1, 0, 0, 0, 0
	var flags Flag
	conflict := false
	cut := o.scan(key, func(off, to, next int) {
		switch Type(b[to]) {
		case t:
			copies++
			if first < 0 {
				first, firstTo, firstEnd = off, to, next
			} else if !bytes.Equal(b[firstTo:firstEnd], b[to:next]) {
				conflict = true
			}
		case TNil:
			nils++
		default:
			flags |= FlagMixedTypeKey
		}
	})
	if nils > 0 && copies > 0 {
		flags |= FlagNilAndValue
	}
	none := Field{Key: key, Path: path, Flags: flags}
	switch {
	case conflict || (nils > 0 && copies > 0):
		return none, Conflict, nil
	case copies == 0 && nils == 0 && cut:
		return none, Undecided, nil
	case cut:
		return none, UniquenessUndecided, nil
	case copies == 0 && nils > 0:
		return none, NilFirst, nil
	case copies == 0:
		return none, Absent, nil
	}
	f, st, err = v.found(path, key, first, firstTo, firstEnd, copies)
	f.Flags |= flags
	return f, st, err
}
