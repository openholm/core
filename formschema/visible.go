package formschema

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// VisibleWhen is the schema keyword that ties a property to a sibling: {"field": "kind", "equals": "video"},
// {"field": "kind", "in": ["video", "embed"]}, or {"field": "button"} (the sibling is set). While the condition does
// not hold the admin hides the field and its value, which is kept, is not validated. An absent sibling counts as its
// "default"; a hidden one makes the condition false. The admin mirrors these rules in admin/src/forms/visible.ts.
const VisibleWhen = "x-openholm-visible-when"

// maxHops bounds a chain of $refs, as the admin's resolveSchema does.
const maxHops = 16

// condition is a parsed VisibleWhen; in is nil for "the sibling is set".
type condition struct {
	field string
	in    []any
}

func (c condition) holds(v any) bool {
	if c.in == nil {
		return isSet(v)
	}
	v = plain(v)
	return slices.ContainsFunc(c.in, func(want any) bool { return reflect.DeepEqual(plain(want), v) })
}

func parseCondition(raw any) (condition, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return condition{}, errors.New("not an object")
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if k != "field" && k != "equals" && k != "in" {
			return condition{}, fmt.Errorf("unknown member %q", k)
		}
	}
	c := condition{}
	if c.field, _ = m["field"].(string); c.field == "" {
		return condition{}, errors.New(`"field" is required`)
	}
	equals, hasEquals := m["equals"]
	in, hasIn := m["in"]
	switch {
	case hasEquals && hasIn:
		return condition{}, errors.New(`"equals" and "in" together`)
	case hasEquals:
		c.in = []any{equals}
	case hasIn:
		list, ok := in.([]any)
		if !ok {
			return condition{}, errors.New(`"in" is not a list`)
		}
		if len(list) == 0 {
			return condition{}, errors.New(`"in" is empty`)
		}
		c.in = list
	}
	return c, nil
}

// isSet reports whether v holds something: not null, false, 0, "", an empty list, or an object of only such values.
func isSet(v any) bool {
	switch v := plain(v).(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		for _, sub := range v {
			if isSet(sub) {
				return true
			}
		}
		return false
	}
	return true
}

// plain gives numbers one type: a value decoded with UseNumber holds json.Number, another float64.
func plain(v any) any {
	switch v := v.(type) {
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
		return v.String()
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			out[i] = plain(sub)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, sub := range v {
			out[k] = plain(sub)
		}
		return out
	}
	return v
}

// resolve follows local $refs of node against root; the keywords beside a $ref win over its target. Nil when node is
// not an object schema or a reference is external, missing or too long a chain.
func resolve(root map[string]any, node any) map[string]any {
	var beside []map[string]any
	for range maxHops {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		ref, has := m["$ref"]
		if !has {
			if len(beside) == 0 {
				return m
			}
			out := maps.Clone(m)
			for _, b := range slices.Backward(beside) {
				for k, v := range b {
					if k != "$ref" {
						out[k] = v
					}
				}
			}
			return out
		}
		s, _ := ref.(string)
		if !strings.HasPrefix(s, "#") {
			return nil
		}
		beside = append(beside, m)
		if node, ok = lookup(root, s[1:]); !ok {
			return nil
		}
	}
	return nil
}

// unescape decodes one token of a JSON pointer.
func unescape(tok string) string { return strings.NewReplacer("~1", "/", "~0", "~").Replace(tok) }

// lookup follows the JSON pointer of a $ref's fragment from root.
func lookup(root any, fragment string) (any, bool) {
	path, err := url.PathUnescape(fragment)
	if err != nil {
		return nil, false
	}
	if path == "" {
		return root, true
	}
	if path[0] != '/' {
		return nil, false // an anchor
	}
	node := root
	for _, tok := range strings.Split(path[1:], "/") {
		tok = unescape(tok)
		switch n := node.(type) {
		case map[string]any:
			next, ok := n[tok]
			if !ok {
				return nil, false
			}
			node = next
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(n) {
				return nil, false
			}
			node = n[i]
		default:
			return nil, false
		}
	}
	return node, true
}

// hiddenTree marks the hidden fields of a value by location.
type hiddenTree struct {
	hidden bool
	under  map[string]*hiddenTree
}

func (h *hiddenTree) at(tok string) *hiddenTree {
	if h.under == nil {
		h.under = map[string]*hiddenTree{}
	}
	next := h.under[tok]
	if next == nil {
		next = &hiddenTree{}
		h.under[tok] = next
	}
	return next
}

// covers reports whether loc is a hidden field or lies under one.
func (h *hiddenTree) covers(loc []string) bool {
	for _, tok := range loc {
		if h.hidden {
			return true
		}
		if h = h.under[tok]; h == nil {
			return false
		}
	}
	return h.hidden
}

// findHidden marks in h the hidden fields of v, a value of the schema node; it does not look under a hidden one.
func findHidden(root map[string]any, node, v any, h *hiddenTree) {
	schema := resolve(root, node)
	if schema == nil {
		return
	}
	switch v := v.(type) {
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		hidden := hiddenNames(root, props, v)
		for name, prop := range props {
			if hidden[name] {
				h.at(name).hidden = true
			} else if sub, ok := v[name]; ok {
				findHidden(root, prop, sub, h.at(name))
			}
		}
	case []any:
		items, ok := schema["items"]
		if !ok {
			return
		}
		for i, sub := range v {
			findHidden(root, items, sub, h.at(strconv.Itoa(i)))
		}
	}
}

// hiddenNames decides every property of one object; a condition that does not parse hides nothing.
func hiddenNames(root, props, value map[string]any) map[string]bool {
	hidden := map[string]bool{}
	var decide func(name string) bool
	decide = func(name string) bool {
		if h, done := hidden[name]; done {
			return h
		}
		hidden[name] = false // ends a cycle, which Compile refuses but HiddenIn may meet
		h := false
		if raw, ok := resolve(root, props[name])[VisibleWhen]; ok {
			if c, err := parseCondition(raw); err == nil {
				v, stored := value[c.field]
				if !stored {
					v = resolve(root, props[c.field])["default"]
				}
				h = decide(c.field) || !c.holds(v)
			}
		}
		hidden[name] = h
		return h
	}
	for name := range props {
		decide(name)
	}
	return hidden
}

// checker checks the conditions of a document.
type checker struct {
	root  map[string]any
	seen  map[visit]bool
	found bool // some property has a condition
}

// visit is a schema object (by identity) checked inside a keyword.
type visit struct {
	schema uintptr
	inside string
}

// check checks node and the schemas inside it, $refs followed. findHidden walks properties, items and $refs only: a
// condition inside another keyword ("" for none) would never be applied, so it is refused.
func (ck *checker) check(node any, inside string) error {
	schema, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	at := visit{reflect.ValueOf(schema).Pointer(), inside}
	if ck.seen[at] {
		return nil
	}
	ck.seen[at] = true
	props, _ := schema["properties"].(map[string]any)
	found, err := checkSiblings(ck.root, props, inside)
	if err != nil {
		return err
	}
	ck.found = ck.found || found
	if ref, _ := schema["$ref"].(string); strings.HasPrefix(ref, "#") {
		if target, ok := lookup(ck.root, ref[1:]); ok {
			if err := ck.check(target, inside); err != nil {
				return err
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		in := inside
		switch key {
		case "properties", "$defs", "definitions", "items":
		case "allOf", "anyOf", "oneOf", "prefixItems", "not", "if", "then", "else", "contains", "additionalProperties",
			"patternProperties", "dependentSchemas", "unevaluatedProperties", "unevaluatedItems":
			in = cmp.Or(inside, key)
		default:
			continue // not a schema
		}
		var subs []any
		switch v := schema[key].(type) {
		case []any:
			subs = v
		case map[string]any:
			subs = []any{v}
			switch key {
			case "properties", "$defs", "definitions", "patternProperties", "dependentSchemas":
				subs = nil
				for _, name := range slices.Sorted(maps.Keys(v)) {
					subs = append(subs, v[name])
				}
			}
		}
		for _, sub := range subs {
			if err := ck.check(sub, in); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkSiblings checks the conditions between the properties of one object schema.
func checkSiblings(root, props map[string]any, inside string) (found bool, err error) {
	controls := map[string]string{} // property → the sibling it depends on
	for _, name := range slices.Sorted(maps.Keys(props)) {
		raw, ok := resolve(root, props[name])[VisibleWhen]
		if !ok {
			continue
		}
		bad := func(err error) error { return fmt.Errorf("property %q: %s: %w", name, VisibleWhen, err) }
		if inside != "" {
			return false, bad(fmt.Errorf("a condition is not applied inside %q", inside))
		}
		c, err := parseCondition(raw)
		if err != nil {
			return false, bad(err)
		}
		if c.field == name {
			return false, bad(errors.New("the field names itself"))
		}
		if _, ok := props[c.field]; !ok {
			return false, bad(fmt.Errorf("unknown field %q", c.field))
		}
		if enum, ok := resolve(root, props[c.field])["enum"].([]any); ok {
			for _, v := range c.in {
				if !(condition{in: enum}).holds(v) {
					text, _ := json.Marshal(v)
					return false, bad(fmt.Errorf("%s is not a value of %q", text, c.field))
				}
			}
		}
		controls[name] = c.field
	}
	for _, name := range slices.Sorted(maps.Keys(controls)) {
		path := []string{name}
		for next, ok := controls[name]; ok; next, ok = controls[next] {
			path = append(path, next)
			if slices.Contains(path[:len(path)-1], next) {
				return false, fmt.Errorf("property %q: %s: a cycle: %s", name, VisibleWhen, strings.Join(path, " → "))
			}
		}
	}
	return len(controls) > 0, nil
}
