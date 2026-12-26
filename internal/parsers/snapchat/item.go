package snapchat

import (
	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// app is the channel of the records and the prefix of addresses.
const app = "snapchat"

const (
	stateUndecodable = "undecodable"   // the content is not in the form of the application
	stateNotRead     = "not-read"      // the content is there and this parser does not know its form
	stateNoText      = "no-text"       // a text message without its text
	stateNoFriend    = "no-friend-row" // the sender of an old message is not in the database
	stateNoID        = "no-id"         // the sender is there, without an account id
	stateNoThread    = "no-thread-row" // the conversation of a message is not in the database
	stateNoContent   = "no-content"    // the row has no content at all
)

// The bytes a record takes of an address and of a type of a picture.
const (
	maxURL  = 4 << 10
	maxType = 64
)

// refs collects the names of the pictures of a message on the server.
type refs struct {
	out   []message.Attachment
	total int
	state string // why some have no name here
}

func (r *refs) add(b []byte) {
	if r.total++; len(r.out) == rowcell.MaxList {
		return
	}
	id, ok := "", len(b) <= rowcell.MaxAddr
	if ok {
		id, ok = rowcell.Ident(b)
	}
	switch {
	case !ok:
		r.state = rowcell.StateTooLong
	case id != string(b):
		r.state = chat.StateAltered
	default:
		r.out = append(r.out, message.Attachment{SourceRef: id})
	}
}

func (r *refs) put(m *chat.Message) {
	m.Attachments = r.out
	rowcell.PutText(m.Raw, "media_id_state", r.state)
	if r.total > len(r.out) {
		m.Raw["attachments_total"] = int64(r.total)
	}
}

// direction is the one chat gives a message from the account sender.
func direction(sender, owner string) string {
	sender, owner = chat.Person{ID: sender}.Clean().ID, chat.Person{ID: owner}.Clean().ID
	switch {
	case sender == "" || owner == "":
		return message.DirUnknown
	case sender == owner:
		return message.DirOut
	}
	return message.DirIn
}

// status is what the state the app keeps of a message says in the direction it has.
func status(direction, state string) string {
	switch {
	case state == "FAILED":
		return message.StatusFailed
	case state == "PREPARING" || state == "SENDING":
		return message.StatusQueued
	case state == "COMMITTED" && direction == message.DirOut:
		return message.StatusSent
	case state == "COMMITTED" && direction == message.DirIn:
		return message.StatusReceived
	}
	return ""
}

// noContent is the state of a content that could not be decoded: one that is not there is another fact.
func noContent(b []byte, unknown any) string {
	if len(b) == 0 && unknown == nil {
		return stateNoContent
	}
	return stateUndecodable
}
