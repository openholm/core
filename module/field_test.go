package module

import (
	"encoding/json"
	"html/template"
	"strings"
	"testing"
)

func fieldData(t *testing.T, raw string) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func fieldAttr(pointer string) template.HTMLAttr {
	return template.HTMLAttr(` data-openholm-field="` + pointer + `"`)
}

func TestMarkFields(t *testing.T) {
	d := fieldData(t, `{"title":"T","link":{},"items":[{"title":"A"},{"cases":[{"task":"x"}]}],"a/b":{"c":1},"spans":[{"text":"s"}]}`)
	MarkFields(d)
	MarkFields(d) // again: the same marks
	items := d["items"].([]any)
	for _, c := range []struct {
		v    any
		name string
		want string
	}{
		{d, "title", "/title"},
		{items[0], "title", "/items/0/title"},
		{items[1].(map[string]any)["cases"].([]any)[0], "task", "/items/1/cases/0/task"},
		{d["a/b"], "c", "/a~1b/c"},
		{d, "x~y", "/x~0y"},
	} {
		if got := FieldAttr(c.v, c.name); got != fieldAttr(c.want) {
			t.Errorf("FieldAttr(%q) = %q, want %q", c.name, got, fieldAttr(c.want))
		}
	}
	// An empty object stays empty: {{ with .link }} answers as in public.
	if n := len(d["link"].(map[string]any)); n != 0 {
		t.Errorf("the empty link has %d keys", n)
	}
	if n := len(d["spans"].([]any)[0].(map[string]any)); n != 1 {
		t.Errorf("a span has %d keys, want 1", n)
	}
}

// More steps after the name reach an item of a list, which cannot carry a mark of its own (a picture, a text).
func TestFieldAttrSteps(t *testing.T) {
	d := map[string]any{"items": []any{"a", "b"}}
	MarkFields(d)
	if got := FieldAttr(d, "items", 1); got != fieldAttr("/items/1") {
		t.Errorf("got %q", got)
	}
	if got := FieldAttr(d, "items", 1, "x/y"); got != fieldAttr("/items/1/x~1y") {
		t.Errorf("got %q", got)
	}
}

func TestMarkRoot(t *testing.T) {
	d := map[string]any{"title": "T"}
	MarkRoot(d)
	if got := FieldAttr(d, "title"); got != fieldAttr("/title") {
		t.Errorf("got %q", got)
	}
	empty := map[string]any{}
	MarkRoot(empty)
	MarkRoot(nil)
	if len(empty) != 0 {
		t.Error("empty data was marked")
	}
}

func TestFieldAttrView(t *testing.T) {
	if got := FieldAttr(View{Preview: true}, "title"); got != fieldAttr("/title") {
		t.Errorf("preview page: %q", got)
	}
}

func TestFieldAttrEmpty(t *testing.T) {
	var none map[string]any
	for _, v := range []any{map[string]any{"title": "T"}, none, nil, "text", struct{}{}, View{}, []any{1}} {
		if got := FieldAttr(v, "title"); got != "" {
			t.Errorf("FieldAttr(%#v) = %q, want nothing", v, got)
		}
	}
}

func TestFieldAttrInTemplate(t *testing.T) {
	run := func(src string, data any) string {
		t.Helper()
		var b strings.Builder
		tpl := template.Must(template.New("t").Funcs(template.FuncMap{"field": FieldAttr}).Parse(src))
		if err := tpl.Execute(&b, data); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	const src = `<h3{{ field . "title" }} class="x">{{ .title }}</h3><p{{ field . "text" }}>`
	d := map[string]any{"title": "T"}
	if got, want := run(src, d), `<h3 class="x">T</h3><p>`; got != want {
		t.Errorf("public = %q, want %q", got, want)
	}
	MarkFields(d)
	if got, want := run(src, d), `<h3 data-openholm-field="/title" class="x">T</h3><p data-openholm-field="/text">`; got != want {
		t.Errorf("preview = %q, want %q", got, want)
	}
	if got, want := run(`<p{{ field . "a\"b" }}>`, d), `<p data-openholm-field="/a&#34;b">`; got != want {
		t.Errorf("escaped = %q, want %q", got, want)
	}
}
