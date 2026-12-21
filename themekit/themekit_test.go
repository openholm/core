package themekit

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"openholm.com/core/module"
)

func TestNewReadsManifest(t *testing.T) {
	files := fstest.MapFS{"theme.json": {Data: []byte(`{"id":"x","version":"1.2.3","description":"X theme"}`)}}
	called := 0
	th := New(files, func(module.ThemeRegistrar) error { called++; return nil })
	if got := th.Info(); got.Name != "x" || got.Version != "1.2.3" || got.Description != "X theme" {
		t.Fatalf("Info = %+v", got)
	}
	wd, _ := os.Getwd()
	if th.SourceDir() != wd {
		t.Errorf("SourceDir = %q, want the caller's dir %q", th.SourceDir(), wd)
	}
	if p := th.(interface{ Package() string }).Package(); p != "openholm.com/core/themekit" {
		t.Errorf("Package = %q", p)
	}
	if err := th.RegisterTheme(nil); err != nil || called != 1 {
		t.Fatalf("RegisterTheme: %v, called %d", err, called)
	}
	if err := th.Register(nil); err == nil {
		t.Error("Register must refuse: a theme is not a module")
	}
	if err := New(files, nil).RegisterTheme(nil); err != nil {
		t.Errorf("nil register: %v", err)
	}
}

func TestNewPanicsWithoutManifest(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a theme without theme.json")
		}
	}()
	New(fstest.MapFS{}, nil)
}

func TestDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"d","version":"0.1.0"}`), 0o644)
	th := Dir(dir)
	if th.Info().Name != "d" || th.SourceDir() != dir {
		t.Fatalf("Info = %+v, SourceDir = %q", th.Info(), th.SourceDir())
	}
	if _, err := th.Files().Open("theme.json"); err != nil {
		t.Fatal(err)
	}
}

func TestFuncPackage(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/a/b.New":       "github.com/a/b",
		"github.com/a/b.(*T).M":    "github.com/a/b",
		"github.com/a/b.New.func1": "github.com/a/b",
		"main.main":                "main",
		"github.com/a/b.v2/c.New":  "github.com/a/b.v2/c",
	} {
		if got := funcPackage(in); got != want {
			t.Errorf("funcPackage(%q) = %q, want %q", in, got, want)
		}
	}
}
