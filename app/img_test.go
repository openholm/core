package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
	"openholm.com/core/themekit"
)

// imgMod renders template "p" at /p with what data returns; it keeps the core's media lookup.
type imgMod struct {
	data func(ctx context.Context, lk module.MediaLookup, siteID int64) any
	lk   module.MediaLookup
}

func (m *imgMod) Info() module.Info { return module.Info{Name: "imgs", Version: "0.1.0"} }
func (m *imgMod) Register(r module.Registrar) error {
	m.lk = r.Media()
	rd := r.Renderer()
	r.PublicRoute("GET", "/p", func(w http.ResponseWriter, req *http.Request) {
		s, _ := site.FromContext(req.Context())
		var data any
		if m.data != nil {
			data = m.data(req.Context(), m.lk, s.ID)
		}
		rd.Render(w, req, http.StatusOK, "p", data)
	})
	return nil
}

// newImgApp is an App over a theme "t" (preset card = fit 400x webp q75, assets/images/hero.png 900×600) whose
// template "p" is tpl, with sites a.localhost and b.localhost.
func newImgApp(t *testing.T, tpl string, m *imgMod) (*bytes.Buffer, *App, site.Site) {
	t.Helper()
	logs := quietLogs(t)
	themes := t.TempDir()
	var hero bytes.Buffer
	png.Encode(&hero, image.NewNRGBA(image.Rect(0, 0, 900, 600)))
	files := map[string][]byte{
		"t/theme.json":             []byte(`{"id":"t","name":"T","version":"0.1.0","presets":{"card":"fit 400x webp q75"}}`),
		"t/templates/p.html":       []byte(`{{define "p"}}` + tpl + `{{end}}`),
		"t/assets/images/hero.png": hero.Bytes(),
	}
	for name, body := range files {
		p := filepath.Join(themes, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a, err := New(context.Background(), cfg, &helloMod{}, m, themekit.Dir(filepath.Join(themes, "t")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := createSite(t, a, "a.localhost", "t")
	createSite(t, a, "b.localhost", "t")
	return logs, a, s
}

// ref is a media field value as stored.
func ref(pid, alt string) map[string]any { return map[string]any{"id": pid, "alt": alt} }

// noColor is it without its placeholder colour, as a light/dark pair prints it.
func noColor(it media.Item) media.Item {
	it.Color = ""
	return it
}

// cardImg is the img markup of it through the theme's card preset (fit 400x) for a 1000-wide original.
func cardImg(a *App, it media.Item, alt, loading string) string {
	card := a.sitePresets("t")["card"]
	u := func(size int) string { return it.VariantURL("card", card, size) }
	style := ""
	if it.Color != "" {
		style = ` style="background-color:` + it.Color + `"`
	}
	return fmt.Sprintf(`<img src="%s" srcset="%s 200w, %s 400w, %s 600w, %s 800w" sizes="(max-width: 400px) 100vw, 400px" `+
		`width="400" height="280" alt="%s" %s%s>`, u(400), u(200), u(400), u(600), u(800), alt, loading, style)
}

const (
	lazyAttrs  = `loading="lazy" decoding="async"`
	eagerAttrs = `loading="eager" fetchpriority="high"`
)

func TestImgDefaultLazy(t *testing.T) {
	var pa, pb media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		return map[string]any{"a": lk.Resolve(ctx, siteID, ref(pa.PID, "First")), "b": lk.Resolve(ctx, siteID, ref(pb.PID, "Second"))}
	}}
	_, a, s := newImgApp(t, `{{ img .Data.a "card" }}|{{ img .Data.b "card" }}`, m)
	pa, pb = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	if pb.Color == "" {
		t.Fatal("upload has no dominant colour")
	}
	// The first image of each page loads eagerly, every other one lazily; the state is per request.
	want := cardImg(a, pa, "First", eagerAttrs) + "|" + cardImg(a, pb, "Second", lazyAttrs)
	for _, path := range []string{"/p", "/p?again=1"} {
		rec := get(a, "a.localhost", path)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s = %d\n%s\nwant\n%s", path, rec.Code, rec.Body.String(), want)
		}
	}
	// Rendering only computes URLs: nothing was encoded.
	n := 0
	filepath.WalkDir(filepath.Join(a.cfg.DataDir, "cache", "media"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	if n != 0 {
		t.Errorf("%d variant files after rendering, want 0", n)
	}
}

func TestImgLCPEager(t *testing.T) {
	var pa, pb, pc media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		lcp := ref(pa.PID, "Cover")
		lcp["lcp"] = true
		return map[string]any{"a": lk.Resolve(ctx, siteID, lcp), "b": lk.Resolve(ctx, siteID, ref(pb.PID, "Logo")),
			"c": lk.Resolve(ctx, siteID, ref(pc.PID, "Also"))}
	}}
	_, a, s := newImgApp(t, `{{ img .Data.b "card" }}|{{ img .Data.a "card" }}|{{ img .Data.c "card" "eager" }}|{{ img .Data.c "card" "lazy" }}`, m)
	pa, pb, pc = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840), uploadPNG(t, a, s.ID, 1400, 980)
	// A page that marks its LCP image gives no other image the first-image priority.
	want := cardImg(a, pb, "Logo", lazyAttrs) + "|" + cardImg(a, pa, "Cover", eagerAttrs) + "|" +
		cardImg(a, pc, "Also", eagerAttrs) + "|" + cardImg(a, pc, "Also", lazyAttrs)
	if rec := get(a, "a.localhost", "/p"); rec.Body.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", rec.Body.String(), want)
	}
}

func TestImgDarkPair(t *testing.T) {
	var light, dark media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		v := ref(light.PID, "Chart")
		v["dark"] = map[string]any{"id": dark.PID}
		return lk.Resolve(ctx, siteID, v)
	}}
	_, a, s := newImgApp(t, `{{ img .Data "card" "lazy" }}`, m)
	light, dark = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	card := a.sitePresets("t")["card"]
	d := func(size int) string { return dark.VariantURL("card", card, size) }
	want := fmt.Sprintf(`<picture><source media="(prefers-color-scheme: dark)" srcset="%s 200w, %s 400w, %s 600w, %s 800w" `+
		`sizes="(max-width: 400px) 100vw, 400px">`, d(200), d(400), d(600), d(800)) + cardImg(a, noColor(light), "Chart", lazyAttrs) + `</picture>`
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestImgSVG(t *testing.T) {
	var svg, anim media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		return map[string]any{"svg": lk.Resolve(ctx, siteID, ref(svg.PID, "Logo")), "gif": lk.Resolve(ctx, siteID, ref(anim.PID, "Cat"))}
	}}
	_, a, s := newImgApp(t, `{{ img .Data.svg "card" "lazy" }}|{{ img .Data.gif "card" "lazy" }}`, m)
	var err error
	svg, err = a.media.Upload(context.Background(), media.UploadInput{SiteID: s.ID, Name: "logo.svg",
		Body: strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60"><rect width="120" height="60"/></svg>`)})
	if err != nil {
		t.Fatal(err)
	}
	var g bytes.Buffer
	gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 30, 20), color.Palette{color.Black, color.White}), nil)
	if anim, err = a.media.Upload(context.Background(), media.UploadInput{SiteID: s.ID, Name: "cat.gif", Body: &g}); err != nil {
		t.Fatal(err)
	}
	style := func(it media.Item) string {
		if it.Color == "" {
			return ""
		}
		return ` style="background-color:` + it.Color + `"`
	}
	want := `<img src="/_media/` + svg.PID + `/logo.svg" width="120" height="60" alt="Logo" ` + lazyAttrs + style(svg) + `>|` +
		`<img src="/_media/` + anim.PID + `/cat.gif" width="30" height="20" alt="Cat" ` + lazyAttrs + style(anim) + `>`
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestImgUnknownPidEmpty(t *testing.T) {
	var ok, trashed, other media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		return map[string]any{
			"unknown":  lk.Resolve(ctx, siteID, ref("0123456789ab", "x")),
			"trashed":  lk.Resolve(ctx, siteID, ref(trashed.PID, "x")),
			"other":    lk.Resolve(ctx, siteID, ref(other.PID, "x")),
			"bad":      lk.Resolve(ctx, siteID, ref("../../etc", "x")),
			"raw":      ref(ok.PID, "x"),
			"pid":      ok.PID,
			"resolved": lk.Resolve(ctx, siteID, ref(ok.PID, "x")),
		}
	}}
	logs, a, s := newImgApp(t, `[{{ img .Data.unknown "card" }}][{{ img .Data.trashed "card" }}][{{ img .Data.other "card" }}]`+
		`[{{ img .Data.bad "card" }}][{{ img .Data.raw "card" }}][{{ img .Data.pid "card" }}][{{ img .Data.resolved "nope" }}]`+
		`[{{ img .Data.missing "card" }}]ok`, m)
	ok, trashed = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	b, _ := a.sites.ByHost(context.Background(), "b.localhost")
	other = uploadPNG(t, a, b.ID, 1400, 980)
	if _, err := a.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, trashed.ID); err != nil {
		t.Fatal(err)
	}
	rec := get(a, "a.localhost", "/p")
	if rec.Code != http.StatusOK || rec.Body.String() != "[][][][][][][][]ok" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"0123456789ab", trashed.PID, other.PID, "media field value", `preset \"nope\"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %q:\n%s", want, logs.String())
		}
	}
	// One warning per file, not per render.
	before := strings.Count(logs.String(), trashed.PID)
	get(a, "a.localhost", "/p?again=1")
	if after := strings.Count(logs.String(), trashed.PID); after != before {
		t.Errorf("trashed warned %d times, then %d", before, after)
	}
}

func TestImgThemeAsset(t *testing.T) {
	_, a, _ := newImgApp(t, `{{ img (asset "images/hero.png") "icon-192" "alt=Icon" }}|{{ img "images/hero.png" "card" "lcp" "alt=Hero" "class=wide" }}`, &imgMod{})
	th := a.themes()["t"]
	u := func(preset string, size int) string {
		url, err := a.themeImageURL(context.Background(), th, "images/hero.png", preset, size)
		if err != nil {
			t.Fatal(err)
		}
		return url
	}
	// A theme image is lazy unless asked: it never takes the first-image priority.
	want := fmt.Sprintf(`<img src="%s" srcset="%s 96w, %s 192w, %s 288w, %s 384w" sizes="(max-width: 192px) 100vw, 192px" `+
		`width="192" height="192" alt="Icon" `+lazyAttrs+`>|`, u("icon-192", 192), u("icon-192", 96), u("icon-192", 192), u("icon-192", 288), u("icon-192", 384)) +
		fmt.Sprintf(`<img src="%s" srcset="%s 200w, %s 400w, %s 600w, %s 800w" sizes="(max-width: 400px) 100vw, 400px" `+
			`width="400" height="267" alt="Hero" class="wide" `+eagerAttrs+`>`, u("card", 400), u("card", 200), u("card", 400), u("card", 600), u("card", 800))
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestImgAltEscaped(t *testing.T) {
	var it media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		return map[string]any{"a": lk.Resolve(ctx, siteID, ref(it.PID, `"Tom" & <Jerry>`)), "none": lk.Resolve(ctx, siteID, map[string]any{"id": it.PID})}
	}}
	_, a, s := newImgApp(t, `{{ img .Data.a "card" "lazy" "class=a\"b" }}|{{ img .Data.none "card" "lazy" }}`, m)
	it = uploadPNG(t, a, s.ID, 1000, 700)
	got := get(a, "a.localhost", "/p").Body.String()
	for _, want := range []string{`alt="&#34;Tom&#34; &amp; &lt;Jerry&gt;"`, `class="a&#34;b"`, `alt="" loading`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
	// A use without alt falls back to the file's default alt in the request language.
	if _, err := a.db.Exec(`INSERT INTO core_media_text (media_id, locale, alt) VALUES (?, 'en', 'A default')`, it.ID); err != nil {
		t.Fatal(err)
	}
	if got := get(a, "a.localhost", "/p?again=1").Body.String(); !strings.Contains(got, `alt="A default" loading`) {
		t.Errorf("default alt: %s", got)
	}
}

func TestImgTagsMedia(t *testing.T) {
	var it, looked media.Item
	m := &imgMod{data: func(ctx context.Context, lk module.MediaLookup, siteID int64) any {
		lk.Variants(ctx, siteID, looked.PID, "social") // a module printing a file itself (og:image)
		return lk.Resolve(ctx, siteID, ref(it.PID, "A"))
	}}
	_, a, s := newImgApp(t, `{{ img .Data "card" }}`, m)
	it, looked = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	get(a, "a.localhost", "/p")
	if a.cache.Len() != 1 {
		t.Fatalf("cache len %d, want 1", a.cache.Len())
	}
	ctx := context.Background()
	a.events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: "0123456789ab"})
	if a.cache.Len() != 1 {
		t.Fatal("another file's change dropped the page")
	}
	for _, name := range []string{events.MediaReplaced, events.MediaUpdated, events.MediaDeleted} {
		for _, pid := range []string{it.PID, looked.PID} {
			get(a, "a.localhost", "/p")
			a.events.Publish(ctx, events.Event{Name: name, SiteID: s.ID, Media: pid})
			if a.cache.Len() != 0 {
				t.Errorf("%s of %s kept the page using the file", name, pid)
			}
		}
	}
}

func TestMediaViewMethod(t *testing.T) {
	var logo, other media.Item
	m := &imgMod{data: func(context.Context, module.MediaLookup, int64) any { return other.PID }}
	_, a, s := newImgApp(t, `{{ with .Media "general.logo" }}{{ img . "card" "lazy" }}{{ end }}|{{ with .Media "general.icon" }}icon{{ end }}|`+
		`{{ img (.Media .Data) "card" "lazy" "alt=Pid" }}|{{ with .Media "nope.nope" }}x{{ end }}`, m)
	logo, other = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	putGeneral(t, a, s.ID, `{"name":"Test Site","logo":{"id":"`+logo.PID+`","alt":"Logo"}}`)
	want := cardImg(a, logo, "Logo", lazyAttrs) + "||" + cardImg(a, other, "Pid", lazyAttrs) + "|"
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func putGeneral(t *testing.T, a *App, siteID int64, v string) {
	t.Helper()
	if err := a.settings.Put(context.Background(), siteID, "general", json.RawMessage(v), 0); err != nil {
		t.Fatal(err)
	}
}

func TestFavicons(t *testing.T) {
	_, a, s := newImgApp(t, `{{ .Favicons }}`, &imgMod{})
	icon := uploadPNG(t, a, s.ID, 600, 600)
	putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+icon.PID+`","alt":"Icon"}}`)
	pr := a.sitePresets("t")
	u := func(name string, size int) string { return icon.VariantURL(name, pr[name], size) }
	want := `<link rel="icon" type="image/png" sizes="32x32" href="` + u("icon-32", 32) + `">` + "\n" +
		`<link rel="apple-touch-icon" sizes="180x180" href="` + u("icon-180", 180) + `">` + "\n" +
		`<link rel="manifest" href="/_openholm/manifest.webmanifest">`
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	rec := get(a, "a.localhost", "/_openholm/manifest.webmanifest")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/manifest+json" || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("manifest = %d %v", rec.Code, rec.Header())
	}
	var mf struct {
		Name  string `json:"name"`
		Icons []struct{ Src, Sizes, Type string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &mf); err != nil {
		t.Fatal(err)
	}
	wantIcons := []struct{ Src, Sizes, Type string }{{u("icon-192", 192), "192x192", "image/png"}, {u("icon-512", 512), "512x512", "image/png"}}
	if mf.Name != "Test Site" || !reflect.DeepEqual(mf.Icons, wantIcons) {
		t.Errorf("manifest = %s", rec.Body.String())
	}
	// The icon URLs are served (built on first request).
	if rec := get(a, "a.localhost", u("icon-32", 32)); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("icon-32 = %d", rec.Code)
	}

	// No icon: no tags, no manifest.
	if got := get(a, "b.localhost", "/p").Body.String(); got != "" {
		t.Errorf("no icon: %q", got)
	}
	if rec := get(a, "b.localhost", "/_openholm/manifest.webmanifest"); rec.Code != http.StatusNotFound {
		t.Errorf("manifest without icon = %d", rec.Code)
	}

	// An SVG icon is linked as is; the manifest lists it for any size.
	svg, err := a.media.Upload(context.Background(), media.UploadInput{SiteID: s.ID, Name: "icon.svg",
		Body: strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="30"/></svg>`)})
	if err != nil {
		t.Fatal(err)
	}
	putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+svg.PID+`","alt":"Icon"}}`)
	want = `<link rel="icon" type="image/svg+xml" href="/_media/` + svg.PID + `/icon.svg">` + "\n" +
		`<link rel="manifest" href="/_openholm/manifest.webmanifest">`
	// The settings were written past the events: a query skips the stored page.
	if got := get(a, "a.localhost", "/p?svg=1").Body.String(); got != want {
		t.Errorf("svg icon:\n%s\nwant\n%s", got, want)
	}
	rec = get(a, "a.localhost", "/_openholm/manifest.webmanifest")
	if !strings.Contains(rec.Body.String(), `{"src":"/_media/`+svg.PID+`/icon.svg","sizes":"any","type":"image/svg+xml"}`) {
		t.Errorf("svg manifest = %s", rec.Body.String())
	}
}

func TestSiteLogoAndIconFields(t *testing.T) {
	_, a, _ := newImgApp(t, ``, &imgMod{})
	g, ok := a.settings.Group("general")
	if !ok {
		t.Fatal("no general group")
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(g.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	for name, title := range map[string]string{"logo": "Logo", "icon": "Site icon"} {
		var got, want any
		json.Unmarshal(schema.Properties[name], &got)
		json.Unmarshal([]byte(media.Field(media.FieldOpts{Types: []string{media.KindImage, media.KindSVG}, Title: title,
			Label: "From the media library · 512 × 512"})), &want)
		if got == nil || !reflect.DeepEqual(got, want) {
			t.Errorf("general.%s = %s, want media.Field", name, schema.Properties[name])
		}
	}
}

func TestMediaLookup(t *testing.T) {
	m := &imgMod{}
	_, a, s := newImgApp(t, ``, m)
	ctx := context.Background()
	it := uploadPNG(t, a, s.ID, 1000, 700)
	if _, err := a.db.Exec(`INSERT INTO core_media_text (media_id, locale, alt, caption) VALUES (?, 'en', 'Default', 'Cap'), (?, 'uk', 'Типово', '')`, it.ID, it.ID); err != nil {
		t.Fatal(err)
	}
	info, ok := m.lk.Lookup(ctx, s.ID, it.PID)
	want := module.MediaInfo{PID: it.PID, Kind: "image", MIME: "image/png", Name: "photo.png", URL: it.Path(), Width: 1000, Height: 700,
		Color: it.Color, FocalX: 0.5, FocalY: 0.5, DefaultAlt: map[string]string{"en": "Default", "uk": "Типово"},
		Caption: map[string]string{"en": "Cap"}}
	if !ok || !reflect.DeepEqual(info, want) {
		t.Fatalf("Lookup = %+v %v\nwant %+v", info, ok, want)
	}
	card := a.sitePresets("t")["card"]
	set, ok := m.lk.Variants(ctx, s.ID, it.PID, "card")
	if !ok || set.Src != (module.MediaVariant{URL: it.VariantURL("card", card, 400), Width: 400, Height: 280}) || len(set.Sizes) != 4 {
		t.Errorf("Variants = %+v %v", set, ok)
	}
	if _, ok := m.lk.Variants(ctx, s.ID, it.PID, "nope"); ok {
		t.Error("unknown preset has variants")
	}
	b, _ := a.sites.ByHost(ctx, "b.localhost")
	if _, ok := m.lk.Lookup(ctx, b.ID, it.PID); ok {
		t.Error("another site's file found")
	}
	// A hidden file is left out of pickers only: it still resolves, so inline links to it keep working (L4).
	if _, err := a.db.Exec(`UPDATE core_media SET hidden = TRUE WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if r := m.lk.Resolve(ctx, s.ID, map[string]any{"id": it.PID}); r == nil || !r.Hidden || r.URL != it.Path() {
		t.Errorf("hidden file resolved to %+v", r)
	}
	if _, err := a.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z', hidden = TRUE WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if r := m.lk.Resolve(ctx, s.ID, map[string]any{"id": it.PID}); r != nil {
		t.Errorf("trashed file resolved to %+v", r)
	}
	if info, ok := m.lk.Lookup(ctx, s.ID, it.PID); !ok || !info.Trashed || !info.Hidden {
		t.Errorf("trashed = %+v %v", info, ok)
	}
	if _, ok := m.lk.Variants(ctx, s.ID, it.PID, "card"); ok {
		t.Error("trashed file has variants")
	}
}

// An img inside a cached fragment takes no part in the page's first-image state: it is lazy unless an option
// says otherwise, on the run that fills the fragment and on every hit, and the page's first image stays eager.
func TestImgInCachedFragment(t *testing.T) {
	var logo, photo media.Item
	m := &imgMod{data: func(context.Context, module.MediaLookup, int64) any { return photo.PID }}
	_, a, s := newImgApp(t, `{{ cached "frag" . }}|{{ img (.Media .Data) "card" "alt=Photo" }}{{ end }}`+
		`{{ define "frag" }}{{ with .Media "general.logo" }}{{ img . "card" }}|{{ img . "card" "eager" }}{{ end }}`, m)
	logo, photo = uploadPNG(t, a, s.ID, 1000, 700), uploadPNG(t, a, s.ID, 1200, 840)
	putGeneral(t, a, s.ID, `{"name":"Test Site","logo":{"id":"`+logo.PID+`","alt":"Logo"}}`)
	want := cardImg(a, logo, "Logo", lazyAttrs) + "|" + cardImg(a, logo, "Logo", eagerAttrs) + "|" + cardImg(a, photo, "Photo", eagerAttrs)
	// The second request takes the fragment from the cache (the query keeps the page itself from it).
	for _, path := range []string{"/p?a=1", "/p?a=2"} {
		if got := get(a, "a.localhost", path).Body.String(); got != want {
			t.Fatalf("%s:\n%s\nwant\n%s", path, got, want)
		}
	}
}

// A theme image path is URL-escaped per segment in src and srcset, and the escaped address is served.
func TestImgThemeAssetPathEscaped(t *testing.T) {
	_, a, _ := newImgApp(t, `{{ img "images/my hero#1.png" "card" "alt=Hero" }}`, &imgMod{})
	dir := filepath.Join(a.themes()["t"].Dir, "assets", "images")
	hero, err := os.ReadFile(filepath.Join(dir, "hero.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my hero#1.png"), hero, 0o644); err != nil {
		t.Fatal(err)
	}
	got := get(a, "a.localhost", "/p").Body.String()
	if strings.Contains(got, "my hero#1") || strings.Count(got, "/images/my%20hero%231.png.webp") != 5 {
		t.Fatalf("not escaped per segment:\n%s", got)
	}
	src := regexp.MustCompile(`src="([^"]+)"`).FindStringSubmatch(got)
	if rec := get(a, "a.localhost", src[1]); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" {
		t.Errorf("GET %s = %d %v", src[1], rec.Code, rec.Header())
	}
}

// A resolved video carries its poster (a resolved image), and a file carries its caption in the request language.
func TestResolvePosterAndCaption(t *testing.T) {
	var video string
	m := &imgMod{data: func(context.Context, module.MediaLookup, int64) any { return video }}
	_, a, s := newImgApp(t, `{{ with .Media .Data }}{{ .Kind }}|{{ .Caption }}|{{ with .Poster }}{{ (.Src "card").URL }} `+
		`{{ (.Src "card").Width }}x{{ (.Src "card").Height }}{{ end }}{{ end }}`, m)
	poster := uploadPNG(t, a, s.ID, 1000, 700)
	video = "0f0e0d0c0b0a"
	var id int64
	err := a.db.QueryRow(`INSERT INTO core_media (pid, site_id, kind, mime, name, size, sha256, storage_key, poster_id, created_at, updated_at)
		VALUES (?, ?, 'video', 'video/mp4', 'clip.mp4', 1, 'x', 'k', ?, '2026-11-18T00:00:00Z', '2026-11-18T00:00:00Z') RETURNING id`, video, s.ID, poster.ID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO core_media_text (media_id, locale, caption) VALUES (?, 'en', 'A short clip')`, id); err != nil {
		t.Fatal(err)
	}
	card := a.sitePresets("t")["card"]
	want := "video|A short clip|" + poster.VariantURL("card", card, 400) + " 400x280"
	if got := get(a, "a.localhost", "/p").Body.String(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// Without a poster the video has none.
	if _, err := a.db.Exec(`UPDATE core_media SET poster_id = NULL WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if got := get(a, "a.localhost", "/p?b=1").Body.String(); got != "video|A short clip|" {
		t.Fatalf("no poster: %q", got)
	}
}

// themeImageURL is the URL of the theme file p (under assets/) through preset name at size, one of the preset's
// widths for that file.
func (a *App) themeImageURL(ctx context.Context, t *theme.Theme, p, name string, size int) (string, error) {
	pr, ok := a.sitePresets(t.Manifest.ID)[name]
	if !ok {
		return "", media.ErrNoVariant
	}
	src, err := a.themeImageSource(ctx, t, p)
	if err != nil {
		return "", err
	}
	if !pr.HasSize(size, src.Width, src.Height) {
		return "", media.ErrNoVariant
	}
	return themeImageAddr(src, p, name, pr, size), nil
}
