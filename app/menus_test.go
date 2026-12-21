package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/menus"
	"openholm.com/core/module"
)

type docData struct{ doc string }

func (d docData) DocID() string { return d.doc }

// menuMod resolves pages from a map and serves /m/{doc}, a page of that document printing two menus.
func menuMod(pages map[string]map[string][2]string) module.Module {
	return regMod{"mm", func(r module.Registrar) {
		r.PageResolver(func(_ context.Context, _ int64, _, doc, locale string) (string, string, bool) {
			v, ok := pages[doc][locale]
			return v[0], v[1], ok
		})
		tpl := `{{define "menu"}}{{range .}}[{{.Label}} {{.URL}}{{if .Active}} A{{end}}{{if .ActiveChild}} C{{end}}` +
			`{{if .External}} E{{end}}{{if .Children}} ({{template "menu" .Children}}){{end}}]{{end}}{{end}}` +
			`{{define "mp"}}<nav>{{template "menu" (.Menu "header")}}</nav><aside>{{range $.Menu "sidebar"}}x{{end}}</aside>{{end}}`
		r.Templates(fstest.MapFS{"mp.html": {Data: []byte(tpl)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/m/{doc}", func(w http.ResponseWriter, req *http.Request) {
			rd.Render(w, req, 200, "mp", docData{req.PathValue("doc")})
		})
	}}
}

func nav(t *testing.T, a *App, path string) string {
	t.Helper()
	rec := get(a, "t.localhost", path)
	body := rec.Body.String()
	i, j := strings.Index(body, "<nav>"), strings.Index(body, "</nav>")
	if rec.Code != 200 || i < 0 || j < 0 {
		t.Fatalf("%s = %d %s", path, rec.Code, body)
	}
	return body[i+len("<nav>") : j]
}

func TestMenuInTemplate(t *testing.T) {
	pages := map[string]map[string][2]string{
		"d1": {"en": {"/projects", "Projects"}, "uk": {"/uk/proekty", "Проєкти"}},
		"d2": {"en": {"/projects/nimbus", "Nimbus"}},
	}
	a, _, _ := newApp(t, menuMod(pages))
	s := createSite(t, a, "t.localhost", "t")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	items := []menus.Item{
		{ID: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "d1", Weight: 1},
		{ID: -2, Parent: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "d2"},
		{ID: -3, Kind: menus.KindLink, URL: "https://github.com/acme", Weight: 2, Labels: map[string]string{"en": "GitHub"}},
		{ID: -4, Kind: menus.KindLink, URL: "/files/cv.pdf", Labels: map[string]string{"en": "CV", "uk": "Резюме"}},
	}
	if err := a.menus.Save(context.Background(), s.ID, "header", items, 0); err != nil {
		t.Fatal(err)
	}
	logs := quietLogs(t)
	if got, want := nav(t, a, "/m/d2"), "[CV /files/cv.pdf][Projects /projects C ([Nimbus /projects/nimbus A])][GitHub https://github.com/acme E]"; got != want {
		t.Errorf("en nav = %s\nwant %s", got, want)
	}
	// uk: the link path is not prefixed; the child page with no uk entry is left out.
	if got, want := nav(t, a, "/uk/m/d1"), "[Резюме /files/cv.pdf][Проєкти /uk/proekty A][GitHub https://github.com/acme E]"; got != want {
		t.Errorf("uk nav = %s\nwant %s", got, want)
	}
	// "sidebar" is not in theme.json: nothing, and one warning for the theme.
	if n := strings.Count(logs.String(), `declares no menu slot \"sidebar\"`); n != 1 {
		t.Errorf("sidebar warnings = %d in %s", n, logs)
	}
}

func TestPageResolverRegistration(t *testing.T) {
	quietLogs(t)
	f := func(context.Context, int64, string, string, string) (string, string, bool) { return "", "", false }
	_, err := New(context.Background(), testConfig(t),
		regMod{"one", func(r module.Registrar) { r.PageResolver(f) }},
		regMod{"two", func(r module.Registrar) { r.PageResolver(f) }})
	if err == nil || !strings.Contains(err.Error(), `page resolver already registered by module "one"`) {
		t.Errorf("err = %v", err)
	}
	_, err = New(context.Background(), testConfig(t), regMod{"n", func(r module.Registrar) { r.PageResolver(nil) }})
	if err == nil || !strings.Contains(err.Error(), "PageResolver called with a nil func") {
		t.Errorf("nil: err = %v", err)
	}
}
