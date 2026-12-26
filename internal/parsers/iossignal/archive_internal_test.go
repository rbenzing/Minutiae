package iossignal

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/parse"
)

// inst is an object of an archive built by keyed: F holds its fields.
type inst struct {
	Class string
	F     map[string]any
}

func dict(kv ...any) inst {
	k, v := []any{}, []any{}
	for i := 1; i < len(kv); i += 2 {
		k, v = append(k, kv[i-1]), append(v, kv[i])
	}
	return inst{"NSDictionary", map[string]any{"NS.keys": k, "NS.objects": v}}
}

func array(v ...any) inst {
	return inst{"NSArray", map[string]any{"NS.objects": slices.Concat([]any{}, v)}}
}

func nsuuid(b ...byte) inst {
	return inst{"NSUUID", map[string]any{"NS.uuidbytes": slices.Concat(b, make([]byte, 16-len(b)))}}
}

func addr(id any) inst {
	return inst{"SignalServiceKit.SignalServiceAddress", map[string]any{"backingUuid": id, "backingPhoneNumber": nil}}
}

func phone(p string) inst {
	return inst{"SignalServiceKit.SignalServiceAddress", map[string]any{"backingUuid": nil, "backingPhoneNumber": p}}
}

// keyed is the NSKeyedArchiver document of root, as a binary plist.
func keyed(root any) []byte {
	objs := []any{"$null"}
	var add func(v any) plist.UID
	add = func(v any) plist.UID {
		if v == nil {
			return 0
		}
		at := len(objs)
		objs = append(objs, nil)
		o, ok := v.(inst)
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
			case plist.UID, int, []byte: // encodeBytes and encodeInteger store the value itself
				f[k] = x
			default:
				f[k] = add(x)
			}
		}
		f["$class"] = add(classRecord(o.Class))
		objs[at] = f
		return plist.UID(at) //nolint:gosec // an index
	}
	top := add(root)
	return bplist(map[string]any{"$archiver": "NSKeyedArchiver", "$version": 100000, "$top": map[string]any{"root": top}, "$objects": objs})
}

func classRecord(name string) map[string]any { return map[string]any{"$classname": name} }

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func bplist(root any) []byte {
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
			panic(fmt.Sprintf("bplist: %T", v))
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

func view(t testing.TB, limit int64) *parse.BudgetView {
	b := parse.NewBudget(limit).View()
	t.Cleanup(func() {
		if n := b.Used(); n != 0 {
			t.Errorf("%d bytes of the budget are still held", n)
		}
	})
	return b
}

const (
	aci1 = "01000000-0000-0000-0000-000000000000"
	aci2 = "02000000-0000-0000-0000-000000000000"
)

func membership(json string) inst {
	return inst{"SignalServiceKit.GroupMembership", map[string]any{"memberStates": []byte(json), "bannedMembers": dict(nsuuid(9), 1)}}
}

func TestReadGroup(t *testing.T) {
	const flat = `[{"backingUuid":"` + aci1 + `"},{"typeKey":0,"role":1,"didJoinFromInviteLink":false},` +
		`{"backingUuid":null,"backingPhoneNumber":"+15550100"},{"role":0,"typeKey":0},` +
		`{"backingUuid":"PNI:` + aci2 + `"},{"typeKey":1,"role":0,"addedByUuid":"` + aci1 + `"},{"backingUuid":"` + aci2 + `"},{"typeKey":2}]`
	v2 := func(m any) inst {
		return inst{"TSGroupModelV2", map[string]any{
			"groupId": []byte("0123456789abcdef0123456789abcdef"), "groupName": "Boat", "descriptionText": "about", "secretParamsData": []byte("secret"), "membership": m,
		}}
	}
	two := []member{{address{ID: aci1}, "admin"}, {address{Phone: "+15550100"}, "member"}}
	id := []byte("0123456789abcdef0123456789abcdef")
	for name, c := range map[string]struct {
		in   any
		want group
		st   string
	}{
		"version 2": {v2(membership(flat)), group{ID: id, Title: "Boat", About: "about", Members: two, Invited: 1, Requesting: 1, Known: true}, ""},
		"legacy states": {
			v2(inst{"GroupMembership", map[string]any{"memberStateMap": dict(
				addr(nsuuid(1)), inst{"_TtCC16SignalServiceKit15GroupMembership11MemberState", map[string]any{"isPending": false, "role": 1}},
				addr(nsuuid(2)), inst{"_TtCC16SignalServiceKit15GroupMembership11MemberState", map[string]any{"isPending": true, "role": 0}})}}),
			group{ID: id, Title: "Boat", About: "about", Members: two[:1], Invited: 1, Known: true},
			"",
		},
		"version 1":           {inst{"TSGroupModel", map[string]any{"groupName": "Old", "groupMembers": array(addr(nsuuid(1)), phone("+15550100"))}}, group{Title: "Old", Members: []member{{address{ID: aci1}, ""}, {address{Phone: "+15550100"}, ""}}, Known: true}, ""},
		"version 1, phones":   {inst{"TSGroupModel", map[string]any{"groupMemberIds": array("+15550100")}}, group{Members: []member{{address{Phone: "+15550100"}, ""}}, Known: true}, ""},
		"version 1, one bad":  {inst{"TSGroupModel", map[string]any{"groupName": "Old", "groupMembers": array(addr(nsuuid(1)), inst{"Other", nil})}}, group{Title: "Old"}, stateDamaged},
		"version 1, no list":  {inst{"TSGroupModel", map[string]any{"groupName": "Old", "groupMembers": "x"}}, group{Title: "Old"}, stateDamaged},
		"version 1, a bad id": {inst{"TSGroupModel", map[string]any{"groupName": "Old", "groupMemberIds": array("+1", 5)}}, group{Title: "Old"}, stateDamaged},
		"version 1, nobody":   {inst{"TSGroupModel", map[string]any{"groupName": "Old", "groupMembers": array()}}, group{Title: "Old", Known: true}, ""},
		"no membership":       {v2(nil), group{ID: id, Title: "Boat", About: "about"}, ""},
		"no states":           {v2(inst{"GroupMembership", map[string]any{}}), group{ID: id, Title: "Boat", About: "about"}, ""},
		"states are no JSON":  {v2(membership(`[{"backingUuid":`)), group{ID: id, Title: "Boat", About: "about"}, stateDamaged},
		"an odd list":         {v2(membership(`[{"backingUuid":"` + aci1 + `"}]`)), group{ID: id, Title: "Boat", About: "about"}, stateDamaged},
		"an unknown type key": {v2(membership(`[{"backingUuid":"` + aci1 + `"},{"typeKey":7}]`)), group{ID: id, Title: "Boat", About: "about"}, stateDamaged},
		"an empty group":      {v2(membership(`[]`)), group{ID: id, Title: "Boat", About: "about", Known: true}, ""},
		"another class":       {inst{"TSGroupModelV3", map[string]any{"groupName": "x"}}, group{}, stateOtherClass},
	} {
		if got, st := readGroup(keyed(c.in), view(t, 1<<24)); !reflect.DeepEqual(got, c.want) || st != c.st {
			t.Errorf("%s: %+v, %q; want %+v, %q", name, got, st, c.want, c.st)
		}
	}
}

func TestReadRecipients(t *testing.T) {
	state := func(kv ...any) inst {
		f := map[string]any{}
		for i := 1; i < len(kv); i += 2 {
			f[kv[i-1].(string)] = kv[i]
		}
		return inst{"SignalServiceKit.TSOutgoingMessageRecipientState", f}
	}
	in := dict(
		addr(nsuuid(1)), state("state", 6, "statusTimestamp", 1700000000001, "wasSentByUD", true),
		addr(append([]byte{1, 2}, make([]byte, 15)...)), state("state", 0, "statusTimestamp", 5, "errorCode", 777),
		phone("+15550100"), state("state", 3, "readTimestamp", 1700000000002, "deliveryTimestamp", 1),
		addr(nsuuid(2)), state("state", 3, "deliveryTimestamp", 1700000000003),
		addr(nsuuid(3)), state("state", 3))
	want := []recipient{
		{Who: address{ID: aci1}, State: 6, At: 1700000000001},
		{Who: address{ID: "PNI:" + aci2}, State: 0, At: 5, Error: 777},
		{Who: address{Phone: "+15550100"}, State: 6, At: 1700000000002},
		{Who: address{ID: aci2}, State: 5, At: 1700000000003},
		{Who: address{ID: "03000000-0000-0000-0000-000000000000"}, State: 3},
	}
	if got, total, st := readRecipients(keyed(in), view(t, 1<<24)); !reflect.DeepEqual(got, want) || total != 5 || st != "" {
		t.Errorf("%+v, %d, %q", got, total, st)
	}
	got, total, st := readRecipients(keyed(dict(addr(nsuuid(1)), state(), "x", state("state", 3))), view(t, 1<<24))
	if len(got) != 0 || total != 2 || st != stateDamaged {
		t.Errorf("without a state or an address: %+v, %d, %q", got, total, st)
	}
	if _, _, st := readRecipients(keyed(array()), view(t, 1<<24)); st != stateOtherClass {
		t.Errorf("an array: %q", st)
	}
}

func nsrange(at, n int) inst {
	return inst{"NSValue", map[string]any{"NS.special": 4, "NS.rangeval.location": at, "NS.rangeval.length": n}}
}

func TestReadQuoteRangesContactPreviewSticker(t *testing.T) {
	ranges := inst{"SignalServiceKit.MessageBodyRanges", map[string]any{
		"mentionsCount": 1, "mentions.range.0": nsrange(3, 1), "mentions.uuid.0": nsuuid(2), "stylesCount": 1, "styles.range.0": nsrange(0, 2), "styles.style.0": 1,
	}}
	quoteIn := inst{"TSQuotedMessage", map[string]any{
		"authorAddress": addr(nsuuid(1)), "body": "hi", "bodyRanges": ranges, "bodySource": 2, "timestamp": 1700000000000, "isPoll": true, "isGiftBadge": false,
		"quotedAttachment": inst{"OWSAttachmentInfo", map[string]any{"contentType": "image/png", "sourceFilename": "a.png"}},
	}}
	q, st := readQuote(keyed(quoteIn), view(t, 1<<24))
	if want := (quote{Author: address{ID: aci1}, Body: "hi", Sent: 1700000000000, Source: "remote", Poll: true, FileType: "image/png", FileName: "a.png"}); q != want || st != "" {
		t.Errorf("quote %+v, %q", q, st)
	}
	q, st = readQuote(keyed(inst{"TSQuotedMessage", map[string]any{"authorId": "+15550100", "quotedAttachments": array(inst{"OWSAttachmentInfo", map[string]any{"contentType": "x/y"}})}}), view(t, 1<<24))
	if want := (quote{Author: address{Phone: "+15550100"}, FileType: "x/y"}); q != want || st != "" {
		t.Errorf("legacy quote %+v, %q", q, st)
	}
	ms, total, st := readMentions(keyed(ranges), view(t, 1<<24))
	if want := []mention{{ID: aci2, Start: 3, Length: 1, Placed: true}}; !reflect.DeepEqual(ms, want) || total != 1 || st != "" {
		t.Errorf("mentions %+v, %d, %q", ms, total, st)
	}
	huge := inst{"MessageBodyRanges", map[string]any{"mentionsCount": 1 << 60, "mentions.uuid.0": nsuuid(2)}}
	if ms, _, st := readMentions(keyed(huge), view(t, 1<<24)); !reflect.DeepEqual(ms, []mention{{ID: aci2}}) || st != stateDamaged {
		t.Errorf("a huge count: %+v, %q", ms, st)
	}
	card := inst{"OWSContact", map[string]any{
		"name":         inst{"OWSContactName", map[string]any{"givenName": "Ann", "familyName": "Lee", "organizationName": "Org"}},
		"phoneNumbers": array(inst{"OWSContactPhoneNumber", map[string]any{"phoneNumber": "+15550101"}}),
		"emails":       array(inst{"OWSContactEmail", map[string]any{"email": "a@example.org"}}), "note": "n",
	}}
	sc, st := readShared(keyed(card), view(t, 1<<24))
	if want := (shared{Name: "Ann Lee", Org: "Org", Note: "n", Phones: []string{"+15550101"}, Emails: []string{"a@example.org"}}); !reflect.DeepEqual(sc, want) || st != "" {
		t.Errorf("shared contact %+v, %q", sc, st)
	}
	lp, st := readPreview(keyed(inst{"SignalServiceKit.OWSLinkPreview", map[string]any{"urlString": "https://example.org", "title": "T", "previewDescription": "D"}}), view(t, 1<<24))
	if want := (preview{URL: "https://example.org", Title: "T", About: "D"}); lp != want || st != "" {
		t.Errorf("preview %+v, %q", lp, st)
	}
	if e, st := readSticker(keyed(inst{"MessageSticker", map[string]any{"emoji": "x", "info": inst{"StickerInfo", map[string]any{"packKey": []byte("k")}}}}), view(t, 1<<24)); e != "x" || st != "" {
		t.Errorf("sticker %q, %q", e, st)
	}
}

func TestReadStrings(t *testing.T) {
	got, total, st := readStrings(keyed(array("a", "b")), view(t, 1<<24))
	if !slices.Equal(got, []string{"a", "b"}) || total != 2 || st != "" {
		t.Errorf("%q, %d, %q", got, total, st)
	}
	if got, _, st := readStrings(keyed("one"), view(t, 1<<24)); !slices.Equal(got, []string{"one"}) || st != "" {
		t.Errorf("a string: %q, %q", got, st)
	}
	if got, _, st := readStrings(keyed(array("a", 5)), view(t, 1<<24)); !slices.Equal(got, []string{"a"}) || st != stateDamaged {
		t.Errorf("a number in it: %q, %q", got, st)
	}
	for name, in := range map[string]inst{"no entries": {"NSArray", map[string]any{}}, "a null entry": array("a", nil)} {
		if _, _, st := readStrings(keyed(in), view(t, 1<<24)); st != stateDamaged {
			t.Errorf("%s: state %q, want %q", name, st, stateDamaged)
		}
	}
}

func TestASharedContactIsCutWithItsRest(t *testing.T) {
	var phones []any
	for range maxMembers + 6 {
		phones = append(phones, inst{"OWSContactPhoneNumber", map[string]any{"phoneNumber": "+1555"}})
	}
	c, st := readShared(keyed(inst{"OWSContact", map[string]any{"phoneNumbers": array(phones...)}}), view(t, 1<<24))
	if len(c.Phones) != maxMembers || c.Cut != 6 || st != "" {
		t.Errorf("%d numbers, %d left out, %q", len(c.Phones), c.Cut, st)
	}
}

func TestAnArchiveThatCannotBeReadIsNeverEmpty(t *testing.T) {
	good := keyed(array("a"))
	for name, c := range map[string]struct {
		in    []byte
		limit int64
		want  string
	}{
		"no archive":   {[]byte("nothing"), 1 << 24, stateUndecodable},
		"cut":          {good[:len(good)-1], 1 << 24, stateUndecodable},
		"no archiver":  {bplist(map[string]any{"$top": map[string]any{"root": plist.UID(1)}, "$objects": []any{"$null", "a"}}), 1 << 24, stateUndecodable},
		"no budget":    {good, 10, stateBudget},
		"root is gone": {bplist(map[string]any{"$archiver": "NSKeyedArchiver", "$top": map[string]any{"root": plist.UID(7)}, "$objects": []any{"$null"}}), 1 << 24, stateDamaged},
		"root is null": {keyed(nil), 1 << 24, stateOtherClass},
	} {
		if got, _, st := readStrings(c.in, view(t, c.limit)); len(got) != 0 || st != c.want {
			t.Errorf("%s: %q, %q, want %q", name, got, st, c.want)
		}
	}
	cycle := bplist(map[string]any{"$archiver": "NSKeyedArchiver", "$top": map[string]any{"root": plist.UID(1)}, "$objects": []any{
		"$null", map[string]any{"$class": plist.UID(2), "NS.objects": []any{plist.UID(1)}}, classRecord("NSArray"),
	}})
	if got, _, st := readStrings(cycle, view(t, 1<<24)); len(got) != 0 || st != stateDamaged {
		t.Errorf("a cycle: %q, %q", got, st)
	}
}

func TestAListInAnArchiveIsCutWithItsTotal(t *testing.T) {
	v := make([]any, maxList+5)
	for i := range v {
		v[i] = "a"
	}
	if got, total, st := readStrings(keyed(array(v...)), view(t, 1<<26)); len(got) != maxList || total != maxList+5 || st != "" {
		t.Errorf("%d of %d, %q", len(got), total, st)
	}
}

func TestReadJSON(t *testing.T) {
	for in, want := range map[string]any{
		`{"a":[1,-2,true,null,"x\u00e9\/\n"]}`: map[string]any{"a": []any{int64(1), int64(-2), true, nil, "xé/\n"}},
		` [ ] `:                                []any{},
		`{}`:                                   map[string]any{},
		`[1.5e3]`:                              []any{jsonOther{}},
	} {
		if got, ok := readJSON([]byte(in)); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v, %v", in, got, ok)
		}
	}
	deep := slices.Repeat([]byte("["), 1<<20)
	for _, in := range []string{"", "[", "[1", "[1,]", "{", `{"a"}`, `{"a":1,}`, `"a`, `"\ud800"`, `"\u12"`, "tru", "[] x", "-", "{\"a\":1,\"a\":2}", "\"\n\"", string(deep)} {
		if got, ok := readJSON([]byte(in)); ok {
			t.Errorf("%.20q: read as %v", in, got)
		}
	}
}

func FuzzArchives(f *testing.F) {
	f.Add(keyed(array("a", "b")))
	f.Add(keyed(inst{"TSGroupModelV2", map[string]any{"groupName": "g", "membership": membership(`[{"backingUuid":"` + aci1 + `"},{"typeKey":0,"role":1}]`)}}))
	f.Add(keyed(dict(addr(nsuuid(1)), inst{"TSOutgoingMessageRecipientState", map[string]any{"state": 3}})))
	f.Add(keyed(inst{"MessageBodyRanges", map[string]any{"mentionsCount": 1, "mentions.range.0": nsrange(3, 1), "mentions.uuid.0": nsuuid(2)}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		v := view(t, 1<<24)
		readGroup(b, v)
		readRecipients(b, v)
		readQuote(b, v)
		readMentions(b, v)
		readShared(b, v)
		readPreview(b, v)
		readSticker(b, v)
		readStrings(b, v)
		readJSON(b)
	})
}
