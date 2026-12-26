package chat

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/jsontext"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/parse"
)

// maxJSONDepth is ample for the objects of a message; deeper ones are not read.
const maxJSONDepth = 32

// The states of a cell that holds a document.
const (
	StateUnreadable = "unreadable"     // it cannot be decoded
	StatePartly     = "partly-decoded" // what was read is there, something else in it could not be read
)

// Digits says that s is a number an application gives an account.
func Digits(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

// Document is the object in a JSON cell.
func Document(m parse.MapContext, c rowcell.Cells, name string) (o map[string]any, state string) {
	v, state := JSON(m, c, name)
	o, ok := v.(map[string]any)
	if !ok && state != "budget" {
		state = StateUnreadable
	}
	return o, state
}

// JSON is the value in a JSON cell, nil with a state when there is none. Some applications declare the column as text and
// write a BLOB.
func JSON(m parse.MapContext, c rowcell.Cells, name string) (v any, state string) {
	col := c.Cols.At(name)
	if col < 0 || c.Row.IsNull(col) {
		return nil, StateUnreadable
	}
	b, ok := c.Row.Blob(col)
	if !ok {
		b = c.Bytes(name)
	}
	if len(b) == 0 {
		return nil, StateUnreadable
	}
	bud := m.Input().Budget
	cost := int64(len(b)) * jsontext.Cost
	if bud.Alloc(cost) != nil {
		return nil, "budget"
	}
	defer bud.Free(cost)
	v, altered, err := jsontext.Read(b, maxJSONDepth)
	switch {
	case err != nil:
		return nil, StateUnreadable
	case altered:
		return v, StatePartly
	}
	return v, ""
}

// Str is a text or a whole number.
func Str(o map[string]any, key string) string {
	switch v := o[key].(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case jsontext.Number: // an identifier over the largest signed number
		if Digits(string(v)) {
			return string(v)
		}
	}
	return ""
}

// Obj is an object.
func Obj(o map[string]any, key string) map[string]any {
	v, _ := o[key].(map[string]any)
	return v
}

// Flag is true or false, nil when it is neither.
func Flag(o map[string]any, key string) *bool {
	if v, ok := o[key].(bool); ok {
		return &v
	}
	return nil
}

// Integer is a whole number.
func Integer(o map[string]any, key string) int64 {
	v, _ := o[key].(int64)
	return v
}
