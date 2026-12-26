package snapchat

import (
	"strconv"
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/flatbuf"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	tblFriend    = "Friend"
	tblOld       = "Message" // versions before arroyo.db
	tblOldThread = "Feed"
)

func friendSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("userId", "text", true), rowcell.Column("username", "text", true), rowcell.Column("displayName", "text", false),
		rowcell.Column("serverDisplayName", "text", false), rowcell.Column("phone", "text", false), rowcell.Column("friendLinkType", "integer", false),
		rowcell.Column("addedTimestamp", "integer", false), rowcell.Column("reverseAddedTimestamp", "integer", false),
	}
}

func friend(c rowcell.Cells) chat.Person {
	return chat.Person{ID: string(c.Bytes("userId")), Username: string(c.Bytes("username")), Name: string(c.Bytes("displayName"))}
}

func friendMapping() parse.TableMapping {
	return parse.TableMapping{Table: tblFriend, Columns: friendSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := newBase(m, row)
		if err != nil {
			return nil, err
		}
		c := cellsOf(m, row, friendSpecs(), base.Raw, base.Unknown, "")
		p := friend(c)
		if phone := string(c.Bytes("phone")); phone != "" {
			p.Phones = []string{phone}
		}
		if name := c.Text("serverDisplayName"); name != "" && name != p.Name {
			base.Raw["server_display_name"] = name
		}
		if v, ok := c.Int("friendLinkType"); ok { // most rows are suggestions of the app, not friends
			base.Raw["friend_link_type"] = v
		}
		for _, at := range [][2]string{{"addedTimestamp", "added"}, {"reverseAddedTimestamp", "added_by_them"}} {
			if v, ok := c.Int(at[0]); ok && v != 0 {
				base.Times = append(base.Times, named(at[1], c.Time(at[0]))...)
			}
		}
		return one(base, p)
	}}
}

// one is the contact of an account.
func one(base chat.Base, p chat.Person) ([]records.Record, error) {
	rec, ok := chat.Contact(base, p)
	if !ok {
		return nil, rowrun.Unmappable("the account has no usable id")
	}
	return []records.Record{rec}, nil
}

func oldSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("key", "text", true), rowcell.Column("feedRowId", "integer", true), rowcell.Column("timestamp", "integer", true),
		rowcell.Column("senderId", "integer", true), rowcell.Column("type", "text", true), rowcell.Column("content", "blob", true),
		rowcell.Column("clientStatus", "text", false), rowcell.Column("seenTimestamp", "integer", false), rowcell.Column("preserved", "integer", false),
		rowcell.Column("savedStates", "text", false), rowcell.Column("released", "integer", false), rowcell.Column("screenshottedOrReplayed", "text", false),
		rowcell.Column("snapServerStatus", "text", false), rowcell.Column("lastInteractionTimestamp", "integer", false),
	}
}

type oldStore struct{ feeds chat.Cache[conversation] }

// person is the account in row id of Friend.
func person(m parse.MapContext, id int64, unknown map[string]any) (p chat.Person, undecided bool, err error) {
	row, st, err := rowcell.GetRow(m, tblFriend, id)
	if err != nil || st == rowcell.Undecided || row == nil {
		return p, st == rowcell.Undecided, err
	}
	return friend(joined(m, row, unknown, rowcell.Names(friendSpecs())...)), false, nil
}

// thread reads the conversation in row id of Feed. The database does not say whose it is: in a conversation of two, the
// key holds both user names, and the one that is not the friend's is the owner's.
func (e *oldStore) thread(m parse.MapContext, id int64) (conversation, error) {
	key := string([]byte{byte(id >> 56), byte(id >> 48), byte(id >> 40), byte(id >> 32), byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}) //nolint:gosec // the bytes of the number
	if cv, ok := e.feeds.Get(m.Input(), key); ok {
		return cv, nil
	}
	cv := conversation{Unknown: map[string]any{}}
	row, st, err := rowcell.GetRow(m, tblOldThread, id)
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided:
		cv.Undecided = []string{tblOldThread}
	case row == nil:
		cv.State = stateNoThread
	default:
		c := joined(m, row, cv.Unknown, "key", "specifiedName", "friendRowId", "kind")
		names := string(c.Bytes("key"))
		cv.Thread.ID, cv.Thread.Title = names, string(c.Bytes("specifiedName"))
		if v, ok := c.Int("kind"); ok && (v == 0 || v == 1) {
			group := v == 1
			cv.Thread.Group = &group
		}
		if v, ok := c.Int("friendRowId"); ok {
			if err := cv.pair(m, v, names); err != nil {
				return cv, err
			}
		}
	}
	cv.Thread = cv.Thread.Clean()
	e.feeds.Put(key, cv, cv.Thread.Size()+len(cv.Owner))
	return cv, nil
}

// pair reads the two people of a conversation of two.
func (cv *conversation) pair(m parse.MapContext, friendRow int64, names string) error {
	other, undecided, err := person(m, friendRow, cv.Unknown)
	if err != nil {
		return err
	}
	if undecided {
		cv.Undecided = append(cv.Undecided, tblFriend)
	}
	if other.ID == "" {
		return nil
	}
	cv.Thread.People, cv.Thread.Known = []chat.Person{other}, true
	a, b, two := strings.Cut(names, "~")
	switch {
	case !two || strings.Contains(b, "~") || a == b || other.Username == "":
		return nil
	case a == other.Username:
		a = b
	case b != other.Username:
		return nil
	}
	rows, st, err := rowcell.MatchText(m, tblFriend, "username", []byte(a))
	switch {
	case err != nil:
		return err
	case st == rowcell.Undecided || len(rows) > 1:
		cv.Undecided = append(cv.Undecided, tblFriend)
	case len(rows) == 1:
		cv.Owner = friend(joined(m, rows[0], cv.Unknown, rowcell.Names(friendSpecs())...)).ID
	}
	return nil
}

func oldMapping() parse.TableMapping {
	e := &oldStore{}
	return parse.TableMapping{Table: tblOld, Columns: oldSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := newBase(m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := cellsOf(m, row, oldSpecs(), raw, base.Unknown, "")
		base.Time = c.Time("timestamp")
		cv := conversation{State: stateNoThread}
		if id, ok := c.Int("feedRowId"); ok {
			if cv, err = e.thread(m, id); err != nil {
				return nil, err
			}
		} else if base.Unknown["feedRowId"] != nil {
			cv = conversation{Undecided: []string{tblOldThread}}
		}
		cv.state(&base)
		msg := chat.Message{Base: base, Kind: message.KindUnknown, GUID: string(c.Bytes("key")), Thread: cv.Thread}
		sender := ""
		if id, ok := c.Int("senderId"); ok {
			p, undecided, err := person(m, id, base.Unknown)
			if err != nil {
				return nil, err
			}
			if undecided {
				rowcell.UndecidedJoin(raw, tblFriend)
			}
			if p.ID != "" {
				msg.From, sender = &p, p.ID
			}
		}
		if c.Text("clientStatus") == "OK" {
			msg.Status = status(direction(sender, cv.Owner), "COMMITTED")
		}
		for _, col := range []string{"clientStatus", "savedStates", "screenshottedOrReplayed", "snapServerStatus"} {
			rowcell.PutText(raw, col, c.Text(col))
		}
		c.Kept("seenTimestamp", "preserved", "released", "lastInteractionTimestamp")
		oldContent(&msg, c.Text("type"), c.Blob("content"))
		return []records.Record{msg.Record()}, nil
	}}
}

// oldContent reads the content of a message by its type. The keys of a picture lie beside its name; they are not taken.
func oldContent(m *chat.Message, typ string, b []byte) {
	raw := m.Raw
	rowcell.PutText(raw, "item_type", typ)
	switch typ {
	case "text":
		m.Kind = message.KindText
	case "media_v4", "snap":
		m.Kind = message.KindMedia
	}
	if typ != "text" && typ != "media_v4" {
		raw["content_state"] = stateNotRead
		return
	}
	r := flatbuf.New(b)
	root, ok := r.Root()
	if !ok {
		raw[chat.RawState] = stateUndecodable
		return
	}
	if typ == "text" {
		if m.Text, _ = r.Bytes(root, 0); len(m.Text) == 0 {
			raw["content_state"] = stateNoText
		}
	} else {
		media := list{}
		for md := range r.Tables(root, 0) {
			d := map[string]any{}
			if id, ok := r.Bytes(md, 0); ok && len(id) > 0 && len(id) <= rowcell.MaxAddr {
				m.Attachments = append(m.Attachments, message.Attachment{SourceRef: string(id)})
			}
			if t, ok := r.Bytes(md, 1); ok {
				rowcell.PutText(d, "type", rowcell.CleanField(raw, "media", t))
			}
			a, okA := r.Int(md, 4, 4)
			b, okB := r.Int(md, 5, 4)
			if okA && okB {
				d["stored_size"] = strconv.FormatInt(a, 10) + "x" + strconv.FormatInt(b, 10) // which is the width was not confirmed
			}
			media.add(d)
			if media.total > 100*rowcell.MaxList { // the tables of a list can all be the same few bytes
				r.Damaged = true
				break
			}
		}
		media.put(raw, "media")
		raw["media_state"] = "on-server"
	}
	if r.Damaged {
		raw[chat.RawState] = statePartly
	}
}
