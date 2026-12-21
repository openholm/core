package theme

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// builtTheme loads the basic theme with extra files (assets/… included) and builds its assets.
func builtTheme(t *testing.T, extra map[string]string) (*Theme, string) {
	t.Helper()
	th := loadWith(t, nil, extra)
	cache := t.TempDir()
	if err := th.BuildAssets(cache); err != nil {
		t.Fatalf("BuildAssets: %v", err)
	}
	return th, cache
}

func serve(th *Theme, urlPath string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	http.StripPrefix("/_assets", th.Assets()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, urlPath, nil))
	return rec
}

func sha10(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:10]
}

func sri(b []byte) string {
	sum := sha512.Sum384(b)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestBuildAssetsFingerprints(t *testing.T) {
	th, cache := builtTheme(t, map[string]string{
		"assets/css/site.css": "body {\n  color : red ;\n}\n",
	})
	url, ok := th.AssetURL("css/site.css")
	if !ok || !regexp.MustCompile(`^/_assets/css/site\.[0-9a-f]{10}\.css$`).MatchString(url) {
		t.Fatalf("url = %q, %v", url, ok)
	}
	built, err := os.ReadFile(filepath.Join(cache, "assets", "basic", strings.TrimPrefix(url, "/_assets/")))
	if err != nil {
		t.Fatalf("built file: %v", err)
	}
	if string(built) != "body{color:red}\n" {
		t.Fatalf("not minified: %q", built)
	}
	if want := "/_assets/css/site." + sha10(built) + ".css"; url != want {
		t.Fatalf("url = %q, want the hash of the output bytes %q", url, want)
	}
	if a, _ := th.Asset("css/site.css"); a.Integrity != sri(built) {
		t.Fatalf("integrity = %q, want %q", a.Integrity, sri(built))
	}
}

func TestCSSURLRewritten(t *testing.T) {
	font := "wOF2-fake-font-bytes"
	th, cache := builtTheme(t, map[string]string{
		"assets/css/site.css":   "@font-face{font-family:A;src:url(../fonts/a.woff2) format('woff2')}\n.l{background:url(\"../img/l.svg#x\")}\n",
		"assets/fonts/a.woff2":  font,
		"assets/img/l.svg":      `<svg xmlns="http://www.w3.org/2000/svg"/>`,
		"assets/fonts/copy.txt": "plain",
	})
	fontURL, ok := th.AssetURL("fonts/a.woff2")
	if want := "/_assets/fonts/a." + sha10([]byte(font)) + ".woff2"; !ok || fontURL != want {
		t.Fatalf("font url = %q, want %q", fontURL, want)
	}
	cssURL, _ := th.AssetURL("css/site.css")
	css, err := os.ReadFile(filepath.Join(cache, "assets", "basic", strings.TrimPrefix(cssURL, "/_assets/")))
	if err != nil {
		t.Fatal(err)
	}
	imgURL, _ := th.AssetURL("img/l.svg")
	for _, want := range []string{fontURL, imgURL + "#x"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("css %q does not point at %q", css, want)
		}
	}
	// One URL per file: nothing in the CSS names a source path any more.
	if strings.Contains(string(css), "a.woff2)") || strings.Contains(string(css), "l.svg#") {
		t.Errorf("css still has an unfingerprinted URL: %q", css)
	}
	// Every other file is copied under its fingerprinted name.
	if u, ok := th.AssetURL("fonts/copy.txt"); !ok || !strings.HasPrefix(u, "/_assets/fonts/copy.") {
		t.Errorf("copy url = %q, %v", u, ok)
	}
}

func TestCSSAbsoluteAssetURLRewritten(t *testing.T) {
	th, cache := builtTheme(t, map[string]string{
		"assets/css/site.css": ".l{background:url(/_assets/img/l.svg)}\n",
		"assets/img/l.svg":    "<svg/>",
	})
	imgURL, _ := th.AssetURL("img/l.svg")
	cssURL, _ := th.AssetURL("css/site.css")
	css, _ := os.ReadFile(filepath.Join(cache, "assets", "basic", strings.TrimPrefix(cssURL, "/_assets/")))
	if !strings.Contains(string(css), imgURL) {
		t.Errorf("css %q does not point at %q", css, imgURL)
	}
}

func TestUnderscoreFilesNotEntries(t *testing.T) {
	th, cache := builtTheme(t, map[string]string{
		"assets/css/site.css":     `@import "./_partial.css"; body{margin:0}`,
		"assets/css/_partial.css": ".p{color:blue}",
		"assets/js/_lib.js":       "export const x = 1",
		"assets/js/app.js":        `import {x} from "./_lib.js"; console.log(x)`,
	})
	if _, ok := th.AssetURL("css/_partial.css"); ok {
		t.Error("_partial.css has a URL of its own")
	}
	if _, ok := th.AssetURL("js/_lib.js"); ok {
		t.Error("_lib.js has a URL of its own")
	}
	for _, dir := range []string{"css", "js"} {
		files, _ := os.ReadDir(filepath.Join(cache, "assets", "basic", dir))
		if len(files) != 1 || strings.Contains(files[0].Name(), "_") {
			t.Errorf("%s output = %v, want the one entry", dir, files)
		}
	}
	u, _ := th.AssetURL("css/site.css")
	body := serve(th, u).Body.String()
	if !strings.Contains(body, ".p{color:") || !strings.Contains(body, "margin:0") {
		t.Errorf("bundle misses the partial: %q", body)
	}
}

func TestAssetsHeaders(t *testing.T) {
	src := "body {\n  color : red ;\n}\n"
	th, _ := builtTheme(t, map[string]string{"assets/css/site.css": src})
	u, _ := th.AssetURL("css/site.css")
	rec := serve(th, u)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("fingerprinted: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("content type %q", ct)
	}
	rec = serve(th, "/_assets/css/site.css") // anti-goal 11: the old URL keeps answering
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "public, max-age=300" || rec.Body.String() != src {
		t.Fatalf("plain: %d %q %q", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	if rec = serve(th, "/_assets/css/site.0000000000.css"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown fingerprint: %d", rec.Code)
	}
}

func TestAssetTagSRI(t *testing.T) {
	th, _ := builtTheme(t, map[string]string{
		"assets/css/site.css": "body{color:red}",
		"assets/js/app.js":    "console.log( 1 )",
		"templates/t.html":    `{{ define "t" }}{{ assetTag "css/site.css" }}|{{ assetTag "js/app.js" }}{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, "|")
	check := func(tag, name string) {
		t.Helper()
		m := regexp.MustCompile(`(?:href|src)="([^"]+)"`).FindStringSubmatch(tag)
		in := regexp.MustCompile(`integrity="([^"]+)"`).FindStringSubmatch(tag)
		if m == nil || in == nil {
			t.Fatalf("%s tag %q has no URL or integrity", name, tag)
		}
		want, _ := th.AssetURL(name)
		if m[1] != want {
			t.Errorf("%s url %q, want %q", name, m[1], want)
		}
		served := serve(th, m[1]).Body.Bytes()
		if in[1] != sri(served) {
			t.Errorf("%s integrity %q does not match the served bytes (%q)", name, in[1], sri(served))
		}
	}
	check(parts[0], "css/site.css")
	check(parts[1], "js/app.js")
	if !strings.HasPrefix(parts[0], `<link rel="stylesheet" href=`) || !strings.HasSuffix(parts[0], ` crossorigin="anonymous">`) {
		t.Errorf("css tag %q", parts[0])
	}
	if !strings.HasPrefix(parts[1], `<script src=`) || !strings.HasSuffix(parts[1], ` defer></script>`) {
		t.Errorf("js tag %q", parts[1])
	}
}

func TestAssetUnknownPathFallsBackAndWarnsOnce(t *testing.T) {
	logs := captureLogs(t)
	th, _ := builtTheme(t, map[string]string{
		"assets/css/site.css": "body{}",
		"templates/t.html":    `{{ define "t" }}{{ asset "nope.css" }} {{ asset "nope.css" }}{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil || got != "/_assets/nope.css /_assets/nope.css" {
		t.Fatalf("got %q, %v", got, err)
	}
	if logs.n != 1 {
		t.Errorf("%d warnings, want 1", logs.n)
	}
}

func TestAssetPreloads(t *testing.T) {
	th, _ := builtTheme(t, map[string]string{
		"theme.json":           `{"id":"basic","name":"Basic","version":"0.1.0","preload":["fonts/a.woff2","css/site.css"]}`,
		"assets/fonts/a.woff2": "wOF2",
		"assets/css/site.css":  "body{}",
		"templates/t.html":     `{{ define "t" }}{{ assetPreloads }}{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil {
		t.Fatal(err)
	}
	fu, _ := th.AssetURL("fonts/a.woff2")
	cu, _ := th.AssetURL("css/site.css")
	want := `<link rel="preload" as="font" type="font/woff2" crossorigin href="` + fu + `">` + "\n" +
		`<link rel="preload" as="style" crossorigin href="` + cu + `">` + "\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got, _ := render(t, loadWith(t, nil, map[string]string{"templates/t.html": `{{ define "t" }}[{{ assetPreloads }}]{{ end }}`}), "t"); got != "[]" {
		t.Errorf("no preload: %q", got)
	}
}

func TestBuildAssetsErrorsAndEmpty(t *testing.T) {
	th := loadWith(t, nil, nil) // no assets/ at all
	if err := th.BuildAssets(t.TempDir()); err != nil {
		t.Fatalf("no assets dir: %v", err)
	}
	th = loadWith(t, nil, map[string]string{"assets/css/site.css": `@import "./missing.css";`})
	if err := th.BuildAssets(t.TempDir()); err == nil || !strings.Contains(err.Error(), "site.css") {
		t.Fatalf("broken css: %v", err)
	}
}

func TestBuildAssetsLeavesNoTempFilesAndPrunesStale(t *testing.T) {
	th, cache := builtTheme(t, map[string]string{"assets/css/site.css": "body{color:red}"})
	old, _ := th.AssetURL("css/site.css")
	if err := os.WriteFile(filepath.Join(th.Dir, "assets", "css", "site.css"), []byte("body{color:blue}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := th.BuildAssets(cache); err != nil {
		t.Fatal(err)
	}
	cur, _ := th.AssetURL("css/site.css")
	if cur == old {
		t.Fatal("same URL after the file changed")
	}
	var names []string
	filepath.WalkDir(filepath.Join(cache, "assets", "basic"), func(p string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			names = append(names, filepath.Base(p))
		}
		return nil
	})
	if len(names) != 1 || names[0] != filepath.Base(cur) {
		t.Errorf("build dir = %v, want only %s", names, filepath.Base(cur))
	}
}

func TestDevRebuild(t *testing.T) {
	th, _ := builtTheme(t, map[string]string{"assets/css/site.css": "body{color:red}"})
	first, _ := th.AssetURL("css/site.css")
	now := time.Now()
	th.RebuildIfChanged(now)
	if u, _ := th.AssetURL("css/site.css"); u != first {
		t.Fatal("rebuilt without a change")
	}

	p := filepath.Join(th.Dir, "assets", "css", "site.css")
	if err := os.WriteFile(p, []byte("body{color:blue}"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := now.Add(5 * time.Second)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	th.RebuildIfChanged(now.Add(200 * time.Millisecond)) // checked less than a second ago
	if u, _ := th.AssetURL("css/site.css"); u != first {
		t.Fatal("checked twice within a second")
	}
	th.RebuildIfChanged(now.Add(2 * time.Second))
	second, _ := th.AssetURL("css/site.css")
	if second == first {
		t.Fatal("no rebuild after the file changed")
	}
	if rec := serve(th, second); rec.Code != 200 || !strings.Contains(rec.Body.String(), "#00f") {
		t.Fatalf("new hash serves %d %q", rec.Code, rec.Body.String())
	}
}

func TestFailedBuildIsPickedUpAfterFix(t *testing.T) {
	logs := captureLogs(t)
	th := loadWith(t, nil, map[string]string{"assets/css/site.css": `@import "./missing.css";`})
	cache := t.TempDir()
	if err := th.BuildAssets(cache); err == nil {
		t.Fatal("broken css built")
	}
	if _, ok := th.AssetURL("css/site.css"); ok {
		t.Fatal("a failed first build has a manifest")
	}
	now := time.Now()
	th.RebuildIfChanged(now.Add(2 * time.Second)) // no change: no retry, no new error
	if logs.n != 0 {
		t.Fatalf("retried an unchanged broken file (%d logs)", logs.n)
	}

	p := filepath.Join(th.Dir, "assets", "css", "site.css")
	if err := os.WriteFile(p, []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := now.Add(10 * time.Second)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	th.RebuildIfChanged(now.Add(4 * time.Second))
	if _, ok := th.AssetURL("css/site.css"); !ok {
		t.Fatal("the fix was not picked up")
	}
}

func TestAssetsDoNotServeOutsideTheFolder(t *testing.T) {
	th, _ := builtTheme(t, map[string]string{"assets/css/site.css": "body{}"})
	h := th.Assets()
	for _, p := range []string{"/../theme.json", "/%2e%2e/theme.json", "/css/../../theme.json", "/..%2ftheme.json", "/%2e%2e%2ftheme.json"} {
		for _, mount := range []bool{false, true} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/_assets"+p, nil)
			var hh http.Handler = h
			if mount {
				hh = http.StripPrefix("/_assets", h)
			}
			if !mount {
				req.URL.Path = p
			}
			hh.ServeHTTP(rec, req)
			if strings.Contains(rec.Body.String(), `"id"`) {
				t.Errorf("%q (stripped=%v) served theme.json: %d", p, mount, rec.Code)
			}
		}
	}
}
