package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"openholm.com/core/theme"
)

// Dev theme reload: a dev server polls the source dir of every theme it read from there and loads
// the theme again on a change; the browsers learn about it through the openholm dev supervisor (devNotify). A change
// the blocks module or the settings took at start (block schemas, the settings schema, presets, requirements) asks
// the supervisor for a restart instead. Nothing of this exists outside dev: App.dev is nil.

// devThemePoll is how often the dev server looks at the theme files.
const devThemePoll = time.Second

// devState is what a dev server keeps for the reload, the overlay and the metrics.
type devState struct {
	notify   func(event, data string) // devNotify; a test records the events
	defaults []fs.FS                  // the modules' default templates, as the themes were loaded with
	metrics  *devMetrics
	// sources are the themes read from their source dir, by id. The map is filled while the themes load and only
	// read afterwards.
	sources map[string]*devSource
	mu      sync.Mutex // guards devSource.failed
}

// devSource is a theme the dev server reloads from its source dir.
type devSource struct {
	dir    string
	reg    *themeRegistrar
	sig    uint64 // of the files the last load read; only the watch goroutine touches it
	failed string // the last reload's error, shown on the theme's pages until a reload succeeds
}

func newDevState() *devState {
	return &devState{notify: devNotify, metrics: newDevMetrics(), sources: map[string]*devSource{}}
}

// themeFailed is the error of the theme's last failed reload; "" when it loaded.
func (d *devState) themeFailed(id string) string {
	src := d.sources[id]
	if src == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return src.failed
}

func (d *devState) setFailed(src *devSource, msg string) {
	d.mu.Lock()
	src.failed = msg
	d.mu.Unlock()
}

// devThemeSig fingerprints (path, mtime, size) what theme.Load reads: the *.html and *.json files below templates/,
// blocks/, modules/, starters/, patterns/ and i18n/, and theme.json. Like devScan it skips dot files and dirs and editor backups
// (*~), and anything else (swap files, ___jb_tmp___, .DS_Store) is not read by the loader either, so a save that
// writes those first never reloads twice. assets/ has its own check (Theme.CheckAssets).
func devThemeSig(dir string) uint64 {
	h := fnv.New64a()
	add := func(p string, info fs.FileInfo) {
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.ModTime().UnixNano(), info.Size())
	}
	if info, err := os.Stat(filepath.Join(dir, "theme.json")); err == nil {
		add("theme.json", info)
	}
	for _, sub := range []string{"templates", "blocks", "modules", "starters", "patterns", "i18n"} {
		root := filepath.Join(dir, sub)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // a missing dir is an empty one
			}
			name := d.Name()
			if d.IsDir() {
				if p != root && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if ext := filepath.Ext(name); strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || (ext != ".html" && ext != ".json") {
				return nil
			}
			if info, err := d.Info(); err == nil {
				add(p, info)
			}
			return nil
		})
	}
	return h.Sum64()
}

// devWatch checks the themes every devThemePoll until ctx ends.
func (a *App) devWatch(ctx context.Context) {
	t := time.NewTicker(devThemePoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.devCheckThemes()
		}
	}
}

// devCheckThemes is one look: the assets of every theme, then the files of the themes read from their source dir.
func (a *App) devCheckThemes() {
	for _, t := range a.themes() {
		a.refreshAssets(t)
	}
	for _, id := range slices.Sorted(maps.Keys(a.dev.sources)) {
		a.devReloadTheme(id, a.dev.sources[id])
	}
}

// devReloadTheme loads theme id again when its files changed. On success the new theme serves (with the old one's
// asset build), the rendered pages are dropped and the browsers reload, or, when what the start registered changed,
// the supervisor restarts the server. On an error the old theme keeps serving and the browsers show the error.
func (a *App) devReloadTheme(id string, src *devSource) {
	sig := devThemeSig(src.dir)
	if sig == src.sig {
		return
	}
	src.sig = sig
	old := a.themes()[id]
	funcs, bound := src.reg.loadFuncs()
	th, err := theme.Load(src.dir, a.built, a.dev.defaults, funcs, bound)
	if err == nil {
		err = src.reg.checkBlocks(th)
	}
	if err != nil {
		msg := devThemeError(id, src.dir, err)
		slog.Error("theme reload failed", "theme", id, "err", err)
		a.dev.setFailed(src, msg)
		a.cache.DropAll() // pages rendered from now on carry the error for the overlay
		a.dev.notify("error", msg)
		return
	}
	a.dev.setFailed(src, "")
	th.KeepAssets(old)
	a.setTheme(id, th)
	a.cache.DropAll()
	if devNeedsRestart(old, th) {
		slog.Info("theme blocks, supports, settings or requirements changed: restarting", "theme", id)
		a.dev.notify("restart", "")
		return
	}
	slog.Info("theme reloaded", "theme", id)
	a.dev.notify("reload", "")
}

// devNeedsRestart reports whether a reload changed what the start took from the theme: its block types (the blocks
// module defined them at Ready), its supports (the modules read them at Ready), its settings schema, presets or
// requirements.
func devNeedsRestart(old, cur *theme.Theme) bool {
	if old == nil {
		return true
	}
	om, cm := old.Manifest, cur.Manifest
	return om.ID != cm.ID ||
		!reflect.DeepEqual(om.Requires, cm.Requires) || !maps.Equal(om.Optional, cm.Optional) ||
		!maps.Equal(om.Presets, cm.Presets) || !jsonEqual(om.Settings, cm.Settings) || !reflect.DeepEqual(om.Supports, cm.Supports) ||
		!slices.EqualFunc(old.Blocks(), cur.Blocks(), func(a, b theme.Block) bool {
			return a.Type == b.Type && a.Label == b.Label && jsonEqual(a.Schema, b.Schema)
		})
}

// jsonEqual compares two JSON texts ignoring the spacing.
func jsonEqual(a, b json.RawMessage) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}

// devThemeError is the text the overlay shows for a failed reload: the error and, for a template error, the lines
// around it.
func devThemeError(id, dir string, err error) string {
	msg := fmt.Sprintf("Theme %q: %v", id, err)
	var te *theme.TemplateError
	if errors.As(err, &te) {
		if ex := devExcerpt(dir, te.File, te.Line); ex != "" {
			msg += "\n\n" + ex
		}
	}
	return msg
}

// devExcerpt is lines line-2..line+2 of a theme file, numbered, the line itself marked with ">". "" when the file
// is not one of the theme's (a module's default) or cannot be read.
func devExcerpt(dir, file string, line int) string {
	if line < 1 || !filepath.IsLocal(filepath.FromSlash(file)) || strings.HasPrefix(file, "module/") {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if line > len(lines) {
		return ""
	}
	from, to := max(1, line-2), min(len(lines), line+2)
	width := len(strconv.Itoa(to))
	var sb strings.Builder
	for n := from; n <= to; n++ {
		mark := " "
		if n == line {
			mark = ">"
		}
		fmt.Fprintf(&sb, "%s %*d | %s\n", mark, width, n, lines[n-1])
	}
	return strings.TrimRight(sb.String(), "\n")
}

var (
	// execPlace is a place in an exec error: "template: templates/page.html:3:5: ", "html/template:x.html:3:5: ".
	execPlace = regexp.MustCompile(`(?:html/)?template: ?([^\s:"]+):(\d+)(?::\d+)?: `)
	execName  = regexp.MustCompile(`executing "([^"]+)"`)
	execAt    = regexp.MustCompile(`^executing "[^"]*" at <.*?>: `)
)

// devExecError answers a page whose template failed with the overlay: the template, the innermost file:line, the
// message (with a hint for an unknown name) and the lines around it. It is never stored by the render cache (500).
func (a *App) devExecError(w http.ResponseWriter, t *theme.Theme, name string, err error) {
	text := err.Error()
	file, line := "", 0
	if ms := execPlace.FindAllStringSubmatchIndex(text, -1); ms != nil {
		m := ms[len(ms)-1]
		file = text[m[2]:m[3]]
		line, _ = strconv.Atoi(text[m[4]:m[5]])
		text = execAt.ReplaceAllString(text[m[1]:], "")
	}
	if ms := execName.FindAllStringSubmatch(err.Error(), -1); ms != nil {
		name = ms[len(ms)-1][1]
	}
	text = theme.Hint(text, a.TemplateFuncNames(), t.TemplateNames())
	var sb strings.Builder
	fmt.Fprintf(&sb, "Template %q", name)
	if file != "" {
		fmt.Fprintf(&sb, " — %s:%d", file, line)
	}
	sb.WriteString("\n\n" + text)
	if ex := devExcerpt(t.Dir, file, line); ex != "" {
		sb.WriteString("\n\n" + ex)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusInternalServerError)
	fmt.Fprintf(w, devErrorPage, html.EscapeString(sb.String()))
}

// devErrorPage is the exec error page: the text. Unlike the supervisor's overlay page it reloads only on "reload"
// (a fixed template), not on "hello up".
const devErrorPage = `<!doctype html>
<html><head><meta charset="utf-8"><title>openholm dev: Template error</title>
<style>body{margin:0;font:14px/1.5 system-ui,sans-serif;background:#1e1e1e;color:#eee}
h1{margin:0;padding:16px 24px;font-size:18px;background:#b3261e;color:#fff}
pre{margin:0;padding:16px 24px;font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap}</style>
</head><body><h1>Template error</h1><pre>%s</pre>` + devScriptTag + `</body></html>
`

// devExecute executes a page template under a trace: the executions go to the metrics, the deprecation warnings
// met are returned for the page's overlay.
func (a *App) devExecute(t *theme.Theme, w io.Writer, name string, data any) (warnings []string, err error) {
	tr := theme.StartTrace()
	defer func() {
		tr.Stop()
		a.dev.metrics.add(tr.Execs)
	}()
	err = t.Execute(w, name, data)
	return tr.Warnings, err
}

// devPageID is the id of the JSON the dev page carries for live.js: the theme's reload error and the page's
// deprecation warnings.
const devPageID = "openholm-dev-page"

// injectDevPage adds the live-reload script to a dev page and, when there is any, what the overlay shows on load.
func (a *App) injectDevPage(page []byte, themeID string, warnings []string) []byte {
	failed := a.dev.themeFailed(themeID)
	if failed == "" && len(warnings) == 0 {
		return injectDevScript(page)
	}
	// json.Marshal escapes <, > and &, so the text cannot end the script element.
	data, _ := json.Marshal(struct {
		Error    string   `json:"error,omitempty"`
		Warnings []string `json:"warnings,omitempty"`
	}{failed, warnings})
	tag := `<script type="application/json" id="` + devPageID + `">` + string(data) + `</script>`
	i := lastIndexFold(page, "</body")
	if i < 0 {
		i = len(page)
	}
	return slices.Insert(page, i, []byte(tag+devScriptTag)...)
}

// notifyAssets tells the browsers about a dev asset rebuild: the new URL of each changed stylesheet when only
// stylesheets changed (swapped in place), else a reload.
func (a *App) notifyAssets(t *theme.Theme, changed []string) {
	var urls []string
	for _, p := range changed {
		u, ok := t.AssetURL(p)
		if path.Ext(p) != ".css" || !ok {
			a.dev.notify("reload", "")
			return
		}
		urls = append(urls, u)
	}
	for _, u := range urls {
		a.dev.notify("css", u)
	}
}
