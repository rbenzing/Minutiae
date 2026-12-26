// Package protomsg reads protocol buffer messages without their schema. It works on a byte slice, returns sub-slices and
// never allocates from a stored length. A message is checked whole, one level deep, before any field of it is given.
package protomsg

// The wire types of a field.
const (
	Varint  = 0
	Fixed64 = 1
	Bytes   = 2
	Fixed32 = 5
)

// Field is one field: Int for a number, Data for bytes.
type Field struct {
	Num  uint64
	Wire byte
	Int  uint64
	Data []byte
}

func varint(b []byte) (v uint64, rest []byte, ok bool) {
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7F) << (7 * i)
		if b[i] < 0x80 {
			return v, b[i+1:], true
		}
	}
	return 0, nil, false
}

func fixed(b []byte, n int) (v uint64, rest []byte, ok bool) {
	if len(b) < n {
		return 0, nil, false
	}
	for i := range n {
		v |= uint64(b[i]) << (8 * i)
	}
	return v, b[n:], true
}

// Next is the first field of b and what follows it; ok is false when b does not begin with one. Data aliases b.
func Next(b []byte) (f Field, rest []byte, ok bool) {
	tag, b, ok := varint(b)
	if !ok || tag>>3 == 0 || tag>>3 >= 1<<29 {
		return Field{}, nil, false
	}
	f = Field{Num: tag >> 3, Wire: byte(tag & 7)}
	switch f.Wire {
	case Varint:
		f.Int, rest, ok = varint(b)
	case Fixed64:
		f.Int, rest, ok = fixed(b, 8)
	case Fixed32:
		f.Int, rest, ok = fixed(b, 4)
	case Bytes:
		var n uint64
		if n, rest, ok = varint(b); !ok || n > uint64(len(rest)) {
			return Field{}, nil, false
		}
		f.Data, rest = rest[:n:n], rest[n:]
	default:
		return Field{}, nil, false
	}
	return f, rest, ok
}

// Message is a message whose fields were all found to be well formed. The zero Message has none.
type Message struct{ b []byte }

// Read is the message in b; ok is false when b is not one.
func Read(b []byte) (m Message, ok bool) {
	for rest := b; len(rest) > 0; {
		if _, rest, ok = Next(rest); !ok {
			return Message{}, false
		}
	}
	return Message{b}, true
}

// Fields gives the fields in their order.
func (m Message) Fields(yield func(Field) bool) {
	for b := m.b; len(b) > 0; {
		f, rest, ok := Next(b)
		if !ok || !yield(f) {
			return
		}
		b = rest
	}
}

// Empty says that m has no field.
func (m Message) Empty() bool { return len(m.b) == 0 }

// Reader follows fixed paths through messages. What a path does not lead to is absent; what lies there and is not what
// the path expects sets Damaged.
type Reader struct{ Damaged bool }

// Message is the message in b.
func (r *Reader) Message(b []byte) Message {
	m, ok := Read(b)
	r.Damaged = r.Damaged || !ok
	return m
}

func (r *Reader) last(m Message, num uint64, wire byte) (out Field, ok bool) {
	for f := range m.Fields {
		if f.Num != num {
			continue
		}
		if f.Wire != wire {
			r.Damaged = true
			continue
		}
		out, ok = f, true
	}
	return out, ok
}

// Int is a number; of several the last one counts, as in the format's own rules.
func (r *Reader) Int(m Message, num uint64) (int64, bool) {
	f, ok := r.last(m, num, Varint)
	return int64(f.Int), ok //nolint:gosec // the wire form of an int64 is its two's complement
}

// Bytes are the bytes of a field.
func (r *Reader) Bytes(m Message, num uint64) ([]byte, bool) {
	f, ok := r.last(m, num, Bytes)
	return f.Data, ok
}

// Sub is the message at the end of path, empty when there is none.
func (r *Reader) Sub(m Message, path ...uint64) Message {
	for _, num := range path {
		b, ok := r.Bytes(m, num)
		if !ok {
			return Message{}
		}
		m = r.Message(b)
	}
	return m
}

// Subs are the messages of a repeated field.
func (r *Reader) Subs(m Message, num uint64) func(yield func(Message) bool) {
	return func(yield func(Message) bool) {
		for f := range m.Fields {
			if f.Num != num {
				continue
			}
			if f.Wire != Bytes {
				r.Damaged = true
				continue
			}
			sub, ok := Read(f.Data)
			if !ok {
				r.Damaged = true
				continue
			}
			if !yield(sub) {
				return
			}
		}
	}
}
