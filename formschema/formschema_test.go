package formschema

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// object is a form where url depends on kind and note on url.
const object = `{
  "type": "object", "additionalProperties": false, "required": ["title", "url"],
  "properties": {
    "kind": {"type": "string", "enum": ["image", "video"], "default": "image"},
    "url": {"type": "string", "maxLength": 5, "x-openholm-visible-when": {"field": "kind", "equals": "video"}},
    "note": {"type": "string", "x-openholm-visible-when": {"field": "url"}},
    "title": {"type": "string"}
  }
}`

func mustCompile(t *testing.T, raw string) *Schema {
	t.Helper()
	s, err := Compile("test", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func decode(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// problems lists the leaves of a validation error: "missing /items/1/url", "/url maxLength".
func problems(t *testing.T, err error) []string {
	t.Helper()
	out := []string{}
	if err == nil {
		return out
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("not a validation error: %v", err)
	}
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		at := ""
		for _, tok := range e.InstanceLocation {
			at += "/" + tok
		}
		switch k := e.ErrorKind.(type) {
		case *kind.Schema, *kind.Reference, *kind.Group:
		case *kind.Required:
			for _, m := range k.Missing {
				out = append(out, "missing "+at+"/"+m)
			}
		default:
			path := k.KeywordPath()
			out = append(out, at+" "+path[len(path)-1])
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	slices.Sort(out)
	return out
}

func TestValidateHidden(t *testing.T) {
	s := mustCompile(t, object)
	for _, tc := range []struct {
		value string
		want  []string
	}{
		{`{"title":"t"}`, nil},
		{`{"title":"t","kind":"video"}`, []string{"missing /url"}},
		{`{"kind":"image"}`, []string{"missing /title"}},
		{`{"title":"t","kind":"image","url":"too long"}`, nil},
		{`{"title":"t","kind":"video","url":"too long"}`, []string{"/url maxLength"}},
		{`{"title":"t","kind":"image","url":"abc","note":5}`, nil},
		{`{"title":"t","kind":"video","url":"abc","note":5}`, []string{"/note type"}},
		{`{"title":"t","kind":"image","x":1}`, []string{" additionalProperties"}},
	} {
		if got := problems(t, s.Validate(decode(t, tc.value))); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestValidateRows(t *testing.T) {
	s := mustCompile(t, `{"type": "object", "properties": {"items": {"type": "array", "items": {"$ref": "#/$defs/row"}}}, "$defs": {"row": `+object+`}}`)
	got := problems(t, s.Validate(decode(t, `{"items":[{"title":"a"},{"title":"b","kind":"video"}]}`)))
	if want := []string{"missing /items/1/url"}; !slices.Equal(got, want) {
		t.Errorf("rows: %q, want %q", got, want)
	}
}

func TestConditionForms(t *testing.T) {
	// "b" is required, so it is reported exactly while it is visible.
	visible := func(cond string, value any) bool {
		t.Helper()
		s := mustCompile(t, `{"type": "object", "required": ["b"], "properties": {"a": {}, "b": {"x-openholm-visible-when": `+cond+`}}}`)
		return s.Validate(value) != nil
	}
	const in = `{"field": "a", "in": ["video", "embed"]}`
	for value, want := range map[string]bool{`{"a":"video"}`: true, `{"a":"embed"}`: true, `{"a":"image"}`: false, `{}`: false} {
		if got := visible(in, decode(t, value)); got != want {
			t.Errorf("in, %s: %v", value, got)
		}
	}
	const set = `{"field": "a"}`
	for _, v := range []string{`{}`, `{"a":null}`, `{"a":false}`, `{"a":0}`, `{"a":""}`, `{"a":[]}`, `{"a":{}}`, `{"a":{"a":""}}`} {
		if visible(set, decode(t, v)) {
			t.Errorf("set: %s counts as set", v)
		}
	}
	for _, v := range []string{`{"a":true}`, `{"a":1}`, `{"a":"a"}`, `{"a":["a"]}`, `{"a":{"id":"x"}}`} {
		if !visible(set, decode(t, v)) {
			t.Errorf("set: %s does not count as set", v)
		}
	}
	const two = `{"field": "a", "equals": 2}`
	for _, v := range []any{float64(2), json.Number("2"), json.Number("2.0")} {
		if !visible(two, map[string]any{"a": v}) {
			t.Errorf("equals 2 fails for %T %v", v, v)
		}
	}
	if visible(set, map[string]any{"a": json.Number("0")}) {
		t.Error("json.Number 0 counts as set")
	}
}

func TestNoConditionsSameError(t *testing.T) {
	s := mustCompile(t, `{"type": "object", "required": ["a"], "properties": {"a": {}, "n": {"type": "integer"}}}`)
	v := decode(t, `{"n":"x"}`)
	if got, want := s.Validate(v).Error(), s.Schema.Validate(v).Error(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := s.Validate(decode(t, `{"a":1}`)); err != nil {
		t.Errorf("valid value: %v", err)
	}
}

func TestCompileRefuses(t *testing.T) {
	one := func(cond string) string {
		return `{"type": "object", "properties": {"kind": {"enum": ["image", "video"]}, "url": {"x-openholm-visible-when": ` + cond + `}}}`
	}
	for _, tc := range []struct{ schema, want string }{
		{one(`{"field": "x"}`), `unknown field "x"`},
		{one(`{"field": "url"}`), `names itself`},
		{one(`{"field": "kind", "equals": "video", "in": ["image"]}`), `"equals" and "in" together`},
		{one(`{"field": "kind", "in": []}`), `"in" is empty`},
		{one(`{"field": "kind", "in": "video"}`), `"in" is not a list`},
		{one(`{"field": "kind", "is": "video"}`), `unknown member "is"`},
		{one(`{"equals": "video"}`), `"field" is required`},
		{one(`"kind"`), `not an object`},
		{one(`{"field": "kind", "equals": "movie"}`), `"movie" is not a value of "kind"`},
		{one(`{"field": "kind", "in": ["video", "movie"]}`), `"movie" is not a value of "kind"`},
		{`{"$defs": {"row": ` + one(`{"field": "x"}`) + `}}`, `unknown field "x"`},
		{`{"properties": {"a": {"x-openholm-visible-when": {"field": "url"}}, "url": {"x-openholm-visible-when": {"field": "a"}}}}`, `cycle`},
	} {
		_, err := Compile("test", []byte(tc.schema))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "url") {
			t.Errorf("%s: error %v, want %q", tc.schema, err, tc.want)
		}
	}
}

// Keywords on the object itself see it without its hidden fields.
func TestValidateObjectKeywords(t *testing.T) {
	schema := func(more string) string {
		return `{"type": "object", ` + more + `, "properties": {"kind": {"enum": ["image", "video"], "default": "image"}, "file": {},
			"title": {"type": "string"}, "url": {"type": "string", "maxLength": 5, "x-openholm-visible-when": {"field": "kind", "equals": "video"}}}}`
	}
	const (
		not      = `"not": {"required": ["url", "file"]}`
		depends  = `"dependentRequired": {"title": ["url"]}`
		oneOf    = `"oneOf": [{"required": ["url"]}, {"required": ["file"]}]`
		anyOf    = `"anyOf": [{"required": ["url"]}, {"required": ["file"]}]`
		atLeast2 = `"dependentRequired": {"title": ["file", "url"]}`
	)
	for _, tc := range []struct {
		more, value string
		ok          bool
	}{
		{not, `{"kind":"image","file":"f","url":"u"}`, true},
		{not, `{"kind":"video","file":"f","url":"u"}`, false},
		{depends, `{"title":"t"}`, true},
		{depends, `{"title":"t","kind":"video"}`, false},
		{atLeast2, `{"title":"t"}`, false},
		{oneOf, `{}`, true},
		{oneOf, `{"kind":"image","file":"f","url":"u"}`, true},
		{oneOf, `{"kind":"video"}`, false},
		{oneOf, `{"kind":"video","file":"f","url":"u"}`, false},
		{anyOf, `{}`, true},
		{anyOf, `{"kind":"video"}`, false},
	} {
		if err := mustCompile(t, schema(tc.more)).Validate(decode(t, tc.value)); (err == nil) != tc.ok {
			t.Errorf("%s with %s: %v, want ok %v", tc.more, tc.value, err, tc.ok)
		}
	}
	behind := mustCompile(t, `{"$ref": "#/$defs/o", "unevaluatedProperties": false, "$defs": {"o": `+schema(`"title": "O"`)+`}}`)
	if err := behind.Validate(decode(t, `{"kind":"image","title":"t","url":"too long"}`)); err != nil {
		t.Errorf("unevaluatedProperties: %v", err)
	}
}

// A $ref may point anywhere in the document: the schema there is checked and applied as one in $defs.
func TestRefOutsideDefs(t *testing.T) {
	rows := func(row string) string {
		return `{"type": "object", "properties": {"rows": {"type": "array", "items": {"$ref": "#/definitions/row"}}}, "definitions": {"row": ` + row + `}}`
	}
	s := mustCompile(t, rows(object))
	if got := problems(t, s.Validate(decode(t, `{"rows":[{}]}`))); !slices.Equal(got, []string{"missing /rows/0/title"}) {
		t.Errorf("rows behind definitions: %q", got)
	}
	_, err := Compile("test", []byte(rows(`{"properties": {"a": {"x-openholm-visible-when": {"field": "b"}}, "b": {"x-openholm-visible-when": {"field": "a"}}}}`)))
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("a cycle behind definitions: %v", err)
	}
	mustCompile(t, `{"type": "object", "properties": {"child": {"$ref": "#"}, "on": {}, "x": {"x-openholm-visible-when": {"field": "on"}}}}`) // refers to itself
}

func TestCompileRefusesConditionNeverApplied(t *testing.T) {
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		for _, sub := range []string{object, `{"$ref": "#/$defs/o"}`} {
			_, err := Compile("test", []byte(`{"`+key+`": [`+sub+`], "$defs": {"o": `+object+`}}`))
			if err == nil || !strings.Contains(err.Error(), `not applied inside "`+key+`"`) {
				t.Errorf("%s %s: %v", key, sub[:8], err)
			}
		}
	}
	for _, key := range []string{"then", "additionalProperties"} {
		if _, err := Compile("test", []byte(`{"`+key+`": `+object+`}`)); err == nil || !strings.Contains(err.Error(), `not applied inside "`+key+`"`) {
			t.Errorf("%s: %v", key, err)
		}
	}
}

func TestHiddenIn(t *testing.T) {
	covers := HiddenIn(json.RawMessage(object), json.RawMessage(`{"url":"u"}`))
	for pointer, want := range map[string]bool{"/url": true, "/url/alt": true, "/note": true, "/kind": false, "/title": false, "": false} {
		if got := covers(pointer); got != want {
			t.Errorf("covers %q = %v", pointer, got)
		}
	}
	for _, raw := range []string{`{}`, `not json`, ``} {
		if HiddenIn(json.RawMessage(raw), json.RawMessage(`{"url":"u"}`))("/url") || HiddenIn(json.RawMessage(object), json.RawMessage(`[`))("/url") {
			t.Errorf("%q hides a field", raw)
		}
	}
}
