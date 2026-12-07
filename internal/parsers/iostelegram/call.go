package iostelegram

import (
	"fmt"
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
	labelMissed          = "missed"        // the facts' word of the reason an incoming call was missed
	labelBusy            = "busy"          // the facts' word of the reason an incoming call was rejected
	durationNegative     = "negative"      // a stored duration below 0 (the 4I4 state)
	durationNoStart      = "no-start-time" // a positive duration whose start (the key timestamp) gives no time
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
// duration_s and the end time start+d from d when it is above 0, the start is known and unitCallDuration is seconds
// (else raw only: raw.duration_unit unestablished, or raw.duration_state negative or no-start-time, the 4I4 states of
// androidtelegram/call.go); a key the view cannot give (i, dr, d, vc) states its field state and no value (ruling
// T9d), a Nil one included (design 10.3 says nothing of Nil, so it stays type-mismatch, ruling T9c); the address
// user:<id> only for a canonical user dialog (else raw.address_state not-user-dialog). start is the key timestamp's
// time (nil when there is none). It returns the call and its end time; the action's fields are added to raw. The error
// is a refused budget of a key read, naming the action (plan 4I6c ruling T11b).
func callOf(k postbox.MessageKey, keyOK bool, dir string, start *records.Time, act postbox.Object, raw map[string]any) (call.Call, *records.Time, error) {
	c := call.Call{Direction: dir, Outcome: call.OutcomeUnknown, Kind: call.KindVoice, Service: channelTelegram}
	refused := func(err error) (call.Call, *records.Time, error) {
		return call.Call{}, nil, fmt.Errorf("the phone-call %s: %w", classAction, err)
	}
	id, ok, err := lookupInto(raw, "call_id_state", act, "i", postbox.TInt64)
	if err != nil {
		return refused(err)
	}
	if ok {
		raw["call_id"] = id.Int
	}
	vc, st, ok, err := lookup(act, "vc", postbox.TInt32)
	switch {
	case err != nil:
		return refused(err)
	case ok && vc.Int != 0:
		raw["video"] = true
		c.Kind = call.KindVideo
	case st != "":
		raw["video_state"] = st
		c.Kind = call.KindUnknown
	}
	dr, st, ok, err := lookup(act, "dr", postbox.TInt32)
	switch {
	case err != nil:
		return refused(err)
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
	d, st, ok, err := lookup(act, "d", postbox.TInt32)
	switch {
	case err != nil:
		return refused(err)
	case st != "":
		raw["duration_state"] = st
	case !ok:
	case unitCallDuration != "seconds":
		raw["duration"], raw["duration_unit"] = d.Int, unitUnestablished
	default:
		raw["duration"] = d.Int
		switch {
		case d.Int < 0:
			raw["duration_state"] = durationNegative
		case d.Int > 0 && start == nil:
			raw["duration_state"] = durationNoStart
		case d.Int > 0:
			secs := float64(d.Int)
			c.DurationS = &secs
			end = &records.Time{T: start.T.Add(time.Duration(d.Int) * time.Second), Basis: start.Basis}
			raw["time_end_basis"] = basisStartDuration
		}
	}
	if p := postbox.SplitPeerID(k.PeerID); keyOK && !p.Max && p.Canonical && p.Namespace == 0 {
		c.Address = "user:" + strconv.FormatInt(p.ID, 10)
	} else {
		raw["address_state"] = addressNotUserDialog
	}
	return c, end, nil
}
