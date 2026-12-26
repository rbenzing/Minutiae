package iossignal

import (
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

// class is what a row of model_TSInteraction is.
type class uint8

const (
	classUnknown class = iota // a number this parser does not know
	classMessage              // something a person wrote or sent
	classCall                 // the row of a call in the conversation
	classSystem               // an event of the conversation
	classScreen               // a marker or an offer the app draws; it says nothing of what happened
)

// rowType is a decoded recordType. Label is empty for a plain message and for an unknown number.
type rowType struct {
	Class     class
	Direction string
	Label     string
}

// decodeRow says what recordType v is. It alone gives the direction of a message; the app has no column for it.
func decodeRow(v int64) rowType {
	switch v {
	case 19:
		return rowType{classMessage, message.DirIn, ""}
	case 21:
		return rowType{classMessage, message.DirOut, ""}
	case 68:
		return rowType{classMessage, message.DirOut, "payment"}
	case 75:
		return rowType{classMessage, message.DirIn, "payment"}
	case 78:
		return rowType{classMessage, message.DirIn, "archived_payment"}
	case 79:
		return rowType{classMessage, message.DirOut, "archived_payment"}
	}
	for c, labels := range map[class]map[int64]string{
		classCall:   {20: "call", 65: "group_call"},
		classScreen: {4: "unread_marker", 5: "block_offer", 7: "profile_offer", 25: "contact_offer"},
		classSystem: {
			1: "invalid_key_receiving", 9: "error", 10: "info", 13: "verification_change", 17: "invalid_key", 23: "invalid_key_sending",
			28: "expiration_timer_update", 54: "unknown_protocol_version", 70: "undecrypted_message", 81: "release_notes",
		},
	} {
		if l := labels[v]; l != "" {
			return rowType{c, message.DirUnknown, l}
		}
	}
	return rowType{classUnknown, message.DirUnknown, ""}
}

func labelAt(labels []string, v int64) string {
	if v < 0 || v >= int64(len(labels)) {
		return ""
	}
	return labels[v]
}

// infoLabel names messageType of an info row.
func infoLabel(v int64) string {
	return labelAt([]string{
		"session_ended", "user_not_registered", "unsupported_message", "group_update", "group_quit", "expiration_timer_update",
		"contact_offer", "verification_change", "user_profile_offer", "group_profile_offer", "unknown_protocol_version", "contact_joined",
		"synced_thread", "profile_update", "number_change", "recipient_hidden", "payment_activation_request", "payments_activated",
		"thread_merge", "session_switchover", "reported_spam", "learned_profile_name", "blocked", "blocked_group", "unblocked",
		"unblocked_group", "message_request_accepted", "session_ended_by_other", "poll_ended", "message_pinned",
	}, v)
}

// errorLabel names errorType of an error row.
func errorLabel(v int64) string {
	return labelAt([]string{
		"no_session", "wrong_trusted_key", "invalid_key", "missing_key_id", "invalid_message", "duplicate_message", "invalid_version",
		"identity_change", "block_offer", "group_creation_failed", "session_refresh", "decryption_failure",
	}, v)
}

// outgoingState is storedMessageState of an outgoing row.
func outgoingState(v int64) (status, label string) {
	label = labelAt([]string{"sending", "failed", "sent_obsolete", "delivered_obsolete", "sent", "pending"}, v)
	switch v {
	case 0, 5:
		return message.StatusQueued, label
	case 1:
		return message.StatusFailed, label
	case 2, 4:
		return message.StatusSent, label
	case 3:
		return message.StatusDelivered, label
	}
	return message.StatusUnknown, label
}

// recipientState names the state of one recipient of an outgoing message.
func recipientState(v int64) string {
	return labelAt([]string{"failed", "sending", "skipped", "sent", "pending", "delivered", "read", "viewed"}, v)
}

// callState is what a number says of a call.
type callState struct{ Direction, Outcome, Label string }

// interactionCall is callType of a call row in the conversation. An outgoing call has another number until it connects,
// so the plain one was answered. "Elsewhere" is another device of the same account.
func interactionCall(v int64) callState {
	in := func(outcome, label string) callState { return callState{call.DirIn, outcome, label} }
	out := func(outcome, label string) callState { return callState{call.DirOut, outcome, label} }
	switch v {
	case 1:
		return in(call.OutcomeAnswered, "incoming")
	case 2:
		return out(call.OutcomeAnswered, "outgoing")
	case 3:
		return in(call.OutcomeMissed, "incoming_missed")
	case 4:
		return out(call.OutcomeUnknown, "outgoing_incomplete")
	case 5:
		return in(call.OutcomeUnknown, "incoming_incomplete")
	case 6:
		return in(call.OutcomeMissed, "missed_identity_changed")
	case 7:
		return in(call.OutcomeRejected, "incoming_declined")
	case 8:
		return out(call.OutcomeUnknown, "outgoing_missed")
	case 9:
		return in(call.OutcomeAnswered, "answered_elsewhere")
	case 10:
		return in(call.OutcomeRejected, "declined_elsewhere")
	case 11:
		return in(call.OutcomeMissed, "busy_elsewhere")
	case 12:
		return in(call.OutcomeMissed, "missed_do_not_disturb")
	case 13:
		return in(call.OutcomeMissed, "missed_blocked_contact")
	}
	return callState{call.DirUnknown, call.OutcomeUnknown, ""}
}

// The kinds of a CallRecord.
const (
	recordAudio = 0
	recordVideo = 1
	recordGroup = 2
	recordLink  = 3
)

// recordStatus is the status of a CallRecord of kind typ. A status that belongs to another kind proves nothing. An
// outgoing group ring is stored as accepted when it starts, so it does not say that anyone answered.
func recordStatus(typ, status int64, direction string) (outcome, label string) {
	outcome = call.OutcomeUnknown
	switch {
	case (typ == recordAudio || typ == recordVideo) && status >= 0 && status <= 3:
		switch status {
		case 1:
			outcome = call.OutcomeAnswered
		case 2:
			if direction == call.DirIn { // declined on purpose; for an outgoing one the other side did not accept
				outcome = call.OutcomeRejected
			}
		case 3:
			outcome = call.OutcomeMissed
		}
		label = labelAt([]string{"pending", "accepted", "not_accepted", "incoming_missed"}, status)
	case typ == recordGroup && status >= 4 && status <= 10:
		switch status {
		case 5:
			outcome = call.OutcomeAnswered
		case 6:
			if direction == call.DirIn {
				outcome = call.OutcomeAnswered
			}
		case 7:
			outcome = call.OutcomeRejected
		case 8, 10:
			outcome = call.OutcomeMissed
		}
		label = labelAt([]string{
			"generic", "joined", "ringing_accepted", "ringing_declined", "ringing_missed", "ringing", "ringing_missed_notification_profile",
		}, status-4)
	case typ == recordLink && status == 11:
		label = "generic"
	case typ == recordLink && status == 12:
		outcome, label = call.OutcomeAnswered, "joined"
	}
	return outcome, label
}
