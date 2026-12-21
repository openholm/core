package theme

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Supports is the theme.json "supports" section: the module block types the theme renders and, per block
// type and per content type, the top-level fields it uses. A nil *Supports supports everything (themes without the
// section). The theme's own block types are always supported and are not listed.
type Supports struct {
	// Blocks: module block type → its fields the theme uses. Nil (no "blocks" key): every block type. Present: only
	// the listed types; the others are not offered in the editor and not rendered.
	Blocks map[string]FieldList `json:"blocks"`
	// Types: content type ("pages.page") → its fields the theme uses. A type not listed: every field.
	Types map[string]FieldList `json:"types"`
}

// FieldList is "*" (All: every field) or a list of top-level field names. The required fields, the fields marked
// "x-openholm-always" and a content type's title field are used whatever the list says (module.UnusedTypeFields).
type FieldList struct {
	All   bool
	Names []string
}

var errFieldList = errors.New(`supports: want "*" or a list of field names`)

// UnmarshalJSON reads "*" or an array of strings; an empty array is a list of no names (not nil).
func (f *FieldList) UnmarshalJSON(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || s != "*" {
			return errFieldList
		}
		*f = FieldList{All: true}
		return nil
	}
	if len(raw) == 0 || raw[0] != '[' {
		return errFieldList
	}
	names := []string{}
	if err := json.Unmarshal(raw, &names); err != nil {
		return errFieldList
	}
	*f = FieldList{Names: names}
	return nil
}

// MarshalJSON writes the form UnmarshalJSON reads.
func (f FieldList) MarshalJSON() ([]byte, error) {
	if f.All {
		return []byte(`"*"`), nil
	}
	if f.Names == nil {
		return []byte(`[]`), nil
	}
	return json.Marshal(f.Names)
}
