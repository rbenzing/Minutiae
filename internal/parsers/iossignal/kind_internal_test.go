package iossignal

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

func TestDecodeRowSaysWhatTheRecordTypeIs(t *testing.T) {
	in, out, unk := message.DirIn, message.DirOut, message.DirUnknown
	want := map[int64]rowType{
		19: {classMessage, in, ""}, 21: {classMessage, out, ""},
		68: {classMessage, out, "payment"}, 75: {classMessage, in, "payment"}, 78: {classMessage, in, "archived_payment"}, 79: {classMessage, out, "archived_payment"},
		20: {classCall, unk, "call"}, 65: {classCall, unk, "group_call"},
		1: {classSystem, unk, "invalid_key_receiving"}, 9: {classSystem, unk, "error"}, 10: {classSystem, unk, "info"}, 13: {classSystem, unk, "verification_change"},
		17: {classSystem, unk, "invalid_key"}, 23: {classSystem, unk, "invalid_key_sending"}, 28: {classSystem, unk, "expiration_timer_update"},
		54: {classSystem, unk, "unknown_protocol_version"}, 70: {classSystem, unk, "undecrypted_message"}, 81: {classSystem, unk, "release_notes"},
		4: {classScreen, unk, "unread_marker"}, 5: {classScreen, unk, "block_offer"}, 7: {classScreen, unk, "profile_offer"}, 25: {classScreen, unk, "contact_offer"},
	}
	for v := int64(-2); v < 100; v++ {
		w, known := want[v]
		if !known {
			w = rowType{classUnknown, unk, ""}
		}
		if got := decodeRow(v); got != w {
			t.Errorf("record type %d: %+v, want %+v", v, got, w)
		}
	}
}

func TestInfoAndErrorLabels(t *testing.T) {
	for v, w := range map[int64]string{-1: "", 0: "session_ended", 3: "group_update", 13: "profile_update", 14: "number_change", 18: "thread_merge", 29: "message_pinned", 30: ""} {
		if got := infoLabel(v); got != w {
			t.Errorf("info %d: %q, want %q", v, got, w)
		}
	}
	for v, w := range map[int64]string{-1: "", 0: "no_session", 7: "identity_change", 8: "block_offer", 11: "decryption_failure", 12: ""} {
		if got := errorLabel(v); got != w {
			t.Errorf("error %d: %q, want %q", v, got, w)
		}
	}
}

func TestOutgoingState(t *testing.T) {
	for v, w := range map[int64][2]string{
		0: {message.StatusQueued, "sending"}, 1: {message.StatusFailed, "failed"}, 2: {message.StatusSent, "sent_obsolete"},
		3: {message.StatusDelivered, "delivered_obsolete"}, 4: {message.StatusSent, "sent"}, 5: {message.StatusQueued, "pending"},
		6: {message.StatusUnknown, ""}, -1: {message.StatusUnknown, ""},
	} {
		if s, l := outgoingState(v); s != w[0] || l != w[1] {
			t.Errorf("state %d: %q %q, want %v", v, s, l, w)
		}
	}
	for v, w := range map[int64]string{0: "failed", 2: "skipped", 4: "pending", 7: "viewed", 8: "", -1: ""} {
		if got := recipientState(v); got != w {
			t.Errorf("recipient state %d: %q, want %q", v, got, w)
		}
	}
}

// The call number of an interaction row: 1 to 13.
func TestInteractionCall(t *testing.T) {
	want := map[int64]callState{
		1: {call.DirIn, call.OutcomeAnswered, "incoming"}, 2: {call.DirOut, call.OutcomeAnswered, "outgoing"},
		3: {call.DirIn, call.OutcomeMissed, "incoming_missed"}, 4: {call.DirOut, call.OutcomeUnknown, "outgoing_incomplete"},
		5: {call.DirIn, call.OutcomeUnknown, "incoming_incomplete"}, 6: {call.DirIn, call.OutcomeMissed, "missed_identity_changed"},
		7: {call.DirIn, call.OutcomeRejected, "incoming_declined"}, 8: {call.DirOut, call.OutcomeUnknown, "outgoing_missed"},
		9: {call.DirIn, call.OutcomeAnswered, "answered_elsewhere"}, 10: {call.DirIn, call.OutcomeRejected, "declined_elsewhere"},
		11: {call.DirIn, call.OutcomeMissed, "busy_elsewhere"}, 12: {call.DirIn, call.OutcomeMissed, "missed_do_not_disturb"},
		13: {call.DirIn, call.OutcomeMissed, "missed_blocked_contact"},
	}
	for v := int64(-1); v < 20; v++ {
		w, known := want[v]
		if !known {
			w = callState{call.DirUnknown, call.OutcomeUnknown, ""}
		}
		if got := interactionCall(v); got != w {
			t.Errorf("call type %d: %+v, want %+v", v, got, w)
		}
	}
}

// The status numbers of a CallRecord are one space for every kind of call, so a status of another kind proves nothing.
func TestCallRecordStatus(t *testing.T) {
	for _, tc := range []struct {
		typ, status    int64
		dir            string
		outcome, label string
	}{
		{0, 0, call.DirIn, call.OutcomeUnknown, "pending"},
		{0, 1, call.DirIn, call.OutcomeAnswered, "accepted"},
		{1, 1, call.DirOut, call.OutcomeAnswered, "accepted"},
		{0, 2, call.DirIn, call.OutcomeRejected, "not_accepted"},
		{0, 2, call.DirOut, call.OutcomeUnknown, "not_accepted"},
		{1, 3, call.DirIn, call.OutcomeMissed, "incoming_missed"},
		{2, 4, call.DirIn, call.OutcomeUnknown, "generic"},
		{2, 5, call.DirIn, call.OutcomeAnswered, "joined"},
		{2, 6, call.DirIn, call.OutcomeAnswered, "ringing_accepted"},
		{2, 6, call.DirOut, call.OutcomeUnknown, "ringing_accepted"},
		{2, 7, call.DirIn, call.OutcomeRejected, "ringing_declined"},
		{2, 8, call.DirIn, call.OutcomeMissed, "ringing_missed"},
		{2, 9, call.DirIn, call.OutcomeUnknown, "ringing"},
		{2, 10, call.DirIn, call.OutcomeMissed, "ringing_missed_notification_profile"},
		{3, 11, call.DirOut, call.OutcomeUnknown, "generic"},
		{3, 12, call.DirOut, call.OutcomeAnswered, "joined"},
		{0, 5, call.DirIn, call.OutcomeUnknown, ""},
		{2, 1, call.DirIn, call.OutcomeUnknown, ""},
		{3, 4, call.DirIn, call.OutcomeUnknown, ""},
		{4, 1, call.DirIn, call.OutcomeUnknown, ""},
		{0, 13, call.DirIn, call.OutcomeUnknown, ""},
	} {
		if o, l := recordStatus(tc.typ, tc.status, tc.dir); o != tc.outcome || l != tc.label {
			t.Errorf("type %d status %d %s: %q %q, want %q %q", tc.typ, tc.status, tc.dir, o, l, tc.outcome, tc.label)
		}
	}
}
