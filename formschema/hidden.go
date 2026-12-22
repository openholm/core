package formschema

import (
	"bytes"
	"encoding/json"
	"strings"
)

// HiddenIn returns a test of JSON pointers into value (data of an object of schema): whether one is a field its
// condition hides, or lies under one. Nothing is hidden when either cannot be read.
func HiddenIn(schema, value json.RawMessage) func(pointer string) bool {
	none := func(string) bool { return false }
	if !bytes.Contains(schema, []byte(VisibleWhen)) {
		return none
	}
	var root map[string]any
	var v any
	if json.Unmarshal(schema, &root) != nil || json.Unmarshal(value, &v) != nil {
		return none
	}
	h := &hiddenTree{}
	findHidden(root, root, v, h)
	return func(pointer string) bool {
		if !strings.HasPrefix(pointer, "/") {
			return false
		}
		loc := strings.Split(pointer[1:], "/")
		for i, tok := range loc {
			loc[i] = unescape(tok)
		}
		return h.covers(loc)
	}
}
