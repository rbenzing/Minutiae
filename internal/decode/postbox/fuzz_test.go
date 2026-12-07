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
	f.Add(fields().bin("b", []byte{1, 2}).i32("b", 7).null("k").null("a").i32("a", 1).root(1))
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
				for ty := TInt32; ty <= TBytesArray; ty++ {
					tf, tst, err := o.FindTyped(k, ty)
					if err != nil {
						sentinel(t, "FindTyped", err)
						continue
					}
					switch tst {
					case Unique, Agree:
						if tf.Type != ty {
							t.Fatalf("%s: FindTyped(%v) returned a %v", tf.Path, ty, tf.Type)
						}
						inside(tf, tf.Offset+2+len(k)+4)
					default:
						if tf.Offset != 0 || tf.Bytes != nil || tf.Type != 0 {
							t.Fatalf("%s: FindTyped %v returned a value", tf.Path, tst)
						}
					}
				}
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

// FuzzPostboxEntry (design section 7): ReadMessageEntry never panics; every error is an *Error
// wrapping one sentinel; Done is FEnd exactly when there is no error; fields at or after Done
// are zero; every item lies inside the input; the budget holds exactly Charged().
func FuzzPostboxEntry(f *testing.F) {
	full := joinSegs(layoutVector())
	f.Add(full)
	f.Add(full[:len(full)-3])
	f.Add(append(append([]byte{}, full...), 1, 2, 3))
	f.Add([]byte{})
	f.Add([]byte{1})
	f.Add(cat([]byte{0}, le32(1), le32(1), []byte{0x3f}, le64(1)))
	f.Add(joinSegs(layoutVector()[:FAttributes]))
	f.Fuzz(func(t *testing.T, in []byte) {
		bud := open()
		e, err := ReadMessageEntry(in, Opts{Budget: bud})
		if (err == nil) != (e.Done == FEnd) || e.Done > FEnd {
			t.Fatalf("err %v with Done %v", err, e.Done)
		}
		if err != nil {
			var pe *Error
			if !errors.As(err, &pe) || (pe.Err != ErrTruncated && pe.Err != ErrCount && pe.Err != ErrNegativeLength &&
				pe.Err != ErrEntryType && pe.Err != ErrNoBudget) {
				t.Fatalf("unexpected error %v", err)
			}
			if pe.Path != e.Done.String() {
				t.Fatalf("path %q, Done %v", pe.Path, e.Done)
			}
		}
		if e.StopOffset < 0 || e.StopOffset > len(in) {
			t.Fatalf("stop offset %d of %d", e.StopOffset, len(in))
		}
		if zerr := zeroFrom(e, e.Done); zerr != nil {
			t.Fatal(zerr)
		}
		inside := func(what string, b []byte) {
			if len(b) == 0 {
				return
			}
			p := &b[0]
			for i := range in {
				if &in[i] == p {
					if i+len(b) > len(in) || cap(b) != len(b) {
						t.Fatalf("%s runs past the input", what)
					}
					return
				}
			}
			t.Fatalf("%s is not in the input", what)
		}
		inside("text", e.Text)
		for _, a := range e.Attributes {
			inside("attribute", a)
		}
		for _, m := range e.Media {
			inside("media", m)
		}
		if e.Forward != nil {
			inside("author signature", e.Forward.AuthorSignature)
			inside("psa type", e.Forward.PSAType)
		}
		if int64(len(e.Attributes)+len(e.Media))*FieldOverhead+int64(len(e.MediaRefs))*mediaRefCharge > e.Charged() {
			t.Fatalf("charged %d for %d items", e.Charged(), len(e.Attributes)+len(e.Media))
		}
		if e.Charged() != bud.held {
			t.Fatalf("charged %d, budget holds %d", e.Charged(), bud.held)
		}
	})
}

// FuzzPostboxKeyAndPeer: ParseMessageKey takes exactly 20 bytes and SplitPeerID never panics,
// and a canonical split packs back to its input.
func FuzzPostboxKeyAndPeer(f *testing.F) {
	f.Add(make([]byte, 20), int64(0))
	f.Add(make([]byte, 19), int64(3<<32|0xFFFFFFFF))
	f.Add(make([]byte, 21), int64(0x7fffffff<<32))
	f.Add([]byte{}, int64(-1))
	f.Add([]byte{}, int64(7<<32))
	f.Fuzz(func(t *testing.T, k []byte, n int64) {
		if _, err := ParseMessageKey(k); (err == nil) != (len(k) == 20) {
			t.Fatalf("%d-byte key: %v", len(k), err)
		}
		p := SplitPeerID(n)
		if p.Canonical != (p.Pack() == n) || p.Namespace < 0 || p.Namespace > 7 {
			t.Fatalf("%#x: %+v packs to %#x", n, p, p.Pack())
		}
		if p.Max && p.Namespace != 7 {
			t.Fatalf("%#x: max in namespace %d", n, p.Namespace)
		}
	})
}

// FuzzPostboxMediaEntry (design section 4.2): ReadMediaEntry never panics; every error is an
// *Error wrapping one sentinel; Object lies inside the input with cap == len; a count is stated
// only with a Direct entry.
func FuzzPostboxMediaEntry(f *testing.F) {
	obj := fields().i32("a", 1).root(0x1234)
	f.Add(directEntry(obj, 3))
	f.Add(directEntry(obj))
	f.Add(append(directEntry(obj, 1), 9))
	f.Add(referenceEntry(1000002, 0, 7, 1700000000))
	f.Add(referenceEntry(1, 0, 1, 1)[:19])
	f.Add([]byte{})
	f.Add([]byte{2})
	f.Add(cat([]byte{0}, le32(0xFFFFFFFF)))
	f.Fuzz(func(t *testing.T, in []byte) {
		e, err := ReadMediaEntry(in)
		if err != nil {
			var pe *Error
			if !errors.As(err, &pe) || (pe.Err != ErrTruncated && pe.Err != ErrKind && pe.Err != ErrNegativeLength) {
				t.Fatalf("unexpected error %v", err)
			}
			if pe.Offset < 0 || pe.Offset > len(in) {
				t.Fatalf("offset %d of %d", pe.Offset, len(in))
			}
		}
		if e.HasRefCount && e.Kind != MediaDirect {
			t.Fatalf("count on kind %v", e.Kind)
		}
		if len(e.Object) > 0 {
			if e.Kind != MediaDirect || len(in) < 5+len(e.Object) || &e.Object[0] != &in[5] || cap(e.Object) != len(e.Object) {
				t.Fatalf("Object is not the input at 5")
			}
		}
	})
}

// FuzzPostboxReadState (design section 4.3): ReadPeerReadStates never panics; every error is an
// *Error wrapping one sentinel; it returns at most len/25 states, each charged 96 bytes, and the
// budget holds exactly Charged() until the caller frees it.
func FuzzPostboxReadState(f *testing.F) {
	in := MessageIndex{PeerID: 1000002, ID: 40, Timestamp: 1700000000}
	e0, e1 := kind0(0, 10, 11, 12, 3, 1), kind1(1, in, in, 4, 2)
	f.Add(states(e0, e1))
	f.Add(states(e1, e0)[:4+53+24])
	f.Add(states(e0, e0))
	f.Add(append(states(e0), 7))
	f.Add(cat(le32(0x7fffffff), make([]byte, 60)))
	f.Add([]byte{})
	bad := kind0(1, 0, 0, 0, 0, 0)
	bad[4] = 2
	f.Add(states(e0, bad))
	f.Fuzz(func(t *testing.T, v []byte) {
		bud := open()
		r, err := ReadPeerReadStates(v, Opts{Budget: bud})
		if err != nil {
			var pe *Error
			if !errors.As(err, &pe) || (pe.Err != ErrTruncated && pe.Err != ErrKind && pe.Err != ErrNegativeLength &&
				pe.Err != ErrCount && pe.Err != ErrNoBudget) {
				t.Fatalf("unexpected error %v", err)
			}
		}
		if len(r.States) > len(v)/25 {
			t.Fatalf("%d states from %d bytes", len(r.States), len(v))
		}
		for _, s := range r.States {
			if s.Kind > 1 {
				t.Fatalf("state of kind %d", s.Kind)
			}
		}
		if r.Charged() != 96*int64(len(r.States)) || bud.held != r.Charged() {
			t.Fatalf("charged %d for %d states, budget holds %d", r.Charged(), len(r.States), bud.held)
		}
		bud.Free(r.Charged())
		if bud.held != 0 {
			t.Fatalf("after the free the budget holds %d", bud.held)
		}
	})
}

// FuzzPostboxIndexEntry (plan 4I6c Task 7): ReadIndexEntry never panics, never reports a negative
// tail, and succeeds only on at least 5 bytes.
func FuzzPostboxIndexEntry(f *testing.F) {
	f.Add([]byte{2, 0x10, 0x27, 0, 0})
	f.Add([]byte{2, 0x10, 0x27, 0, 0, 1, 2, 3})
	f.Add([]byte{1, 2, 3, 4})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, v []byte) {
		e, err := ReadIndexEntry(v)
		if e.TailLen < 0 {
			t.Fatalf("TailLen %d", e.TailLen)
		}
		if err == nil && len(v) < 5 {
			t.Fatalf("no error for %d bytes", len(v))
		}
		if err == nil && e.TailLen != len(v)-5 {
			t.Fatalf("TailLen %d for %d bytes", e.TailLen, len(v))
		}
		if err != nil {
			var pe *Error
			if !errors.As(err, &pe) || (pe.Err != ErrTruncated && pe.Err != ErrInternal) {
				t.Fatalf("unexpected error %v", err)
			}
		}
	})
}
