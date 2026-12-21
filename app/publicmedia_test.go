package app

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/jobs"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
)

const (
	pubOrigin = "https://media.example.com"
	pubBase   = pubOrigin + "/openholm/"
)

// pubMod serves the template "pub" at /pub, at /preview as a draft's preview, with the status ?status=, and has the preset
// card. The data is what data returns.
type pubMod struct {
	tpl  string
	data func(ctx context.Context, lk module.MediaLookup, siteID int64) any
	runs int
}

func (m *pubMod) Info() module.Info { return module.Info{Name: "pub", Version: "0.1.0"} }
func (m *pubMod) Register(r module.Registrar) error {
	r.Preset("card", "fit 400x webp q75")
	r.TemplateFuncs(template.FuncMap{"pubRun": func() string { m.runs++; return "" }})
	r.Templates(fstest.MapFS{"pub.html": {Data: []byte(`{{define "pub"}}<!doctype html><html><head><title>t</title></head><body>` + m.tpl +
		`</body></html>{{end}}{{define "pub-f"}}{{pubRun}}<footer>{{ img (.Media "general.logo") "card" }}</footer>{{end}}`)}})
	rd, lk := r.Renderer(), r.Media()
	serve := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			s, _ := site.FromContext(req.Context())
			rendercache.Tag(req.Context(), "pub:page")
			var data any
			if m.data != nil {
				data = m.data(req.Context(), lk, s.ID)
			}
			rd.Render(w, req, status, "pub", data)
		}
	}
	for path, status := range map[string]int{"/pub": 200, "/other": 200, "/missing": 404, "/broken": 500} {
		r.PublicRoute("GET", path, serve(status))
	}
	r.Collection(module.CollectionDef{Type: "pub.page", Label: "Pages", Section: "content",
		Impl:    &noteColl{entries: map[string]module.Entry{"p1": {ID: "p1", SiteID: 1, Fields: json.RawMessage(`{}`)}}},
		Preview: func(w http.ResponseWriter, req *http.Request, _ module.Entry) { serve(200)(w, req) }})
	return nil
}

// publish uploads every variant of it to the bucket.
func publishVariants(t *testing.T, a *App, it media.Item) {
	t.Helper()
	run := jobs.Job{SiteID: it.SiteID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	if err := a.variantsJob(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if err := a.variantUploadJob(context.Background(), run); err != nil {
		t.Fatal(err)
	}
}

// onlySize forgets every uploaded variant but those of size.
func onlySize(t *testing.T, a *App, size int) {
	t.Helper()
	if _, err := a.db.Exec(`DELETE FROM core_media_variants WHERE name NOT LIKE ?`, fmt.Sprintf("%%/%d.%%", size)); err != nil {
		t.Fatal(err)
	}
	a.cache.DropAll()
}

// pubVariant is the public address of the uploaded variant of it at the core's address core; "" when none is.
func pubVariant(t *testing.T, a *App, it media.Item, core string) string {
	t.Helper()
	name := core[strings.LastIndexByte(core, '/')+1:]
	var key string
	if err := a.db.QueryRow(`SELECT COALESCE(MAX(object_key), '') FROM core_media_variants WHERE media_id = ? AND name LIKE ?`,
		it.ID, "%/"+name).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if key == "" {
		return ""
	}
	return pubBase + key
}

// hasObject reports whether the bucket has what a public address names.
func hasObject(t *testing.T, bucket *fakeS3, addr string) bool {
	t.Helper()
	u, err := url.Parse(addr)
	if err != nil {
		t.Fatal(err)
	}
	bucket.mu.Lock()
	defer bucket.mu.Unlock()
	_, ok := bucket.objects["/files"+u.Path]
	return ok
}

// A page prints the public address of what is uploaded and the core's of what is not; each of them answers.
func TestPageMixesPublicAndCore(t *testing.T) {
	var light, dark media.Item
	m := &pubMod{tpl: `{{ img .Data.pic "card" }}|{{ (.Data.pic.Src "card").URL }}|{{ (index .Data.set.Sizes 1).URL }}`,
		data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
			set, _ := lk.Variants(ctx, siteID, light.PID, "card")
			return map[string]any{"pic": lk.Resolve(ctx, siteID, map[string]any{"id": light.PID, "alt": "L", "dark": map[string]any{"id": dark.PID}}), "set": set}
		}}
	a, bucket := s3App(t, m)
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	light, dark = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	publishVariants(t, a, light)
	onlySize(t, a, 400)

	body := get(a, "one.localhost", "/pub").Body.String()
	card := a.sitePresets("t")["card"]
	core := func(size int) string { return light.VariantURL("card", card, size) }
	p400 := pubVariant(t, a, light, core(400))
	want := fmt.Sprintf(`<img src="%s" srcset="%s 200w, %s 400w, %s 600w, %s 800w"`, p400, core(200), p400, core(600), core(800))
	if !strings.HasPrefix(p400, pubBase+"1/v/") || !strings.Contains(body, want) || !strings.Contains(body, "|"+p400+"|"+p400+"<") {
		t.Errorf("page lacks %s:\n%s", want, body)
	}
	if !strings.Contains(body, `srcset="`+dark.VariantURL("card", card, 200)+" 200w") {
		t.Errorf("the dark file is not uploaded, its core addresses are not printed:\n%s", body)
	}
	for _, u := range regexp.MustCompile(`(?:https://|/_media/)[^ "|<]+\.webp`).FindAllString(body, -1) {
		if strings.HasPrefix(u, pubOrigin) {
			if !hasObject(t, bucket, u) {
				t.Errorf("no object behind %s", u)
			}
		} else if rec := get(a, "one.localhost", u); rec.Code != 200 {
			t.Errorf("%s = %d", u, rec.Code)
		}
	}

	// Once everything is uploaded the page, dropped by the uploads, names the bucket only.
	publishVariants(t, a, light)
	publishVariants(t, a, dark)
	if body := get(a, "one.localhost", "/pub").Body.String(); strings.Contains(body, "/_media/") {
		t.Errorf("after the uploads:\n%s", body)
	}
}

// What is shown or linked as it is uses the public address of its original, escaped.
func TestPublicOriginals(t *testing.T) {
	ctx := context.Background()
	var files map[string]media.Item
	m := &pubMod{tpl: `{{ range $k, $v := .Data }}{{ $k }}={{ $v.URL }}{{ if $v.Picture }} {{ img $v "card" "lazy" }}{{ end }}{{ with $v.Poster }} poster {{ .URL }}{{ end }};` + "\n" + `{{ end }}`,
		data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
			out := map[string]any{}
			for k, it := range files {
				out[k] = lk.Resolve(ctx, siteID, it.PID)
				if info, ok := lk.Lookup(ctx, siteID, it.PID); !ok || info.URL != out[k].(*module.MediaRef).URL {
					t.Errorf("Lookup of %s = %+v", k, info)
				}
			}
			return out
		}}
	a, bucket := s3App(t, m)
	s, _ := a.sites.ByHost(ctx, "one.localhost")
	files = map[string]media.Item{
		"svg":    addMedia(t, a, s.ID, "Лого 1.svg", media.KindSVG, "image/svg+xml", []byte("<svg/>")),
		"gif":    addMedia(t, a, s.ID, "Фото 1.gif", media.KindGIF, "image/gif", []byte("GIF89a")),
		"pdf":    addMedia(t, a, s.ID, "Резюме.pdf", media.KindPDF, "application/pdf", []byte("%PDF-")),
		"video":  addMedia(t, a, s.ID, "clip.mp4", media.KindVideo, "video/mp4", []byte("mp4")),
		"poster": uploadPNG(t, a, s.ID, 300, 200),
	}
	if _, err := a.db.Exec(`UPDATE core_media SET poster_id = ? WHERE id = ?`, files["poster"].ID, files["video"].ID); err != nil {
		t.Fatal(err)
	}
	body := get(a, "one.localhost", "/pub").Body.String()
	for k, it := range files {
		mm := regexp.MustCompile(k + `=(\S+?)[ ;]`).FindStringSubmatch(body)
		if mm == nil {
			t.Fatalf("no %s in\n%s", k, body)
		}
		u, err := url.Parse(mm[1])
		if err != nil || !strings.HasPrefix(mm[1], pubBase) || u.Path != "/openholm/"+it.StorageKey || !hasObject(t, bucket, mm[1]) {
			t.Errorf("%s = %s, want the object %s", k, mm[1], it.StorageKey)
		}
		if (k == "svg" || k == "gif") && !strings.Contains(body, `<img src="`+mm[1]+`"`) {
			t.Errorf("img of %s is not public:\n%s", k, body)
		}
		if k == "poster" && !strings.Contains(body, " poster "+mm[1]+";") {
			t.Errorf("poster is not public:\n%s", body)
		}
	}
	// A trashed file never is.
	if _, changed, err := a.media.Trash(ctx, s.ID, files["pdf"].PID); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if info, ok := (mediaLookup{a}).Lookup(ctx, s.ID, files["pdf"].PID); !ok || !info.Trashed || info.URL != files["pdf"].Path() {
		t.Errorf("trashed = %+v", info)
	}
}

// The addresses are asked once, when a file is resolved, not per size; when that fails the page shows the core's and is
// not kept.
func TestPublicOfFails(t *testing.T) {
	var pic media.Item
	m := &pubMod{tpl: `{{ pubRun }}{{ img .Data "card" }}`, data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		return lk.Resolve(ctx, siteID, pic.PID)
	}}
	a, _ := s3App(t, m)
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	pic = uploadPNG(t, a, s.ID, 1000, 700)
	publishVariants(t, a, pic)
	if body := get(a, "one.localhost", "/pub").Body.String(); !strings.Contains(body, pubBase) || m.runs != 1 {
		t.Fatalf("%d runs:\n%s", m.runs, body)
	}
	resolved := a.resolveMedia(context.Background(), s.ID, pic.PID)
	if _, err := a.db.Exec(`ALTER TABLE core_media_variants RENAME TO away`); err != nil {
		t.Fatal(err)
	}
	if u := resolved.Src("card").URL; !strings.HasPrefix(u, pubBase) {
		t.Errorf("asked again for a size: %s", u)
	}
	a.cache.DropAll()
	for range 2 {
		rec := get(a, "one.localhost", "/pub")
		if rec.Code != 200 || strings.Contains(rec.Body.String(), pubOrigin) || !strings.Contains(rec.Body.String(), pic.VariantURL("card", a.sitePresets("t")["card"], 400)) ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("database down = %d %v\n%s", rec.Code, rec.Header(), rec.Body)
		}
	}
	if m.runs != 3 {
		t.Errorf("%d runs, want the page rendered each time", m.runs)
	}
}

func TestPreviewUsesCore(t *testing.T) {
	var pic, svg media.Item
	m := &pubMod{tpl: `{{ img (index .Data 0) "card" }}{{ img (index .Data 1) "card" }}{{ .Favicons }}{{ cached "pub-f" . }}`,
		data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
			return []any{lk.Resolve(ctx, siteID, pic.PID), lk.Resolve(ctx, siteID, svg.PID)}
		}}
	a, _ := s3App(t, m)
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	pic = uploadPNG(t, a, s.ID, 1000, 700)
	svg = addMedia(t, a, s.ID, "l.svg", media.KindSVG, "image/svg+xml", []byte("<svg/>"))
	publishVariants(t, a, pic)
	putGeneral(t, a, s.ID, `{"name":"Test Site","logo":{"id":"`+pic.PID+`","alt":""},"icon":{"id":"`+pic.PID+`","alt":""}}`)
	if body := get(a, "one.localhost", "/pub").Body.String(); strings.Count(body, pubBase) < 3 || m.runs != 1 {
		t.Fatalf("the published page (%d fragment runs):\n%s", m.runs, body)
	}
	raw, err := a.previews.Create(context.Background(), s.ID, "pub.page", "p1", preview.KindPanel, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	rec := get(a, "one.localhost", "/_preview/"+raw)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `src="/_media/`) || strings.Contains(rec.Body.String(), pubOrigin) {
		t.Errorf("preview = %d\n%s", rec.Code, rec.Body)
	}
}

// The admin API and MCP give the core's address whatever is uploaded.
func TestAdminURLsStayCore(t *testing.T) {
	a, _ := s3App(t, mcpParts()...)
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	pic := uploadPNG(t, a, s.ID, 1000, 700)
	publishVariants(t, a, pic)
	e := adminOn(t, a, s)
	for _, path := range []string{"/media", "/media/" + pic.PID} {
		rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d%s", s.ID, path), nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"url":"`+pic.Path()+`"`) || strings.Contains(rec.Body.String(), pubOrigin) {
			t.Errorf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	page := callOK[adminapi.MediaPage](t, mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true})), "list_media", map[string]any{"site": s.ID})
	if len(page.Items) != 1 || page.Items[0].URL != pic.Path() {
		t.Errorf("list_media = %+v", page)
	}
}

// /favicon.ico is the core's answer also for an uploaded icon; the tags and the manifest use the public address.
func TestFaviconICOStaysCore(t *testing.T) {
	a, _ := s3App(t, &pubMod{tpl: `{{ .Favicons }}`})
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	icon := uploadPNG(t, a, s.ID, 600, 600)
	putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+icon.PID+`","alt":"Icon"}}`)
	core := map[string]string{}
	var bodies []string
	for _, n := range []int{32, 180, 192, 512} {
		preset := fmt.Sprintf("icon-%d", n)
		core[preset] = icon.VariantURL(preset, a.sitePresets("t")[preset], n)
		rec := get(a, "one.localhost", core[preset])
		if rec.Code != 200 {
			t.Fatalf("%s = %d", preset, rec.Code)
		}
		bodies = append(bodies, rec.Body.String())
	}
	publishVariants(t, a, icon)
	rec := get(a, "one.localhost", "/favicon.ico")
	if rec.Code != 200 || rec.Body.String() != bodies[0] || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("favicon.ico = %d %v", rec.Code, rec.Header())
	}
	body := get(a, "one.localhost", "/pub").Body.String()
	for _, n := range []string{"icon-32", "icon-180"} {
		if u := pubVariant(t, a, icon, core[n]); u == "" || !strings.Contains(body, `href="`+u+`"`) {
			t.Errorf("no public %s (%q) in\n%s", n, u, body)
		}
	}
	if !strings.Contains(body, `<link rel="manifest" href="/_openholm/`) {
		t.Errorf("manifest link:\n%s", body)
	}
	mf := get(a, "one.localhost", manifestPath).Body.String()
	for _, n := range []string{"icon-192", "icon-512"} {
		if u := pubVariant(t, a, icon, core[n]); u == "" || !strings.Contains(mf, `"src":"`+u+`"`) {
			t.Errorf("no public %s (%q) in %s", n, u, mf)
		}
	}
}

func TestPreconnect(t *testing.T) {
	const link = `<link rel="preconnect" href="` + pubOrigin + `">`
	var pic media.Item
	shown, addr := false, ""
	m := &pubMod{tpl: `{{ with .Data.pic }}{{ img . "card" }}{{ end }}{{ with .Data.addr }}<a href="{{ . }}">a</a>{{ end }}{{ cached "pub-f" . }}`,
		data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
			data := map[string]any{"addr": addr}
			if shown {
				data["pic"] = lk.Resolve(ctx, siteID, pic.PID)
			}
			return data
		}}
	a, _ := s3App(t, m)
	s, _ := a.sites.ByHost(context.Background(), "one.localhost")
	pic = uploadPNG(t, a, s.ID, 1000, 700)
	if body := get(a, "one.localhost", "/pub").Body.String(); strings.Contains(body, "preconnect") {
		t.Errorf("a page without media:\n%s", body)
	}
	// Another host that begins like it, or another port of it, is not the media host.
	for _, other := range []string{pubOrigin + ".evil/a.png", pubOrigin + ":8443/a.png"} {
		addr = other
		a.cache.DropAll()
		if body := get(a, "one.localhost", "/pub").Body.String(); !strings.Contains(body, `href="`+other+`"`) || strings.Contains(body, "preconnect") {
			t.Errorf("a page that names %s:\n%s", other, body)
		}
	}
	addr = ""
	// Not uploaded yet: the page names the core only.
	shown = true
	a.cache.DropAll()
	if body := get(a, "one.localhost", "/pub").Body.String(); !strings.Contains(body, "/_media/") || strings.Contains(body, "preconnect") {
		t.Errorf("not uploaded:\n%s", body)
	}

	publishVariants(t, a, pic)
	first := get(a, "one.localhost", "/pub")
	body := first.Body.String()
	if strings.Count(body, "preconnect") != 1 || !strings.Contains(body, link+"\n</head>") {
		t.Errorf("want one %s before </head>:\n%s", link, body)
	}
	// The stored page has it, and the ETag is that of what is sent.
	again := get(a, "one.localhost", "/pub")
	if again.Body.String() != body || again.Header().Get("ETag") != first.Header().Get("ETag") || first.Header().Get("ETag") == "" {
		t.Errorf("stored page = %v\n%s", again.Header(), again.Body)
	}
	req := httptest.NewRequest("GET", "/pub?x=1", nil)
	req.Host = "one.localhost"
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	nm := httptest.NewRecorder()
	a.Handler().ServeHTTP(nm, req)
	if nm.Code != http.StatusNotModified {
		t.Errorf("revalidation of a fresh render = %d", nm.Code)
	}

	// The snippet comes after it, also one that names the host or closes the head.
	if err := a.settings.Put(context.Background(), s.ID, "analytics", json.RawMessage(`{"snippet":"<script>/* `+pubOrigin+`/ </head> */</script>"}`), 0); err != nil {
		t.Fatal(err)
	}
	a.cache.DropAll()
	body = get(a, "one.localhost", "/pub").Body.String()
	if strings.Count(body, "preconnect") != 1 || !strings.Contains(body, link+"\n<script>/*") {
		t.Errorf("with a snippet:\n%s", body)
	}
	// A page that shows no media of its own gets none for the snippet's sake.
	shown = false
	if body := get(a, "one.localhost", "/other").Body.String(); strings.Contains(body, "preconnect") || !strings.Contains(body, "<script>/*") {
		t.Errorf("a snippet alone:\n%s", body)
	}

	// Only a cached fragment shows media: the page that takes it from the cache gets the link too.
	putGeneral(t, a, s.ID, `{"name":"Test Site","logo":{"id":"`+pic.PID+`","alt":""}}`)
	a.cache.DropAll()
	m.runs = 0
	for _, path := range []string{"/pub", "/other"} {
		if body := get(a, "one.localhost", path).Body.String(); strings.Count(body, "preconnect") != 1 {
			t.Errorf("%s with a fragment:\n%s", path, body)
		}
	}
	if m.runs != 1 {
		t.Errorf("%d fragment runs, want 1", m.runs)
	}
	// Error pages and previews get none.
	for _, path := range []string{"/missing", "/broken"} {
		if body := get(a, "one.localhost", path).Body.String(); !strings.Contains(body, pubOrigin) || strings.Contains(body, "preconnect") {
			t.Errorf("%s:\n%s", path, body)
		}
	}
	raw, err := a.previews.Create(context.Background(), s.ID, "pub.page", "p1", preview.KindPanel, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "one.localhost", "/_preview/"+raw); rec.Code != 200 || strings.Contains(rec.Body.String(), "preconnect") {
		t.Errorf("preview = %d\n%s", rec.Code, rec.Body)
	}
}

// With no public URL, and with storage local whatever the setting says, the page is what it was before, recorded
// variants or not.
func TestPublicOff(t *testing.T) {
	var pic, svg media.Item
	m := &pubMod{tpl: `{{ img (index .Data 0) "card" "lazy" }}|{{ img (index .Data 1) "card" "lazy" }}|{{ .Favicons }}`,
		data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
			return []any{lk.Resolve(ctx, siteID, ref(pic.PID, "A")), lk.Resolve(ctx, siteID, ref(svg.PID, "B"))}
		}}
	for _, c := range []struct{ storage, publicURL string }{{"s3", ""}, {"local", pubOrigin}} {
		if c.storage == "local" && dbtest.Postgres() {
			continue // Postgres refuses local storage
		}
		a, _ := s3AppCfg(t, c.storage, c.publicURL, m)
		s, _ := a.sites.ByHost(context.Background(), "one.localhost")
		pic = uploadPNG(t, a, s.ID, 1000, 700)
		svg = addMedia(t, a, s.ID, "Лого.svg", media.KindSVG, "image/svg+xml", []byte("<svg/>"))
		putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+pic.PID+`","alt":""}}`)
		card := a.sitePresets("t")["card"]
		if c.storage == "s3" { // uploaded while there was a public URL
			a.media.SetRemote(strings.TrimSuffix(pubBase, "/"))
			publishVariants(t, a, pic)
			a.media.SetRemote("")
			if pubVariant(t, a, pic, pic.VariantURL("card", card, 400)) == "" {
				t.Fatal("nothing is recorded")
			}
		}
		icon := func(n int) string {
			preset := fmt.Sprintf("icon-%d", n)
			return pic.VariantURL(preset, a.sitePresets("t")[preset], n)
		}
		want := `<!doctype html><html><head><title>t</title></head><body>` + cardImg(a, pic, "A", lazyAttrs) +
			`|<img src="` + svg.Path() + `" alt="B" ` + lazyAttrs + `>|` +
			`<link rel="icon" type="image/png" sizes="32x32" href="` + icon(32) + `">` + "\n" +
			`<link rel="apple-touch-icon" sizes="180x180" href="` + icon(180) + `">` + "\n" +
			`<link rel="manifest" href="/_openholm/manifest.webmanifest"></body></html>`
		if got := get(a, "one.localhost", "/pub").Body.String(); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", c.storage, got, want)
		}
	}
}
