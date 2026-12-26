package androidsignal

import "github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"

// The values the app stores encoded: protobuf messages, in a BLOB or as base64 text in the column body. Only the
// fields named here are read; a value that is not such a message is undecodable, never shown as text.

// field is one field of a protobuf message: Num (Data nil) or Data.
type field struct {
	N    uint64
	Num  int64
	Data []byte
}

// readFields reads a message whose fields are varints and length-delimited values, the only kinds the messages read
// here have. ok is false when b is not one. The values alias b.
func readFields(b []byte) (out []field, ok bool) {
	varint := func() (uint64, bool) {
		var v uint64
		for s := 0; s < 64 && len(b) > 0; s += 7 {
			c := b[0]
			b = b[1:]
			v |= uint64(c&0x7F) << s
			if c < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	for len(b) > 0 {
		tag, ok := varint()
		if !ok || tag>>3 == 0 {
			return nil, false
		}
		v, ok := varint()
		if !ok {
			return nil, false
		}
		switch tag & 7 {
		case 0:
			out = append(out, field{N: tag >> 3, Num: int64(v)}) //nolint:gosec // the wire form of an int64 is its two's complement
		case 2:
			if v > uint64(len(b)) {
				return nil, false
			}
			out = append(out, field{N: tag >> 3, Data: b[:v:v]})
			b = b[v:]
		default:
			return nil, false
		}
	}
	return out, true
}

// unbase64 decodes standard padded base64 (encoding/base64 is not importable by a parser).
func unbase64(s []byte) ([]byte, bool) {
	if len(s)%4 != 0 {
		return nil, false
	}
	out := make([]byte, 0, len(s)/4*3)
	for i := 0; i < len(s); i += 4 {
		var n uint32
		pad := 0
		for j, c := range s[i : i+4] {
			var v byte
			switch {
			case c >= 'A' && c <= 'Z':
				v = c - 'A'
			case c >= 'a' && c <= 'z':
				v = c - 'a' + 26
			case c >= '0' && c <= '9':
				v = c - '0' + 52
			case c == '+':
				v = 62
			case c == '/':
				v = 63
			case c == '=' && i+4 == len(s) && j >= 2:
				pad++
			default:
				return nil, false
			}
			if pad > 0 && c != '=' {
				return nil, false
			}
			n = n<<6 | uint32(v)
		}
		out = append(out, []byte{byte(n >> 16), byte(n >> 8), byte(n)}[:3-pad]...)
	}
	return out, true
}

// encodedBody is the message in a body that holds base64.
func encodedBody(b []byte) ([]field, bool) {
	d, ok := unbase64(b)
	if !ok {
		return nil, false
	}
	return readFields(d)
}

// fact is one decoded text of an event.
type fact struct {
	Key string
	Val []byte
}

// profileFacts reads ProfileChangeDetails: a changed profile name, or what a person was known as before.
func profileFacts(fs []field) []fact {
	var out []fact
	for _, f := range fs {
		if f.Data == nil || (f.N != 1 && f.N != 3) {
			continue
		}
		sub, ok := readFields(f.Data)
		if !ok {
			continue
		}
		keys := []string{"previous_name", "new_name"}
		if f.N == 3 {
			keys = []string{"previous_e164", "previous_username", "previous_shared_name"}
		}
		for _, s := range sub {
			if len(s.Data) > 0 && s.N <= uint64(len(keys)) {
				out = append(out, fact{keys[s.N-1], s.Data})
			}
		}
	}
	return out
}

// firstText is field 1 of a message, under key: ThreadMergeEvent and SessionSwitchoverEvent hold one phone number.
func firstText(fs []field, key string) []fact {
	for _, f := range fs {
		if f.N == 1 && len(f.Data) > 0 {
			return []fact{{key, f.Data}}
		}
	}
	return nil
}

// The states of an encoded value that gave nothing.
const (
	stateUndecodable = "undecodable"
	stateNoField     = "no-known-field" // it decodes, but holds none of the fields that are read
)

func emptyState(decoded bool) string {
	if decoded {
		return stateNoField
	}
	return stateUndecodable
}

// groupCall reads GroupCallUpdateDetails; state says why there is nothing. The people of the call are only counted.
func groupCall(body []byte) (out map[string]any, state string) {
	fs, ok := encodedBody(body)
	if !ok {
		return nil, stateUndecodable
	}
	out = map[string]any{}
	var in int64
	for _, f := range fs {
		switch {
		case f.N == 4 && f.Data != nil:
			in++
		case f.Data != nil:
		case f.N == 3 && f.Num != 0:
			rowrun.MillisFrom1973(f.Num).Record(out, "started_timestamp")
		case f.N == 7 && f.Num != 0:
			rowrun.MillisFrom1973(f.Num).Record(out, "ended_timestamp")
		case f.N == 5:
			out["full"] = f.Num != 0
		case f.N == 6:
			out["local_user_joined"] = f.Num != 0
		}
	}
	if in > 0 {
		out["in_call"] = in
	}
	if len(out) == 0 {
		return nil, stateNoField
	}
	return out, ""
}
