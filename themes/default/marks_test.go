package defaulttheme_test // themetest imports the app, which imports this theme

import (
	"bytes"
	"encoding/json"
	"html/template"
	"os"
	"slices"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
	"openholm.com/core/themetest"
)

// The preview's marks: a click on a text or a picture of the theme's own block templates goes to its field.
func TestPreviewMarks(t *testing.T) {
	funcs := template.FuncMap{"img": func(...any) template.HTML { return "<img>" }, "field": module.FieldAttr,
		"inline": func(any) string { return "text" }, "renderBlocks": func(any) string { return "" }}
	src := map[string]string{}
	for _, name := range []string{"hero", "image", "gallery"} {
		raw, err := os.ReadFile("modules/blocks/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		src[name] = string(raw)
	}
	for name, c := range map[string]struct {
		data string
		want []string
	}{
		"hero": {`{"eyebrow":"E","title":"T","lead":"L","action":{"label":"A","href":"/a"},"secondary":{"label":"S","href":"/s"},"image":{"Caption":""}}`,
			[]string{"/eyebrow", "/title", "/lead", "/action/label", "/secondary/label", "/image"}},
		"image":   {`{"image":{"Caption":""},"caption":"C","link":"/x"}`, []string{"/image", "/caption"}},
		"gallery": {`{"items":[{"Caption":"a"},{"Caption":"b"}]}`, []string{"/items/0", "/items/1"}},
	} {
		tpl := template.Must(template.New(name).Funcs(funcs).Parse(src[name]))
		render := func(preview bool) string {
			var data map[string]any
			if err := json.Unmarshal([]byte(c.data), &data); err != nil {
				t.Fatal(err)
			}
			if preview {
				module.MarkFields(data)
			}
			var buf bytes.Buffer
			if err := tpl.ExecuteTemplate(&buf, "block/"+name, map[string]any{"Anchor": "", "Data": data}); err != nil {
				t.Fatal(err)
			}
			return buf.String()
		}
		marks := themetest.CheckMarks(t, render(false), render(true), json.RawMessage(c.data))
		if !slices.Equal(marks, c.want) {
			t.Errorf("%s: marks %q, want %q", name, marks, c.want)
		}
	}
	v := module.View{Site: site.Site{Name: "Demo", DefaultLocale: "en"}, Locale: "en", Data: map[string]any{"Title": "Hello", "Cover": "x"}}
	th, err := theme.Load(".", nil, nil, funcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	page := func() string {
		var buf bytes.Buffer
		if err := th.Execute(&buf, "page", v); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	public := page()
	v.Preview = true
	marks := themetest.CheckMarks(t, public, page(), json.RawMessage(`{"title":"","cover":""}`))
	if !slices.Equal(marks, []string{"/cover", "/title"}) {
		t.Errorf("page: marks %q", marks)
	}
}
