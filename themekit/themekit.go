// Package themekit turns a theme package's files into a module.Theme. A theme package is a few lines:
//
//	package product
//
//	//go:embed *
//	var files embed.FS
//
//	func New() module.Theme { return themekit.New(files, register) }
package themekit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// New builds a module.Theme from an embedded package dir (//go:embed * in the theme package). Info comes
// from theme.json: Name = id, Version = version, Description = description. SourceDir is the caller's dir.
// register may be nil. A theme.json that cannot be read panics, like template.Must: the files are fixed at
// build time, so the first run (or the theme's own test) shows it.
func New(files fs.FS, register func(module.ThemeRegistrar) error) module.Theme {
	t := &kitTheme{files: files, register: register}
	if pc, file, _, ok := runtime.Caller(1); ok {
		if dir := filepath.Dir(file); filepath.IsAbs(dir) { // not with -trimpath
			t.src = dir
		}
		t.pkg = funcPackage(runtime.FuncForPC(pc).Name())
	}
	t.read()
	return t
}

// Dir builds a module.Theme from a theme folder on disk, for tests and tooling only: a production theme embeds
// its files (New), nothing is read from a themes folder. Files reads the folder, SourceDir is its absolute path.
// A theme.json that cannot be read panics.
func Dir(path string) module.Theme {
	abs, err := filepath.Abs(path)
	if err != nil {
		panic(fmt.Sprintf("themekit: %v", err))
	}
	t := &kitTheme{files: os.DirFS(abs), src: abs, pkg: abs}
	t.read()
	return t
}

type kitTheme struct {
	files    fs.FS
	register func(module.ThemeRegistrar) error
	src      string // SourceDir
	pkg      string // where the theme comes from, for error messages
	info     module.Info
}

func (t *kitTheme) read() {
	m, err := theme.ReadManifest(t.files)
	if err != nil {
		panic(fmt.Sprintf("themekit: theme in %s: %v", t.pkg, err))
	}
	t.info = module.Info{Name: m.ID, Version: m.Version, Description: m.Description}
}

func (t *kitTheme) Info() module.Info { return t.info }

// Register is never called: the app hands a theme only a ThemeRegistrar.
func (t *kitTheme) Register(module.Registrar) error {
	return errors.New("a theme is not registered as a module")
}

func (t *kitTheme) Files() fs.FS      { return t.files }
func (t *kitTheme) SourceDir() string { return t.src }

// Package is where the theme comes from: the Go import path of the package that called New, or the folder
// given to Dir. The app names it in a duplicate id error.
func (t *kitTheme) Package() string { return t.pkg }

func (t *kitTheme) RegisterTheme(r module.ThemeRegistrar) error {
	if t.register == nil {
		return nil
	}
	return t.register(r)
}

// funcPackage is the import path in a runtime func name: "example.com/a/b.New" → "example.com/a/b".
func funcPackage(name string) string {
	slash := strings.LastIndex(name, "/")
	if dot := strings.Index(name[slash+1:], "."); dot >= 0 {
		return name[:slash+1+dot]
	}
	return name
}
