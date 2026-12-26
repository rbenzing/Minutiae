package iossignal

import (
	"reflect"
	"slices"
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// inst is an instance in an archive under test.
type inst = parsertest.Inst

func dict(kv ...any) inst {
	k, v := []any{}, []any{}
	for i := 1; i < len(kv); i += 2 {
		k, v = append(k, kv[i-1]), append(v, kv[i])
	}
	return inst{Class: "NSDictionary", F: map[string]any{"NS.keys": k, "NS.objects": v}}
}

func array(v ...any) inst {
	return inst{Class: "NSArray", F: map[string]any{"NS.objects": slices.Concat([]any{}, v)}}
}

func nsuuid(b ...byte) inst {
	return inst{Class: "NSUUID", F: map[string]any{"NS.uuidbytes": slices.Concat(b, make([]byte, 16-len(b)))}}
}

func addr(id any) inst {
	return inst{Class: "SignalServiceKit.SignalServiceAddress", F: map[string]any{"backingUuid": id, "backingPhoneNumber": nil}}
}

func phone(p string) inst {
	return inst{Class: "SignalServiceKit.SignalServiceAddress", F: map[string]any{"backingUuid": nil, "backingPhoneNumber": p}}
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
	return inst{Class: "SignalServiceKit.GroupMembership", F: map[string]any{"memberStates": []byte(json), "bannedMembers": dict(nsuuid(9), 1)}}
}

func TestReadGroup(t *testing.T) {
	const flat = `[{"backingUuid":"` + aci1 + `"},{"typeKey":0,"role":1,"didJoinFromInviteLink":false},` +
		`{"backingUuid":null,"backingPhoneNumber":"+15550100"},{"role":0,"typeKey":0},` +
		`{"backingUuid":"PNI:` + aci2 + `"},{"typeKey":1,"role":0,"addedByUuid":"` + aci1 + `"},{"backingUuid":"` + aci2 + `"},{"typeKey":2}]`
	v2 := func(m any) inst {
		return inst{Class: "TSGroupModelV2", F: map[string]any{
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
			v2(inst{Class: "GroupMembership", F: map[string]any{"memberStateMap": dict(
				addr(nsuuid(1)), inst{Class: "_TtCC16SignalServiceKit15GroupMembership11MemberState", F: map[string]any{"isPending": false, "role": 1}},
				addr(nsuuid(2)), inst{Class: "_TtCC16SignalServiceKit15GroupMembership11MemberState", F: map[string]any{"isPending": true, "role": 0}})}}),
			group{ID: id, Title: "Boat", About: "about", Members: two[:1], Invited: 1, Known: true},
			"",
		},
		"version 1":           {inst{Class: "TSGroupModel", F: map[string]any{"groupName": "Old", "groupMembers": array(addr(nsuuid(1)), phone("+15550100"))}}, group{Title: "Old", Members: []member{{address{ID: aci1}, ""}, {address{Phone: "+15550100"}, ""}}, Known: true}, ""},
		"version 1, phones":   {inst{Class: "TSGroupModel", F: map[string]any{"groupMemberIds": array("+15550100")}}, group{Members: []member{{address{Phone: "+15550100"}, ""}}, Known: true}, ""},
		"version 1, one bad":  {inst{Class: "TSGroupModel", F: map[string]any{"groupName": "Old", "groupMembers": array(addr(nsuuid(1)), inst{Class: "Other", F: nil})}}, group{Title: "Old"}, keyed.StateDamaged},
		"version 1, no list":  {inst{Class: "TSGroupModel", F: map[string]any{"groupName": "Old", "groupMembers": "x"}}, group{Title: "Old"}, keyed.StateDamaged},
		"version 1, a bad id": {inst{Class: "TSGroupModel", F: map[string]any{"groupName": "Old", "groupMemberIds": array("+1", 5)}}, group{Title: "Old"}, keyed.StateDamaged},
		"version 1, nobody":   {inst{Class: "TSGroupModel", F: map[string]any{"groupName": "Old", "groupMembers": array()}}, group{Title: "Old", Known: true}, ""},
		"no membership":       {v2(nil), group{ID: id, Title: "Boat", About: "about"}, ""},
		"no states":           {v2(inst{Class: "GroupMembership", F: map[string]any{}}), group{ID: id, Title: "Boat", About: "about"}, ""},
		"states are no JSON":  {v2(membership(`[{"backingUuid":`)), group{ID: id, Title: "Boat", About: "about"}, keyed.StateDamaged},
		"an odd list":         {v2(membership(`[{"backingUuid":"` + aci1 + `"}]`)), group{ID: id, Title: "Boat", About: "about"}, keyed.StateDamaged},
		"an unknown type key": {v2(membership(`[{"backingUuid":"` + aci1 + `"},{"typeKey":7}]`)), group{ID: id, Title: "Boat", About: "about"}, keyed.StateDamaged},
		"an empty group":      {v2(membership(`[]`)), group{ID: id, Title: "Boat", About: "about", Known: true}, ""},
		"another class":       {inst{Class: "TSGroupModelV3", F: map[string]any{"groupName": "x"}}, group{}, keyed.StateOtherClass},
	} {
		if got, st := readGroup(parsertest.Archive(c.in), view(t, 1<<24)); !reflect.DeepEqual(got, c.want) || st != c.st {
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
		return inst{Class: "SignalServiceKit.TSOutgoingMessageRecipientState", F: f}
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
	if got, total, st := readRecipients(parsertest.Archive(in), view(t, 1<<24)); !reflect.DeepEqual(got, want) || total != 5 || st != "" {
		t.Errorf("%+v, %d, %q", got, total, st)
	}
	got, total, st := readRecipients(parsertest.Archive(dict(addr(nsuuid(1)), state(), "x", state("state", 3))), view(t, 1<<24))
	if len(got) != 0 || total != 2 || st != keyed.StateDamaged {
		t.Errorf("without a state or an address: %+v, %d, %q", got, total, st)
	}
	if _, _, st := readRecipients(parsertest.Archive(array()), view(t, 1<<24)); st != keyed.StateOtherClass {
		t.Errorf("an array: %q", st)
	}
}

func nsrange(at, n int) inst {
	return inst{Class: "NSValue", F: map[string]any{"NS.special": 4, "NS.rangeval.location": at, "NS.rangeval.length": n}}
}

func TestReadQuoteRangesContactPreviewSticker(t *testing.T) {
	ranges := inst{Class: "SignalServiceKit.MessageBodyRanges", F: map[string]any{
		"mentionsCount": 1, "mentions.range.0": nsrange(3, 1), "mentions.uuid.0": nsuuid(2), "stylesCount": 1, "styles.range.0": nsrange(0, 2), "styles.style.0": 1,
	}}
	quoteIn := inst{Class: "TSQuotedMessage", F: map[string]any{
		"authorAddress": addr(nsuuid(1)), "body": "hi", "bodyRanges": ranges, "bodySource": 2, "timestamp": 1700000000000, "isPoll": true, "isGiftBadge": false,
		"quotedAttachment": inst{Class: "OWSAttachmentInfo", F: map[string]any{"contentType": "image/png", "sourceFilename": "a.png"}},
	}}
	q, st := readQuote(parsertest.Archive(quoteIn), view(t, 1<<24))
	if want := (quote{Author: address{ID: aci1}, Body: "hi", Sent: 1700000000000, Source: "remote", Poll: true, FileType: "image/png", FileName: "a.png"}); q != want || st != "" {
		t.Errorf("quote %+v, %q", q, st)
	}
	q, st = readQuote(parsertest.Archive(inst{Class: "TSQuotedMessage", F: map[string]any{"authorId": "+15550100", "quotedAttachments": array(inst{Class: "OWSAttachmentInfo", F: map[string]any{"contentType": "x/y"}})}}), view(t, 1<<24))
	if want := (quote{Author: address{Phone: "+15550100"}, FileType: "x/y"}); q != want || st != "" {
		t.Errorf("legacy quote %+v, %q", q, st)
	}
	ms, total, st := readMentions(parsertest.Archive(ranges), view(t, 1<<24))
	if want := []mention{{ID: aci2, Start: 3, Length: 1, Placed: true}}; !reflect.DeepEqual(ms, want) || total != 1 || st != "" {
		t.Errorf("mentions %+v, %d, %q", ms, total, st)
	}
	huge := inst{Class: "MessageBodyRanges", F: map[string]any{"mentionsCount": 1 << 60, "mentions.uuid.0": nsuuid(2)}}
	if ms, _, st := readMentions(parsertest.Archive(huge), view(t, 1<<24)); !reflect.DeepEqual(ms, []mention{{ID: aci2}}) || st != keyed.StateDamaged {
		t.Errorf("a huge count: %+v, %q", ms, st)
	}
	card := inst{Class: "OWSContact", F: map[string]any{
		"name":         inst{Class: "OWSContactName", F: map[string]any{"givenName": "Ann", "familyName": "Lee", "organizationName": "Org"}},
		"phoneNumbers": array(inst{Class: "OWSContactPhoneNumber", F: map[string]any{"phoneNumber": "+15550101"}}),
		"emails":       array(inst{Class: "OWSContactEmail", F: map[string]any{"email": "a@example.org"}}), "note": "n",
	}}
	sc, st := readShared(parsertest.Archive(card), view(t, 1<<24))
	if want := (shared{Name: "Ann Lee", Org: "Org", Note: "n", Phones: []string{"+15550101"}, Emails: []string{"a@example.org"}}); !reflect.DeepEqual(sc, want) || st != "" {
		t.Errorf("shared contact %+v, %q", sc, st)
	}
	lp, st := readPreview(parsertest.Archive(inst{Class: "SignalServiceKit.OWSLinkPreview", F: map[string]any{"urlString": "https://example.org", "title": "T", "previewDescription": "D"}}), view(t, 1<<24))
	if want := (preview{URL: "https://example.org", Title: "T", About: "D"}); lp != want || st != "" {
		t.Errorf("preview %+v, %q", lp, st)
	}
	if e, st := readSticker(parsertest.Archive(inst{Class: "MessageSticker", F: map[string]any{"emoji": "x", "info": inst{Class: "StickerInfo", F: map[string]any{"packKey": []byte("k")}}}}), view(t, 1<<24)); e != "x" || st != "" {
		t.Errorf("sticker %q, %q", e, st)
	}
}

func TestReadStrings(t *testing.T) {
	got, total, st := readStrings(parsertest.Archive(array("a", "b")), view(t, 1<<24))
	if !slices.Equal(got, []string{"a", "b"}) || total != 2 || st != "" {
		t.Errorf("%q, %d, %q", got, total, st)
	}
	if got, _, st := readStrings(parsertest.Archive("one"), view(t, 1<<24)); !slices.Equal(got, []string{"one"}) || st != "" {
		t.Errorf("a string: %q, %q", got, st)
	}
	if got, _, st := readStrings(parsertest.Archive(array("a", 5)), view(t, 1<<24)); !slices.Equal(got, []string{"a"}) || st != keyed.StateDamaged {
		t.Errorf("a number in it: %q, %q", got, st)
	}
	for name, in := range map[string]inst{"no entries": {Class: "NSArray", F: map[string]any{}}, "a null entry": array("a", nil)} {
		if _, _, st := readStrings(parsertest.Archive(in), view(t, 1<<24)); st != keyed.StateDamaged {
			t.Errorf("%s: state %q, want %q", name, st, keyed.StateDamaged)
		}
	}
}

func TestASharedContactIsCutWithItsRest(t *testing.T) {
	var phones []any
	for range maxMembers + 6 {
		phones = append(phones, inst{Class: "OWSContactPhoneNumber", F: map[string]any{"phoneNumber": "+1555"}})
	}
	c, st := readShared(parsertest.Archive(inst{Class: "OWSContact", F: map[string]any{"phoneNumbers": array(phones...)}}), view(t, 1<<24))
	if len(c.Phones) != maxMembers || c.Cut != 6 || st != "" {
		t.Errorf("%d numbers, %d left out, %q", len(c.Phones), c.Cut, st)
	}
}

func TestAnArchiveThatCannotBeReadIsNeverEmpty(t *testing.T) {
	good := parsertest.Archive(array("a"))
	for name, c := range map[string]struct {
		in    []byte
		limit int64
		want  string
	}{
		"no archive":   {[]byte("nothing"), 1 << 24, keyed.StateUndecodable},
		"cut":          {good[:len(good)-1], 1 << 24, keyed.StateUndecodable},
		"no archiver":  {parsertest.BPlist(map[string]any{"$top": map[string]any{"root": plist.UID(1)}, "$objects": []any{"$null", "a"}}), 1 << 24, keyed.StateUndecodable},
		"no budget":    {good, 10, keyed.StateBudget},
		"root is gone": {parsertest.BPlist(map[string]any{"$archiver": "NSKeyedArchiver", "$top": map[string]any{"root": plist.UID(7)}, "$objects": []any{"$null"}}), 1 << 24, keyed.StateDamaged},
		"root is null": {parsertest.Archive(nil), 1 << 24, keyed.StateOtherClass},
	} {
		if got, _, st := readStrings(c.in, view(t, c.limit)); len(got) != 0 || st != c.want {
			t.Errorf("%s: %q, %q, want %q", name, got, st, c.want)
		}
	}
	cycle := parsertest.BPlist(map[string]any{"$archiver": "NSKeyedArchiver", "$top": map[string]any{"root": plist.UID(1)}, "$objects": []any{
		"$null", map[string]any{"$class": plist.UID(2), "NS.objects": []any{plist.UID(1)}}, parsertest.ClassRecord("NSArray"),
	}})
	if got, _, st := readStrings(cycle, view(t, 1<<24)); len(got) != 0 || st != keyed.StateDamaged {
		t.Errorf("a cycle: %q, %q", got, st)
	}
}

func TestAListInAnArchiveIsCutWithItsTotal(t *testing.T) {
	v := make([]any, rowcell.MaxList+5)
	for i := range v {
		v[i] = "a"
	}
	if got, total, st := readStrings(parsertest.Archive(array(v...)), view(t, 1<<26)); len(got) != rowcell.MaxList || total != rowcell.MaxList+5 || st != "" {
		t.Errorf("%d of %d, %q", len(got), total, st)
	}
}

func FuzzArchives(f *testing.F) {
	f.Add(parsertest.Archive(array("a", "b")))
	f.Add(parsertest.Archive(inst{Class: "TSGroupModelV2", F: map[string]any{"groupName": "g", "membership": membership(`[{"backingUuid":"` + aci1 + `"},{"typeKey":0,"role":1}]`)}}))
	f.Add(parsertest.Archive(dict(addr(nsuuid(1)), inst{Class: "TSOutgoingMessageRecipientState", F: map[string]any{"state": 3}})))
	f.Add(parsertest.Archive(inst{Class: "MessageBodyRanges", F: map[string]any{"mentionsCount": 1, "mentions.range.0": nsrange(3, 1), "mentions.uuid.0": nsuuid(2)}}))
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
		(&group{}).addJSON(b)
	})
}
