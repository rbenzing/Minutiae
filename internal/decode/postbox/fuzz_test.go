package postbox

import (
	"errors"
	"testing"
)

// fuzzKeys are the keys the fuzz target asks every object for (the seeds use them).
var fuzzKeys = []string{"", "_", "a", "b", "k", "x"}

// FuzzPostboxValue (design section 14): ReadRoot and the view never panic; every error is an
// *Error wrapping one sentinel; a found field's Bytes lies inside the input at its own offset;
// the budget holds exactly Charged() until Release frees it.
func FuzzPostboxValue(f *testing.F) {
	all := fields().i32("a", -5).i64("b", 1<<40).boolean("k", 2).dbl("x", 1.5).str("a", "hi").
		obj("b", 0x1234, fields().i32("x", 7).str("k", "v")).i32s("k", 1, -2).i64s("x", 4).
		objs("a", 0x99, fields(), fields().bin("b", []byte{1})).
		dict("b", 0x11, 0x22, fields().i32("k", 1), fields().i32("x", 2)).
		bin("k", []byte{1, 2}).null("").strs("x", "p", "qq").bins("a", []byte{9})
	f.Add(all.root(1))
	f.Add(nest(MaxDepth + 1))
	f.Add(nest(5))
	f.Add(fields().obj("k", sealedHash, fields().raw("k", 0xff)).objs("a", sealedHash, fields()).root(1))
	f.Add(sealed1())
	f.Add(fields().i32("a", 1).i32("a", 2).str("b", "x").str("b", "x").root(1))
	f.Add(append(fields().str("a", "t").root(1), 1, 2, 3))
	f.Add(fields().raw("a", TObjectArray, le32(0x7fffffff)).root(1))
	f.Add(fields().i32("a", 1).raw("b", 99).root(1))
	sentinels := []error{
		ErrTruncated, ErrBadKeyLength, ErrBadType, ErrNegativeLength, ErrCount, ErrDepth,
		ErrSteps, ErrTooLarge, ErrNoBudget, ErrInternal, ErrRoot,
	}
	sentinel := func(t *testing.T, what string, err error) {
		t.Helper()
		var pe *Error
		if !errors.As(err, &pe) {
			t.Fatalf("%s: %v is not an *Error", what, err)
		}
		for _, s := range sentinels {
			if pe.Err == s {
				return
			}
		}
		t.Fatalf("%s: %v wraps no sentinel", what, err)
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		bud := open()
		val, root, err := ReadRoot(in, Opts{Budget: bud, Sealed: func(h uint32) bool { return h == sealedHash }})
		if err != nil {
			sentinel(t, "ReadRoot", err)
		}
		if val == nil {
			return
		}
		var walk func(o Object, depth int)
		inside := func(fd Field, start int) {
			if len(fd.Bytes) == 0 {
				return
			}
			if start < 0 || start+len(fd.Bytes) > len(in) || &fd.Bytes[0] != &in[start] || cap(fd.Bytes) != len(fd.Bytes) {
				t.Fatalf("%s: Bytes is not the input at %d", fd.Path, start)
			}
		}
		walk = func(o Object, depth int) {
			if o.Sealed && BodyOf(o) != nil {
				t.Fatalf("%s: sealed object references its body", o.Path)
			}
			for _, k := range fuzzKeys {
				fd, st, err := o.Find(k)
				if err != nil {
					sentinel(t, "Find", err)
					continue
				}
				if st != Unique && st != Agree {
					continue
				}
				inside(fd, fd.Offset+2+len(k)+4)
				if fd.Type == TObject && depth < 4 {
					walk(fd.Obj, depth+1)
				}
				for i := range min(fd.Count, 8) {
					e, err := fd.Elem(i)
					if err != nil {
						if fd.Type != TObjectDictionary {
							sentinel(t, "Elem", err)
							t.Fatalf("%s Elem(%d) of %d: %v", fd.Path, i, fd.Count, err)
						}
						continue
					}
					inside(e, e.Offset+4)
					if e.Type == TObject && depth < 4 {
						walk(e.Obj, depth+1)
					}
				}
			}
		}
		walk(root, 0)
		if val.Charged() != bud.held {
			t.Fatalf("Charged %d, budget holds %d", val.Charged(), bud.held)
		}
		val.Release()
		if bud.held != 0 {
			t.Fatalf("after Release the budget holds %d", bud.held)
		}
	})
}

// sealed1 is a value whose root is sealed.
func sealed1() []byte { return fields().raw("k", 0xff).root(sealedHash) }
