package theme

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

const (
	immutableCache = "public, max-age=31536000, immutable"
	plainCache     = "public, max-age=300"
	// devCheckEvery is how often a dev server looks at the assets for changes.
	devCheckEvery = time.Second
)

func init() {
	// A bare container may have no mime database; fonts must still get a type.
	for ext, typ := range fontTypes {
		mime.AddExtensionType(ext, typ)
	}
}

// fontTypes maps a font file extension to its media type.
var fontTypes = map[string]string{".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".otf": "font/otf"}

// Asset is one built theme file: the only URL it is served at, and its subresource integrity value.
type Asset struct {
	URL       string // /_assets/css/site.<hash>.css
	Integrity string // sha384-<base64>
}

// builtAssets is the result of one build. It is never changed after it is stored.
type builtAssets struct {
	dir    string            // <cacheDir>/assets/<theme id>
	files  map[string]Asset  // source path under assets/ → built file
	served map[string]string // served name (css/site.<hash>.css) → file below dir
}

// Asset returns the built file for a source path under assets/ ("css/site.css"). It reports false for an
// unknown path and for a theme whose assets were not built (BuildAssets is called by the server).
func (t *Theme) Asset(p string) (Asset, bool) {
	b := t.assets.Load()
	if b == nil {
		return Asset{}, false
	}
	a, ok := b.files[cleanAssetPath(p)]
	return a, ok
}

// AssetURL returns the one URL a theme file is served at.
func (t *Theme) AssetURL(p string) (string, bool) {
	a, ok := t.Asset(p)
	return a.URL, ok
}

func cleanAssetPath(p string) string { return strings.TrimPrefix(path.Clean("/"+p), "/") }

// HasBuilt reports whether the build serves p, a path below /_assets/ with the prefix stripped, under its
// fingerprinted name.
func (t *Theme) HasBuilt(p string) bool {
	b := t.assets.Load()
	if b == nil {
		return false
	}
	_, ok := b.served[cleanAssetPath(p)]
	return ok
}

// HasAsset reports whether Assets has a file for p: a built one, or a plain file of the theme.
func (t *Theme) HasAsset(p string) bool {
	if t.HasBuilt(p) {
		return true
	}
	st, err := fs.Stat(os.DirFS(filepath.Join(t.Dir, "assets")), cleanAssetPath(p))
	return err == nil && !st.IsDir()
}

// assetSig tells whether anything under assets/ changed: the newest mtime and the number of files.
type assetSig struct {
	newest int64
	count  int
}

// scanAssets lists the regular files below root (slash paths, sorted) and their signature.
// A missing root is an empty theme, not an error.
func scanAssets(root string) (assetSig, []string, error) {
	var sig assetSig
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		sig.count++
		sig.newest = max(sig.newest, info.ModTime().UnixNano())
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return assetSig{}, nil, nil
	}
	slices.Sort(files)
	return sig, files, err
}

// BuildAssets builds the theme's assets into <cacheDir>/assets/<theme id>/ and keeps the manifest.
//
// Every assets/**/*.css and *.js whose base name does not start with "_" is an entry: esbuild bundles
// and minifies it (an @import of a _partial is bundled, never emitted by itself). Every other file is
// copied as is. Each output is named <dir>/<name>.<hash>.<ext>, with the hash the first 10 hex digits
// of the SHA-256 of the output bytes, and a url() in CSS that points at an asset file is rewritten to
// that file's URL, so a file has exactly one URL. Files are written atomically; files an earlier build
// left that this one does not produce are removed.
func (t *Theme) BuildAssets(cacheDir string) error {
	t.build.Lock()
	defer t.build.Unlock()
	return t.buildLocked(cacheDir)
}

func (t *Theme) buildLocked(cacheDir string) error {
	// Remembered even when this build fails: a dev server that started with a broken file must still notice the fix.
	t.build.cacheDir = cacheDir
	root, err := filepath.Abs(filepath.Join(t.Dir, "assets"))
	if err != nil {
		return err
	}
	// The signature is taken before the files are read, so an edit during the build triggers another one.
	sig, sources, err := scanAssets(root)
	if err != nil {
		return fmt.Errorf("theme %q assets: %w", t.Manifest.ID, err)
	}
	t.build.sig = sig // a failed build is retried only after the files change again
	var entries, leaves []string
	for _, s := range sources {
		switch ext := path.Ext(s); {
		case ext == ".css" || ext == ".js":
			if !strings.HasPrefix(path.Base(s), "_") {
				entries = append(entries, s)
			}
		default:
			leaves = append(leaves, s)
		}
	}

	out := map[string][]byte{} // source path (or bundle path) → output bytes
	names := map[string]string{}
	for _, s := range leaves {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s)))
		if err != nil {
			return fmt.Errorf("theme %q assets: %w", t.Manifest.ID, err)
		}
		out[s] = b
		names[s] = fingerprint(s, b)
	}
	if len(entries) > 0 {
		bundles, err := bundle(root, entries, names)
		if err != nil {
			return fmt.Errorf("theme %q assets: %w", t.Manifest.ID, err)
		}
		for s, b := range bundles {
			out[s] = b
			names[s] = fingerprint(s, b)
		}
	}

	dir := filepath.Join(cacheDir, "assets", t.Manifest.ID)
	b := &builtAssets{dir: dir, files: map[string]Asset{}, served: map[string]string{}}
	for s, body := range out {
		sum := sha512.Sum384(body)
		b.files[s] = Asset{URL: assetPrefix + names[s], Integrity: "sha384-" + base64.StdEncoding.EncodeToString(sum[:])}
		b.served[names[s]] = s
		if err := writeIfMissing(filepath.Join(dir, filepath.FromSlash(names[s])), body); err != nil {
			return fmt.Errorf("theme %q assets: %w", t.Manifest.ID, err)
		}
	}
	prune(dir, b.served)

	t.assets.Store(b)
	return nil
}

// fingerprint names an output: <dir>/<name>.<hash>.<ext>.
func fingerprint(src string, body []byte) string {
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])[:10]
	ext := path.Ext(src)
	return strings.TrimSuffix(src, ext) + "." + hash + ext
}

// assetLoaders are the files a url() in CSS (or an import in JS) may point at.
var assetLoaders = func() map[string]api.Loader {
	m := map[string]api.Loader{}
	for _, ext := range []string{".woff2", ".woff", ".ttf", ".otf", ".eot", ".png", ".jpg", ".jpeg", ".gif",
		".webp", ".avif", ".svg", ".ico"} {
		m[ext] = api.LoaderFile
	}
	return m
}()

// assetRef is a reference to a served asset in a bundle: "/_assets/<path>" after a quote, a parenthesis or a space.
var assetRef = regexp.MustCompile(`([("'\s])` + regexp.QuoteMeta(assetPrefix) + `([^)"'\s?#,;\\]+)`)

// bundle runs esbuild over the entries (paths relative to root) and returns the CSS and JS it produced
// by output path, with every reference to an asset file pointing at that file's fingerprinted URL.
// names maps the source paths of the asset files to their fingerprinted names.
func bundle(root string, entries []string, names map[string]string) (map[string][]byte, error) {
	abs := make([]string, len(entries))
	for i, e := range entries {
		abs[i] = filepath.Join(root, filepath.FromSlash(e))
	}
	outdir := filepath.Join(root, ".build") // nothing is written there: Write is false
	res := api.Build(api.BuildOptions{
		EntryPoints:       abs,
		Bundle:            true,
		Outdir:            outdir,
		Outbase:           root,
		AbsWorkingDir:     root,
		Write:             false,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Loader:            assetLoaders,
		External:          []string{assetPrefix + "*"}, // an absolute reference to a served asset is rewritten below
		// Entry and asset names carry no hash: the hash of the final bytes is added by the caller.
		EntryNames: "[dir]/[name]",
		AssetNames: "[dir]/[name]",
		PublicPath: strings.TrimSuffix(assetPrefix, "/"),
		LogLevel:   api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		var msgs []string
		for _, m := range res.Errors {
			if m.Location != nil {
				msgs = append(msgs, fmt.Sprintf("%s:%d:%d: %s", m.Location.File, m.Location.Line, m.Location.Column+1, m.Text))
			} else {
				msgs = append(msgs, m.Text)
			}
		}
		return nil, errors.New(strings.Join(msgs, "; "))
	}
	bundles := map[string][]byte{}
	for _, f := range res.OutputFiles {
		rel, err := filepath.Rel(outdir, f.Path)
		if err != nil {
			return nil, err
		}
		rel = filepath.ToSlash(rel)
		if ext := path.Ext(rel); ext != ".css" && ext != ".js" {
			// An asset esbuild copied: the pipeline copies it itself, but only from inside assets/.
			if _, ok := names[rel]; !ok {
				return nil, fmt.Errorf("%s is referenced from outside the assets folder", rel)
			}
			continue
		}
		bundles[rel] = assetRef.ReplaceAllFunc(f.Contents, func(m []byte) []byte {
			sub := assetRef.FindSubmatch(m)
			if name, ok := names[string(sub[2])]; ok {
				return append(slices.Clone(sub[1]), []byte(assetPrefix+name)...)
			}
			return m
		})
	}
	return bundles, nil
}

// writeIfMissing writes body to p atomically (a temp file in the same directory, then a rename). A file
// that exists is left alone: its name carries the hash of its content.
func writeIfMissing(p string, body []byte) error {
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() == int64(len(body)) {
		return nil
	}
	return writeAtomic(p, body)
}

// writeAtomic writes body to p so a reader never sees a partial file.
func writeAtomic(p string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// prune removes the files below dir that the current build does not serve (older hashes, temp files).
func prune(dir string, keep map[string]string) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if rel, err := filepath.Rel(dir, p); err == nil {
			if _, ok := keep[filepath.ToSlash(rel)]; !ok {
				os.Remove(p)
			}
		}
		return nil
	})
}

// AssetRebuild is what a dev check did. Built: a build ran and succeeded; Changed then lists, sorted, the source
// paths under assets/ whose URL changed, appeared or went away. Err: a build ran and failed (the last good build
// keeps serving).
type AssetRebuild struct {
	Built   bool
	Changed []string
	Err     error
}

// RebuildIfChanged is CheckAssets reporting only whether a build succeeded.
func (t *Theme) RebuildIfChanged(now time.Time) bool { return t.CheckAssets(now).Built }

// CheckAssets is the dev-mode hook: when a file under assets/ changed since the last build it builds
// again. It looks at most once per devCheckEvery (by now) and costs one directory walk. A failing build
// is logged once per change and the last good build keeps serving. What the build did is reported, so pages
// rendered with the old asset URLs can be dropped and the browsers told.
func (t *Theme) CheckAssets(now time.Time) AssetRebuild {
	t.build.Lock()
	defer t.build.Unlock()
	if t.build.cacheDir == "" || (!t.build.lastCheck.IsZero() && now.Sub(t.build.lastCheck) < devCheckEvery) {
		return AssetRebuild{}
	}
	t.build.lastCheck = now
	sig, _, err := scanAssets(filepath.Join(t.Dir, "assets"))
	if err != nil {
		slog.Error("theme assets check failed", "theme", t.Manifest.ID, "err", err)
		return AssetRebuild{}
	}
	if sig == t.build.sig {
		return AssetRebuild{}
	}
	prev := t.assets.Load()
	if err := t.buildLocked(t.build.cacheDir); err != nil {
		slog.Error("theme assets rebuild failed", "theme", t.Manifest.ID, "err", err)
		return AssetRebuild{Err: err}
	}
	return AssetRebuild{Built: true, Changed: changedAssets(prev, t.assets.Load())}
}

// changedAssets lists, sorted, the source paths whose URL differs between two builds (either may be nil).
func changedAssets(a, b *builtAssets) []string {
	var aa, bb map[string]Asset
	if a != nil {
		aa = a.files
	}
	if b != nil {
		bb = b.files
	}
	var out []string
	for p, x := range aa {
		if y, ok := bb[p]; !ok || y.URL != x.URL {
			out = append(out, p)
		}
	}
	for p := range bb {
		if _, ok := aa[p]; !ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// KeepAssets gives t, a fresh load of old's dir (a dev reload of its templates), old's asset build and dev check
// state, so the reload neither rebuilds nor serves unbuilt URLs.
func (t *Theme) KeepAssets(old *Theme) {
	if old == nil || old == t {
		return
	}
	old.build.Lock()
	defer old.build.Unlock()
	t.build.Lock()
	defer t.build.Unlock()
	t.assets.Store(old.assets.Load())
	t.build.cacheDir, t.build.sig, t.build.lastCheck = old.build.cacheDir, old.build.sig, old.build.lastCheck
}

// Assets serves /_assets/: a fingerprinted name comes from the build and is immutable; any other name is
// the theme's own file, answered as before the pipeline existed, so URLs already in the wild keep working.
// The caller strips the mount prefix.
func (t *Theme) Assets() http.Handler {
	src := http.FileServer(http.FS(noDirFS{os.DirFS(filepath.Join(t.Dir, "assets"))}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b := t.assets.Load(); b != nil {
			name := cleanAssetPath(r.URL.Path)
			if _, ok := b.served[name]; ok {
				if f, err := os.Open(filepath.Join(b.dir, filepath.FromSlash(name))); err == nil {
					defer f.Close()
					if st, err := f.Stat(); err == nil {
						w.Header().Set("Cache-Control", immutableCache)
						http.ServeContent(w, r, name, st.ModTime(), f)
						return
					}
				}
			}
		}
		w.Header().Set("Cache-Control", plainCache) // dropped by the file server on an error
		src.ServeHTTP(w, r)
	})
}

// asset returns the fingerprinted URL of a theme file; a path the build does not know gets the plain URL
// and one warning.
func (h *handle) asset(p string) string {
	if a, ok := h.t.Asset(p); ok {
		return a.URL
	}
	h.t.assetMissing(p)
	return assetURL(p)
}

// assetMissing warns once per path, but only once the assets were built: before that every path is plain.
func (t *Theme) assetMissing(p string) {
	if t.assets.Load() != nil {
		t.warnOnce("asset:"+cleanAssetPath(p), fmt.Sprintf("theme has no asset %q", p))
	}
}

// assetTag returns the <link> or <script> tag of a CSS or JS file, with its integrity value.
func (h *handle) assetTag(p string) (template.HTML, error) {
	a, ok := h.t.Asset(p)
	if !ok {
		h.t.assetMissing(p)
		a.URL = assetURL(p)
	}
	integrity := ""
	if ok {
		integrity = ` integrity="` + template.HTMLEscapeString(a.Integrity) + `"`
	}
	url := template.HTMLEscapeString(a.URL)
	switch path.Ext(p) {
	case ".css":
		cors := ""
		if ok {
			cors = ` crossorigin="anonymous"`
		}
		return template.HTML(`<link rel="stylesheet" href="` + url + `"` + integrity + cors + `>`), nil
	case ".js":
		return template.HTML(`<script src="` + url + `"` + integrity + ` defer></script>`), nil
	}
	return "", fmt.Errorf("assetTag %q: only .css and .js files have a tag", p)
}

// preloadAs gives the as= value for a file extension, and whether the request is made with CORS.
func preloadAs(ext string) (as string, cors bool) {
	switch ext {
	case ".woff2", ".woff", ".ttf", ".otf":
		return "font", true // fonts are always fetched with CORS
	case ".css":
		return "style", true // the tag from assetTag is crossorigin, so must the preload be to be reused
	case ".js":
		return "script", false
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg":
		return "image", false
	}
	return "", false
}

// assetPreloads returns one preload link per file the manifest lists in "preload".
func (h *handle) assetPreloads() template.HTML {
	var sb strings.Builder
	for _, p := range h.t.Manifest.Preload {
		ext := path.Ext(p)
		as, cors := preloadAs(ext)
		if as == "" {
			h.t.warnOnce("preload:"+p, fmt.Sprintf("preload %q: unsupported file type", p))
			continue
		}
		url, ok := h.t.AssetURL(p)
		if !ok {
			h.t.assetMissing(p)
			url = assetURL(p)
		}
		sb.WriteString(`<link rel="preload" as="` + as + `"`)
		if typ, ok := fontTypes[ext]; ok {
			sb.WriteString(` type="` + typ + `"`)
		}
		if cors {
			sb.WriteString(" crossorigin")
		}
		sb.WriteString(` href="` + template.HTMLEscapeString(url) + `">` + "\n")
	}
	return template.HTML(sb.String())
}
