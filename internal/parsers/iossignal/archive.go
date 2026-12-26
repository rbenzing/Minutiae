package iossignal

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/jsontext"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// archive adds the app's own classes to the reader of its archives.
type archive struct{ *keyed.Archive }

func readArchive(blob []byte, bud *parse.BudgetView, f func(a *archive, root any) bool) (state string) {
	return keyed.Read(blob, bud, func(a *keyed.Archive, root any) bool { return f(&archive{a}, root) })
}

// address is a person as the app stores one: a service id, or a phone number while no id is known.
type address struct{ ID, Phone string }

func (p address) none() bool { return p == address{} }

// clean is p as text that can stand in a record: an archive can hold any text.
func (p address) clean() address {
	return address{common.CleanText([]byte(p.ID), rowcell.MaxText).Text, common.CleanText([]byte(p.Phone), rowcell.MaxText).Text}
}

func (a *archive) address(v any) address {
	o, ok := a.Object(v, "SignalServiceAddress")
	if !ok {
		return address{}
	}
	p := address{ID: a.serviceID(o.F["backingUuid"]), Phone: a.Text(o.F["backingPhoneNumber"])}
	a.Damaged = a.Damaged || p.none()
	return p
}

func (a *archive) serviceID(v any) string {
	if v = a.Get(v); v == nil {
		return ""
	}
	b, ok := v.([]byte)
	if o, isObj := v.(keyed.Object); isObj {
		if o.Class == "NSUUID" {
			b, ok = a.Get(o.F["NS.uuidbytes"]).([]byte)
			ok = ok && len(b) == 16
		} else {
			b, ok = a.Get(o.F["NS.data"]).([]byte)
		}
	}
	id := ""
	if ok {
		id = serviceID(b)
	}
	a.Damaged = a.Damaged || id == ""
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
		o, ok := root.(keyed.Object)
		if !ok || (o.Class != "TSGroupModel" && o.Class != "TSGroupModelV2") {
			return false
		}
		g.ID, g.Title, g.About = slices.Clone(a.Data(o.F["groupId"])), a.Text(o.F["groupName"]), a.Text(o.F["descriptionText"])
		if o.Class == "TSGroupModelV2" {
			a.members(&g, o.F["membership"])
			return true
		}
		for _, key := range []string{"groupMembers", "groupMemberIds"} {
			if a.Get(o.F[key]) == nil {
				continue
			}
			list, ok := a.List(o.F[key])
			if !ok {
				return true
			}
			var all []member
			for _, v := range list {
				p := address{}
				if key == "groupMembers" {
					p = a.address(v)
				} else {
					p.Phone = a.Text(v)
				}
				if p.none() { // a shorter list would look like a smaller group
					a.Damaged = true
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
	o, ok := a.Object(v, "GroupMembership")
	if !ok {
		return
	}
	part := group{Known: true}
	if a.Get(o.F["memberStates"]) != nil {
		b := a.Data(o.F["memberStates"])
		if a.Alloc(int64(len(b))*jsontext.Cost) != nil || !part.addJSON(b) {
			a.Damaged = true
			return
		}
	} else {
		if a.Get(o.F["memberStateMap"]) == nil {
			return
		}
		d, ok := a.Object(o.F["memberStateMap"], "NSDictionary", "NSMutableDictionary")
		if !ok {
			return
		}
		keys, vals := a.Pairs(d)
		for i, k := range keys {
			p := a.address(k)
			s, ok := a.Object(vals[i], "_TtCC16SignalServiceKit15GroupMembership11MemberState", "MemberState")
			if p.none() || !ok {
				a.Damaged = true
				return
			}
			kind, _ := a.Num(s.F["isPending"])
			role, _ := a.Num(s.F["role"])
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
		o, ok := root.(keyed.Object)
		if !ok || (o.Class != "NSDictionary" && o.Class != "NSMutableDictionary") {
			return false
		}
		keys, vals := a.Pairs(o)
		total = int64(len(keys))
		for i, k := range keys[:min(len(keys), rowcell.MaxList)] {
			r := recipient{Who: a.address(k)}
			s, ok := a.Object(vals[i], "TSOutgoingMessageRecipientState")
			if ok {
				r.State, ok = a.Num(s.F["state"])
			}
			if !ok || r.Who.none() {
				a.Damaged = true
				continue
			}
			r.Error, _ = a.Num(s.F["errorCode"])
			if r.At, ok = a.Num(s.F["statusTimestamp"]); !ok {
				for _, old := range []struct {
					key   string
					state int64
				}{{"viewedTimestamp", 7}, {"readTimestamp", 6}, {"deliveryTimestamp", 5}} {
					if at, ok := a.Num(s.F[old.key]); ok {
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
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "TSQuotedMessage" {
			return false
		}
		if a.Get(o.F["authorAddress"]) != nil {
			q.Author = a.address(o.F["authorAddress"])
		} else {
			q.Author.Phone = a.Text(o.F["authorId"])
		}
		q.Body = a.Text(o.F["body"])
		q.Sent, _ = a.Num(o.F["timestamp"])
		if n, ok := a.Num(o.F["bodySource"]); ok {
			q.Source = labelAt([]string{"", "local", "remote", "story"}, n)
		}
		q.Gift, q.Poll, q.Once = a.Flag(o.F["isGiftBadge"]), a.Flag(o.F["isPoll"]), a.Flag(o.F["isTargetMessageViewOnce"])
		file := o.F["quotedAttachment"]
		if a.Get(file) == nil && a.Get(o.F["quotedAttachments"]) != nil {
			if list := a.Items(o.F["quotedAttachments"]); len(list) > 0 {
				file = list[0] // the app wrote one at most
			}
		}
		if f, ok := a.Object(file, "OWSAttachmentInfo"); ok {
			q.FileType, q.FileName = a.Text(f.F["contentType"]), a.Text(f.F["sourceFilename"])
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
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "MessageBodyRanges" {
			return false
		}
		total, _ = a.Num(o.F["mentionsCount"])
		for i := range min(total, rowcell.MaxList) {
			n := strconv.FormatInt(i, 10)
			m := mention{ID: a.serviceID(o.F["mentions.uuid."+n])}
			if m.ID == "" { // the count is not believed: nothing follows a gap
				a.Damaged = true
				break
			}
			if r, ok := a.Object(o.F["mentions.range."+n], "NSValue", "NSConcreteValue"); ok {
				var at, size bool
				m.Start, at = a.Num(r.F["NS.rangeval.location"])
				m.Length, size = a.Num(r.F["NS.rangeval.length"])
				m.Placed = at && size
			}
			a.Damaged = a.Damaged || !m.Placed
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
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "OWSContact" {
			return false
		}
		if n, ok := a.Object(o.F["name"], "OWSContactName"); ok {
			var parts []string
			for _, k := range []string{"namePrefix", "givenName", "middleName", "familyName", "nameSuffix"} {
				if s := a.Text(n.F[k]); s != "" {
					parts = append(parts, s)
				}
			}
			c.Name, c.Org = strings.Join(parts, " "), a.Text(n.F["organizationName"])
			if c.Name == "" {
				c.Name = a.Text(n.F["nickname"])
			}
		}
		c.Note, c.ID = a.Text(o.F["note"]), a.Text(o.F["aci"])
		list := func(key, class, field string) (out []string) {
			if a.Get(o.F[key]) == nil {
				return nil
			}
			for _, v := range a.Items(o.F[key]) {
				e, _ := a.Object(v, class)
				switch s := a.Text(e.F[field]); {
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
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "OWSLinkPreview" {
			return false
		}
		p = preview{a.Text(o.F["urlString"]), a.Text(o.F["title"]), a.Text(o.F["previewDescription"])}
		return true
	})
	return p, state
}

// readSticker is the emoji of a sticker; its pack key is never read.
func readSticker(blob []byte, bud *parse.BudgetView) (emoji, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "MessageSticker" {
			return false
		}
		emoji = a.Text(o.F["emoji"])
		return true
	})
	return emoji, state
}

// readStrings reads a text or a list of texts, at most maxList of total.
func readStrings(blob []byte, bud *parse.BudgetView) (out []string, total int64, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		if o, ok := root.(keyed.Object); ok && o.Class != "NSString" && o.Class != "NSMutableString" {
			if !strings.HasSuffix(o.Class, "Array") {
				return false
			}
			list := a.Refs(o, "NS.objects")
			total = int64(len(list))
			for _, v := range list[:min(len(list), rowcell.MaxList)] {
				a.Damaged = a.Damaged || a.Get(v) == nil
				if s := a.Text(v); s != "" {
					out = append(out, s)
				}
			}
			return true
		}
		if root == nil {
			return false
		}
		total = 1
		if s := a.Text(root); s != "" {
			out = []string{s}
		}
		return true
	})
	return out, total, state
}

// readBookName is the name of an address book entry in the older form.
func readBookName(blob []byte, bud *parse.BudgetView) (name, state string) {
	state = readArchive(blob, bud, func(a *archive, root any) bool {
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "Contact" {
			return false
		}
		if name = a.Text(o.F["fullName"]); name == "" {
			name = joined2(a.Text(o.F["firstName"]), a.Text(o.F["lastName"]))
		}
		if name == "" {
			name = a.Text(o.F["nickname"])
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
		o, ok := root.(keyed.Object)
		if !ok || (o.Class != "NSDictionary" && o.Class != "NSMutableDictionary") {
			return false
		}
		keys, vals := a.Pairs(o)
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
				if a.Get(k) == "InfoMessageUserInfoKey"+d.Text {
					if s := a.Text(vals[i]); s != "" {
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
