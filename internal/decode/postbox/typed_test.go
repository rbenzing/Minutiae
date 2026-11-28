package postbox

import "testing"

// Design section 4.6 and ruling A3: the app reads a field by key and type, skipping a copy of
// another type, so FindTyped ignores such copies (FlagMixedTypeKey); a Nil copy alone is
// NilFirst and a Nil copy beside a typed copy is a Conflict (FlagNilAndValue). The `th` shape
// (TelegramMediaImageRepresentation.th, the one key a pinned writer writes twice, facts.tsv)
// is a Bytes copy then an Int32 copy. Find stays as Stage A has it on every case.
func TestPostboxFindTypedFollowsTheApp(t *testing.T) {
	type want struct {
		st    Found
		flags Flag
		val   bool // a value is returned and charged
	}
	cases := []struct {
		name string
		body *enc
		key  string
		typ  Type
		want want
		find Found // Find's state on the same object (Stage A, unchanged)
	}{
		{"int32 once", fields().i32("a", 5), "a", TInt32, want{Unique, 0, true}, Unique},
		{"th ask int32", fields().bin("th", []byte{1, 2}).i32("th", 7), "th", TInt32, want{Unique, FlagMixedTypeKey, true}, Conflict},
		{"th ask bytes", fields().bin("th", []byte{1, 2}).i32("th", 7), "th", TBytes, want{Unique, FlagMixedTypeKey, true}, Conflict},
		{"nil only", fields().null("a"), "a", TInt32, want{NilFirst, 0, false}, Unique},
		{"nil then int32", fields().null("a").i32("a", 1), "a", TInt32, want{Conflict, FlagNilAndValue, false}, Conflict},
		{"int32 then nil", fields().i32("a", 1).null("a"), "a", TInt32, want{Conflict, FlagNilAndValue, false}, Conflict},
		{"two equal", fields().i32("a", 1).i32("b", 0).i32("a", 1), "a", TInt32, want{Agree, FlagDuplicateKey, true}, Agree},
		{"two differing", fields().i32("a", 1).i32("a", 2), "a", TInt32, want{Conflict, 0, false}, Conflict},
		{"string only", fields().str("a", "x"), "a", TInt32, want{Absent, FlagMixedTypeKey, false}, Unique},
		{"absent", fields().i32("b", 1), "a", TInt32, want{Absent, 0, false}, Absent},
	}
	for _, c := range cases {
		bud := open()
		val, root := read(t, c.body.root(1), Opts{Budget: bud})
		f, st, err := root.FindTyped(c.key, c.typ)
		if err != nil || st != c.want.st || f.Flags != c.want.flags {
			t.Errorf("%s: %v %v flags %v, want %v flags %v", c.name, st, err, f.Flags, c.want.st, c.want.flags)
		}
		if f.Key != c.key || f.Path != "_."+c.key {
			t.Errorf("%s: key %q path %q", c.name, f.Key, f.Path)
		}
		wantCharge := int64(0)
		if c.want.val {
			wantCharge = FieldOverhead + int64(len(f.Path))
			if f.Type != c.typ {
				t.Errorf("%s: type %v, want %v", c.name, f.Type, c.typ)
			}
		} else if f.Type != 0 || f.Int != 0 || f.Bytes != nil || f.Offset != 0 {
			t.Errorf("%s: %v returned a value %+v", c.name, st, f)
		}
		if bud.held != wantCharge || val.Charged() != wantCharge {
			t.Errorf("%s: charged %d (%d), want %d", c.name, bud.held, val.Charged(), wantCharge)
		}
		if _, fst, _ := root.Find(c.key); fst != c.find {
			t.Errorf("%s: Find %v, want %v (Stage A)", c.name, fst, c.find)
		}
	}
	// The values of the th shape: each type gets its own copy.
	_, root := read(t, fields().bin("th", []byte{1, 2}).i32("th", 7).root(1), opts())
	if f, _, _ := root.FindTyped("th", TInt32); f.Int != 7 {
		t.Errorf("th int32 = %+v", f)
	}
	if f, _, _ := root.FindTyped("th", TBytes); string(f.Bytes) != "\x01\x02" {
		t.Errorf("th bytes = %+v", f)
	}
	if NilFirst.String() != "nil-first" {
		t.Errorf("name %q", NilFirst.String())
	}

	// The check stopped after field 2: a key not before the stop is Undecided; one copy before
	// the stop is UniquenessUndecided (no value, nothing charged); a Nil copy and a typed copy
	// before the stop are already a Conflict.
	v := fields().i32("a", 1).null("n").i32("n", 2).str("m", "x").raw("t", 200).i32("c", 3).root(1)
	bud := open()
	_, root, err := ReadRoot(v, Opts{Budget: bud})
	if err == nil {
		t.Fatal("stop: no error")
	}
	if _, st, _ := root.FindTyped("a", TInt32); st != UniquenessUndecided {
		t.Errorf("a before the stop: %v, want UniquenessUndecided", st)
	}
	if f, st, _ := root.FindTyped("n", TInt32); st != Conflict || f.Flags != FlagNilAndValue {
		t.Errorf("n before the stop: %v %v", st, f.Flags)
	}
	if f, st, _ := root.FindTyped("m", TInt32); st != Undecided || f.Flags != FlagMixedTypeKey {
		t.Errorf("m before the stop: %v %v, want Undecided with the mixed flag", st, f.Flags)
	}
	for _, k := range []string{"c", "t", "zz"} {
		if _, st, _ := root.FindTyped(k, TInt32); st != Undecided {
			t.Errorf("%s after the stop: %v, want Undecided", k, st)
		}
	}
	if bud.held != 0 {
		t.Errorf("undecided typed finds charged %d", bud.held)
	}

	// Sealed and zero objects decide nothing.
	seal := Opts{Budget: open(), Sealed: func(h uint32) bool { return h == sealedHash }}
	_, root = read(t, fields().obj("s", sealedHash, fields().i32("a", 1)).root(1), seal)
	s := find(t, root, "s")
	if _, st, err := s.Obj.FindTyped("a", TInt32); st != Undecided || err != nil {
		t.Errorf("sealed: %v %v", st, err)
	}
	if _, st, err := (Object{}).FindTyped("a", TInt32); st != Undecided || err != nil {
		t.Errorf("zero Object: %v %v", st, err)
	}

	// A refusing budget.
	_, root = read(t, fields().i32("a", 1).root(1), Opts{Budget: &testBudget{refuse: true}})
	_, _, err = root.FindTyped("a", TInt32)
	wantErr(t, "refused", err, ErrNoBudget, rootHdr, "_.a")
}
