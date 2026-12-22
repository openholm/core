package defaulttheme

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// The forms honeypot hides itself inline; the class rule keeps it hidden where a CSP blocks inline styles.
func TestFormHoneypotHiddenByClass(t *testing.T) {
	css, err := files.ReadFile("assets/css/site.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".form-hp { position: absolute; left: -10000px;") {
		t.Error("site.css has no .form-hp rule that moves the honeypot off screen")
	}
}

// load parses the theme folder with a stub for img and the core's field.
func load(t *testing.T) *theme.Theme {
	t.Helper()
	funcs := template.FuncMap{"img": func(...any) template.HTML { return "<img>" }, "field": module.FieldAttr}
	th, err := theme.Load(".", nil, nil, funcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func run(t *testing.T, th *theme.Theme, name string, v module.View) string {
	t.Helper()
	var buf bytes.Buffer
	if err := th.Execute(&buf, name, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return buf.String()
}

// The frame is the page without its body: a module's page between frame/start and frame/end is a page of the theme.
func TestFrameWrapsThePage(t *testing.T) {
	th := load(t)
	if !th.Has("frame/start") || !th.Has("frame/end") {
		t.Fatal("the theme does not define frame/start and frame/end")
	}
	v := module.View{Site: site.Site{Name: "Demo", DefaultLocale: "en"}, Locale: "en", Data: map[string]any{"Title": "Hello"}}
	page := run(t, th, "page", v)
	framed := run(t, th, "frame/start", v) + `<h1 class="page-title">Hello</h1>` + "\n" + run(t, th, "frame/end", v)
	if framed != page {
		t.Errorf("frame output differs from page:\n%s\n---\n%s", framed, page)
	}
	for _, want := range []string{"<!doctype html>", "<main>", "<footer", "</html>"} {
		if n := strings.Count(framed, want); n != 1 {
			t.Errorf("%q appears %d times in the framed page, want 1", want, n)
		}
	}
	if start := run(t, th, "frame/start", v); !strings.HasSuffix(start, "<main>\n") || strings.Contains(start, "</main>") {
		t.Errorf("frame/start must end inside <main>: %q", start[max(0, len(start)-40):])
	}
	if end := run(t, th, "frame/end", v); !strings.HasPrefix(end, "</main>") || !strings.HasSuffix(end, "</html>") {
		t.Errorf("frame/end must close <main> and the document: %q", end)
	}
}

// layout/home is the home address in the site's URL mode: unchanged on an unprefixed site, prefixed on a prefixed one.
func TestHomeLinkFollowsURLMode(t *testing.T) {
	th := load(t)
	for _, c := range []struct {
		name   string
		mode   site.URLMode
		locale string
		want   string
	}{
		{"unprefixed default", site.URLUnprefixed, "en", "/"},
		{"unprefixed other", site.URLUnprefixed, "uk", "/uk/"},
		{"prefixed default", site.URLPrefixed, "en", "/en/"},
		{"prefixed other", site.URLPrefixed, "uk", "/uk/"},
	} {
		v := module.View{Site: site.Site{Name: "Demo", DefaultLocale: "en", URLMode: c.mode}, Locale: c.locale}
		if got := run(t, th, "layout/home", v); got != c.want {
			t.Errorf("%s: layout/home = %q, want %q", c.name, got, c.want)
		}
	}
}
