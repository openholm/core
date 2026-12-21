package theme

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestMaterialiseStable(t *testing.T) {
	fsys := fstest.MapFS{
		"theme.json":          {Data: []byte(`{"id":"x","version":"0.1.0"}`)},
		"templates/page.html": {Data: []byte(`{{define "page"}}one{{end}}`)},
		"assets/css/a.css":    {Data: []byte(`a{}`)},
	}
	cache := t.TempDir()
	first, err := Materialise(fsys, "x", cache)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(first) != "x" || filepath.Dir(filepath.Dir(first)) != filepath.Join(cache, "themesrc") {
		t.Fatalf("dir = %q, want <cache>/themesrc/<sha8>/x", first)
	}
	if len(filepath.Base(filepath.Dir(first))) != 8 {
		t.Fatalf("dir = %q, want an 8-digit content hash", first)
	}
	page := filepath.Join(first, "templates", "page.html")
	if b, err := os.ReadFile(page); err != nil || string(b) != `{{define "page"}}one{{end}}` {
		t.Fatalf("copied page = %q, %v", b, err)
	}

	// The same files reuse the dir and copy nothing: a mark left in the copy stays.
	if err := os.WriteFile(page, []byte("mark"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := Materialise(fsys, "x", cache)
	if err != nil || again != first {
		t.Fatalf("second call: %q, %v; want %q", again, err, first)
	}
	if b, _ := os.ReadFile(page); string(b) != "mark" {
		t.Fatal("second call copied the files again")
	}

	fsys["templates/page.html"] = &fstest.MapFile{Data: []byte(`{{define "page"}}two{{end}}`)}
	changed, err := Materialise(fsys, "x", cache)
	if err != nil {
		t.Fatal(err)
	}
	if changed == first {
		t.Fatal("changed files reuse the old dir")
	}
	if b, _ := os.ReadFile(filepath.Join(changed, "templates", "page.html")); string(b) != `{{define "page"}}two{{end}}` {
		t.Fatalf("changed page = %q", b)
	}
	entries, _ := os.ReadDir(filepath.Dir(changed))
	if len(entries) != 1 {
		t.Fatalf("leftovers beside the copy: %v", entries)
	}
}

func TestMaterialiseRejectsBadID(t *testing.T) {
	if _, err := Materialise(fstest.MapFS{}, "../x", t.TempDir()); err == nil {
		t.Fatal("want an error for a path-like id")
	}
}
