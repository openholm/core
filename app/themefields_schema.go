package app

import (
	"encoding/json"
	"slices"
	"strings"
)

// schemaNode is one node of a block or content-type data schema, as far as theme check follows it: the
// named properties of an object, the element of an array, or an open node below which any name may exist.
type schemaNode struct {
	props    map[string]*schemaNode // nil: not an object with known properties
	items    *schemaNode            // the array element; nil when not an array or unknown
	open     bool                   // any key may exist below: no properties, additionalProperties not false, an unresolved $ref, media, spans
	required map[string]bool
	always   map[string]bool // properties marked "x-openholm-always"
}

// refDepth bounds the $ref resolutions on one path: a deeper (or cyclic) schema ends in an open node.
const refDepth = 8

var openNode = &schemaNode{open: true}

// parseSchemaNode reads a JSON Schema; never nil. What the check cannot follow (an unparsable schema, an outside
// $ref, oneOf/anyOf/allOf) is an open node.
func parseSchemaNode(raw json.RawMessage) *schemaNode {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return openNode
	}
	return buildSchemaNode(root, root, 0)
}

func buildSchemaNode(s, root map[string]any, depth int) *schemaNode {
	if ref, ok := s["$ref"].(string); ok {
		target := resolveRef(root, ref)
		if target == nil || depth >= refDepth {
			return openNode
		}
		return buildSchemaNode(target, root, depth+1)
	}
	if _, media := s["x-openholm-media"]; media {
		return openNode // the template gets a *module.MediaRef
	}
	for _, k := range []string{"oneOf", "anyOf", "allOf"} {
		if _, ok := s[k]; ok {
			return openNode
		}
	}
	n := &schemaNode{}
	if props, ok := s["properties"].(map[string]any); ok {
		if moreKeys(s) {
			return openNode
		}
		n.props = map[string]*schemaNode{}
		n.required = map[string]bool{}
		n.always = map[string]bool{}
		for name, p := range props {
			sub, _ := p.(map[string]any)
			switch {
			case sub == nil || name == "spans": // spans get href, media, locale, external at render
				n.props[name] = openNode
			default:
				n.props[name] = buildSchemaNode(sub, root, depth)
			}
			if sub != nil && sub["x-openholm-always"] == true {
				n.always[name] = true
			}
		}
		req, _ := s["required"].([]any)
		for _, r := range req {
			if name, ok := r.(string); ok {
				n.required[name] = true
			}
		}
		return n
	}
	if items, ok := s["items"].(map[string]any); ok {
		n.items = buildSchemaNode(items, root, depth)
		return n
	}
	if !scalarType(s["type"]) {
		return openNode // an object without properties, an array without items, no type at all
	}
	return n
}

// moreKeys reports whether an object schema allows keys beyond its properties: additionalProperties true or a schema,
// patternProperties, unevaluatedProperties not false, or a conditional or dependent schema that may add some.
func moreKeys(s map[string]any) bool {
	if extra, ok := s["additionalProperties"]; ok && extra != false {
		return true
	}
	if extra, ok := s["unevaluatedProperties"]; ok && extra != false {
		return true
	}
	for _, k := range []string{"patternProperties", "if", "then", "else", "dependentSchemas"} {
		if _, ok := s[k]; ok {
			return true
		}
	}
	return false
}

// spanKeys are the keys the blocks module adds at render to every object with a string "text" (blocks/view.go
// annotate), at any depth and under any name.
var spanKeys = []string{"href", "media", "locale", "external"}

// scalarType reports whether a schema "type" names only scalars (string, number, integer, boolean, null).
func scalarType(t any) bool {
	var names []string
	switch t := t.(type) {
	case string:
		names = []string{t}
	case []any:
		for _, x := range t {
			s, _ := x.(string)
			names = append(names, s)
		}
	}
	if len(names) == 0 {
		return false
	}
	for _, name := range names {
		switch name {
		case "string", "number", "integer", "boolean", "null":
		default:
			return false
		}
	}
	return true
}

// resolveRef finds a local "#/$defs/<x>" or "#/definitions/<x>" in root; nil for anything else.
func resolveRef(root map[string]any, ref string) map[string]any {
	for _, prefix := range []string{"#/$defs/", "#/definitions/"} {
		if name, ok := strings.CutPrefix(ref, prefix); ok && !strings.Contains(name, "/") {
			defs, _ := root[strings.TrimSuffix(strings.TrimPrefix(prefix, "#/"), "/")].(map[string]any)
			target, _ := defs[name].(map[string]any)
			return target
		}
	}
	return nil
}

// field is the node of property name; known is false when the node is a closed object without it, or a scalar. An
// open node knows every name and stays open below.
func (n *schemaNode) field(name string) (child *schemaNode, known bool) {
	if n.open {
		return openNode, true
	}
	child, known = n.props[name]
	if !known && n.props["text"] != nil && slices.Contains(spanKeys, name) {
		return openNode, true
	}
	return child, known
}
