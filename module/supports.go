package module

import (
	"bytes"
	"encoding/json"
	"slices"

	"openholm.com/core/theme"
)

// Theme supports: helpers that read a theme's theme.Supports against a module schema. Only top-level
// properties are named; the required ones, those marked "x-openholm-always" (read by the core or a module itself, not by
// the theme's templates) and a content type's title field are always used.

// UnusedMark is the schema keyword the admin manifest sets on a top-level property the site's theme does not use: the
// admin hides the field and keeps its value.
const UnusedMark = "x-openholm-unused"

// AlwaysMark is the schema keyword a module sets on a top-level property that is used whatever the theme declares.
const AlwaysMark = "x-openholm-always"

// AlwaysUsed returns the schema object fragment (a property's schema, as a module writes it) marked AlwaysMark: the
// field is read by the core or the module itself, so a theme's supports never hides it. A fragment that is not an
// object is returned as is.
func AlwaysUsed(fragment string) string {
	ps, ok := objectPairs(json.RawMessage(fragment))
	if !ok {
		return fragment
	}
	if slices.ContainsFunc(ps, func(p pair) bool { return p.key == AlwaysMark }) {
		return fragment
	}
	return string(encodePairs(append(ps, pair{AlwaysMark, json.RawMessage(`true`)})))
}

// BlockSupported reports whether the theme with s renders the module block type typ. Ask it for module block types
// only: a theme's own block types are always supported.
func BlockSupported(s *theme.Supports, typ string) bool {
	if s == nil || s.Blocks == nil {
		return true
	}
	_, ok := s.Blocks[typ]
	return ok
}

// UnusedBlockFields returns, sorted, the top-level data properties of block type typ (schema: its data schema) the
// theme with s does not use; nil when every one is used or typ is not listed (an unsupported type has no form).
func UnusedBlockFields(s *theme.Supports, typ string, schema json.RawMessage) []string {
	if s == nil || s.Blocks == nil {
		return nil
	}
	list, ok := s.Blocks[typ]
	if !ok {
		return nil
	}
	return unused(list, schema, "")
}

// UnusedTypeFields returns, sorted, the top-level fields of content type typ (schema: its fields schema) the theme
// with s does not use; titleField is always used. Nil when every field is used.
func UnusedTypeFields(s *theme.Supports, typ string, schema json.RawMessage, titleField string) []string {
	if s == nil {
		return nil
	}
	list, ok := s.Types[typ]
	if !ok {
		return nil
	}
	return unused(list, schema, titleField)
}

func unused(list theme.FieldList, schema json.RawMessage, keep string) []string {
	if list.All {
		return nil
	}
	var root struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Always bool `json:"x-openholm-always"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &root) != nil {
		return nil
	}
	var out []string
	for name, p := range root.Properties {
		if p.Always || name == keep || slices.Contains(list.Names, name) || slices.Contains(root.Required, name) {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// MarkUnused returns schema with "x-openholm-unused": true on each named top-level property, the properties in their
// order; schema itself when names is empty or it cannot be read.
func MarkUnused(schema json.RawMessage, names []string) json.RawMessage {
	if len(names) == 0 {
		return schema
	}
	return rewriteProps(schema, func(props []pair) []pair {
		for i, p := range props {
			if !slices.Contains(names, p.key) {
				continue
			}
			fields, ok := objectPairs(p.val)
			if !ok {
				continue
			}
			if !slices.ContainsFunc(fields, func(f pair) bool { return f.key == UnusedMark }) {
				fields = append(fields, pair{UnusedMark, json.RawMessage(`true`)})
			}
			props[i].val = encodePairs(fields)
		}
		return props
	})
}

// StripUnused returns schema without the top-level properties marked "x-openholm-unused" (MCP: an agent never sees a field
// the theme does not use); schema itself when none is marked.
func StripUnused(schema json.RawMessage) json.RawMessage {
	marked := func(p pair) bool {
		var m map[string]json.RawMessage
		return json.Unmarshal(p.val, &m) == nil && string(bytes.TrimSpace(m[UnusedMark])) == "true"
	}
	var root struct {
		Properties json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &root) != nil {
		return schema
	}
	props, ok := objectPairs(root.Properties)
	if !ok || !slices.ContainsFunc(props, marked) {
		return schema
	}
	return rewriteProps(schema, func(props []pair) []pair { return slices.DeleteFunc(props, marked) })
}

// pair is one member of a JSON object, its value as written.
type pair struct {
	key string
	val json.RawMessage
}

// rewriteProps applies f to the members of schema's root "properties" object, keeping every member's order.
func rewriteProps(schema json.RawMessage, f func([]pair) []pair) json.RawMessage {
	root, ok := objectPairs(schema)
	if !ok {
		return schema
	}
	for i, p := range root {
		if p.key != "properties" {
			continue
		}
		props, ok := objectPairs(p.val)
		if !ok {
			return schema
		}
		root[i].val = encodePairs(f(props))
		return encodePairs(root)
	}
	return schema
}

// objectPairs reads the members of the JSON object raw in order; false when raw is not an object.
func objectPairs(raw json.RawMessage) ([]pair, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	out := []pair{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		out = append(out, pair{key, v})
	}
	return out, true
}

func encodePairs(ps []pair) json.RawMessage {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range ps {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(p.key)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(p.val)
	}
	buf.WriteByte('}')
	return buf.Bytes()
}
