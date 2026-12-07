package iostelegram

import (
	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// The fixed values of the participant mapping (design 10.2, rulings Q8, T5v2).
const (
	senderAuthorIsChat = "author-is-chat"
	fieldThreadTitle   = "thread.title"
)

// secretDialog says a key's peer is a secret chat: canonical, of namespace 3 (design 4.4).
func secretDialog(k postbox.MessageKey, keyOK bool) bool {
	p := postbox.SplitPeerID(k.PeerID)
	return keyOK && !p.Max && p.Canonical && p.Namespace == 3
}

// dialogOf states the dialog of a key's peer (design 10.2, rulings Q7, T5v2, T5s) and returns its address ("" when it
// has none): a user, group or channel dialog is addressed by its class (address; a namespace-2 peer whose t2 row is
// missing or unreadable is channel: with raw.peer_class_state); a secret chat by its TelegramSecretChat row's
// counterparty, with raw.secret_chat and raw.counterparty_state when the row gives none. raw.peer_class is the
// dialog's Postbox class (user, group, channel, community, secret) when its decoded row's class fits the namespace,
// else raw.peer_class_state (classFor, ruling T8d). A group or channel thread takes its title from the row, or states
// raw.thread_title_state. th is the key's thread. The error is a refused budget of the t2 join (plan 4I6c ruling T11b).
func dialogOf(raw map[string]any, p postbox.PeerID, packed int64, th *message.Thread, j joins) (string, error) {
	info, err := j.info(packed)
	if err != nil {
		return "", err
	}
	var dialog string
	switch p.Namespace {
	case 3:
		raw["secret_chat"] = true
		switch {
		case info.State != "":
			raw["counterparty_state"] = info.State
		case info.Class != "secret":
			raw["counterparty_state"] = joinBlobUndecided
		case info.HasCounterparty:
			if dialog, _, err = j.addr(info.Counterparty); err != nil {
				return "", err
			}
		}
		if dialog == "" && raw["counterparty_state"] == nil {
			raw["counterparty_state"] = fieldUndecided
		}
	default:
		dialog, _ = address(p, info)
	}
	// the dialog's class from its row's structure only, never from the namespace (ruling T8d)
	if cls, st := classFor(p, info); cls != "" {
		raw["peer_class"] = cls
	} else {
		raw["peer_class_state"] = st
	}
	if p.Namespace == 1 || p.Namespace == 2 {
		switch {
		case info.State != "":
			raw["thread_title_state"] = info.State
		case info.Title != "":
			th.Title = info.Title
			if info.TitleAltered {
				markText(raw, fieldThreadTitle)
			}
		case info.TitleState != "":
			raw["thread_title_state"] = info.TitleState
		}
	}
	return dialog, nil
}

// participantsOf are the participants of a message (design 10.2, rulings Q8, T5s) and whether they are unknown: none
// for a key without an addressable peer or a direction not read; out is to the dialog; in is from the stored author
// when it was read and set (in a user dialog an author other than the peer is raw.author_conflict; in a group or
// channel an author equal to the chat is raw.sender_basis author-is-chat; a namespace-2 author whose class the join
// cannot give states raw.author_peer_class_state, an author without an address raw.author_peer_state or
// raw.author_peer_namespace_label, rulings T8b, T8e), else from the dialog of a user or secret
// chat, else none with raw.sender_state absent (a group or channel post with no author). An author the entry did not
// reach leaves the sender undecided: none, with no sender state. The error is a refused budget of the t2 join (plan 4I6c ruling
// T11b).
func participantsOf(raw map[string]any, k postbox.MessageKey, keyOK bool, th *message.Thread, r entryRead, dir string, j joins) ([]message.Participant, bool, error) {
	if !keyOK {
		return nil, true, nil
	}
	p := postbox.SplitPeerID(k.PeerID)
	if p.Max || !p.Canonical || p.Namespace > 3 {
		return nil, true, nil
	}
	dialog, err := dialogOf(raw, p, k.PeerID, th, j)
	if err != nil {
		return nil, false, err
	}
	one := func(role, addr string) ([]message.Participant, bool, error) {
		if addr == "" {
			return nil, true, nil
		}
		return []message.Participant{{Role: role, Address: addr}}, false, nil
	}
	switch {
	case dir == message.DirOut:
		return one(message.RoleTo, dialog)
	case dir != message.DirIn || !r.read(postbox.FAuthor):
		return nil, true, nil
	}
	userLike := p.Namespace == 0 || p.Namespace == 3
	switch {
	case !r.en.HasAuthor && userLike:
		return one(message.RoleFrom, dialog)
	case !r.en.HasAuthor:
		raw["sender_state"] = senderAbsent
		return nil, true, nil
	case p.Namespace == 0 && r.en.Author != k.PeerID:
		raw["author_conflict"] = true
	case !userLike && r.en.Author == k.PeerID:
		raw["sender_basis"] = senderAuthorIsChat
	}
	a, st, err := j.addr(r.en.Author)
	if err != nil {
		return nil, false, err
	}
	if st != "" {
		raw["author_peer_class_state"] = st // rulings T8b, T8d
	}
	if a == "" {
		peerStateInto(raw, "author_peer", r.en.Author) // ruling T8e: never only participants_unknown
	}
	return one(message.RoleFrom, a)
}
