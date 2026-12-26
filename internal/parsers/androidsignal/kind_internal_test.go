package androidsignal

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/recordtypes/message"
)

const (
	securePush = 0x800000 | 0x200000
	in, out    = message.DirIn, message.DirOut
	unk        = message.DirUnknown
)

func TestDecodeTypeStatesWhatTheNumberSays(t *testing.T) {
	for _, tc := range []struct {
		name  string
		v     int64
		dir   string
		class class
		label string
		body  bodyFormat
	}{
		{"received", 20 | securePush, in, classMessage, "", bodyText},
		{"sent", 23 | securePush, out, classMessage, "", bodyText},
		{"sending", 22 | securePush, out, classMessage, "", bodyText},
		{"outbox", 21 | securePush, out, classMessage, "", bodyText},
		{"failed", 24 | securePush, out, classMessage, "", bodyText},
		{"pending secure fallback", 25, out, classMessage, "", bodyText},
		{"pending insecure fallback", 26, out, classMessage, "", bodyText},
		{"skipped", 28 | securePush, out, classMessage, "", bodyText},
		{"draft", 27, unk, classMessage, "draft", bodyText},

		{"incoming audio call", 1, in, classCall, "incoming_audio_call", bodyText},
		{"outgoing audio call", 2, out, classCall, "outgoing_audio_call", bodyText},
		{"missed audio call", 3, in, classCall, "missed_audio_call", bodyText},
		{"missed video call", 8, in, classCall, "missed_video_call", bodyText},
		{"incoming video call", 10, in, classCall, "incoming_video_call", bodyText},
		{"outgoing video call", 11, out, classCall, "outgoing_video_call", bodyText},
		{"group call", 12, unk, classCall, "group_call", bodyGroupCall},

		{"joined", 4, unk, classSystem, "contact_joined", bodyText},
		{"unsupported", 5, unk, classSystem, "unsupported_message", bodyText},
		{"invalid", 6, unk, classSystem, "invalid_message", bodyText},
		{"profile change", 7, unk, classSystem, "profile_change", bodyProfileChange},
		{"migration", 9, unk, classSystem, "group_v1_migration", bodyOpaque},
		{"bad decrypt", 13, unk, classSystem, "bad_decrypt", bodyText},
		{"number change", 14, unk, classSystem, "number_change", bodyText},
		{"donation", 15, unk, classSystem, "donation_request", bodyText},
		{"thread merge", 16, unk, classSystem, "thread_merge", bodyThreadMerge},
		{"sms export", 17, unk, classSystem, "sms_export", bodyText},
		{"session switchover", 18, unk, classSystem, "session_switchover", bodySessionSwitchover},

		{"group update received", 20 | securePush | 0x10000 | 0x80000, in, classSystem, "group_update", bodyOpaque},
		{"group update sent", 23 | securePush | 0x10000 | 0x80000, out, classSystem, "group_update", bodyOpaque},
		{"group leave", 20 | 0x20000, in, classSystem, "group_leave", bodyOpaque},
		{"group v2 leave", 23 | 0xB0000, out, classSystem, "group_leave", bodyOpaque},
		{"timer", 23 | securePush | 0x40000, out, classSystem, "expiration_timer_update", bodyText},
		{"end session", 20 | 0x400000, in, classSystem, "end_session", bodyText},
		{"key exchange", 20 | 0x8000, in, classSystem, "key_exchange", bodyOpaque},
		{"identity changed", 20 | 0x200, in, classSystem, "identity_changed", bodyText},
		{"identity verified", 23 | 0x4000, out, classSystem, "identity_verified", bodyText},
		{"identity default", 23 | 0x2000, out, classSystem, "identity_unverified", bodyText},
		{"session refresh", 20 | 0x10000000, in, classSystem, "session_refresh", bodyText},

		{"story reaction", 20 | securePush | 1<<32, in, classStoryReaction, "story_reaction", bodyText},
		{"gift badge", 23 | securePush | 2<<32, out, classSystem, "gift_badge", bodyOpaque},
		{"payment", 20 | securePush | 3<<32, in, classSystem, "payment", bodyPayment},
		{"payment request", 20 | 4<<32, in, classSystem, "payment_activation_request", bodyText},
		{"spam", 20 | 5<<32, in, classSystem, "reported_spam", bodyText},
		{"request accepted", 20 | 6<<32, in, classSystem, "message_request_accepted", bodyText},
		{"payments on", 20 | 8<<32, in, classSystem, "payments_activated", bodyText},
		{"payment tombstone", 20 | 9<<32, in, classSystem, "payment_tombstone", bodyOpaque},
		{"blocked", 20 | 0xA<<32, in, classSystem, "blocked", bodyText},
		{"unblocked", 20 | 0xB<<32, in, classSystem, "unblocked", bodyText},
		{"poll ended", 20 | 0xC<<32, in, classSystem, "poll_ended", bodyText},
		{"pinned", 20 | 0xD<<32, in, classSystem, "message_pinned", bodyText},

		// a number nobody described: the parser claims nothing about the row
		{"zero", 0, unk, classUnknown, "", bodyOpaque},
		{"base 19", 19, unk, classUnknown, "", bodyOpaque},
		{"base 31", 31, unk, classUnknown, "", bodyOpaque},
		{"special 7", 20 | 7<<32, in, classUnknown, "", bodyOpaque},
		{"special F", 23 | 0xF<<32, out, classUnknown, "", bodyOpaque},
		{"a bit above the mask", 20 | 1<<40, unk, classUnknown, "", bodyOpaque},
		{"negative", -1, unk, classUnknown, "", bodyOpaque},
		{"a call number with flags", 1 | securePush, unk, classUnknown, "", bodyOpaque},
	} {
		got := decodeType(tc.v)
		if got.Direction != tc.dir || got.Class != tc.class || got.Label != tc.label || got.Body != tc.body {
			t.Errorf("%s (%#x): %+v", tc.name, tc.v, got)
		}
	}
}

func TestDecodeTypeStatus(t *testing.T) {
	for v, want := range map[int64]string{
		20: message.StatusReceived, 21: message.StatusQueued, 22: message.StatusQueued, 23: message.StatusSent, 24: message.StatusFailed,
		25: message.StatusQueued, 26: message.StatusQueued, 27: message.StatusDraft, 28: message.StatusUnknown, 4: "", 12: "", 19: "",
	} {
		if got := decodeType(v).Status; got != want {
			t.Errorf("%d: %q, want %q", v, got, want)
		}
	}
}

func FuzzDecodeType(f *testing.F) {
	f.Add(int64(20|securePush), int64(0x10000))
	f.Fuzz(func(t *testing.T, v, flags int64) {
		k := decodeType(v)
		if k.Class == classUnknown && (k.Label != "" || k.Body != bodyOpaque) {
			t.Fatalf("%#x: an unknown type is described: %+v", v, k)
		}
		if o := decodeType(v ^ flags&0xFFFFE0); o.Class != classUnknown && k.Class != classUnknown && o.Direction != k.Direction {
			t.Fatalf("%#x: a flag changes the direction: %+v, %+v", v, k, o)
		}
	})
}
