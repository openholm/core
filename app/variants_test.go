package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"openholm.com/core/site"
	"openholm.com/core/theme"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"openholm.com/core/changes"
	"openholm.com/core/config"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/themekit"
)

// presetMod declares presets.
type presetMod struct{ presets map[string]string }

func (m *presetMod) Info() module.Info { return module.Info{Name: "pre", Version: "0.1.0"} }
func (m *presetMod) Register(r module.Registrar) error {
	for name, spec := range m.presets {
		r.Preset(name, spec)
	}
	return nil
}

// newPresetApp is an App over a temp theme "t" with presets and an image under assets/, and site a.localhost.
func newPresetApp(t *testing.T, mods ...module.Module) *App {
	t.Helper()
	_, a := newPresetAppLogs(t, mods...)
	return a
}

// newPresetAppLogs is newPresetApp with the logs it wrote.
func newPresetAppLogs(t *testing.T, mods ...module.Module) (*bytes.Buffer, *App) {
	t.Helper()
	logs := quietLogs(t)
	themes := t.TempDir()
	files := map[string][]byte{
		"t/theme.json": []byte(`{"id":"t","name":"T","version":"0.1.0","presets":{"card":"fit 400x webp q75","shared":"fit 100x png"}}`),
		"t/assets/images/hero.png": func() []byte {
			var b bytes.Buffer
			m := image.NewNRGBA(image.Rect(0, 0, 900, 600))
			for i := range m.Pix {
				m.Pix[i] = 0xc0
			}
			png.Encode(&b, m)
			return b.Bytes()
		}(),
		"t/assets/css/notes.txt": []byte("not an image"),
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
	a, err := New(context.Background(), cfg, append([]module.Module{&helloMod{}, themekit.Dir(filepath.Join(themes, "t"))}, mods...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	createSite(t, a, "a.localhost", "t")
	return logs, a
}

func uploadPNG(t *testing.T, a *App, siteID int64, w, h int) media.Item {
	t.Helper()
	var b bytes.Buffer
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	png.Encode(&b, m)
	it, err := a.media.Upload(context.Background(), media.UploadInput{SiteID: siteID, Name: "photo.png", Body: &b})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestVariantURLImmutable(t *testing.T) {
	a := newPresetApp(t)
	s, _ := a.sites.ByHost(context.Background(), "a.localhost")
	it := uploadPNG(t, a, s.ID, 1000, 700)
	card := a.sitePresets("t")["card"]
	url := it.VariantURL("card", card, 400)
	if !regexp.MustCompile(`^/_media/` + it.PID + `/v/card/400\.[0-9a-f]{8}\.webp$`).MatchString(url) {
		t.Fatalf("url = %q", url)
	}
	rec := get(a, "a.localhost", url)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("variant = %d %v", rec.Code, rec.Header())
	}
	m, err := webp.Decode(rec.Body)
	if err != nil || m.Bounds().Dx() != 400 || m.Bounds().Dy() != 280 {
		t.Fatalf("variant %v %v, want 400x280", m.Bounds(), err)
	}
	if rec := getWith(a, "a.localhost", url, "If-None-Match", rec.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d, want 304", rec.Code)
	}
	// Built-in presets serve too.
	if rec := get(a, "a.localhost", it.VariantURL("social", a.sitePresets("t")["social"], 600)); rec.Code != http.StatusOK {
		t.Errorf("social = %d", rec.Code)
	}

	base := "/_media/" + it.PID + "/v/"
	hash := strings.Split(url, ".")[1]
	for _, bad := range []string{
		base + "card/400.00000000.webp",       // wrong hash
		base + "card/401." + hash + ".webp",   // not a srcset size
		base + "card/0400." + hash + ".webp",  // not canonical
		base + "card/400." + hash + ".png",    // wrong format
		base + "cards/400." + hash + ".webp",  // unknown preset
		base + "card/1600." + hash + ".webp",  // larger than the original gives
		base + "card/400." + hash + ".webp.x", // trailing junk
		"/_media/000000000000/v/card/400." + hash + ".webp",
	} {
		if rec := get(a, "a.localhost", bad); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", bad, rec.Code)
		}
	}

	// Replaced bytes (same pid, new sha256): the old URL is gone, the new one is another.
	if _, err := a.db.Exec(`UPDATE core_media SET sha256 = 'beef' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "a.localhost", url); rec.Code != http.StatusNotFound {
		t.Errorf("old URL after replace = %d, want 404", rec.Code)
	}
	replaced, _ := a.media.Get(context.Background(), s.ID, it.PID)
	if next := replaced.VariantURL("card", card, 400); next == url {
		t.Error("replace keeps the variant URL")
	} else if rec := get(a, "a.localhost", next); rec.Code != http.StatusOK {
		t.Errorf("new URL = %d", rec.Code)
	}

	// Another site's host never serves it; a trashed file is gone.
	createSite(t, a, "b.localhost", "t")
	if rec := get(a, "b.localhost", url); rec.Code != http.StatusNotFound {
		t.Errorf("other site = %d, want 404", rec.Code)
	}
	if _, err := a.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "a.localhost", replaced.VariantURL("card", card, 400)); rec.Code != http.StatusNotFound {
		t.Errorf("trashed = %d, want 404", rec.Code)
	}
}

func TestThemeImageVariant(t *testing.T) {
	a := newPresetApp(t)
	ctx := context.Background()
	th := a.themes()["t"]
	url, err := a.themeImageURL(ctx, th, "images/hero.png", "card", 400)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^/_assets/_img/card/400\.[0-9a-f]{8}/images/hero\.png\.webp$`).MatchString(url) {
		t.Fatalf("url = %q", url)
	}
	rec := get(a, "a.localhost", url)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("theme image = %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}
	m, err := webp.Decode(rec.Body)
	if err != nil || m.Bounds().Dx() != 400 || m.Bounds().Dy() != 267 {
		t.Fatalf("theme image %v %v, want 400x267", m.Bounds(), err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "cache", "themeimg", "t")); err != nil {
		t.Errorf("not kept in the cache: %v", err)
	}
	// Icons from a theme file: the built-in png presets.
	icon, err := a.themeImageURL(ctx, th, "images/hero.png", "icon-32", 32)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "a.localhost", icon); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("icon = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	hash := strings.Split(strings.TrimPrefix(url, "/_assets/_img/card/400."), "/")[0]
	for _, bad := range []string{
		"/_assets/_img/card/400.00000000/images/hero.png.webp",
		"/_assets/_img/card/401." + hash + "/images/hero.png.webp",
		"/_assets/_img/nope/400." + hash + "/images/hero.png.webp",
		"/_assets/_img/card/400." + hash + "/images/hero.png.png",
		"/_assets/_img/card/400." + hash + "/images/../images/hero.png.webp",
		"/_assets/_img/card/400." + hash + "/css/notes.txt.webp",
		"/_assets/_img/card/400." + hash + "/images/missing.png.webp",
		"/_assets/_img/card/400." + hash + "/../theme.json.webp",
		"/_assets/_img/card",
	} {
		if rec := get(a, "a.localhost", bad); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", bad, rec.Code)
		}
	}
	if _, err := a.themeImageURL(ctx, th, "css/notes.txt", "card", 400); err == nil {
		t.Error("a text file has a theme image URL")
	}
	// A changed file gets a new hash.
	var b bytes.Buffer
	png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 800, 800)))
	if err := os.WriteFile(filepath.Join(th.Dir, "assets", "images", "hero.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if next, err := a.themeImageURL(ctx, th, "images/hero.png", "card", 400); err != nil || next == url {
		t.Errorf("after a change: %q %v, want a new URL", next, err)
	}
}

func TestModulePresets(t *testing.T) {
	logs, a := newPresetAppLogs(t, &presetMod{presets: map[string]string{"banner": "fill 1600x400 jpeg q70", "shared": "fit 50x webp",
		"card": "fit 400x webp q75"}})
	ps := a.sitePresets("t")
	if got := ps["banner"].String(); got != "fill 1600x400 jpeg q70" {
		t.Errorf("module preset = %q", got)
	}
	if got := ps["shared"].String(); got != "fit 100x png" {
		t.Errorf("shared = %q, want the theme's", got)
	}
	if ps["social"].String() != "fill 1200x630 jpeg q85" || ps["admin-thumb"].String() != "fit 480x webp q75" {
		t.Error("built-in presets missing")
	}
	if !strings.Contains(logs.String(), "preset=shared") {
		t.Errorf("clash not logged: %s", logs.String())
	}
	// A theme preset equal to the module's is no clash.
	if strings.Contains(logs.String(), "theme=t preset=card") {
		t.Errorf("an equal preset logged as a clash: %s", logs.String())
	}
	// The worker builds ahead every preset but the icons.
	s, _ := a.sites.ByHost(context.Background(), "a.localhost")
	build := a.buildPresets(context.Background(), s.ID)
	if _, ok := build["icon-32"]; ok || build["card"].W != 400 || build["banner"].W != 1600 {
		t.Errorf("build presets = %v", build)
	}

	for spec, want := range map[string]string{
		"blur 1x1":  `preset "x": operation "blur"`,
		"fill 100x": `preset "x": size "100x"`,
	} {
		_, err := New(context.Background(), config.Config{DataDir: t.TempDir()}, &presetMod{presets: map[string]string{"x": spec}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", spec, err, want)
		}
	}
	for name, want := range map[string]string{"social": `preset "social" is built in`, "Bad": `preset "Bad"`} {
		_, err := New(context.Background(), config.Config{DataDir: t.TempDir()}, &presetMod{presets: map[string]string{name: "fit 10x"}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", name, err, want)
		}
	}
	dup := &otherPresetMod{}
	if _, err := New(context.Background(), config.Config{DataDir: t.TempDir()},
		&presetMod{presets: map[string]string{"x": "fit 10x"}}, dup); err == nil || !strings.Contains(err.Error(), `preset "x" already registered by module`) {
		t.Errorf("duplicate: err = %v", err)
	}
}

// otherPresetMod declares preset x too.
type otherPresetMod struct{}

func (otherPresetMod) Info() module.Info { return module.Info{Name: "other", Version: "0.1.0"} }
func (otherPresetMod) Register(r module.Registrar) error {
	r.Preset("x", "fit 20x")
	return nil
}

func TestCacheChangeRescans(t *testing.T) {
	a := newPresetApp(t)
	s, _ := a.sites.ByHost(context.Background(), "a.localhost")
	built := func(it media.Item) bool {
		ents, _ := os.ReadDir(filepath.Join(a.cfg.DataDir, "cache", "media", it.PID))
		return len(ents) > 0
	}
	first := uploadPNG(t, a, s.ID, 800, 500)
	stop := a.runBackground(context.Background()) // as serve: a scan at start, the jobs, the change log polls
	defer stop()
	waitUntil(t, func() bool { return built(first) }) // the start scan is over

	// A file imported by a CLI process of an older build: no run was queued, a flush row is appended.
	it := uploadPNG(t, a, s.ID, 700, 500)
	if err := a.changes.Append(context.Background(), changes.KindFlush, nil); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool { return built(it) })
	if rec := get(a, "a.localhost", it.VariantURL("admin-thumb", a.sitePresets("t")["admin-thumb"], 480)); rec.Code != http.StatusOK {
		t.Errorf("thumb variant = %d", rec.Code)
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestThemeImageOverMaxSize(t *testing.T) {
	a := newPresetApp(t)
	th := a.themes()["t"]
	// A PNG header followed by more than 32 MB: refused before it is read.
	f, err := os.Create(filepath.Join(th.Dir, "assets", "images", "huge.png"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("\x89PNG\r\n\x1a\n"))
	f.Truncate(media.MaxSize + 1)
	f.Close()
	if _, err := a.themeImageURL(context.Background(), th, "images/huge.png", "card", 400); !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("huge theme image: %v, want ErrTooLarge", err)
	}
	if rec := get(a, "a.localhost", "/_assets/_img/card/400.00000000/images/huge.png.webp"); rec.Code != http.StatusNotFound {
		t.Errorf("huge theme image = %d, want 404", rec.Code)
	}
}

// cardTheme is a theme whose preset "card" has the given spec.
func cardTheme(t *testing.T, id, spec string) module.Theme {
	t.Helper()
	return testTheme(t, id, map[string]string{
		"theme.json": `{"id":"` + id + `","name":"` + id + `","version":"0.1.0","presets":{"card":"` + spec + `"}}`,
	})
}

// cardURL is the address of the file through the preset spec under the name "card", at its primary size.
func cardURL(t *testing.T, it media.Item, spec string) string {
	t.Helper()
	p, err := theme.ParsePreset(spec)
	if err != nil {
		t.Fatal(err)
	}
	return it.VariantURL("card", p, media.PrimarySize(p, it.Width, it.Height))
}

const (
	cardA = "fill 800x500 webp q80"
	cardB = "fill 400x400 webp q80"
)

func TestVariantsOfEitherTheme(t *testing.T) {
	ctx := context.Background()
	a, _, _ := newApp(t, cardTheme(t, "a", cardA), cardTheme(t, "b", cardB))
	s := createSite(t, a, abHost, "a")
	it := uploadPNG(t, a, s.ID, 1000, 800)
	ua, ub := cardURL(t, it, cardA), cardURL(t, it, cardB)
	if rec := get(a, abHost, ub); rec.Code != http.StatusNotFound {
		t.Errorf("without a test: b's = %d, want 404", rec.Code)
	}
	check := func(what string) {
		t.Helper()
		for _, u := range []string{ua, ub} {
			rec := get(a, abHost, u)
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
				t.Errorf("%s: %s = %d %v", what, u, rec.Code, rec.Header())
			}
		}
		if u := cardURL(t, it, "fill 300x300 webp q80"); get(a, abHost, u).Code != http.StatusNotFound {
			t.Errorf("%s: a size of neither, %s, is served", what, u)
		}
	}
	if err := a.SaveThemeTest(ctx, s.ID, "t1", []site.Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	check("draft")
	if err := a.StartThemeTest(ctx, s.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
	check("running")
}
