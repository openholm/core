// Package formschema compiles the JSON Schemas the admin's forms are made of (block data, content fields, settings
// groups) and validates values as the form shows them: a field hidden by its condition (VisibleWhen) has no problems.
package formschema

import (
	"bytes"
	"errors"
	"slices"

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
// can never work: an unknown sibling, a cycle, a value the sibling's enum lacks.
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
	s.conditional, err = checkConditions(s.root, s.root)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Validate checks v and returns nil or a *jsonschema.ValidationError without the problems of hidden fields: neither a
// missing required one nor anything at or under a stored one.
func (s *Schema) Validate(v any) error {
	err := s.Schema.Validate(v)
	if err == nil || !s.conditional {
		return err
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	h := &hiddenTree{}
	findHidden(s.root, s.root, v, h)
	if ve = prune(ve, h); ve == nil {
		return nil // not a nil *ValidationError in an error
	}
	return ve
}

// prune copies the error tree without the problems at or under hidden fields; nil when none is left.
func prune(e *jsonschema.ValidationError, h *hiddenTree) *jsonschema.ValidationError {
	if h.covers(e.InstanceLocation) {
		return nil
	}
	out := *e
	if req, ok := e.ErrorKind.(*kind.Required); ok {
		missing := slices.DeleteFunc(slices.Clone(req.Missing), func(name string) bool {
			return h.covers(append(slices.Clone(e.InstanceLocation), name))
		})
		if len(missing) == 0 {
			return nil
		}
		out.ErrorKind = &kind.Required{Missing: missing}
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
	_, anyOf := e.ErrorKind.(*kind.AnyOf)
	// One alternative without problems satisfies an anyOf.
	if len(out.Causes) == 0 || anyOf && len(out.Causes) < len(e.Causes) {
		return nil
	}
	return &out
}
