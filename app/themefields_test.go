package app

import (
	"encoding/json"
	"html/template"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/module"
)

// cardSchema is the schema of block "card" in the field tests.
const cardSchema = `{"type":"object","additionalProperties":false,"properties":{
  "title":{"type":"string"},
  "eyebrow":{"type":"string"},
  "items":{"type":"array","items":{"type":"object","properties":{"when":{"type":"string"},"text":{"type":"string"}}}},
  "image":{"type":"object","x-openholm-media":{"types":["image"]},"properties":{"id":{"type":"string"}}}
}}`

// fieldsTheme builds an App with theme "ft" made of files (templates/*.html) and module default templates defaults,
// and returns the field analysis of the theme with block schemas blocks.
func fieldsTheme(t *testing.T, files map[string]string, defaults map[string]string, blocks map[string]module.BlockSchema) fieldAnalysis {
	t.Helper()
	withoutCoreDefault(t)
	funcs := template.FuncMap{
		"cleanLabel": func(s string) string { return s },
		"someFunc":   func(any) string { return "" },
		"dict":       func(...any) map[string]any { return nil },
	}
	th := goTheme(t, "ft", files, func(r module.ThemeRegistrar) error { r.TemplateFuncs(funcs); return nil })
	parts := []module.Module{th}
	if defaults != nil {
		fsys := fstest.MapFS{}
		for name, body := range defaults {
			fsys[name] = &fstest.MapFile{Data: []byte(body)}
		}
		parts = append([]module.Module{regMod{"blocks", func(r module.Registrar) { r.Templates(fsys) }}}, parts...)
	}
	a := checkApp(t, parts...)
	return analyzeFields(a.themes()["ft"], blocks, nil)
}

func cardBlocks(prepared bool) map[string]module.BlockSchema {
	return map[string]module.BlockSchema{"card": {Schema: json.RawMessage(cardSchema), Prepared: prepared}}
}

func errorLines(fa fieldAnalysis) []string {
	var out []string
	for _, e := range fa.errors {
		out = append(out, e.String())
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func readNames(fa fieldAnalysis, owner string) []string {
	var out []string
	for r := range fa.reads {
		if r.owner == owner {
			out = append(out, r.field)
		}
	}
	slices.Sort(out)
	return out
}

func TestFieldsBlockMisspelled(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
<h2>{{ .Data.titel }}</h2>
{{end}}`}, nil, cardBlocks(false))
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:2: block card: field "titel" is not in the schema (did you mean "title"?)`,
	})
}

func TestFieldsBlockReads(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
{{ $d := .Data }}{{ $d.title }}
{{ with .Data }}{{ .eyebrow }}{{ end }}
{{ index .Data "title" }}
{{ range $i, $e := .Data.items }}{{ $e.when }}{{ $.Data.title }}{{ end }}
{{ .Data.image.URL }}
{{ cleanLabel .Data.title }}{{ someFunc .Data }}{{ someFunc . }}
{{ .Type }}{{ .Anchor }}
{{end}}`}, nil, cardBlocks(false))
	sameLines(t, errorLines(fa), nil)
	sameLines(t, readNames(fa, "block:card"), []string{"eyebrow", "image", "items", "title"})
}

func TestFieldsBlockNested(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
{{ range .Data.items }}{{ .whne }}{{ .text }}{{ end }}
{{ with index .Data.items 0 }}{{ .txet }}{{ end }}
{{end}}`}, nil, cardBlocks(false))
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:2: block card: field "items.whne" is not in the schema (did you mean "items.when"?)`,
		`templates/card.html:3: block card: field "items.txet" is not in the schema (did you mean "items.text"?)`,
	})
}

func TestFieldsBlockTemplateCalls(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
{{ template "x/part" . }}{{ template "x/dict" (dict "T" . "Label" "x") }}{{ template "x/data" .Data }}
{{ template "x/loop" . }}
{{end}}
{{define "x/part"}}{{ .Data.titel }}{{end}}
{{define "x/dict"}}{{ .T.Data.eyebrow }}{{ .Label }}{{end}}
{{define "x/data"}}{{ .tilte }}{{end}}
{{define "x/loop"}}{{ .Data.title }}{{ template "x/loop" . }}{{end}}
{{define "other"}}{{ template "x/part" "a string" }}{{ template "x/data" . }}{{end}}`}, nil, cardBlocks(false))
	// x/part from "other" gets a string: no error from that call (Review Focus 1); x/loop ends (Review Focus 2).
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:5: block card: field "titel" is not in the schema (did you mean "title"?)`,
		`templates/card.html:7: block card: field "tilte" is not in the schema (did you mean "title"?)`,
	})
	sameLines(t, readNames(fa, "block:card"), []string{"eyebrow", "title"})
}

func TestFieldsBlockPrepared(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}{{ .Data.anything.deep }}{{ .Data.title }}{{end}}`},
		nil, cardBlocks(true))
	sameLines(t, errorLines(fa), nil)
}

func TestFieldsBlockModuleDefault(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/x.html": `{{define "x"}}{{end}}`},
		map[string]string{"card.html": `{{define "block/card"}}
{{ .Data.eyebrw }}{{end}}`}, cardBlocks(false))
	got := errorLines(fa)
	if len(got) != 1 || !strings.HasPrefix(got[0], "module/") || !strings.Contains(got[0], `:2: block card: field "eyebrw"`) {
		t.Errorf("got %q", got)
	}
}

func TestFieldsBlockOverrideHidesDefault(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}{{ .Data.title }}{{end}}`},
		map[string]string{"card.html": `{{define "block/card"}}{{ .Data.eyebrw }}{{end}}`}, cardBlocks(false))
	sameLines(t, errorLines(fa), nil)
	sameLines(t, readNames(fa, "block:card"), []string{"title"})
}

func TestFieldsPage(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "pg", map[string]string{"templates/page.html": `{{define "page/pages.page"}}
{{ .Data.Fields.subtitel }}{{ .Data.Title }}{{ with .Data.Fields }}{{ .subtitle }}{{ end }}
{{end}}
{{define "page/pages.page/home"}}
{{ $f := .Data.Fields }}{{ $f.subtile }}{{end}}`}, nil)
	a := checkApp(t, th)
	types := map[string]json.RawMessage{"pages.page": json.RawMessage(
		`{"type":"object","properties":{"subtitle":{"type":"string"},"title":{"type":"string"}}}`)}
	fa := analyzeFields(a.themes()["pg"], nil, types)
	sameLines(t, errorLines(fa), []string{
		`templates/page.html:2: type pages.page: field "subtitel" is not in the schema (did you mean "subtitle"?)`,
		`templates/page.html:5: type pages.page: field "subtile" is not in the schema (did you mean "subtitle"?)`,
	})
	sameLines(t, readNames(fa, "type:pages.page"), []string{"subtitle"})
}

func TestGoFieldKeys(t *testing.T) {
	fsys := fstest.MapFS{
		"theme.go": {Data: []byte(`package x

func f(d struct{ Data map[string]any }, m map[string]string, k string) {
	_ = d.Data["eyebrow"]
	_ = m["title"]
	_ = m[k]
	g("lead")
	_ = []string{"x"}[0]
}

func g(string) {}
`)},
		"sub/more.go":    {Data: []byte("package sub\n\nvar v = map[string]int{}[`anchor`]\n")},
		"theme_test.go":  {Data: []byte("package x\n\nvar _ = map[string]int{}[\"caption\"]\n")},
		"templates/x.go": {Data: []byte("not go")},
	}
	got := slices.Sorted(maps.Keys(goFieldKeys(fsys)))
	sameLines(t, got, []string{"anchor", "eyebrow", "title"})
}

// Final review: a recursive part that wraps its dot in dict ends (the meaning grows each level).
func TestFieldsRecursiveDict(t *testing.T) {
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}{{ template "x" (dict "d" .Data) }}{{end}}
{{define "x"}}{{ .d.title }}{{ template "x" (dict "parent" . "d" .d) }}{{end}}`}, nil, cardBlocks(false))
	sameLines(t, errorLines(fa), nil)
	sameLines(t, readNames(fa, "block:card"), []string{"title"})
}

// Final review: a variable assigned in a nested scope may hold either value afterwards: no error on either.
func TestFieldsAssignInScope(t *testing.T) {
	schema := `{"type":"object","additionalProperties":false,"properties":{
  "title":{"type":"string"},
  "a":{"type":"object","properties":{"x":{"type":"string"}}},
  "b":{"type":"object","properties":{"y":{"type":"string"}}},
  "tags":{"type":"array","items":{"type":"string"}}
}}`
	blocks := map[string]module.BlockSchema{"card": {Schema: json.RawMessage(schema)}}
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
{{ $o := .Data.a }}{{ if .Data.title }}{{ $o = .Data.b }}{{ $o.y }}{{ end }}{{ $o.y }}
{{ $d := .Data }}{{ with someFunc 1 }}{{ $d = . }}{{ end }}{{ $d.anything }}
{{ $p := .Data.a }}{{ range .Data.tags }}{{ $p.x }}{{ $p = someFunc . }}{{ end }}{{ $p.computed }}
{{ $q := .Data.a }}{{ $q = .Data.b }}{{ $q.x }}
{{end}}`}, nil, blocks)
	// Straight-line assignment is definite: $q is b, which has no x.
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:5: block card: field "b.x" is not in the schema (did you mean "b.y"?)`,
	})
}

// Final review: render-added span keys exist on any object with a text property.
func TestFieldsSpanKeys(t *testing.T) {
	schema := `{"type":"object","additionalProperties":false,"properties":{
  "link":{"type":"object","additionalProperties":false,"properties":{"text":{"type":"string"},"href":{"type":"string"}}}
}}`
	blocks := map[string]module.BlockSchema{"card": {Schema: json.RawMessage(schema)}}
	fa := fieldsTheme(t, map[string]string{"templates/card.html": `{{define "block/card"}}
{{ .Data.link.external }}{{ .Data.link.locale }}{{ .Data.link.media }}{{ .Data.link.nope }}
{{end}}`}, nil, blocks)
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:2: block card: field "link.nope" is not in the schema`,
	})
}

// Final review: after a render, html/template's escaper calls a part under a derived name (name$htmltemplate_…);
// the walk still reaches the part.
func TestFieldsAfterRender(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "ft", map[string]string{"templates/card.html": `{{define "block/card"}}<script>var x = {{ template "p" .Data }};</script><a title="{{ template "p" .Data }}">a</a>{{end}}
{{define "p"}}{{ .titel }}{{end}}`}, nil)
	a := checkApp(t, th)
	loaded := a.themes()["ft"]
	if err := loaded.Execute(io.Discard, "block/card", map[string]any{"Data": map[string]any{"titel": "x"}}); err != nil {
		t.Fatal(err)
	}
	fa := analyzeFields(loaded, cardBlocks(false), nil)
	sameLines(t, errorLines(fa), []string{
		`templates/card.html:2: block card: field "titel" is not in the schema (did you mean "title"?)`,
	})
}
