package parsertest

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/rbenzing/minutiae/internal/decode/plist"
)

// Inst is an instance of a class in an archive under test. A list, a number and data stand in it as they are, any other
// value as a reference.
type Inst struct {
	Class string
	F     map[string]any
}

// Archive is the NSKeyedArchiver document of root, as a binary plist.
func Archive(root any) []byte {
	objs := []any{"$null"}
	var add func(v any) plist.UID
	add = func(v any) plist.UID {
		if v == nil {
			return 0
		}
		at := len(objs)
		objs = append(objs, nil)
		o, ok := v.(Inst)
		if !ok {
			objs[at] = v
			return plist.UID(at) //nolint:gosec // an index
		}
		f := map[string]any{}
		for _, k := range sortedKeys(o.F) {
			switch x := o.F[k].(type) {
			case []any:
				refs := make([]any, len(x))
				for i, e := range x {
					refs[i] = add(e)
				}
				f[k] = refs
			case plist.UID, int, bool, float64, []byte: // encodeBytes and encodeInteger store the value itself
				f[k] = x
			default:
				f[k] = add(x)
			}
		}
		f["$class"] = add(ClassRecord(o.Class))
		objs[at] = f
		return plist.UID(at) //nolint:gosec // an index
	}
	top := add(root)
	return BPlist(map[string]any{"$archiver": "NSKeyedArchiver", "$version": 100000, "$top": map[string]any{"root": top}, "$objects": objs})
}

// ClassRecord is what an archive says of a class.
func ClassRecord(name string) map[string]any { return map[string]any{"$classname": name} }

// BPlist is root as a binary property list.
func BPlist(root any) []byte {
	var objs [][]byte
	head := func(t byte, n int) []byte {
		if n < 15 {
			return []byte{t<<4 | byte(n)} //nolint:gosec // below 15
		}
		return binary.BigEndian.AppendUint32([]byte{t<<4 | 15, 0x12}, uint32(n)) //nolint:gosec // small
	}
	var add func(v any) int
	add = func(v any) int {
		at := len(objs)
		objs = append(objs, nil)
		var b []byte
		switch x := v.(type) {
		case string:
			b = append(head(5, len(x)), x...)
		case []byte:
			b = append(head(4, len(x)), x...)
		case bool:
			b = []byte{8}
			if x {
				b[0] = 9
			}
		case int:
			b = binary.BigEndian.AppendUint64([]byte{0x13}, uint64(x)) //nolint:gosec // two's complement
		case float64:
			b = binary.BigEndian.AppendUint64([]byte{0x23}, math.Float64bits(x))
		case plist.UID:
			b = binary.BigEndian.AppendUint32([]byte{0x83}, uint32(x)) //nolint:gosec // small
		case []any:
			b = head(10, len(x))
			for _, e := range x {
				b = binary.BigEndian.AppendUint32(b, uint32(add(e))) //nolint:gosec // small
			}
		case map[string]any:
			b = head(13, len(x))
			var vals []byte
			for _, k := range sortedKeys(x) {
				b = binary.BigEndian.AppendUint32(b, uint32(add(k)))          //nolint:gosec // small
				vals = binary.BigEndian.AppendUint32(vals, uint32(add(x[k]))) //nolint:gosec // small
			}
			b = append(b, vals...)
		default:
			panic(fmt.Sprintf("BPlist: %T", v))
		}
		objs[at] = b
		return at
	}
	add(root)
	out := []byte("bplist00")
	var table []byte
	for _, o := range objs {
		table = binary.BigEndian.AppendUint32(table, uint32(len(out))) //nolint:gosec // small
		out = append(out, o...)
	}
	at := len(out)
	out = append(out, table...)
	out = append(out, 0, 0, 0, 0, 0, 0, 4, 4)
	out = binary.BigEndian.AppendUint64(out, uint64(len(objs)))
	out = binary.BigEndian.AppendUint64(out, 0)
	return binary.BigEndian.AppendUint64(out, uint64(at)) //nolint:gosec // small
}
