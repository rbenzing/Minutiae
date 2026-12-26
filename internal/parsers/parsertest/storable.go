package parsertest

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rbenzing/minutiae/internal/records"
)

const maxPayload = 16 << 20 // the limit of the records database

// AssertStorable says that the database takes the texts and the size of r. A record it refuses is a lost row.
func AssertStorable(t testing.TB, r records.Record) {
	t.Helper()
	var text func(v any)
	text = func(v any) {
		switch v := v.(type) {
		case string:
			if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				t.Fatalf("%s: the text %.60q cannot be stored", r.Locator, v)
			}
		case []any:
			for _, e := range v {
				text(e)
			}
		case map[string]any:
			for k, e := range v {
				text(k)
				text(e)
			}
		}
	}
	text(map[string]any{"summary": r.Summary, "body": r.Body, "locator": r.Locator, "payload": r.Payload})
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(r.Payload); err != nil || b.Len() > maxPayload {
		t.Fatalf("%s: a payload of %d bytes, %v", r.Locator, b.Len(), err)
	}
}
