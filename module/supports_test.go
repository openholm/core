package module

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"openholm.com/core/theme"
)

const supportsSchema = `{
  "type": "object",
  "required": ["a"],
  "properties": {
    "a": {"type": "string"},
    "b": {"type": "string"},
    "c": {"type": "string"},
    "d": {"type": "string", "x-openholm-always": true}
  }
}`

func TestBlockSupported(t *testing.T) {
	list := theme.FieldList{All: true}
	cases := []struct {
		name string
		s    *theme.Supports
		want bool
	}{
		{"nil supports", nil, true},
		{"no blocks section", &theme.Supports{}, true},
		{"listed", &theme.Supports{Blocks: map[string]theme.FieldList{"hero": list}}, true},
		{"not listed", &theme.Supports{Blocks: map[string]theme.FieldList{"paragraph": list}}, false},
	}
	for _, c := range cases {
		if got := BlockSupported(c.s, "hero"); got != c.want {
			t.Errorf("%s: BlockSupported = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUnusedBlockFields(t *testing.T) {
	s := &theme.Supports{Blocks: map[string]theme.FieldList{
		"x":   {Names: []string{"b"}},
		"all": {All: true},
	}}
	if got := UnusedBlockFields(s, "x", json.RawMessage(supportsSchema)); !slices.Equal(got, []string{"c"}) {
		t.Errorf("x: unused = %v, want [c]", got)
	}
	if got := UnusedBlockFields(s, "all", json.RawMessage(supportsSchema)); got != nil {
		t.Errorf("all: unused = %v, want nil", got)
	}
	if got := UnusedBlockFields(s, "unlisted", json.RawMessage(supportsSchema)); got != nil {
		t.Errorf("unlisted: unused = %v, want nil", got)
	}
	if got := UnusedBlockFields(nil, "x", json.RawMessage(supportsSchema)); got != nil {
		t.Errorf("nil supports: unused = %v, want nil", got)
	}
}

func TestUnusedTypeFields(t *testing.T) {
	s := &theme.Supports{Types: map[string]theme.FieldList{"t.doc": {Names: []string{"b"}}, "t.all": {All: true}}}
	if got := UnusedTypeFields(s, "t.doc", json.RawMessage(supportsSchema), ""); !slices.Equal(got, []string{"c"}) {
		t.Errorf("unused = %v, want [c]", got)
	}
	if got := UnusedTypeFields(s, "t.doc", json.RawMessage(supportsSchema), "c"); len(got) != 0 {
		t.Errorf("title field c: unused = %v, want none", got)
	}
	if got := UnusedTypeFields(s, "t.all", json.RawMessage(supportsSchema), ""); got != nil {
		t.Errorf("All: unused = %v, want nil", got)
	}
	if got := UnusedTypeFields(s, "t.other", json.RawMessage(supportsSchema), ""); got != nil {
		t.Errorf("unlisted type: unused = %v, want nil", got)
	}
}

// propOrder returns the root property names of schema in document order.
func propOrder(t *testing.T, schema json.RawMessage) []string {
	t.Helper()
	var root struct {
		Properties json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema, &root); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(root.Properties))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, k.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

const orderSchema = `{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"string","title":"A"},"m":{"type":"integer"}},"additionalProperties":false}`

func TestMarkKeepsPropertyOrder(t *testing.T) {
	out := MarkUnused(json.RawMessage(orderSchema), []string{"a"})
	if got := propOrder(t, out); !slices.Equal(got, []string{"z", "a", "m"}) {
		t.Errorf("order = %v, want [z a m]", got)
	}
	var s struct {
		Properties map[string]map[string]any `json:"properties"`
		Additional *bool                     `json:"additionalProperties"`
	}
	if err := json.Unmarshal(out, &s); err != nil {
		t.Fatal(err)
	}
	if s.Properties["a"]["x-openholm-unused"] != true || s.Properties["a"]["title"] != "A" {
		t.Errorf("a = %v, want marked and its title kept", s.Properties["a"])
	}
	if _, marked := s.Properties["z"]["x-openholm-unused"]; marked {
		t.Error("z marked")
	}
	if s.Additional == nil || *s.Additional {
		t.Error("additionalProperties lost")
	}
}

func TestMarkNothing(t *testing.T) {
	if out := MarkUnused(json.RawMessage(orderSchema), nil); string(out) != orderSchema {
		t.Errorf("MarkUnused(nil) = %s, want the schema as is", out)
	}
}

func TestStripUnused(t *testing.T) {
	out := StripUnused(MarkUnused(json.RawMessage(orderSchema), []string{"a"}))
	if got := propOrder(t, out); !slices.Equal(got, []string{"z", "m"}) {
		t.Errorf("order = %v, want [z m]", got)
	}
	if out := StripUnused(json.RawMessage(orderSchema)); string(out) != orderSchema {
		t.Errorf("StripUnused(unmarked) = %s, want the schema as is", out)
	}
}

func TestAlwaysUsed(t *testing.T) {
	out := AlwaysUsed(`{"type": "string", "title": "T"}`)
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if m[AlwaysMark] != true || m["title"] != "T" {
		t.Errorf("AlwaysUsed = %s", out)
	}
}
