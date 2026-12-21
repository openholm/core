package media

import (
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Ref is a use of a file found in a document.
type Ref struct {
	// Path is the JSON pointer of the media value from the document root: "/fields/cover",
	// "/blocks/3/data/image", "/settings/general/logo".
	Path string
	PID  string
	Alt  string // the use's alt text; empty for Dark and Link
	Dark bool   // the dark version of a pair: it shares the main file's alt
	Link bool   // an inline link to the file (a span's "mediaref"): no alt
	// Loose: found by the shape of a media value in data no schema describes (a block of a type no longer
	// offered), not by a schema mark. It is indexed, so Where used and the delete rules count the file as used,
	// but it raises no publish issue: the site does not render that block and the editor cannot edit it.
	Loose bool
}

// NeedsAlt reports whether the use must have alt text to publish: every image use, SVG and GIF included.
// Kind is the file's.
func (r Ref) NeedsAlt(kind string) bool {
	if r.Dark || r.Link {
		return false
	}
	return IsPicture(kind)
}

// MissingAlt reports whether the use needs alt text and has none (blank counts as none).
func (r Ref) MissingAlt(kind string) bool { return r.NeedsAlt(kind) && strings.TrimSpace(r.Alt) == "" }

// Refs finds the files an entry uses: in fields by the entry schema, in each block's data by the schema of its
// type (blockSchemas by type). Media values are the nodes a schema marks "x-openholm-widget": "media"; any object
// with a "mediaref" member is an inline link to a file. The core reads only these marks, never the content model
// (anti-goal 5). Malformed input yields what can be found; pids that are not well formed are left out.
func Refs(schema json.RawMessage, blockSchemas map[string]json.RawMessage, fields, blocks json.RawMessage) []Ref {
	out := ValueRefs(schema, fields, "/fields")
	var items []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if len(blocks) == 0 || json.Unmarshal(blocks, &items) != nil {
		return out
	}
	for i, b := range items {
		base := "/blocks/" + strconv.Itoa(i) + "/data"
		if s, ok := blockSchemas[b.Type]; ok {
			out = append(out, ValueRefs(s, b.Data, base)...)
			continue
		}
		var v any
		if json.Unmarshal(b.Data, &v) == nil {
			w := walker{seen: map[string]bool{}}
			w.walk(nil, v, base, true)
			out = append(out, w.refs...)
		}
	}
	return out
}

// ValueRefs finds the files a JSON value uses by its schema, with paths under base.
func ValueRefs(schema, value json.RawMessage, base string) []Ref {
	var s, v any
	if len(value) == 0 || json.Unmarshal(value, &v) != nil {
		return nil
	}
	w := walker{seen: map[string]bool{}}
	var nodes []node
	if json.Unmarshal(schema, &s) == nil {
		if m, ok := s.(map[string]any); ok {
			nodes = w.expand(node{m, m}, 0)
		}
	}
	w.walk(nodes, v, base, false)
	return w.refs
}

// FieldPaths are the paths (under base) of every member of value that its schema marks as a media field, whatever it
// holds (a malformed id, another type): for a view that replaces each one with its resolved file or nothing.
func FieldPaths(schema, value json.RawMessage, base string) []string {
	var s, v any
	if len(value) == 0 || json.Unmarshal(value, &v) != nil || json.Unmarshal(schema, &s) != nil {
		return nil
	}
	m, ok := s.(map[string]any)
	if !ok {
		return nil
	}
	w := walker{seen: map[string]bool{}, fields: true}
	w.walk(w.expand(node{m, m}, 0), v, base, false)
	return w.fieldPaths
}

// node is a schema object with the document it belongs to, for its local $refs.
type node struct{ m, root map[string]any }

// maxRefDepth bounds $ref chains and nested combinators, so a schema that refers to itself ends.
const maxRefDepth = 32

type walker struct {
	refs []Ref
	seen map[string]bool // paths found, so two subschemas marking one value count it once
	// fields: collect the path of every value a schema marks as a media field instead of refs (FieldPaths).
	fields     bool
	fieldPaths []string
}

func (w *walker) add(r Ref) {
	key := r.Path
	if w.seen[key] {
		return
	}
	w.seen[key] = true
	w.refs = append(w.refs, r)
}

// expand resolves n's $ref and flattens its allOf, anyOf, oneOf, then and else into the schemas that apply to
// the same value. Each schema object is taken once, so a schema that refers to itself many times over (in
// depth or in breadth) ends.
func (w *walker) expand(n node, depth int) []node {
	return w.expandSeen(n, depth, map[uintptr]bool{})
}

// expandSeen is expand with the schema objects taken so far, by map identity.
func (w *walker) expandSeen(n node, depth int, seen map[uintptr]bool) []node {
	if depth > maxRefDepth || n.m == nil {
		return nil
	}
	id := reflect.ValueOf(n.m).Pointer()
	if seen[id] {
		return nil
	}
	seen[id] = true
	out := []node{n}
	sub := func(m map[string]any) { out = append(out, w.expandSeen(node{m, n.root}, depth+1, seen)...) }
	if ref, ok := n.m["$ref"].(string); ok {
		if t := resolve(n.root, ref); t != nil {
			sub(t)
		}
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf"} {
		list, _ := n.m[k].([]any)
		for _, s := range list {
			if m, ok := s.(map[string]any); ok {
				sub(m)
			}
		}
	}
	for _, k := range []string{"then", "else"} {
		if m, ok := n.m[k].(map[string]any); ok {
			sub(m)
		}
	}
	return out
}

// resolve follows a local $ref ("#", "#/$defs/x") in root; other refs are not followed.
func resolve(root map[string]any, ref string) map[string]any {
	if !strings.HasPrefix(ref, "#") {
		return nil
	}
	frag, err := url.PathUnescape(ref[1:])
	if err != nil {
		return nil
	}
	if frag == "" {
		return root
	}
	if !strings.HasPrefix(frag, "/") {
		return nil
	}
	m, _ := at(root, strings.Split(frag[1:], "/")).(map[string]any)
	return m
}

func isMediaField(nodes []node) bool {
	for _, n := range nodes {
		if n.m["x-openholm-widget"] == "media" {
			return true
		}
	}
	return false
}

// walk visits value v at path with the schemas that apply to it. loose: no schema describes v, so media values
// are recognised by their shape.
func (w *walker) walk(nodes []node, v any, path string, loose bool) {
	if w.fields {
		if isMediaField(nodes) {
			w.fieldPaths = append(w.fieldPaths, path)
			return
		}
		if loose {
			return
		}
	}
	switch x := v.(type) {
	case map[string]any:
		if isMediaField(nodes) {
			w.media(x, path, false)
			return
		}
		if l, ok := x["mediaref"].(map[string]any); ok {
			if pid, _ := l["id"].(string); ValidPID(pid) {
				w.add(Ref{Path: path + "/mediaref", PID: pid, Link: true, Loose: loose})
			}
		}
		if loose && looksLikeMedia(x) {
			w.media(x, path, true)
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			w.walk(w.children(nodes, func(n node) []any { return propertySchemas(n.m, k) }), x[k], path+"/"+escapeToken(k), loose)
		}
	case []any:
		for i, item := range x {
			w.walk(w.children(nodes, func(n node) []any { return itemSchemas(n.m, i) }), item, path+"/"+strconv.Itoa(i), loose)
		}
	}
}

// children expands the subschemas pick takes from each of nodes.
func (w *walker) children(nodes []node, pick func(node) []any) []node {
	var out []node
	for _, n := range nodes {
		for _, s := range pick(n) {
			if m, ok := s.(map[string]any); ok {
				out = append(out, w.expand(node{m, n.root}, 0)...)
			}
		}
	}
	return out
}

// propertySchemas are the schemas of member k of an object: properties, else additionalProperties.
func propertySchemas(m map[string]any, k string) []any {
	if props, ok := m["properties"].(map[string]any); ok {
		if s, ok := props[k]; ok {
			return []any{s}
		}
	}
	if s, ok := m["additionalProperties"].(map[string]any); ok {
		return []any{s}
	}
	return nil
}

// itemSchemas are the schemas of item i of an array: prefixItems[i], else items.
func itemSchemas(m map[string]any, i int) []any {
	if pre, ok := m["prefixItems"].([]any); ok && i < len(pre) {
		return []any{pre[i]}
	}
	if s, ok := m["items"].(map[string]any); ok {
		return []any{s}
	}
	return nil
}

// media records a media value {"id", "alt", "dark"?: {"id"}} at path.
func (w *walker) media(x map[string]any, path string, loose bool) {
	pid, _ := x["id"].(string)
	if !ValidPID(pid) {
		return
	}
	alt, _ := x["alt"].(string)
	w.add(Ref{Path: path, PID: pid, Alt: alt, Loose: loose})
	if d, ok := x["dark"].(map[string]any); ok {
		if dp, _ := d["id"].(string); ValidPID(dp) {
			w.add(Ref{Path: path + "/dark", PID: dp, Dark: true, Loose: loose})
		}
	}
}

// looksLikeMedia reports whether x has the shape of a media value: a well-formed id and no members but alt, dark
// and lcp.
func looksLikeMedia(x map[string]any) bool {
	pid, _ := x["id"].(string)
	if !ValidPID(pid) {
		return false
	}
	for k := range x {
		switch k {
		case "id", "alt", "dark", "lcp":
		default:
			return false
		}
	}
	return true
}

// escapeToken escapes a member name for a JSON pointer.
func escapeToken(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}
