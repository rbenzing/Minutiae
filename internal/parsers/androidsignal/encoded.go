package androidsignal

import (
	"github.com/rbenzing/minutiae/internal/decode/protomsg"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
)

// The values the app stores encoded: protobuf messages, in a BLOB or as base64 text in the column body. Only the
// fields named here are read; a value that is not such a message is undecodable, never shown as text.

// readFields reads a message whose fields are varints and length-delimited values, the only kinds the messages read
// here have. ok is false when b is not one. The values alias b.
func readFields(b []byte) (out []protomsg.Field, ok bool) {
	m, ok := protomsg.Read(b)
	if !ok {
		return nil, false
	}
	for f := range m.Fields {
		if f.Wire != protomsg.Varint && f.Wire != protomsg.Bytes {
			return nil, false
		}
		out = append(out, f)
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
func encodedBody(b []byte) ([]protomsg.Field, bool) {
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
func profileFacts(fs []protomsg.Field) []fact {
	var out []fact
	for _, f := range fs {
		if f.Data == nil || (f.Num != 1 && f.Num != 3) {
			continue
		}
		sub, ok := readFields(f.Data)
		if !ok {
			continue
		}
		keys := []string{"previous_name", "new_name"}
		if f.Num == 3 {
			keys = []string{"previous_e164", "previous_username", "previous_shared_name"}
		}
		for _, s := range sub {
			if len(s.Data) > 0 && s.Num <= uint64(len(keys)) {
				out = append(out, fact{keys[s.Num-1], s.Data})
			}
		}
	}
	return out
}

// firstText is field 1 of a message, under key: ThreadMergeEvent and SessionSwitchoverEvent hold one phone number.
func firstText(fs []protomsg.Field, key string) []fact {
	for _, f := range fs {
		if f.Num == 1 && len(f.Data) > 0 {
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
		case f.Num == 4 && f.Data != nil:
			in++
		case f.Data != nil:
		case f.Num == 3 && f.Int != 0:
			rowrun.MillisFrom1973(int64(f.Int)).Record(out, "started_timestamp") //nolint:gosec // the wire form of an int64
		case f.Num == 7 && f.Int != 0:
			rowrun.MillisFrom1973(int64(f.Int)).Record(out, "ended_timestamp") //nolint:gosec // the wire form of an int64
		case f.Num == 5:
			out["full"] = f.Int != 0
		case f.Num == 6:
			out["local_user_joined"] = f.Int != 0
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
