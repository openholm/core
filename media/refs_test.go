package media

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

const (
	pidA = "aaaaaaaaaaa1"
	pidB = "bbbbbbbbbbb2"
	pidC = "ccccccccccc3"
	pidD = "ddddddddddd4"
	pidE = "eeeeeeeeeee5"
)

// The fields schema reaches its media field through a $ref; the gallery's items are media fields of an array.
var refsFields = json.RawMessage(`{
	"type": "object",
	"properties": {
		"title": {"type": "string"},
		"cover": {"$ref": "#/$defs/cover"},
		"meta": {"type": "object", "properties": {"note": {"type": "string"}}}
	},
	"$defs": {"cover": ` + Field(FieldOpts{Pair: true}) + `}
}`)

var refsBlocks = map[string]json.RawMessage{
	"image": json.RawMessage(`{"type": "object", "properties": {"image": ` + Field(FieldOpts{Types: []string{"image", "svg"}}) + `}}`),
	"gallery": json.RawMessage(`{"type": "object", "properties": {
		"items": {"type": "array", "items": {"$ref": "#/$defs/img"}}
	}, "$defs": {"img": ` + Field(FieldOpts{}) + `}}`),
	"paragraph": json.RawMessage(`{"type": "object", "properties": {"spans": {"type": "array", "items": {"type": "object"}}}}`),
}

func TestRefsBySchemaMarks(t *testing.T) {
	fields := json.RawMessage(`{"title": "T", "cover": {"id": "` + pidA + `", "alt": "Cover", "dark": {"id": "` + pidB + `"}},
		"meta": {"note": "not a file: ` + pidE + `"}}`)
	blocks := json.RawMessage(`[
		{"id": "b1", "type": "image", "data": {"image": {"id": "` + pidC + `", "alt": ""}}},
		{"id": "b2", "type": "gallery", "data": {"items": [{"id": "` + pidD + `", "alt": "One"}]}},
		{"id": "b3", "type": "paragraph", "data": {"spans": [{"text": "see "}, {"text": "the PDF", "mediaref": {"id": "` + pidE + `"}}]}}
	]`)
	got := Refs(refsFields, refsBlocks, fields, blocks)
	want := []Ref{
		{Path: "/fields/cover", PID: pidA, Alt: "Cover"},
		{Path: "/fields/cover/dark", PID: pidB, Dark: true},
		{Path: "/blocks/0/data/image", PID: pidC},
		{Path: "/blocks/1/data/items/0", PID: pidD, Alt: "One"},
		{Path: "/blocks/2/data/spans/1/mediaref", PID: pidE, Link: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %+v\nwant %+v", got, want)
	}
}

// A block whose type is not offered any more (the theme or module changed) keeps its data: its files are still
// found, by the shape of a media value, so they are not deleted while the draft holds them.
func TestRefsUnknownBlockByShape(t *testing.T) {
	blocks := json.RawMessage(`[{"id": "b1", "type": "old", "data": {"pic": {"id": "` + pidA + `", "alt": "A"},
		"doc": {"id": "` + pidB + `", "title": "not a media value"}, "list": [{"id": "` + pidC + `"}]}}]`)
	got := Refs(refsFields, refsBlocks, nil, blocks)
	want := []Ref{
		{Path: "/blocks/0/data/list/0", PID: pidC, Loose: true},
		{Path: "/blocks/0/data/pic", PID: pidA, Alt: "A", Loose: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %+v\nwant %+v", got, want)
	}
}

func TestRefsIgnoresMalformed(t *testing.T) {
	fields := json.RawMessage(`{"cover": {"id": "nope", "alt": "x"}}`)
	blocks := json.RawMessage(`{"not": "an array"}`)
	if got := Refs(refsFields, refsBlocks, fields, blocks); len(got) != 0 {
		t.Errorf("refs = %+v, want none", got)
	}
	if got := Refs(json.RawMessage(`not json`), nil, json.RawMessage(`{"cover": {"id": "`+pidA+`"}}`), nil); len(got) != 0 {
		t.Errorf("refs with a broken schema = %+v, want none", got)
	}
}

// Keys with "/" and "~" are escaped in the pointer; a self-referencing schema does not loop.
func TestValueRefsPointerAndCycle(t *testing.T) {
	schema := json.RawMessage(`{"type": "object", "properties": {"a/b~c": ` + Field(FieldOpts{}) + `,
		"tree": {"$ref": "#/$defs/node"}},
		"$defs": {"node": {"type": "object", "properties": {"img": ` + Field(FieldOpts{}) + `, "kids": {"type": "array", "items": {"$ref": "#/$defs/node"}}}},
		          "loop": {"$ref": "#/$defs/loop"}}}`)
	v := json.RawMessage(`{"a/b~c": {"id": "` + pidA + `"}, "tree": {"kids": [{"img": {"id": "` + pidB + `", "alt": "B"}}]}}`)
	got := ValueRefs(schema, v, "/settings/general")
	want := []Ref{
		{Path: "/settings/general/a~1b~0c", PID: pidA},
		{Path: "/settings/general/tree/kids/0/img", PID: pidB, Alt: "B"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %+v\nwant %+v", got, want)
	}
	loop := json.RawMessage(`{"$ref": "#/$defs/loop", "$defs": {"loop": {"$ref": "#/$defs/loop"}}}`)
	if got := ValueRefs(loop, json.RawMessage(`{"x": 1}`), ""); len(got) != 0 {
		t.Errorf("loop refs = %+v", got)
	}
}

func TestWithAlts(t *testing.T) {
	doc := json.RawMessage(`{"cover": {"id": "` + pidA + `", "alt": "Old"}, "n": 12345678901234567890, "s": "<a&b>"}`)
	out, changed, err := WithAlts(doc, "/fields", map[string]string{"/fields/cover": "Нове", "/blocks/0/data/image": "x"})
	if err != nil || !changed {
		t.Fatalf("changed %v err %v", changed, err)
	}
	want := `{"cover":{"alt":"Нове","id":"` + pidA + `"},"n":12345678901234567890,"s":"<a&b>"}`
	if string(out) != want {
		t.Errorf("out = %s, want %s", out, want)
	}
	if _, changed, _ := WithAlts(doc, "/fields", map[string]string{"/fields/cover": "Old"}); changed {
		t.Error("an equal alt counts as a change")
	}
}

// A schema that refers to itself many times in breadth ends at once: each schema object is expanded once per value.
func TestRefsSelfRefBreadth(t *testing.T) {
	schema := json.RawMessage(`{"anyOf": [{"$ref": "#"}, {"$ref": "#"}], "oneOf": [{"$ref": "#"}, {"$ref": "#"}],
		"properties": {"pic": ` + Field(FieldOpts{}) + `, "next": {"$ref": "#"}}}`)
	v := json.RawMessage(`{"pic": {"id": "` + pidA + `"}, "next": {"next": {"pic": {"id": "` + pidB + `"}}}}`)
	want := []Ref{{Path: "/next/next/pic", PID: pidB}, {Path: "/pic", PID: pidA}}
	if got := ValueRefs(schema, v, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %+v\nwant %+v", got, want)
	}
}

// FieldPaths names every value at a media field, whatever it holds, in the walk's order.
func TestFieldPaths(t *testing.T) {
	f := Field(FieldOpts{})
	schema := json.RawMessage(`{"type": "object", "properties": {"image": ` + f + `, "caption": {"type": "string"},
		"items": {"type": "array", "items": {"$ref": "#/$defs/pic"}}}, "$defs": {"pic": ` + f + `}}`)
	value := json.RawMessage(`{"caption": "0a0a0a0a0a0a", "image": {"id": "not a pid"}, "items": [{"id": "0a0a0a0a0a0a"}, "0b0b0b0b0b0b", 7]}`)
	got := FieldPaths(schema, value, "")
	want := []string{"/image", "/items/0", "/items/1", "/items/2"}
	if !slices.Equal(got, want) {
		t.Errorf("FieldPaths = %v, want %v", got, want)
	}
	if got := FieldPaths(json.RawMessage(`{}`), value, ""); len(got) != 0 {
		t.Errorf("no schema marks: %v", got)
	}
}
