package iossignal

import (
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/jsontext"
	"github.com/rbenzing/minutiae/internal/decode/plist"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// The app stores most structured values as NSKeyedArchiver archives. The readers here follow a few fixed paths through
// the decoded document instead of resolving all of it: plist.Unarchive refuses a dictionary whose keys are objects, which
// is how the recipients of a message are stored, and a path of fixed length cannot loop or expand.

// The states of an archive that did not give everything.
const (
	stateUndecodable = "undecodable"    // not an archive
	stateBudget      = "budget"         // the host refused the memory: says nothing about the data
	stateOtherClass  = "unexpected"     // an archive of another class
	stateDamaged     = "partly-decoded" // what was read is there, something else in it could not be read
)

// meter is a plist.Budget that charges the host's view and remembers what is held, so that all of it is given back when
// the facts are copied out.
type meter struct {
	b   *parse.BudgetView
	net int64
}

func (m *meter) Alloc(n int64) error {
	if err := m.b.Alloc(n); err != nil {
		return err
	}
	m.net += n
	return nil
}

func (m *meter) Free(n int64) {
	m.net -= n
	m.b.Free(n)
}

// archive is a decoded archive.
type archive struct {
	m       *meter
	objs    []any
	damaged bool // a part that should be there could not be read
}

// object is an instance of a class; Class is its name without the module.
type object struct {
	Class string
	F     map[string]any
}

// readArchive decodes blob and gives its root to f, which says whether the root is what it expects.
func readArchive(blob []byte, bud *parse.BudgetView, f func(a *archive, root any) bool) (state string) {
	a := &archive{m: &meter{b: bud}}
	defer func() { a.m.Free(a.m.net) }()
	v, rep, err := plist.DecodeReport(blob, a.m)
	if err != nil {
		if errors.Is(err, plist.ErrNoBudget) {
			return stateBudget
		}
		return stateUndecodable
	}
	doc, _ := v.(map[string]any)
	top, _ := doc["$top"].(map[string]any)
	root, isRoot := top["root"].(plist.UID)
	objs, isObjs := doc["$objects"].([]any)
	if doc["$archiver"] != "NSKeyedArchiver" || !isRoot || !isObjs {
		return stateUndecodable
	}
	a.objs, a.damaged = objs, rep.DuplicateKeys > 0
	ok := f(a, a.get(root))
	switch {
	case a.damaged:
		return stateDamaged
	case !ok:
		return stateOtherClass
	}
	return ""
}

// get is the value v stands for: a plain value, an object, or nil for none. A reference to nothing is damage.
func (a *archive) get(v any) any {
	uid, ok := v.(plist.UID)
	if !ok {
		return v
	}
	if uid == 0 { // $null
		return nil
	}
	if uint64(uid) >= uint64(len(a.objs)) {
		a.damaged = true
		return nil
	}
	f, ok := a.objs[uid].(map[string]any)
	if !ok {
		return a.objs[uid]
	}
	cu, _ := f["$class"].(plist.UID)
	if uint64(cu) >= uint64(len(a.objs)) {
		a.damaged = true
		return nil
	}
	rec, _ := a.objs[cu].(map[string]any)
	name, _ := rec["$classname"].(string)
	if name == "" {
		a.damaged = true
		return nil
	}
	return object{Class: name[strings.LastIndexByte(name, '.')+1:], F: f}
}

// object is get for an instance of one of the classes; another value than none is damage.
func (a *archive) object(v any, classes ...string) (object, bool) {
	v = a.get(v)
	o, ok := v.(object)
	if ok && slices.Contains(classes, o.Class) {
		return o, true
	}
	a.damaged = a.damaged || v != nil
	return object{}, false
}

func (a *archive) text(v any) string {
	switch x := a.get(v).(type) {
	case nil:
		return ""
	case string:
		return x
	case object:
		if x.Class == "NSString" || x.Class == "NSMutableString" {
			if s, ok := a.get(x.F["NS.string"]).(string); ok {
				return s
			}
		}
	}
	a.damaged = true // also a text with half a character pair, which has no form that is not altered
	return ""
}

func (a *archive) data(v any) []byte {
	switch x := a.get(v).(type) {
	case nil:
		return nil
	case []byte:
		return x
	case object:
		if x.Class == "NSData" || x.Class == "NSMutableData" {
			if b, ok := a.get(x.F["NS.data"]).([]byte); ok {
				return b
			}
		}
	}
	a.damaged = true
	return nil
}

// num is a number, or a truth value as 0 or 1; ok is false when there is none.
func (a *archive) num(v any) (int64, bool) {
	switch x := a.get(v).(type) {
	case nil:
		return 0, false
	case int64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	a.damaged = true // also a number above the largest signed one: none of the values read here can be
	return 0, false
}

func (a *archive) flag(v any) bool {
	n, _ := a.num(v)
	return n != 0
}

// items are the entries of an array or a set.
func (a *archive) items(v any) []any {
	list, _ := a.list(v)
	return list
}

// list is items that also says whether v is one: an empty list is not a list that cannot be read.
func (a *archive) list(v any) ([]any, bool) {
	o, ok := a.object(v, "NSArray", "NSMutableArray", "NSSet", "NSMutableSet", "NSOrderedSet")
	if !ok {
		a.damaged = true
		return nil, false
	}
	list, ok := o.F["NS.objects"].([]any)
	a.damaged = a.damaged || !ok
	return list, ok
}

func (a *archive) refs(o object, key string) []any {
	list, ok := o.F[key].([]any)
	a.damaged = a.damaged || !ok
	return list
}

// pairs are the keys and values of a dictionary.
func (a *archive) pairs(o object) (keys, vals []any) {
	keys, vals = a.refs(o, "NS.keys"), a.refs(o, "NS.objects")
	if len(keys) != len(vals) {
		a.damaged = true
		return nil, nil
	}
	return keys, vals
}

// address is a person as the app stores one: a service id, or a phone number while no id is known.
type address struct{ ID, Phone string }

func (p address) none() bool { return p == address{} }

// clean is p as text that can stand in a record: an archive can hold any text.
func (p address) clean() address {
	return address{common.CleanText([]byte(p.ID), maxText).Text, common.CleanText([]byte(p.Phone), maxText).Text}
}

func (a *archive) address(v any) address {
	o, ok := a.object(v, "SignalServiceAddress")
	if !ok {
		return address{}
	}
	p := address{ID: a.serviceID(o.F["backingUuid"]), Phone: a.text(o.F["backingPhoneNumber"])}
	a.damaged = a.damaged || p.none()
	return p
}

func (a *archive) serviceID(v any) string {
	if v = a.get(v); v == nil {
		return ""
	}
	b, ok := v.([]byte)
	if o, isObj := v.(object); isObj {
		if o.Class == "NSUUID" {
			b, ok = a.get(o.F["NS.uuidbytes"]).([]byte)
			ok = ok && len(b) == 16
		} else {
			b, ok = a.get(o.F["NS.data"]).([]byte)
		}
	}
	id := ""
	if ok {
		id = serviceID(b)
	}
	a.damaged = a.damaged || id == ""
	return id
}

// serviceID is the text form of a stored service id: 16 bytes are an account id; in 17 bytes the first one says that it
// is an account id (0) or the id of a phone number (1). It is "" for anything else.
func serviceID(b []byte) string {
	prefix := ""
	if len(b) == 17 && b[0] <= 1 {
		if b[0] == 1 {
			prefix = "PNI:"
		}
		b = b[1:]
	}
	if len(b) != 16 {
		return ""
	}
	h := strings.ToUpper(hex.EncodeToString(b))
	return prefix + h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// member is a member of a group; Role is "" when the group stores none (version 1).
type member struct {
	Who  address
	Role string
}

// group is a group model. Members are the full members; Known is false when the archive does not say who they are.
type group struct {
	ID                  []byte
	Title, About        string
	Members             []member
	Invited, Requesting int64
	Known               bool
}

// readGroup reads a group model. Its keys and secrets are never read.
func readGroup(blob []byte, bud *parse.BudgetView) (g group, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || (o.Class != "TSGroupModel" && o.Class != "TSGroupModelV2") {
			return false
		}
		g.ID, g.Title, g.About = slices.Clone(a.data(o.F["groupId"])), a.text(o.F["groupName"]), a.text(o.F["descriptionText"])
		if o.Class == "TSGroupModelV2" {
			a.members(&g, o.F["membership"])
			return true
		}
		for _, key := range []string{"groupMembers", "groupMemberIds"} {
			if a.get(o.F[key]) == nil {
				continue
			}
			list, ok := a.list(o.F[key])
			if !ok {
				return true
			}
			var all []member
			for _, v := range list {
				p := address{}
				if key == "groupMembers" {
					p = a.address(v)
				} else {
					p.Phone = a.text(v)
				}
				if p.none() { // a shorter list would look like a smaller group
					a.damaged = true
					return true
				}
				all = append(all, member{Who: p})
			}
			g.Members, g.Known = all, true
			break
		}
		return true
	})
	return g, state
}

// The kinds and roles of a stored member.
const (
	memberFull       = 0
	memberInvited    = 1
	memberRequesting = 2
)

func (g *group) add(p address, kind, role int64) bool {
	switch kind {
	case memberInvited:
		g.Invited++
	case memberRequesting:
		g.Requesting++
	case memberFull:
		m := member{Who: p, Role: labelAt([]string{"member", "admin"}, role)}
		if m.Role == "" {
			m.Role = "unknown"
		}
		g.Members = append(g.Members, m)
	default:
		return false
	}
	return true
}

func (a *archive) members(g *group, v any) {
	o, ok := a.object(v, "GroupMembership")
	if !ok {
		return
	}
	part := group{Known: true}
	if a.get(o.F["memberStates"]) != nil {
		b := a.data(o.F["memberStates"])
		if a.m.Alloc(int64(len(b))*jsontext.Cost) != nil || !part.addJSON(b) {
			a.damaged = true
			return
		}
	} else {
		if a.get(o.F["memberStateMap"]) == nil {
			return
		}
		d, ok := a.object(o.F["memberStateMap"], "NSDictionary", "NSMutableDictionary")
		if !ok {
			return
		}
		keys, vals := a.pairs(d)
		for i, k := range keys {
			p := a.address(k)
			s, ok := a.object(vals[i], "_TtCC16SignalServiceKit15GroupMembership11MemberState", "MemberState")
			if p.none() || !ok {
				a.damaged = true
				return
			}
			kind, _ := a.num(s.F["isPending"])
			role, _ := a.num(s.F["role"])
			part.add(p, min(max(kind, memberFull), memberInvited), role)
		}
	}
	g.Members, g.Invited, g.Requesting, g.Known = part.Members, part.Invited, part.Requesting, true
}

// maxJSONDepth is ample for a flat list of small objects.
const maxJSONDepth = 8

// addJSON adds the members in the flat list address, state, address, state. A list with one entry that is not
// understood is refused whole: a shorter list would look like a smaller group.
func (g *group) addJSON(b []byte) bool {
	v, altered, err := jsontext.Read(b, maxJSONDepth)
	list, isList := v.([]any)
	if err != nil || altered || !isList || len(list)%2 != 0 {
		return false
	}
	for i := 0; i < len(list); i += 2 {
		who, _ := list[i].(map[string]any)
		st, _ := list[i+1].(map[string]any)
		var p address
		p.ID, _ = who["backingUuid"].(string)
		p.Phone, _ = who["backingPhoneNumber"].(string)
		kind, isKind := st["typeKey"].(int64)
		role, isRole := st["role"].(int64)
		if !isRole {
			role = -1
		}
		if p.none() || !isKind || !g.add(p, kind, role) {
			return false
		}
	}
	return true
}

// recipient is the state of one recipient of an outgoing message; At is 0 when the archive holds no time.
type recipient struct {
	Who       address
	State, At int64
	Error     int64
}

// readRecipients reads recipientAddressStates, at most maxList of total. The older form keeps the state "sent" and one
// time for each later state.
func readRecipients(blob []byte, bud *parse.BudgetView) (out []recipient, total int64, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || (o.Class != "NSDictionary" && o.Class != "NSMutableDictionary") {
			return false
		}
		keys, vals := a.pairs(o)
		total = int64(len(keys))
		for i, k := range keys[:min(len(keys), maxList)] {
			r := recipient{Who: a.address(k)}
			s, ok := a.object(vals[i], "TSOutgoingMessageRecipientState")
			if ok {
				r.State, ok = a.num(s.F["state"])
			}
			if !ok || r.Who.none() {
				a.damaged = true
				continue
			}
			r.Error, _ = a.num(s.F["errorCode"])
			if r.At, ok = a.num(s.F["statusTimestamp"]); !ok {
				for _, old := range []struct {
					key   string
					state int64
				}{{"viewedTimestamp", 7}, {"readTimestamp", 6}, {"deliveryTimestamp", 5}} {
					if at, ok := a.num(s.F[old.key]); ok {
						r.State, r.At = old.state, at
						break
					}
				}
			}
			out = append(out, r)
		}
		return true
	})
	return out, total, state
}

// quote is the copy of a quoted message.
type quote struct {
	Author             address
	Body               string
	Sent               int64
	Source             string // where the app took the copy from
	Gift, Poll, Once   bool
	FileType, FileName string
}

func readQuote(blob []byte, bud *parse.BudgetView) (q quote, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "TSQuotedMessage" {
			return false
		}
		if a.get(o.F["authorAddress"]) != nil {
			q.Author = a.address(o.F["authorAddress"])
		} else {
			q.Author.Phone = a.text(o.F["authorId"])
		}
		q.Body = a.text(o.F["body"])
		q.Sent, _ = a.num(o.F["timestamp"])
		if n, ok := a.num(o.F["bodySource"]); ok {
			q.Source = labelAt([]string{"", "local", "remote", "story"}, n)
		}
		q.Gift, q.Poll, q.Once = a.flag(o.F["isGiftBadge"]), a.flag(o.F["isPoll"]), a.flag(o.F["isTargetMessageViewOnce"])
		file := o.F["quotedAttachment"]
		if a.get(file) == nil && a.get(o.F["quotedAttachments"]) != nil {
			if list := a.items(o.F["quotedAttachments"]); len(list) > 0 {
				file = list[0] // the app wrote one at most
			}
		}
		if f, ok := a.object(file, "OWSAttachmentInfo"); ok {
			q.FileType, q.FileName = a.text(f.F["contentType"]), a.text(f.F["sourceFilename"])
		}
		return true
	})
	return q, state
}

// mention is a person named in a text; Start and Length count UTF-16 units and mean something only when Placed.
type mention struct {
	ID            string
	Start, Length int64
	Placed        bool
}

// readMentions reads the mentions of a MessageBodyRanges, at most maxList of total. The styles are not read. The keys of
// a range are from memory.
func readMentions(blob []byte, bud *parse.BudgetView) (out []mention, total int64, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "MessageBodyRanges" {
			return false
		}
		total, _ = a.num(o.F["mentionsCount"])
		for i := range min(total, maxList) {
			n := strconv.FormatInt(i, 10)
			m := mention{ID: a.serviceID(o.F["mentions.uuid."+n])}
			if m.ID == "" { // the count is not believed: nothing follows a gap
				a.damaged = true
				break
			}
			if r, ok := a.object(o.F["mentions.range."+n], "NSValue", "NSConcreteValue"); ok {
				var at, size bool
				m.Start, at = a.num(r.F["NS.rangeval.location"])
				m.Length, size = a.num(r.F["NS.rangeval.length"])
				m.Placed = at && size
			}
			a.damaged = a.damaged || !m.Placed
			out = append(out, m)
		}
		return true
	})
	return out, total, state
}

// shared is a contact card sent in a message.
type shared struct {
	Name, Org, Note, ID string
	Phones, Emails      []string
	Cut                 int64 // phones and emails left out
}

func readShared(blob []byte, bud *parse.BudgetView) (c shared, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "OWSContact" {
			return false
		}
		if n, ok := a.object(o.F["name"], "OWSContactName"); ok {
			var parts []string
			for _, k := range []string{"namePrefix", "givenName", "middleName", "familyName", "nameSuffix"} {
				if s := a.text(n.F[k]); s != "" {
					parts = append(parts, s)
				}
			}
			c.Name, c.Org = strings.Join(parts, " "), a.text(n.F["organizationName"])
			if c.Name == "" {
				c.Name = a.text(n.F["nickname"])
			}
		}
		c.Note, c.ID = a.text(o.F["note"]), a.text(o.F["aci"])
		list := func(key, class, field string) (out []string) {
			if a.get(o.F[key]) == nil {
				return nil
			}
			for _, v := range a.items(o.F[key]) {
				e, _ := a.object(v, class)
				switch s := a.text(e.F[field]); {
				case s == "":
				case len(out) < maxMembers:
					out = append(out, s)
				default:
					c.Cut++
				}
			}
			return out
		}
		c.Phones, c.Emails = list("phoneNumbers", "OWSContactPhoneNumber", "phoneNumber"), list("emails", "OWSContactEmail", "email")
		return true
	})
	return c, state
}

// preview is the preview of a link in a message.
type preview struct{ URL, Title, About string }

func readPreview(blob []byte, bud *parse.BudgetView) (p preview, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "OWSLinkPreview" {
			return false
		}
		p = preview{a.text(o.F["urlString"]), a.text(o.F["title"]), a.text(o.F["previewDescription"])}
		return true
	})
	return p, state
}

// readSticker is the emoji of a sticker; its pack key is never read.
func readSticker(blob []byte, bud *parse.BudgetView) (emoji, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "MessageSticker" {
			return false
		}
		emoji = a.text(o.F["emoji"])
		return true
	})
	return emoji, state
}

// readStrings reads a text or a list of texts, at most maxList of total.
func readStrings(blob []byte, bud *parse.BudgetView) (out []string, total int64, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		if o, ok := root.(object); ok && o.Class != "NSString" && o.Class != "NSMutableString" {
			if !strings.HasSuffix(o.Class, "Array") {
				return false
			}
			list := a.refs(o, "NS.objects")
			total = int64(len(list))
			for _, v := range list[:min(len(list), maxList)] {
				a.damaged = a.damaged || a.get(v) == nil
				if s := a.text(v); s != "" {
					out = append(out, s)
				}
			}
			return true
		}
		if root == nil {
			return false
		}
		total = 1
		if s := a.text(root); s != "" {
			out = []string{s}
		}
		return true
	})
	return out, total, state
}

// readBookName is the name of an address book entry in the older form.
func readBookName(blob []byte, bud *parse.BudgetView) (name, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || o.Class != "Contact" {
			return false
		}
		if name = a.text(o.F["fullName"]); name == "" {
			name = joined2(a.text(o.F["firstName"]), a.text(o.F["lastName"]))
		}
		if name == "" {
			name = a.text(o.F["nickname"])
		}
		return true
	})
	return name, state
}

// detail is one text of the details of an event.
type detail struct{ Key, Text string }

// readDetails reads the texts of infoMessageUserInfo that are phone numbers and names. The rest of it (group models, lists
// of changes) is not read.
func readDetails(blob []byte, bud *parse.BudgetView) (out []detail, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(object)
		if !ok || (o.Class != "NSDictionary" && o.Class != "NSMutableDictionary") {
			return false
		}
		keys, vals := a.pairs(o)
		for _, d := range []detail{
			{"previous_phone", "ChangePhoneNumberOld"},
			{"new_phone", "ChangePhoneNumberNew"},
			{"merged_phone", "ThreadMergePhoneNumber"},
			{"session_phone", "SessionSwitchoverPhoneNumber"},
			{"known_as_phone", "PhoneNumberDisplayNameBeforeLearningProfileName"},
			{"known_as_username", "UsernameDisplayNameBeforeLearningProfileName"},
			{"known_as", "SharedNameDisplayNameBeforeLearningProfileName"},
		} {
			for i, k := range keys[:min(len(keys), maxMembers)] {
				if a.get(k) == "InfoMessageUserInfoKey"+d.Text {
					if s := a.text(vals[i]); s != "" {
						out = append(out, detail{d.Key, s})
					}
					break
				}
			}
		}
		return true
	})
	return out, state
}
