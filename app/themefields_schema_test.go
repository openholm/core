package app

import (
	"encoding/json"
	"testing"
)

func mustField(t *testing.T, n *schemaNode, path ...string) *schemaNode {
	t.Helper()
	for _, p := range path {
		child, known := n.field(p)
		if !known {
			t.Fatalf("field %q not known", p)
		}
		n = child
	}
	return n
}

func TestSchemaNodeObject(t *testing.T) {
	n := parseSchemaNode(json.RawMessage(`{"type":"object","additionalProperties":false,"required":["title"],
"properties":{
  "title":{"type":"string"},
  "caption":{"type":"string","x-openholm-always":true},
  "items":{"type":"array","items":{"type":"object","properties":{"when":{"type":"string"},"text":{"type":"string"}}}}
}}`))
	mustField(t, n, "title")
	if _, known := n.field("titel"); known {
		t.Error("titel is known")
	}
	items := mustField(t, n, "items")
	if items.items == nil {
		t.Fatal("items has no element node")
	}
	mustField(t, items.items, "when")
	if _, known := items.items.field("whne"); known {
		t.Error("items.whne is known")
	}
	if !n.required["title"] || n.required["caption"] {
		t.Errorf("required = %v", n.required)
	}
	if !n.always["caption"] || n.always["title"] {
		t.Errorf("always = %v", n.always)
	}
}

func TestSchemaNodeOpen(t *testing.T) {
	n := parseSchemaNode(json.RawMessage(`{"type":"object","properties":{
  "image":{"type":"object","x-openholm-media":{"types":["image"]},"additionalProperties":false,"properties":{"id":{"type":"string"}}},
  "spans":{"type":"array","items":{"type":"object","properties":{"text":{"type":"string"}}}},
  "refSpans":{"$ref":"#/$defs/spans"},
  "far":{"$ref":"other.json"},
  "loose":{"type":"object"},
  "any":{},
  "choice":{"oneOf":[{"type":"string"},{"type":"object"}]},
  "wide":{"type":"object","additionalProperties":true,"properties":{"a":{"type":"string"}}}
},"$defs":{"spans":{"type":"array"}}}`))
	for _, name := range []string{"image", "spans", "far", "loose", "any", "choice", "wide"} {
		f := mustField(t, n, name)
		if !f.open {
			t.Errorf("%s is not open", name)
		}
		mustField(t, f, "anything") // an open node knows every name
	}
	if _, known := parseSchemaNode(json.RawMessage(`not json`)).field("x"); !known {
		t.Error("an unparsable schema is not open")
	}
}

func TestSchemaNodeRef(t *testing.T) {
	n := parseSchemaNode(json.RawMessage(`{"type":"object","properties":{
  "action":{"$ref":"#/$defs/link"},
  "old":{"$ref":"#/definitions/link"},
  "self":{"$ref":"#/$defs/self"}
},"$defs":{"link":{"type":"object","properties":{"label":{"type":"string"},"href":{"type":"string"}}},
  "self":{"type":"object","properties":{"next":{"$ref":"#/$defs/self"}}}},
"definitions":{"link":{"type":"object","properties":{"label":{"type":"string"}}}}}`))
	action := mustField(t, n, "action")
	mustField(t, action, "label")
	if _, known := action.field("lable"); known {
		t.Error("action.lable is known")
	}
	mustField(t, n, "old", "label")
	// A ref cycle ends in an open node, not a hang.
	mustField(t, n, "self", "next", "next", "next", "next", "next", "next", "next", "next", "next", "anything")
}

// Final review: keywords that allow more keys than properties names open the node.
func TestSchemaNodeOpenKeywords(t *testing.T) {
	for _, extra := range []string{
		`"additionalProperties":{"type":"string"}`,
		`"patternProperties":{"^x-":{"type":"string"}}`,
		`"if":{"properties":{"a":{"const":1}}},"then":{"properties":{"b":{"type":"string"}}}`,
		`"dependentSchemas":{"a":{"properties":{"b":{"type":"string"}}}}`,
		`"unevaluatedProperties":true`,
	} {
		n := parseSchemaNode(json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}},` + extra + `}`))
		if _, known := n.field("other"); !known {
			t.Errorf("%s: closed", extra)
		}
	}
	n := parseSchemaNode(json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}},"unevaluatedProperties":false}`))
	if _, known := n.field("other"); known {
		t.Error("unevaluatedProperties false: open")
	}
}
