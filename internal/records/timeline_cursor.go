package records

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// eventCursorPrefix is the version of a timeline cursor; a list cursor ("v1.") is not one, and a timeline cursor is
// not a list cursor.
const eventCursorPrefix = "e1."

// eventCursor is the keyset position after the last event of a timeline page: its direction, the event's ts and
// record id, whether it is a named event (N 1) and its kind (K, "" for the main event), bound to the timeline that
// produced it by F (see TimelineQuery.fingerprint). The wire form is "e1." + base64url(JSON{d,ts,id,n,k,f}).
type eventCursor struct {
	D  int    `json:"d"` // 1 = descending
	TS int64  `json:"ts"`
	ID int64  `json:"id"`
	N  int    `json:"n"` // 1 = a named event
	K  string `json:"k"` // the kind of a named event
	F  string `json:"f"`
}

func (c eventCursor) encode() string {
	b, err := json.Marshal(c)
	if err != nil { // cannot happen: integers and strings
		panic(fmt.Sprintf("records: encode timeline cursor: %v", err))
	}
	return eventCursorPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// rank is the cursor's place among the events of one record at one time.
func (c eventCursor) rank() eventRank { return eventRank{named: c.N == 1, kind: c.K} }

func (c eventCursor) invalid() string {
	switch {
	case c.D != 0 && c.D != 1:
		return "direction is not 0 or 1"
	case c.N != 0 && c.N != 1:
		return "named flag is not 0 or 1"
	case c.N == 0 && c.K != "":
		return "a main event carries a kind"
	case c.N == 1 && !kindRE.MatchString(c.K):
		return "kind is not a time kind"
	case c.ID < 1:
		return "id is not positive"
	case !validFingerprint(c.F):
		return "timeline fingerprint is not 32 lower-case hex digits"
	}
	return ""
}

// decodeEventCursor parses and validates a timeline cursor as strictly as decodeCursor does a list cursor: anything
// encode would not produce is ErrBadCursor.
func decodeEventCursor(s string) (eventCursor, error) {
	bad := func(why string) (eventCursor, error) { return eventCursor{}, fmt.Errorf("%w: %s", ErrBadCursor, why) }
	if len(s) > maxCursorLen {
		return bad("too long")
	}
	body, ok := strings.CutPrefix(s, eventCursorPrefix)
	if !ok {
		return bad("not a timeline cursor")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil {
		return bad("not base64url")
	}
	var w struct {
		D  *int    `json:"d"`
		TS *int64  `json:"ts"`
		ID *int64  `json:"id"`
		N  *int    `json:"n"`
		K  *string `json:"k"`
		F  *string `json:"f"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return bad("not the expected JSON")
	}
	if w.D == nil || w.TS == nil || w.ID == nil || w.N == nil || w.K == nil || w.F == nil {
		return bad("a field is missing")
	}
	c := eventCursor{D: *w.D, TS: *w.TS, ID: *w.ID, N: *w.N, K: *w.K, F: *w.F}
	if why := c.invalid(); why != "" {
		return bad(why)
	}
	if c.encode() != s {
		return bad("not in canonical form")
	}
	return c, nil
}
