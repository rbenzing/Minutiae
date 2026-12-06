package iostelegram

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// The caps of the plan's C1-C10 (C4): free texts are cut and say so, identifiers never are.
const (
	maxBody  = 256 << 10 // the message text (Body)
	maxName  = 1 << 10   // a name or a short free text (a file name, an author signature)
	maxText  = 4 << 10   // a longer free text (a venue title or address, a description)
	maxIdent = 1 << 10   // an identifier (a mime type, a PSA type): never cut, over it absent
)

// stateTooLong is the state of an identifier over its limit.
const stateTooLong = "too-long"

// ident is an identifier as stored, never cut (restated from androidtelegram/text.go, F29): within maxIdent it is
// returned cleaned (each invalid byte and NUL as U+FFFD); over it, nothing is returned and raw states <key>_state
// "too-long", <key>_len and <key>_sha256 (of the stored bytes). A stored text over the limit is refused before any copy.
func ident(raw map[string]any, key string, b []byte) (string, bool) {
	if len(b) <= maxIdent {
		if c := common.CleanText(b, maxIdent); !c.Truncated {
			return c.Text, true
		}
	}
	raw[key+"_state"] = stateTooLong
	raw[key+"_len"] = int64(len(b))
	raw[key+"_sha256"] = sha256Hex(b)
	return "", false
}

// sha256Hex is the lower-case hex SHA-256 of b: the digest raw keeps of a whole t7 entry (B12) and of an identifier it
// does not hold whole.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// cleanInto is b cleaned at limit (C4); a text the cleaning altered or cut is named flag in raw.text_flags.
func cleanInto(raw map[string]any, flag string, b []byte, limit int) string {
	cl := common.CleanText(b, limit)
	if len(cl.Flags) > 0 {
		markText(raw, flag)
	}
	return cl.Text
}

// markText names a text CleanText altered or cut in raw.text_flags: one comma-joined string of names, sorted
// (restated from androidtelegram/media.go, F29).
func markText(raw map[string]any, name string) {
	var names []string
	if s, ok := raw["text_flags"].(string); ok && s != "" {
		names = strings.Split(s, ",")
	}
	if slices.Contains(names, name) {
		return
	}
	names = append(names, name)
	slices.Sort(names)
	raw["text_flags"] = strings.Join(names, ",")
}
