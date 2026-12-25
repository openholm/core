package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// regExtension is a module's admin extension: its Vite build, the entry's JS file and the CSS files the entry needs
// (paths inside fsys, as the Vite manifest names them).
type regExtension struct {
	module string
	fsys   fs.FS
	srcDir string // the module's source dir (holding admin/), "" when unknown; dev reads admin/dist from it
	entry  string // source path of the entry in the manifest
	js     string
	css    []string
}

// viteManifestPath is where Vite writes the manifest of a build (build.manifest: true).
const viteManifestPath = ".vite/manifest.json"

// viteChunk is an entry of a Vite manifest.
type viteChunk struct {
	File    string   `json:"file"`
	IsEntry bool     `json:"isEntry"`
	Imports []string `json:"imports"`
	CSS     []string `json:"css"`
}

// parseViteManifest reads the Vite manifest of fsys and returns the JS file of entry and the CSS files it needs: its
// own and those of every chunk reachable through imports, each once, in first-seen order.
func parseViteManifest(fsys fs.FS, entry string) (js string, css []string, err error) {
	data, err := fs.ReadFile(fsys, viteManifestPath)
	if err != nil {
		return "", nil, fmt.Errorf("read %s: %w", viteManifestPath, err)
	}
	var m map[string]viteChunk
	if err := json.Unmarshal(data, &m); err != nil {
		return "", nil, fmt.Errorf("read %s: %w", viteManifestPath, err)
	}
	e, ok := m[entry]
	switch {
	case !ok:
		return "", nil, fmt.Errorf("entry %q is not in the Vite manifest", entry)
	case !e.IsEntry:
		return "", nil, fmt.Errorf("%q is not an entry of the Vite manifest", entry)
	case e.File == "":
		return "", nil, fmt.Errorf("entry %q has no file in the Vite manifest", entry)
	}
	css = []string{}
	seenCSS, seenChunk := map[string]bool{}, map[string]bool{entry: true}
	var walk func(c viteChunk)
	walk = func(c viteChunk) {
		for _, f := range c.CSS {
			if !seenCSS[f] {
				seenCSS[f] = true
				css = append(css, f)
			}
		}
		for _, imp := range c.Imports {
			if seenChunk[imp] {
				continue
			}
			seenChunk[imp] = true
			if next, ok := m[imp]; ok {
				walk(next)
			}
		}
	}
	walk(e)
	return e.File, css, nil
}

func (r *registrar) AdminExtension(fsys fs.FS, entry string) {
	if r.extended {
		r.errs = append(r.errs, errors.New("AdminExtension called more than once"))
		return
	}
	r.extended = true
	if fsys == nil {
		r.errs = append(r.errs, errors.New("AdminExtension needs the files of the build"))
		return
	}
	js, css, err := parseViteManifest(fsys, entry)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("admin extension: %w", err))
		return
	}
	ext := regExtension{module: r.name, fsys: fsys, entry: entry, js: js, css: css}
	if _, file, _, ok := runtime.Caller(1); ok {
		ext.srcDir = adminSourceDir(filepath.Dir(file))
	}
	r.app.extensions = append(r.app.extensions, ext)
}

// adminSourceDir is dir or the nearest dir above it that holds an admin dir: the calling module's source dir, which
// dev reads a rebuilt admin/dist from. "" when dir is not absolute (a -trimpath build) or none is found.
func adminSourceDir(dir string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	for {
		if fi, err := os.Stat(filepath.Join(dir, "admin")); err == nil && fi.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// extensionOf returns the admin extension of module, if it serves one.
func (a *App) extensionOf(module string) (regExtension, bool) {
	for _, e := range a.extensions {
		if e.module == module {
			return e, true
		}
	}
	return regExtension{}, false
}

// screenRoute reports whether route is a screen route of module: /x/<module> or below it.
func screenRoute(module, route string) bool {
	base := "/x/" + module
	return route == base || strings.HasPrefix(route, base+"/")
}

// checkExtensions runs once every module registered: a module serving an admin extension must require "admin-sdk",
// so no bundle is loaded without the version check of module.Order.
func (a *App) checkExtensions() []error {
	var errs []error
	for _, e := range a.extensions {
		if f := a.facts[e.module]; f == nil || f.Requires["admin-sdk"] == "" {
			errs = append(errs, fmt.Errorf("module %q serves an admin extension but does not require \"admin-sdk\"", e.module))
		}
	}
	return errs
}
