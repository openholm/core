// Package theme loads site themes and executes their html/template sets.
//
// Limitation: text/template ignores a definition whose body is empty, whitespace
// only or only {{/* */}} comments when a definition of that name already exists.
// So a theme override such as {{define "block/x"}}{{end}} does NOT suppress a
// module default. To blank a default, use an HTML comment body, for example
// {{define "block/x"}}<!-- off -->{{end}}: it replaces the default, and
// html/template strips the comment, so the output is empty.
package theme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/template/parse"
	"time"
)

const assetPrefix = "/_assets/"

// maxIncludeDepth caps nested include calls within one Execute.
const maxIncludeDepth = 32

// Manifest is the parsed theme.json.
type Manifest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Requires    Requires `json:"requires"`
	// Optional are modules the theme works with but does not need: name → constraint, checked only when
	// the module is in the build.
	Optional map[string]string `json:"optional"`
	// Settings is the JSON Schema (an object) of the theme's settings; the app declares it as the settings
	// group SettingsGroup(ID). Templates read the values with .Setting "theme.<field>".
	Settings json.RawMessage `json:"settings"`
	// Menus are the menu slots the theme renders with .Menu "<slot>"; the admin edits one menu per slot.
	Menus []MenuSlot `json:"menus"`
	// Presets are the theme's named image presets: name → "<op> <W>x<H> [format] [q<quality>]" (ParsePreset).
	Presets map[string]string `json:"presets"`
	// Preload lists asset paths (fonts) the assetPreloads func announces in the page head.
	Preload []string `json:"preload"`
	// Supports declares the module block types and fields the theme renders (supports.go); nil: everything.
	Supports *Supports `json:"supports"`
}

// MenuSlot is a place in the theme's layout that shows a menu: "header", "footer".
type MenuSlot struct {
	Slot  string `json:"slot"`  // ^[a-z][a-z0-9_-]*$, unique in the theme
	Label string `json:"label"` // shown in the admin; the slot when empty
}

// SlotName is the shape of a menu slot name.
var SlotName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// HasMenu reports whether the theme declares the menu slot.
func (m Manifest) HasMenu(slot string) bool {
	for _, s := range m.Menus {
		if s.Slot == slot {
			return true
		}
	}
	return false
}

func checkMenus(m *Manifest) error {
	seen := map[string]bool{}
	for i, s := range m.Menus {
		if !SlotName.MatchString(s.Slot) {
			return fmt.Errorf("menu slot %q: use lower-case letters, digits, - and _", s.Slot)
		}
		if seen[s.Slot] {
			return fmt.Errorf("menu slot %q declared twice", s.Slot)
		}
		seen[s.Slot] = true
		if strings.TrimSpace(s.Label) == "" {
			m.Menus[i].Label = s.Slot
		}
	}
	return nil
}

// Requires lists compatibility constraints (module.ParseConstraint grammar); the app checks them at start.
type Requires struct {
	Core    string            `json:"core"`    // "^0.1"
	Modules map[string]string `json:"modules"` // name → constraint; each module must be in the build
}

// ReadManifest parses theme.json at the root of fsys.
func ReadManifest(fsys fs.FS) (Manifest, error) {
	raw, err := fs.ReadFile(fsys, "theme.json")
	if err != nil {
		return Manifest{}, fmt.Errorf("read theme manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse theme manifest: %w", err)
	}
	return m, nil
}

// Theme is a loaded theme. Safe for concurrent use after Load.
type Theme struct {
	Manifest Manifest
	Dir      string
	// Presets are Manifest.Presets, parsed.
	Presets map[string]Preset

	root     *template.Template
	files    map[string]bool               // the names the template files were parsed under (not defines)
	i18n     map[string]map[string]Message // locale → key → message, from i18n/<locale>.json
	blocks   []Block                       // blocks/<type>.schema.json, by type
	starters []Starter                     // starters/<id>.json, by id
	patterns []Pattern                     // patterns/<id>.json, by id
	warned   sync.Map                      // Warn keys already logged

	assets atomic.Pointer[builtAssets] // the last asset build; nil until BuildAssets ran
	build  struct {                    // guards builds and the dev checks
		sync.Mutex
		cacheDir  string
		sig       assetSig
		lastCheck time.Time
	}
}

// Load parses, in this order: every defaults FS (*.html at root), then <dir>/templates/*.html,
// then <dir>/blocks/*.html, then <dir>/modules/<name>/*.html for every name in built (by name). Later
// definitions replace earlier ones, so the theme overrides module defaults. A modules/<name>/ folder of a
// module not in the build is never parsed: its templates may call that module's funcs.
// <dir>/i18n/<locale>.json holds the theme's strings (see T), <dir>/blocks/<type>.schema.json its blocks (see
// Blocks) and <dir>/starters/<id>.json its page starters (see Starters) and <dir>/patterns/<id>.json its block patterns (see Patterns). Only <dir>/theme.json is required.
//
// funcs are shared by every theme. Each bound builder is called once per theme with that theme's Handle, so
// the funcs it returns act on the theme they are loaded into; a name defined twice across funcs and bound
// builders is an error. The built-in asset, assetTag, assetPreloads, defined and include come last and replace any same-named func.
func Load(dir string, built map[string]bool, defaults []fs.FS, funcs template.FuncMap, bound []func(Handle) template.FuncMap) (*Theme, error) {
	themeFS := os.DirFS(dir)
	m, err := ReadManifest(themeFS)
	if err != nil {
		return nil, fmt.Errorf("%w (in %s)", err, dir)
	}
	if err := checkMenus(&m); err != nil {
		return nil, fmt.Errorf("theme manifest in %s: %w", dir, err)
	}

	presets, err := parsePresets(m.Presets)
	if err != nil {
		return nil, fmt.Errorf("theme manifest in %s: %w", dir, err)
	}

	t := &Theme{Manifest: m, Dir: dir, Presets: presets}

	// The root exists before parsing so the bound funcs can refer to it.
	t.root = template.New("")
	h := &handle{t: t}
	all := template.FuncMap{}
	for k, v := range funcs {
		all[k] = v
	}
	for _, build := range bound {
		for k, v := range build(h) {
			if _, dup := all[k]; dup {
				return nil, fmt.Errorf("template func %q defined more than once", k)
			}
			all[k] = v
		}
	}
	all["asset"] = h.asset
	all["assetTag"] = h.assetTag
	all["assetPreloads"] = h.assetPreloads
	all["include"] = h.include
	all["defined"] = h.Has
	t.root.Funcs(all)
	t.files = map[string]bool{}
	names := make([]string, 0, len(all)+len(builtinFuncs))
	for k := range all {
		names = append(names, k)
	}
	names = append(names, builtinFuncs...)

	for _, d := range defaults {
		if err := t.parseGlob(d, "*.html", defaultsPrefix, names); err != nil {
			return nil, err
		}
	}
	patterns := []string{"templates/*.html", "blocks/*.html"}
	mods, err := fs.ReadDir(themeFS, "modules") // sorted
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range mods {
		if e.IsDir() && built[e.Name()] {
			patterns = append(patterns, "modules/"+e.Name()+"/*.html")
		}
	}
	for _, pattern := range patterns {
		if err := t.parseGlob(themeFS, pattern, "", names); err != nil {
			return nil, err
		}
	}
	if t.i18n, err = loadI18n(themeFS); err != nil {
		return nil, err
	}
	if t.blocks, err = loadBlocks(themeFS, t.Has); err != nil {
		return nil, err
	}
	if t.starters, err = loadStarters(themeFS); err != nil {
		return nil, err
	}
	if t.patterns, err = loadPatterns(themeFS); err != nil {
		return nil, err
	}
	return t, nil
}

// parseGlob parses matching files into the theme's set; files are expected to use {{define}}. Each file is parsed
// under its path (prefix + path in fsys), so parse and exec errors name the file: "templates/page.html:3: ...". A
// parse error is a *TemplateError; funcs are the names an unknown func is compared with.
func (t *Theme) parseGlob(fsys fs.FS, pattern, prefix string, funcs []string) error {
	files, err := fs.Glob(fsys, pattern) // sorted; missing directories match nothing
	if err != nil {
		return err
	}
	for _, name := range files {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read template %s: %w", name, err)
		}
		file := prefix + name
		t.files[file] = true
		if _, err := t.root.New(file).Parse(string(body)); err != nil {
			return parseError(file, err, funcs)
		}
	}
	return nil
}

// defaultsPrefix starts the file name a module's default template is parsed under ("module/<name>").
const defaultsPrefix = "module/"

// builtinFuncs are text/template's own funcs, compared with an unknown func name too.
var builtinFuncs = []string{"and", "call", "html", "index", "slice", "js", "len", "not", "or", "print", "printf",
	"println", "urlquery", "eq", "ge", "gt", "le", "lt", "ne"}

// TemplateError is a template parse error at a place in a theme file.
type TemplateError struct {
	File string // the theme-relative path ("templates/page.html"); "module/<name>" for a module's default
	Line int    // 0 when unknown
	Msg  string
}

func (e *TemplateError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg)
	}
	return e.File + ": " + e.Msg
}

// parseError turns text/template's "template: <file>:<line>: <msg>" into a TemplateError, with a hint for an
// unknown func.
func parseError(file string, err error, funcs []string) error {
	msg, line := err.Error(), 0
	if rest, ok := strings.CutPrefix(msg, "template: "+file+":"); ok {
		if i := strings.Index(rest, ": "); i > 0 {
			if n, err := strconv.Atoi(rest[:i]); err == nil {
				line, msg = n, rest[i+2:]
			}
		}
	}
	return &TemplateError{File: file, Line: line, Msg: Hint(msg, funcs, nil)}
}

var (
	unknownFunc     = regexp.MustCompile(`function "([^"]+)" not defined`)
	unknownTemplate = regexp.MustCompile(`(?:no such template "([^"]+)"|template "([^"]+)" not (?:found|defined))`)
)

// Hint adds ` — did you mean "x"?` to an error message about an unknown func (x from funcs) or an unknown template
// (x from templates) when a name is at most two edits away; the message is returned as is otherwise.
func Hint(msg string, funcs, templates []string) string {
	var name string
	var from []string
	if m := unknownFunc.FindStringSubmatch(msg); m != nil {
		name, from = m[1], funcs
	} else if m := unknownTemplate.FindStringSubmatch(msg); m != nil {
		name, from = m[1]+m[2], templates
	}
	if best := closest(name, from); best != "" {
		return msg + fmt.Sprintf(" — did you mean %q?", best)
	}
	return msg
}

// closest is the name in names nearest to s (Levenshtein distance at most 2, ties by name); "" when none is.
func closest(s string, names []string) string {
	best, bestD := "", 3
	for _, n := range names {
		if n == s || n == "" {
			continue
		}
		if d := levenshtein(s, n); d < bestD || (d == bestD && n < best) {
			best, bestD = n, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// TemplateNames lists, sorted, the templates the theme (with defaults) defines.
func (t *Theme) TemplateNames() []string {
	var out []string
	for _, tpl := range t.root.Templates() {
		if n := tpl.Name(); n != "" && !t.files[n] {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// Trees returns, sorted by name, the parse trees of the templates the theme's own files define: each {{define}} and
// each file's top level. A tree's ParseName is its file ("templates/page.html"); the module defaults the theme does
// not override are left out. For tooling (theme check): the trees must not be changed.
func (t *Theme) Trees() []*parse.Tree {
	var out []*parse.Tree
	for _, tpl := range t.root.Templates() {
		if tpl.Tree != nil && !strings.HasPrefix(tpl.Tree.ParseName, defaultsPrefix) {
			out = append(out, tpl.Tree)
		}
	}
	slices.SortFunc(out, func(a, b *parse.Tree) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// DefaultTrees returns, sorted by name, the parse trees of the module default templates the theme does not
// override (its own definition replaces a default of the same name). For tooling: the trees must not be changed.
func (t *Theme) DefaultTrees() []*parse.Tree {
	var out []*parse.Tree
	for _, tpl := range t.root.Templates() {
		if tpl.Tree != nil && strings.HasPrefix(tpl.Tree.ParseName, defaultsPrefix) {
			out = append(out, tpl.Tree)
		}
	}
	slices.SortFunc(out, func(a, b *parse.Tree) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Execute renders the named template of this theme into w.
func (t *Theme) Execute(w io.Writer, name string, data any) error {
	if tr := currentTrace(); tr != nil {
		return tr.record(name, w, func(w io.Writer) error { return t.root.ExecuteTemplate(w, name, data) })
	}
	return t.root.ExecuteTemplate(w, name, data)
}

// Trace collects, while it is open, what the template executions on the goroutine that opened it did: every
// Execute (the page's and the nested ones of include, cached and theme-bound funcs; not {{template}}) and the
// deprecation warnings met. Dev only: the app opens one per page render. With none open anywhere an execution pays
// one atomic load.
type Trace struct {
	Execs    []Exec
	Warnings []string // deduplicated, in the order met
	gid      uint64
	prev     *Trace // the trace this one hides on the same goroutine
}

// Exec is one template execution: its time includes the nested executions; Sum hashes the output.
type Exec struct {
	Name string
	Dur  time.Duration
	Sum  uint64
}

var (
	traces  sync.Map // goroutine id → *Trace
	tracing atomic.Int32
)

// StartTrace opens a trace on the calling goroutine; Stop closes it.
func StartTrace() *Trace {
	tr := &Trace{gid: goid()}
	if v, ok := traces.Load(tr.gid); ok {
		tr.prev = v.(*Trace)
	}
	traces.Store(tr.gid, tr)
	tracing.Add(1)
	return tr
}

// Stop closes the trace; call it on the goroutine that opened it.
func (tr *Trace) Stop() {
	if tr.prev != nil {
		traces.Store(tr.gid, tr.prev)
	} else {
		traces.Delete(tr.gid)
	}
	tracing.Add(-1)
}

func currentTrace() *Trace {
	if tracing.Load() == 0 {
		return nil
	}
	if v, ok := traces.Load(goid()); ok {
		return v.(*Trace)
	}
	return nil
}

// record runs exec, writing to w, and notes its time and output.
func (tr *Trace) record(name string, w io.Writer, exec func(io.Writer) error) error {
	h := fnv.New64a()
	start := time.Now()
	err := exec(io.MultiWriter(w, h))
	tr.Execs = append(tr.Execs, Exec{Name: name, Dur: time.Since(start), Sum: h.Sum64()})
	return err
}

func (tr *Trace) warn(msg string) {
	if !slices.Contains(tr.Warnings, msg) {
		tr.Warnings = append(tr.Warnings, msg)
	}
}

// goid is the calling goroutine's id, read from its stack header ("goroutine 12 [running]:").
func goid() uint64 {
	var buf [64]byte
	b := bytes.TrimPrefix(buf[:runtime.Stack(buf[:], false)], []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	n, _ := strconv.ParseUint(string(b), 10, 64)
	return n
}

// Has reports whether the theme (with defaults) defines the template.
func (t *Theme) Has(name string) bool {
	return t.root.Lookup(name) != nil
}

// First returns the first of names the theme (with defaults) defines. A deprecated name (see Alias) the
// theme does not define itself stands for the template that replaced it, which is what First returns.
func (t *Theme) First(names ...string) (string, bool) {
	for _, n := range names {
		if r, ok := t.resolve(n); ok {
			return r, true
		}
	}
	return "", false
}

// Warn logs msg once per theme and key.
func (t *Theme) Warn(key, msg string) { t.warnOnce(key, msg) }

func assetURL(p string) string {
	return assetPrefix + strings.TrimPrefix(path.Clean("/"+p), "/")
}

// noDirFS hides directories so http.FileServer cannot list them (they answer 404).
type noDirFS struct{ fs.FS }

func (n noDirFS) Open(name string) (fs.File, error) {
	f, err := n.FS.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.IsDir() {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}
