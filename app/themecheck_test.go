package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// checkApp builds an App (not migrated: theme check needs no data) over parts.
func checkApp(t *testing.T, parts ...module.Module) *App {
	t.Helper()
	a, err := New(context.Background(), themeCfg(t), parts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

// checkLines runs the check of theme id and returns its lines.
func checkLines(t *testing.T, a *App, id string) []string {
	t.Helper()
	var out []string
	for _, f := range a.checkTheme(id) {
		out = append(out, f.String())
	}
	return out
}

// goTheme is testThemeReg with a Go source (theme.go) unless files has one: theme check warns about a theme without.
func goTheme(t *testing.T, id string, files map[string]string, register func(module.ThemeRegistrar) error) module.Theme {
	t.Helper()
	all := map[string]string{"theme.go": "package x\n"}
	for name, body := range files {
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			delete(all, "theme.go")
		}
		all[name] = body
	}
	return testThemeReg(t, id, all, register)
}

func sameLines(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCheckImports(t *testing.T) {
	th := testTheme(t, "imp", map[string]string{
		"sample.go": `package sample

import (
	"embed"
	"net/http"
	"net/url"
	"os/exec"
	_ "unsafe"

	"openholm.com/core/themekit"
	"openholm.com/core/settings"
	"openholm.com/modules/seo"
	"golang.org/x/text/language"
)
`,
		"sub/more.go": "package sub\n\nimport \"database/sql\"\n",
		// Tests are not compiled into the theme.
		"sample_test.go": "package sample\n\nimport (\n\t\"database/sql\"\n\t\"net/http\"\n)\n",
	})
	a := checkApp(t, th)
	sameLines(t, checkLines(t, a, "imp"), []string{
		`sample.go:5: import "net/http" is not allowed in a theme`,
		`sample.go:7: import "os/exec" is not allowed in a theme`,
		`sample.go:8: import "unsafe" is not allowed in a theme`,
		`sample.go:11: import "openholm.com/core/settings" is not allowed in a theme`,
		`sample.go:13: import "golang.org/x/text/language" is not allowed in a theme`,
		`sub/more.go:3: import "database/sql" is not allowed in a theme`,
	})
}

func TestImportAllowed(t *testing.T) {
	for p, want := range map[string]bool{
		"embed": true, "strconv": true, "html/template": true, "net/url": true, "io/fs": true, "runtime": true,
		"crypto/sha256": true, "log/slog": true, "go/ast": true,
		"openholm.com/core/module": true, "openholm.com/core/theme": true,
		"openholm.com/core/themekit": true, "openholm.com/modules/blocks": true,
		"net": false, "net/http": false, "net/netip": false, "os": false, "os/exec": false, "io/ioutil": false,
		"path/filepath": false, "database/sql": false, "syscall": false, "unsafe": false, "plugin": false,
		"runtime/cgo": false, "debug/elf": false, "C": false, "openholm.com/core/app": false,
		"openholm.com/core/themes/default": false, "openholm.com/modules": false, "openholm.com/modulesx/a": false,
		"golang.org/x/text/language": false,
		// They reach the network, files, processes or the default mux by themselves.
		"crypto/tls": false, "log/syslog": false, "expvar": false, "runtime/pprof": false, "runtime/debug": false,
		"go/build": false, "go/build/constraint": false,
	} {
		if got := importAllowed(p); got != want {
			t.Errorf("importAllowed(%q) = %v, want %v", p, got, want)
		}
	}
}

// funcsMod registers plain funcs (and deprecated aliases: old → replacement) as module name.
type funcsMod struct {
	name  string
	funcs template.FuncMap
	old   map[string]string
}

func (m funcsMod) Info() module.Info { return module.Info{Name: m.name, Version: "0.1.0"} }
func (m funcsMod) Register(r module.Registrar) error {
	if m.funcs != nil {
		r.TemplateFuncs(m.funcs)
	}
	for old, repl := range m.old {
		r.DeprecatedFunc(old, repl, "0.1.0")
	}
	return nil
}

func TestCheckModuleFuncs(t *testing.T) {
	str := func() string { return "" }
	seo := funcsMod{name: "seo", funcs: template.FuncMap{"seoHead": str}, old: map[string]string{"seoOld": "seoHead"}}
	need := funcsMod{name: "need", funcs: template.FuncMap{"needFn": str}}
	stray := funcsMod{name: "stray", funcs: template.FuncMap{"strayFn": str}}
	th := goTheme(t, "mf", map[string]string{
		"theme.json": `{"id":"mf","name":"MF","version":"0.1.0","requires":{"core":"^0.1","modules":{"need":"^0.1"}},` +
			`"optional":{"seo":"^0.1"}}`,
		"templates/layout.html": `{{define "layout"}}<head>
{{ seoHead }}
{{ if .ModuleOn "seo" }}{{ seoHead }}{{ seoOld }}{{ end }}
{{ if and .X ($.ModuleOn "seo") }}{{ seoHead }}{{ else }}{{ seoHead }}{{ end }}
{{ needFn }}{{ own }}{{ asset "x" }}{{ len "x" }}
{{ strayFn }}
{{end}}`,
		// Parsed only when stray is in the build, so its funcs are fine here; seo's are not.
		"modules/stray/x.html": `{{define "x"}}{{ strayFn }}{{ seoHead }}{{end}}`,
	}, func(r module.ThemeRegistrar) error {
		r.TemplateFuncs(template.FuncMap{"own": str})
		return nil
	})
	a := checkApp(t, seo, need, stray, th)
	// An optional module's func outside modules/<m>/ is an error, guarded or not: funcs are resolved at parse time,
	// so a build without the module cannot load the file.
	opt := func(file string, line int, fn string) string {
		return fmt.Sprintf(`%s:%d: func %q of optional module "seo" outside modules/seo/: a build without "seo" cannot `+
			`load this file; move the template to modules/seo/ and reach it with {{ if .ModuleOn "seo" }}{{ include … }}{{ end }}`,
			file, line, fn)
	}
	sameLines(t, checkLines(t, a, "mf"), []string{
		opt("modules/stray/x.html", 1, "seoHead"),
		opt("templates/layout.html", 2, "seoHead"),
		`templates/layout.html:3: warning: "seoOld" is deprecated since 0.1.0, use "seoHead"`,
		opt("templates/layout.html", 3, "seoHead"), // guarded
		opt("templates/layout.html", 3, "seoOld"),
		opt("templates/layout.html", 4, "seoHead"),
		`templates/layout.html:6: func "strayFn" of module "stray", which the theme does not require: add it to requires in theme.json or move the template to modules/stray/`,
	})
}

func TestCheckModuleIncludes(t *testing.T) {
	seo := funcsMod{name: "seo", funcs: template.FuncMap{"seoHead": func() string { return "" }}}
	th := goTheme(t, "inc", map[string]string{
		"theme.json":            `{"id":"inc","name":"Inc","version":"0.1.0","optional":{"seo":"^0.1","gone":"^0.1"}}`,
		"modules/seo/head.html": `{{define "seo-part"}}{{ seoHead }}{{end}}`,
		"modules/seo/more.html": `{{define "more"}}{{ include "seo-part" . }}{{end}}`,
		// gone is not in the build: the file is not loaded, its templates are still known as gone's.
		"modules/gone/x.html":  `{{define "gone-part"}}{{ goneFn }}{{end}}`,
		"templates/other.html": `{{define "other"}}<p></p>{{end}}`,
		"templates/layout.html": `{{define "layout"}}
{{ include "seo-part" . }}
{{ if .ModuleOn "seo" }}{{ include "seo-part" . }}{{ end }}
{{ if and .X ($.ModuleOn "seo") }}{{ include "seo-part" . }}{{ else }}{{ include "gone-part" . }}{{ end }}
{{ if .ModuleOn "gone" }}{{ include "gone-part" . }}{{ end }}{{ include "other" . }}{{ include .Name . }}
{{end}}`,
	}, nil)
	a := checkApp(t, seo, th)
	sameLines(t, checkLines(t, a, "inc"), []string{
		`templates/layout.html:2: warning: include "seo-part" of modules/seo/ is outside {{ if .ModuleOn "seo" }}`,
		`templates/layout.html:4: warning: include "gone-part" of modules/gone/ is outside {{ if .ModuleOn "gone" }}`,
	})
}

func TestCheckRawHTML(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	_, _, line, _ := runtime.Caller(0)
	badge := func(s string) template.HTML { return template.HTML(s) }
	link := func(s string) template.URL { return template.URL(s) }
	ptr := func() *template.HTML { return nil }
	card := func() rawCard { return rawCard{} }
	cards := func() map[string][]*rawCard { return nil }
	anything := func() any { return template.HTML("") }
	list := func() chainNode { return chainNode{} }
	th := goTheme(t, "raw", nil, func(r module.ThemeRegistrar) error {
		r.TemplateFuncs(template.FuncMap{"badge": badge, "plain": strings.ToUpper, "ptr": ptr, "card": card,
			"cards": cards, "anything": anything, "list": list})
		r.ThemeFuncs(func(theme.Handle) template.FuncMap {
			return template.FuncMap{"link": link, "count": func() (int, error) { return 0, nil }}
		})
		return nil
	})
	a := checkApp(t, srcTheme{th, wd})
	sameLines(t, checkLines(t, a, "raw"), []string{
		fmt.Sprintf(`themecheck_test.go:%d: func "badge" returns template.HTML: a theme must not make raw markup (module renderers do)`, line+1),
		fmt.Sprintf(`themecheck_test.go:%d: func "link" returns template.URL: a theme must not make raw markup (module renderers do)`, line+2),
		fmt.Sprintf(`themecheck_test.go:%d: func "ptr" returns *template.HTML, which holds template.HTML: a theme must not make raw markup (module renderers do)`, line+3),
		fmt.Sprintf(`themecheck_test.go:%d: func "card" returns app.rawCard, which holds template.HTML: a theme must not make raw markup (module renderers do)`, line+4),
		fmt.Sprintf(`themecheck_test.go:%d: func "cards" returns map[string][]*app.rawCard, which holds template.HTML: a theme must not make raw markup (module renderers do)`, line+5),
	})
}

// rawCard holds raw markup in a field.
type rawCard struct {
	Title string
	Body  template.HTML
}

// chainNode refers to itself and holds no raw markup.
type chainNode struct {
	Name string
	Next *chainNode
	Kids []chainNode
}

func TestCheckNoGoSources(t *testing.T) {
	for id, files := range map[string]map[string]string{
		"none":  nil,
		"tests": {"x_test.go": "package x\n"},
	} {
		a := checkApp(t, testTheme(t, id, files))
		sameLines(t, checkLines(t, a, id), []string{
			`theme.json:1: warning: no Go sources embedded — use //go:embed * so theme check can scan imports`,
		})
	}
}

func TestCheckI18n(t *testing.T) {
	th := goTheme(t, "tr", map[string]string{
		"i18n/en.json": `{"nav.home":"Home","nav.about":"About"}`,
		"i18n/uk.json": `{"nav.about":"Про нас"}`,
		"templates/nav.html": `{{define "nav"}}
<a>{{ .T "nav.home" }}</a>{{ $.T "nav.about" }}
{{ with .Data }}{{ $.T "nav.none" 2 }}{{ end }}{{ .T .Dynamic }}
{{end}}`,
	}, nil)
	a := checkApp(t, th)
	sameLines(t, checkLines(t, a, "tr"), []string{
		`templates/nav.html:2: i18n key "nav.home" is missing in i18n/uk.json`,
		`templates/nav.html:3: i18n key "nav.none" is missing in i18n/en.json`,
		`templates/nav.html:3: i18n key "nav.none" is missing in i18n/uk.json`,
	})
}

// TestThemeCheckSitePath: a literal path of the site in a template (an href to "/…", a localePath or .URL path) is
// site content in the theme: a warning, the owner cannot change it without a developer.
func TestThemeCheckSitePath(t *testing.T) {
	str := func(...any) string { return "" }
	th := goTheme(t, "sp", map[string]string{
		"templates/layout.html": `{{define "layout"}}
<a href="/contacts">x</a> <a href="/">home</a>
<a href="#x">x</a>{{ localePath . "projects" }}
<a href="https://x">x</a>{{ .URL .Locale "/about" }}
{{ localePath . "" }}<a href="{{ .URL }}">x</a>{{ $.URL .Locale "" }}{{ .URL .Locale "/" }}
{{end}}`,
	}, func(r module.ThemeRegistrar) error {
		r.TemplateFuncs(template.FuncMap{"localePath": str})
		return nil
	})
	a := checkApp(t, th)
	sameLines(t, checkLines(t, a, "sp"), []string{
		`templates/layout.html:2: warning: a site path "/contacts" in the theme: use a menu slot or a setting`,
		`templates/layout.html:3: warning: a site path "projects" in the theme: use a menu slot or a setting`,
		`templates/layout.html:4: warning: a site path "/about" in the theme: use a menu slot or a setting`,
	})
}

// blocksMod is a stand-in for the blocks module: one content type whose module blocks are hero and quote, plus the
// blocks of theme "bl" (pricing) on a site with that theme.
func blocksMod() module.Module {
	schema := func(s string) module.BlockSchema { return module.BlockSchema{Label: "x", Schema: json.RawMessage(s)} }
	return regMod{"blocks", func(r module.Registrar) {
		def := pagesDef(module.CollectionPerms{})
		def.Blocks = func(th string) map[string]module.BlockSchema {
			m := map[string]module.BlockSchema{
				"hero":  schema(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"}}}`),
				"quote": schema(`{"type":"object"}`),
			}
			if th == "bl" {
				m["pricing"] = schema(`{"type":"object","properties":{"plans":{"type":"array"}}}`)
			}
			return m
		}
		r.Collection(def)
	}}
}

func TestCheckBlocksAndStarters(t *testing.T) {
	withoutCoreDefault(t) // its modules/blocks/ templates need the real blocks funcs
	th := goTheme(t, "bl", map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object","properties":{"plans":{"type":"array"}}}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>p</p>{{end}}`,
		"blocks/bad.schema.json":     `{"label":"Bad","schema":{"type":"object","properties":{"x":{"type":"nope"}}}}`,
		"blocks/bad.html":            `{{define "block/bad"}}<p>b</p>{{end}}`,
		"blocks/quote.schema.json":   `{"label":"Quote","schema":{"type":"object"}}`,
		"blocks/quote.html":          `{{define "block/quote"}}<q></q>{{end}}`,
		"blocks/hero.html":           `{{define "block/hero"}}<h1></h1>{{end}}`, // overrides the module block
		"blocks/orphan.html":         `{{define "block/orphan"}}<p></p>{{end}}`,
		"templates/x.html":           `{{define "block/inside"}}<p></p>{{end}}`,
		"blocks/inside.schema.json":  `{"label":"Inside","schema":{"type":"object"}}`,
		"starters/landing.json": `{
  "label": "Landing",
  "type": "pages.page",
  "blocks": [
    {"type": "hero", "data": {"title": "Hi"}},
    {"type": "pricing", "data": {"plans": "none"}},
    {"type": "hero", "data": {}},
    {"type": "nope", "data": {}}
  ]
}`,
		"starters/post.json": `{"label":"Post","type":"posts.post","blocks":[]}`,
	}, nil)
	a := checkApp(t, blocksMod(), th)
	got := checkLines(t, a, "bl")
	// The schema compiler's own words follow the fixed prefixes.
	prefixes := []string{
		`blocks/bad.schema.json:1: the schema does not compile: `,
		`starters/landing.json:6: block 1 (pricing): `,
		`starters/landing.json:7: block 2 (hero): `,
	}
	var rest []string
	for _, l := range got {
		if i := slices.IndexFunc(prefixes, func(p string) bool { return strings.HasPrefix(l, p) }); i >= 0 {
			prefixes = slices.Delete(prefixes, i, i+1)
			continue
		}
		rest = append(rest, l)
	}
	if len(prefixes) > 0 {
		t.Errorf("no lines starting with %q in:\n%s", prefixes, strings.Join(got, "\n"))
	}
	sameLines(t, rest, []string{
		`blocks/inside.schema.json:1: no blocks/inside.html: define "block/inside" there`,
		`blocks/orphan.html:1: no blocks/orphan.schema.json, and no module block "orphan" to override`,
		`blocks/pricing.schema.json:1: warning: block pricing: field "plans" is offered in the editor but nothing renders it`,
		`blocks/quote.schema.json:1: block type "quote" is also a module block`,
		`starters/landing.json:8: block 3 (nope): no block type "nope" on a site with theme "bl"`,
		`starters/post.json:1: warning: content type "posts.post" is not in the build, so the starter is never offered`,
	})
}

func TestCheckPatterns(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "bl", map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object","properties":{"plans":{"type":"array"}}}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>{{.Data.plans}}</p>{{end}}`,
		"patterns/offer.json": `{
  "label": "Offer",
  "blocks": [
    {"type": "hero", "data": {"title": "Hi"}},
    {"type": "pricing", "data": {"plans": []}},
    {"type": "nope", "data": {}},
    {"type": "hero"}
  ]
}`,
	}, nil)
	a := checkApp(t, blocksMod(), th)
	var got []string
	for _, l := range checkLines(t, a, "bl") {
		if strings.HasPrefix(l, "patterns/") {
			got = append(got, l)
		}
	}
	sameLines(t, got, []string{
		`patterns/offer.json:6: block 2 (nope): no block type "nope" on a site with theme "bl"`,
		`patterns/offer.json:7: block 3 (hero): data is required`,
	})
}

func TestCheckBlocksWithoutBlocksModule(t *testing.T) {
	th := goTheme(t, "nb", map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object"}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>p</p>{{end}}`,
		"blocks/plans.schema.json":   `{"label":"Plans","schema":{"type":"object"}}`,
		"blocks/plans.html":          `{{define "block/plans"}}<p>p</p>{{end}}`,
	}, nil)
	a := checkApp(t, th)
	sameLines(t, checkLines(t, a, "nb"), []string{
		`blocks/plans.schema.json:1: warning: the "blocks" module is not in the build, so the theme's blocks are not used`,
	})
}

func TestCheckManifest(t *testing.T) {
	th := goTheme(t, "man", map[string]string{
		"theme.json": `{
  "id": "man",
  "version": "1.0",
  "requirse": {},
  "optional": {"seo": "^0.1"},
  "requires": {"modules": {"seo": "^0.1"}}
}`,
	}, nil)
	a := checkApp(t, funcsMod{name: "seo"}, th)
	sameLines(t, checkLines(t, a, "man"), []string{
		`theme.json:1: "name" is missing`,
		`theme.json:3: version "1.0" is not MAJOR.MINOR.PATCH`,
		`theme.json:4: warning: unknown field "requirse"`,
		`theme.json:5: warning: module "seo" is both required and optional`,
	})
}

func TestCheckDefaultClean(t *testing.T) {
	// The core-only build; site.test's make test checks default and sample in the real build (theme check --all).
	a := checkApp(t)
	sameLines(t, checkLines(t, a, "default"), nil)
}

func TestThemeCheckCommand(t *testing.T) {
	ctx := context.Background()
	bad := testTheme(t, "bad", map[string]string{"x.go": "package x\n\nimport \"os\"\n"})
	a := checkApp(t, bad)
	var out, errOut bytes.Buffer
	a.stdout, a.stderr = &out, &errOut

	if err := a.RunCommand(ctx, []string{"theme", "check", "default"}); err != nil {
		t.Fatalf("check default: %v", err)
	}
	if got := out.String(); got != "theme \"default\": ok\n" {
		t.Errorf("default: %q", got)
	}

	out.Reset()
	err := a.RunCommand(ctx, []string{"theme", "check", "--all"})
	if err == nil || err.Error() != "theme check: 1 error" {
		t.Errorf("--all: err = %v", err)
	}
	want := "x.go:3: import \"os\" is not allowed in a theme\ntheme \"bad\": 1 error\ntheme \"default\": ok\n"
	if got := out.String(); got != want {
		t.Errorf("--all output:\n%s\nwant:\n%s", got, want)
	}

	for _, args := range [][]string{{"theme", "check", "nope"}, {"theme", "check", "a", "b"}, {"theme", "check", "--x"}} {
		if err := a.RunCommand(ctx, args); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

// TestCheckNotEmbedded: dev and theme check read a theme's source dir, production reads Files(), where //go:embed *
// left out the names starting with _ or . below the top level. Such files are errors (they 500 in production).
func TestCheckNotEmbedded(t *testing.T) {
	dir := t.TempDir()
	disk := map[string]string{
		"theme.json":           `{"id":"s","name":"s","version":"0.1.0"}`,
		"theme.go":             "package s\n",
		"theme_test.go":        "package s\n",
		"templates/_part.html": `{{define "part"}}x{{end}}`,
		"assets/.hidden/x.css": "a{}",
		"templates/.DS_Store":  "junk",
		"templates/ok.html":    `{{define "ok"}}x{{end}}`,
	}
	for name, body := range disk {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	part := srcTheme{testTheme(t, "s", map[string]string{"theme.go": "package s\n",
		"templates/ok.html": `{{define "ok"}}x{{end}}`}), dir}
	cfg := themeCfg(t)
	cfg.Dev = true
	logs := quietLogs(t)
	a, err := New(context.Background(), cfg, part)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	const msg = "not embedded: //go:embed * leaves out names starting with _ or ."
	sameLines(t, checkLines(t, a, "s"), []string{
		"assets/.hidden/x.css:1: " + msg,
		"templates/_part.html:1: " + msg,
	})
	for _, f := range []string{"templates/_part.html", "assets/.hidden/x.css"} {
		if !strings.Contains(logs.String(), f) {
			t.Errorf("dev load does not warn about %s:\n%s", f, logs.String())
		}
	}

	// Not in dev the theme is read from Files(): nothing to compare.
	b := checkApp(t, part)
	sameLines(t, checkLines(t, b, "s"), nil)
}

// fieldsMod is a blocks stand-in whose module blocks are hero (read in part, one field only in Go) and faq.
func fieldsMod() module.Module {
	return regMod{"blocks", func(r module.Registrar) {
		def := pagesDef(module.CollectionPerms{})
		def.Blocks = func(th string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{
				"hero": {Label: "Hero", Schema: json.RawMessage(`{"type":"object","required":["kicker"],"properties":{
  "title":{"type":"string"},"caption":{"type":"string"},"lead":{"type":"string"},"kicker":{"type":"string"},
  "note":{"type":"string","x-openholm-always":true},"hidden":{"type":"string"}}}`)},
				"faq":  {Label: "FAQ", Schema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)},
				"prep": {Label: "Prep", Schema: json.RawMessage(`{"type":"object","properties":{"z":{"type":"string"}}}`), Prepared: true},
			}
		}
		r.Collection(def)
	}}
}

// fieldsFixture is an App whose theme "fc" has one field error and two field warnings.
func fieldsFixture(t *testing.T) *App {
	t.Helper()
	withoutCoreDefault(t)
	th := goTheme(t, "fc", map[string]string{
		"theme.json": `{"id":"fc","name":"fc","version":"0.1.0","requires":{"modules":{"blocks":"^0.1"}},
"supports":{"blocks":{"hero":["title","caption","lead"],"prep":"*"}}}`,
		"theme.go": "package x\n\nfunc lead(d map[string]any) any { return d[\"lead\"] }\n",
		"blocks/hero.html": `{{define "block/hero"}}
<h1>{{ .Data.title }}{{ .Data.titel }}</h1>{{end}}`,
		"blocks/faq.html":         `{{define "block/faq"}}{{ .Data.qq }}{{end}}`,
		"blocks/card.schema.json": `{"label":"Card","schema":{"type":"object","properties":{"title":{"type":"string"},"eyebrow":{"type":"string"}}}}`,
		"blocks/card.html":        `{{define "block/card"}}{{ .Data.title }}{{end}}`,
	}, nil)
	return checkApp(t, fieldsMod(), th)
}

func TestCheckFields(t *testing.T) {
	a := fieldsFixture(t)
	sameLines(t, checkLines(t, a, "fc"), []string{
		`blocks/card.schema.json:1: warning: block card: field "eyebrow" is offered in the editor but nothing renders it`,
		`blocks/hero.html:2: block hero: field "titel" is not in the schema (did you mean "title"?)`,
		`theme.json:2: warning: block hero: field "caption" is offered in the editor but nothing renders it`,
	})
}

func TestThemeFindings(t *testing.T) {
	a := fieldsFixture(t)
	fs, err := a.ThemeFindings("fc")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.String())
	}
	sameLines(t, got, checkLines(t, a, "fc"))
	if fs[0].Warn != true || fs[0].File != "blocks/card.schema.json" || fs[0].Line != 1 {
		t.Errorf("first finding = %+v", fs[0])
	}
	if _, err := a.ThemeFindings("nope"); err == nil || err.Error() != `theme "nope" is not in the build` {
		t.Errorf("unknown theme: err = %v", err)
	}
}

func TestDevLogsFieldFindings(t *testing.T) {
	a := fieldsFixture(t)
	buf := quietLogs(t)
	a.logFieldFindings()
	if buf.Len() != 0 {
		t.Fatalf("not dev: logged %s", buf)
	}
	a.dev = newDevState()
	a.logFieldFindings()
	out := buf.String()
	for _, want := range []string{
		`level=ERROR msg="theme fields: blocks/hero.html:2: block hero: field \"titel\"`,
		`level=WARN msg="theme fields: theme.json:2: block hero: field \"caption\"`,
		`theme=fc`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in:\n%s", want, out)
		}
	}
}

func TestCheckBlockVisibleWhen(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "bl", map[string]string{
		"blocks/clip.schema.json": `{"label":"Clip","schema":{"type":"object","properties":{
			"url":{"type":"string","x-openholm-visible-when":{"field":"nope"}}}}}`,
		"blocks/clip.html": `{{define "block/clip"}}<p></p>{{end}}`,
	}, nil)
	got := strings.Join(checkLines(t, checkApp(t, blocksMod(), th), "bl"), "\n")
	if !strings.Contains(got, "blocks/clip.schema.json:1: the schema does not compile: ") || !strings.Contains(got, `unknown field "nope"`) {
		t.Errorf("findings:\n%s", got)
	}
}

// A theme may name a module widget in its blocks and settings when it requires that module and the module serves an
// admin extension.
func TestThemeCheckWidgets(t *testing.T) {
	th := goTheme(t, "wid", map[string]string{
		"theme.json": `{
  "id": "wid",
  "name": "Wid",
  "version": "1.0.0",
  "requires": {"modules": {"organization": "^0.1", "plain": "^0.1"}},
  "settings": {"type": "object", "properties": {"note": {"type": "string", "x-openholm-widget": "plain.x"}}}
}`,
		"blocks/hours.schema.json": `{"label":"Hours","schema":{"type":"object","properties":{` +
			`"week":{"type":"array","x-openholm-widget":"organization.hours"},` +
			`"pin":{"type":"object","x-openholm-widget":"geo.map"},` +
			`"logo":{"type":"string","x-openholm-widget":"media"}}}}`,
		"blocks/hours.html": `{{define "block/hours"}}<p>{{.week}}{{.pin}}{{.logo}}</p>{{end}}`,
	}, nil)
	org := extMod{"organization", sdkReq, func(r module.Registrar) { r.AdminExtension(viteDist(), "src/index.tsx") }}
	a := checkApp(t, org, funcsMod{name: "plain"}, th)
	var got []string
	for _, l := range checkLines(t, a, "wid") {
		if strings.Contains(l, "widget") {
			got = append(got, l)
		}
	}
	sameLines(t, got, []string{
		`blocks/hours.schema.json:1: widget "geo.map" needs module "geo" in "requires"`,
		`theme.json:6: widget "plain.x": module "plain" serves no admin extension`,
	})
}
