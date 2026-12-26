package androidsignal

import "github.com/rbenzing/minutiae/internal/recordtypes/message"

// The column message.type packs three things: a base type in the lowest five bits, flags above them, and a special type
// in bits 32 to 35. The base type alone gives the direction.

// class is what a row of the message table is.
type class uint8

const (
	classUnknown       class = iota // a number this parser does not know
	classMessage                    // something a person wrote or sent
	classCall                       // the event row of a call
	classSystem                     // an event the app shows in the conversation
	classStoryReaction              // an emoji sent as a reaction to a story
)

// bodyFormat is what the column body holds for a type. Only bodyText is text.
type bodyFormat uint8

const (
	bodyOpaque            bodyFormat = iota // an encoded value that is not decoded, or an unknown one
	bodyText                                // plain text
	bodyGroupCall                           // GroupCallUpdateDetails
	bodyProfileChange                       // ProfileChangeDetails, in old rows only
	bodyThreadMerge                         // ThreadMergeEvent
	bodySessionSwitchover                   // SessionSwitchoverEvent
	bodyPayment                             // the id of a row of payments
)

const (
	maskBase    = 0x1F
	maskSpecial = 0xF00000000
	maskAll     = 0xFFFFFFFFF
	baseInbox   = 20

	flagIdentityChanged  = 0x200
	flagIdentityDefault  = 0x2000
	flagIdentityVerified = 0x4000
	maskKeyExchange      = 0x8000 | 0x800 | 0x400
	flagGroupUpdate      = 0x10000
	flagGroupLeave       = 0x20000
	flagTimerUpdate      = 0x40000
	flagEndSession       = 0x400000
	maskSessionRefresh   = 0x3E000000

	// maskKnown are the bits the app gives a meaning: beside the ones above, 0x80 and 0x40 (delivery), 0x800000 and
	// 0x200000 (encrypted transport).
	maskKnown = maskBase | maskSpecial | flagIdentityChanged | flagIdentityDefault | flagIdentityVerified | maskKeyExchange |
		flagGroupUpdate | flagGroupLeave | flagTimerUpdate | flagEndSession | maskSessionRefresh | 0x80 | 0x40 | 0x800000 | 0x200000
)

// msgType is a decoded message.type. Label names an event; it is empty for a message and for an unknown type.
type msgType struct {
	Direction, Status, Label string
	Class                    class
	Body                     bodyFormat
	Extra                    int64 // bits without a known meaning, beside a type that is known
}

// decodeType says what v means. An unknown base or special type gives classUnknown; the direction is still stated when the
// base type is one of a message. Unknown flag bits do not hide the message: they are in Extra.
func decodeType(v int64) msgType {
	if v&^maskAll != 0 {
		return msgType{Direction: message.DirUnknown}
	}
	base := v & maskBase
	if base < baseInbox { // these types stand alone: the app compares the whole number
		if v != base {
			return msgType{Direction: message.DirUnknown}
		}
		return eventType(base)
	}
	k := msgType{Direction: message.DirOut, Class: classMessage, Body: bodyText}
	switch base {
	case baseInbox:
		k.Direction, k.Status = message.DirIn, message.StatusReceived
	case 21, 22, 25, 26:
		k.Status = message.StatusQueued
	case 23:
		k.Status = message.StatusSent
	case 24:
		k.Status = message.StatusFailed
	case 27:
		k.Direction, k.Status, k.Label = message.DirUnknown, message.StatusDraft, "draft"
	case 28: // not sent, on purpose
		k.Status = message.StatusUnknown
	default:
		return msgType{Direction: message.DirUnknown}
	}
	k.Extra = v &^ maskKnown
	if s := v & maskSpecial; s != 0 {
		return k.special(s >> 32)
	}
	return k.flagged(v)
}

func (k msgType) as(c class, label string, b bodyFormat) msgType {
	k.Class, k.Label, k.Body = c, label, b
	return k
}

func (k msgType) special(s int64) msgType {
	switch s {
	case 0x1:
		return k.as(classStoryReaction, "story_reaction", bodyText)
	case 0x2:
		return k.as(classSystem, "gift_badge", bodyOpaque)
	case 0x3:
		return k.as(classSystem, "payment", bodyPayment)
	case 0x4:
		return k.as(classSystem, "payment_activation_request", bodyText)
	case 0x5:
		return k.as(classSystem, "reported_spam", bodyText)
	case 0x6:
		return k.as(classSystem, "message_request_accepted", bodyText)
	case 0x8:
		return k.as(classSystem, "payments_activated", bodyText)
	case 0x9:
		return k.as(classSystem, "payment_tombstone", bodyOpaque)
	case 0xA:
		return k.as(classSystem, "blocked", bodyText)
	case 0xB:
		return k.as(classSystem, "unblocked", bodyText)
	case 0xC:
		return k.as(classSystem, "poll_ended", bodyText)
	case 0xD:
		return k.as(classSystem, "message_pinned", bodyText)
	}
	return k.as(classUnknown, "", bodyOpaque)
}

func (k msgType) flagged(v int64) msgType {
	switch {
	case v&flagGroupLeave != 0:
		return k.as(classSystem, "group_leave", bodyOpaque)
	case v&flagGroupUpdate != 0:
		return k.as(classSystem, "group_update", bodyOpaque)
	case v&flagTimerUpdate != 0:
		return k.as(classSystem, "expiration_timer_update", bodyText)
	case v&flagEndSession != 0:
		return k.as(classSystem, "end_session", bodyText)
	case v&flagIdentityChanged != 0:
		return k.as(classSystem, "identity_changed", bodyText)
	case v&flagIdentityVerified != 0:
		return k.as(classSystem, "identity_verified", bodyText)
	case v&flagIdentityDefault != 0:
		return k.as(classSystem, "identity_unverified", bodyText)
	case v&maskKeyExchange != 0:
		return k.as(classSystem, "key_exchange", bodyOpaque)
	case v&maskSessionRefresh != 0:
		return k.as(classSystem, "session_refresh", bodyText)
	}
	return k
}

// eventType is a type below the ones of messages.
func eventType(base int64) msgType {
	k := msgType{Direction: message.DirUnknown}
	callRow := func(dir, label string) msgType {
		k.Direction = dir
		return k.as(classCall, label, bodyText)
	}
	switch base {
	case 1:
		return callRow(message.DirIn, "incoming_audio_call")
	case 2:
		return callRow(message.DirOut, "outgoing_audio_call")
	case 3:
		return callRow(message.DirIn, "missed_audio_call")
	case 8:
		return callRow(message.DirIn, "missed_video_call")
	case 10:
		return callRow(message.DirIn, "incoming_video_call")
	case 11:
		return callRow(message.DirOut, "outgoing_video_call")
	case 12:
		return k.as(classCall, "group_call", bodyGroupCall)
	case 4:
		return k.as(classSystem, "contact_joined", bodyText)
	case 5:
		return k.as(classSystem, "unsupported_message", bodyText)
	case 6:
		return k.as(classSystem, "invalid_message", bodyText)
	case 7:
		return k.as(classSystem, "profile_change", bodyProfileChange)
	case 9:
		return k.as(classSystem, "group_v1_migration", bodyOpaque)
	case 13:
		return k.as(classSystem, "bad_decrypt", bodyText)
	case 14:
		return k.as(classSystem, "number_change", bodyText)
	case 15:
		return k.as(classSystem, "donation_request", bodyText)
	case 16:
		return k.as(classSystem, "thread_merge", bodyThreadMerge)
	case 17:
		return k.as(classSystem, "sms_export", bodyText)
	case 18:
		return k.as(classSystem, "session_switchover", bodySessionSwitchover)
	}
	return k
}
