package present

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/locations"
)

// LocationGaps says which records can have a position that is not among those of t, "" when none is known.
func LocationGaps(t locations.Totals) string {
	note := ""
	if t.NotLifted > 0 {
		note = "The locations are not complete: " + Count(t.NotLifted) + " messages were read by a parser version that did not list positions yet. Parse their artifacts again to see theirs."
	}
	if t.NotIndexed > 0 {
		note = strings.TrimSpace(note + " " + Count(t.NotIndexed) + " photos or videos are from a gallery that stores no position for them: their files may hold one, listed here when the parser media.files has read them.")
	}
	return note
}
