package iostelegram

import (
	"strconv"
	"time"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
)

// The fixed values of the call mapping (design 10.3, plan "State vocabularies": Calls).
const (
	reasonNotRecorded    = "not-recorded"
	addressNotUserDialog = "not-user-dialog"
	basisStartDuration   = "start+duration"
	unitUnestablished    = "unestablished"
	labelMissed          = "missed" // the facts' word of the reason an incoming call was missed
	labelBusy            = "busy"   // the facts' word of the reason an incoming call was rejected
)

// callReasonLabel is the label facts.tsv gives a phone call's discard reason dr (call.reason.<n>, design 4.8), "" for
// one it names not.
func callReasonLabel(n int64) string {
	switch n {
	case 0:
		return callReason0
	case 1:
		return callReason1
	case 2:
		return callReason2
	case 3:
		return callReason3
	}
	return ""
}

// phoneCall is the action object of an entry whose first decoded TelegramMediaAction with a read raw value has the
// phone-call raw value of facts.tsv (design 10.3).
func (md mediaOut) phoneCall() (postbox.Object, bool) {
	if !md.hasAction || md.actionRaw != actionRawPhoneCall {
		return postbox.Object{}, false
	}
	return md.action, true
}

// callOf is the call of a phone-call action (design 10.3, rulings Q12 (the 4I4 precedent), Q13, Q15): direction as a
// message's; outcome missed for an incoming call whose reason the facts name missed, rejected for an incoming busy one,
// else unknown, with raw.label_reason for a named reason or raw.reason_state (not-recorded when no reason is stored,
// the field state when the view cannot give it); answered is never inferred, from a duration or anything else; kind
// video when vc is set, voice when it is clear or absent, unknown when the view cannot give it (raw.video_state);
// duration_s from d when it is above 0 and unitCallDuration is seconds (else raw only, with raw.duration_unit
// unestablished), and the end time start+d when the start is known; the address user:<id> only for a canonical user
// dialog (else raw.address_state not-user-dialog). start is the key timestamp's time (nil when there is none). It
// returns the call and its end time; the action's fields are added to raw.
func callOf(k postbox.MessageKey, keyOK bool, dir string, start *records.Time, act postbox.Object, raw map[string]any) (call.Call, *records.Time) {
	c := call.Call{Direction: dir, Outcome: call.OutcomeUnknown, Kind: call.KindVoice, Service: channelTelegram}
	if id, ok := lookupInto(raw, "call_id_state", act, "i", postbox.TInt64); ok {
		raw["call_id"] = id.Int
	}
	vc, st, ok := lookup(act, "vc", postbox.TInt32)
	switch {
	case ok && vc.Int != 0:
		raw["video"] = true
		c.Kind = call.KindVideo
	case st != "":
		raw["video_state"] = st
		c.Kind = call.KindUnknown
	}
	dr, st, ok := lookup(act, "dr", postbox.TInt32)
	switch {
	case ok:
		raw["reason"] = dr.Int
		switch label := callReasonLabel(dr.Int); {
		case label == labelMissed && dir == call.DirIn:
			c.Outcome = call.OutcomeMissed
		case label == labelBusy && dir == call.DirIn:
			c.Outcome = call.OutcomeRejected
		case label != "":
			raw["label_reason"] = label
		}
	case st == "":
		raw["reason_state"] = reasonNotRecorded
	default:
		raw["reason_state"] = st
	}
	var end *records.Time
	d, st, ok := lookup(act, "d", postbox.TInt32)
	switch {
	case st != "":
		raw["duration_state"] = st
	case !ok:
	case unitCallDuration != "seconds":
		raw["duration"], raw["duration_unit"] = d.Int, unitUnestablished
	default:
		raw["duration"] = d.Int
		if d.Int > 0 {
			secs := float64(d.Int)
			c.DurationS = &secs
			if start != nil {
				end = &records.Time{T: start.T.Add(time.Duration(d.Int) * time.Second), Basis: start.Basis}
				raw["time_end_basis"] = basisStartDuration
			}
		}
	}
	if p := postbox.SplitPeerID(k.PeerID); keyOK && !p.Max && p.Canonical && p.Namespace == 0 {
		c.Address = "user:" + strconv.FormatInt(p.ID, 10)
	} else {
		raw["address_state"] = addressNotUserDialog
	}
	return c, end
}
