// Package formschema compiles the JSON Schemas the admin's forms are made of (block data, content fields, settings
// groups) and validates values as the form shows them: a field hidden by its condition (VisibleWhen) has no problems.
package formschema

import (
	"bytes"
	"errors"
	"slices"
	"strconv"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// Schema is a compiled schema. Validate it through this type, not through the embedded one, which knows no conditions.
type Schema struct {
	*jsonschema.Schema
	root        map[string]any // the document as written
	conditional bool           // some property has a condition
}

// Compile compiles raw (draft 2020-12) under the resource name, which error texts carry, and refuses a condition that
// can never work: an unknown sibling, a cycle, a value the sibling's enum lacks, a place where none is applied.
func Compile(name string, raw []byte) (*Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	url := "mem:///" + name + ".json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	sch, err := c.Compile(url)
	if err != nil {
		return nil, err
	}
	s := &Schema{Schema: sch}
	s.root, _ = doc.(map[string]any)
	ck := checker{root: s.root, seen: map[visit]bool{}}
	if err := ck.check(s.root, ""); err != nil {
		return nil, err
	}
	s.conditional = ck.found
	return s, nil
}

// Validate checks v as if its hidden fields were neither stored nor asked for; it returns nil or a
// *jsonschema.ValidationError.
func (s *Schema) Validate(v any) error {
	err := s.Schema.Validate(v)
	if err == nil || !s.conditional {
		return err
	}
	h := &hiddenTree{}
	findHidden(s.root, s.root, v, h)
	// Without the hidden values, so a keyword on the object itself (not, oneOf, unevaluatedProperties) does not see them.
	if err = s.Schema.Validate(without(v, h)); err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	if ve = prune(ve, h); ve == nil {
		return nil // not a nil *ValidationError in an error
	}
	return ve
}

// without copies v leaving out the hidden fields; what holds none is shared.
func without(v any, h *hiddenTree) any {
	if h == nil || len(h.under) == 0 {
		return v
	}
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, sub := range v {
			if next := h.under[k]; next == nil || !next.hidden {
				out[k] = without(sub, next)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, sub := range v {
			out[i] = without(sub, h.under[strconv.Itoa(i)])
		}
		return out
	}
	return v
}

// prune copies the error tree without the demands for hidden fields; nil when nothing else is wrong.
func prune(e *jsonschema.ValidationError, h *hiddenTree) *jsonschema.ValidationError {
	out := *e
	visible := func(names []string) []string {
		return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
			return h.covers(append(slices.Clone(e.InstanceLocation), name))
		})
	}
	alternatives := false
	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		missing := visible(k.Missing)
		if len(missing) == 0 {
			return nil
		}
		out.ErrorKind = &kind.Required{Missing: missing}
	case *kind.DependentRequired:
		missing := visible(k.Missing)
		if len(missing) == 0 {
			return nil
		}
		out.ErrorKind = &kind.DependentRequired{Prop: k.Prop, Missing: missing}
	case *kind.AnyOf, *kind.OneOf:
		alternatives = true
	}
	if len(e.Causes) == 0 {
		return &out
	}
	out.Causes = nil
	for _, c := range e.Causes {
		if c = prune(c, h); c != nil {
			out.Causes = append(out.Causes, c)
		}
	}
	// One alternative without problems is enough.
	if len(out.Causes) == 0 || alternatives && len(out.Causes) < len(e.Causes) {
		return nil
	}
	return &out
}
