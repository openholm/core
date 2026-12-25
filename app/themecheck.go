package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"html/template"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/mod/semver"

	"openholm.com/core/formschema"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// Theme check reads the compiled themes of the build as the start loaded them: a theme that does not
// load (a template parse error, a bad manifest) has already stopped the start with its own file:line. What a load
// accepts but a theme must not do is reported here, one finding per place.

// finding is one result of theme check, at a place in the theme's files.
type finding struct {
	file string // theme-relative, slash-separated
	line int
	msg  string
	warn bool
}

func (f finding) String() string {
	if f.warn {
		return fmt.Sprintf("%s:%d: warning: %s", f.file, f.line, f.msg)
	}
	return fmt.Sprintf("%s:%d: %s", f.file, f.line, f.msg)
}

// themeCheck runs "theme check [<theme>|--all]": the findings of each theme, then one summary line per theme. Any
// error fails the command; warnings do not. It needs no data: no lock, no migration.
func (a *App) themeCheck(_ context.Context, args []string) error {
	flags := flag.NewFlagSet("theme check", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	all := flags.Bool("all", false, "check every theme of the build (the default)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	ids := slices.Sorted(maps.Keys(a.themeParts))
	switch {
	case flags.NArg() > 1 || (*all && flags.NArg() > 0):
		return errors.New("theme check: usage: theme check [<theme>|--all]")
	case flags.NArg() == 1:
		id := flags.Arg(0)
		if a.themeParts[id] == nil {
			return fmt.Errorf("theme %q is %w", id, site.ErrUnknownTheme)
		}
		ids = []string{id}
	}
	total := 0
	for _, id := range ids {
		errs, warns := 0, 0
		for _, f := range a.checkTheme(id) {
			fmt.Fprintln(a.stdout, f)
			if f.warn {
				warns++
			} else {
				errs++
			}
		}
		var sum []string
		if errs > 0 {
			sum = append(sum, count(errs, "error"))
		}
		if warns > 0 {
			sum = append(sum, count(warns, "warning"))
		}
		if len(sum) == 0 {
			sum = []string{"ok"}
		}
		fmt.Fprintf(a.stdout, "theme %q: %s\n", id, strings.Join(sum, ", "))
		total += errs
	}
	if total > 0 {
		return fmt.Errorf("theme check: %s", count(total, "error"))
	}
	return nil
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// checker collects the findings of one theme.
type checker struct {
	a    *App
	id   string
	part module.Theme
	th   *theme.Theme
	reg  *themeRegistrar
	out  []finding
}

func (c *checker) errorf(file string, line int, format string, args ...any) {
	c.out = append(c.out, finding{file: file, line: max(line, 1), msg: fmt.Sprintf(format, args...)})
}

func (c *checker) warnf(file string, line int, format string, args ...any) {
	c.out = append(c.out, finding{file: file, line: max(line, 1), msg: fmt.Sprintf(format, args...), warn: true})
}

// checkTheme checks theme id of the build; the findings come sorted by file and line.
func (a *App) checkTheme(id string) []finding {
	c := &checker{a: a, id: id, part: a.themeParts[id], th: a.themes()[id], reg: a.themeRegs[id]}
	c.manifest()
	c.templates()
	c.blocks()
	c.starters()
	c.patterns()
	c.supports()
	c.fields()
	c.widgets()
	c.goImports()
	c.rawMarkup()
	if c.th.Dir == c.part.SourceDir() {
		for _, f := range notEmbedded(c.part) {
			c.errorf(f, 1, "%s", notEmbeddedMsg)
		}
	}
	slices.SortFunc(c.out, func(x, y finding) int {
		return cmp.Or(strings.Compare(x.file, y.file), cmp.Compare(x.line, y.line), strings.Compare(x.msg, y.msg),
			cmp.Compare(btoi(x.warn), btoi(y.warn)))
	})
	return slices.Compact(c.out)
}

// Finding is one result of theme check: a place in the theme's files (File theme-relative, slash-separated; a module
// default template is "module/<file>") and what is wrong there. Warn: a warning, not an error.
type Finding struct {
	File string
	Line int
	Msg  string
	Warn bool
}

// String is the line theme check prints.
func (f Finding) String() string {
	return finding{file: f.File, line: f.Line, msg: f.Msg, warn: f.Warn}.String()
}

// ThemeFindings returns what theme check finds in theme id of the build, sorted by file and line; an error for a
// theme the build does not have. Theme tests call it through package themetest.
func (a *App) ThemeFindings(id string) ([]Finding, error) {
	if _, ok := a.themes()[id]; !ok {
		return nil, fmt.Errorf("theme %q is not in the build", id)
	}
	var out []Finding
	for _, f := range a.checkTheme(id) {
		out = append(out, Finding{File: f.file, Line: f.line, Msg: f.msg, Warn: f.warn})
	}
	return out, nil
}

// logFieldFindings logs the field findings of every theme of the build in dev: an error as ERROR, a
// warning as WARN. Serving goes on: a misspelled field must not stop the dev loop. Outside dev it does nothing
// (make deploy runs theme check).
func (a *App) logFieldFindings() {
	if a.dev == nil {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(a.themes())) {
		c := &checker{a: a, id: id, part: a.themeParts[id], th: a.themes()[id], reg: a.themeRegs[id]}
		c.fields()
		for _, f := range c.out {
			msg := "theme fields: " + finding{file: f.file, line: f.line, msg: f.msg}.String()
			if f.warn {
				slog.Warn(msg, "theme", id)
			} else {
				slog.Error(msg, "theme", id)
			}
		}
	}
}

const notEmbeddedMsg = "not embedded: //go:embed * leaves out names starting with _ or ."

// notEmbedded lists the files of part's source dir that its Files() lacks, tests left out: dev and theme check read
// the source dir, production reads Files(), so such a file works in dev and fails in production.
func notEmbedded(part module.Theme) []string {
	src := part.SourceDir()
	if src == "" {
		return nil
	}
	var out []string
	fs.WalkDir(os.DirFS(src), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case d.IsDir():
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		case strings.HasSuffix(p, "_test.go") || d.Name() == ".DS_Store":
			return nil
		}
		if _, err := fs.Stat(part.Files(), p); err != nil {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// read reads a file of the theme as it was loaded.
func (c *checker) read(name string) []byte {
	raw, _ := fs.ReadFile(os.DirFS(c.th.Dir), name)
	return raw
}

// manifestFields are the fields theme.json may have (theme.Manifest).
var manifestFields = []string{"id", "name", "version", "description", "requires", "optional", "settings", "menus",
	"presets", "preload", "supports"}

// manifest checks theme.json beyond what the load refuses: the load already parsed the menus, presets and settings
// schema, and the start checked requires/optional against the build.
func (c *checker) manifest() {
	const file = "theme.json"
	m := c.th.Manifest
	keys := keyLines(c.read(file))
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if !slices.Contains(manifestFields, k) {
			c.warnf(file, keys[k], "unknown field %q", k)
		}
	}
	if strings.TrimSpace(m.Name) == "" {
		c.errorf(file, keys["name"], `"name" is missing`)
	}
	switch {
	case m.Version == "":
		c.errorf(file, keys["version"], `"version" is missing`)
	case semver.Canonical("v"+m.Version) != "v"+m.Version:
		c.errorf(file, keys["version"], "version %q is not MAJOR.MINOR.PATCH", m.Version)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Optional)) {
		if _, req := m.Requires.Modules[name]; req {
			c.warnf(file, keys["optional"], "module %q is both required and optional", name)
		}
	}
	for _, err := range checkRequires(c.id, m, c.a.versions) {
		c.errorf(file, keys["requires"], "%s", strings.TrimPrefix(err.Error(), fmt.Sprintf("theme %q: ", c.id)))
	}
}

// templates walks the parse trees of the theme's templates: the module funcs they call (and where), the deprecated
// funcs, and the literal keys of .T, which every language file of the theme must have.
func (c *checker) templates() {
	deprecated := map[string]regDeprecated{}
	for _, d := range c.a.deprecated {
		deprecated[d.old] = d
	}
	locales := c.th.Locales()
	m := c.th.Manifest
	modTemplates := c.moduleTemplates()
	for _, tree := range c.th.Trees() {
		file := tree.ParseName
		folder := "" // the module of modules/<module>/, loaded only when that module is in the build
		if rest, ok := strings.CutPrefix(file, "modules/"); ok {
			folder, _, _ = strings.Cut(rest, "/")
		}
		w := treeWalker{
			fn: func(name string, n parse.Node, guards []string) {
				line := nodeLine(tree, n)
				if d, ok := deprecated[name]; ok {
					c.warnf(file, line, "%q is deprecated since %s, use %q", name, d.since, d.replacement)
				}
				mod, ok := c.a.funcBy[name]
				if !ok || c.reg.names[name] || folder == mod {
					return // the core's, text/template's or the theme's own
				}
				if _, req := m.Requires.Modules[mod]; req {
					return
				}
				if _, opt := m.Optional[mod]; opt {
					// Funcs are resolved at parse time: a build without mod cannot load this file, guard or not.
					c.errorf(file, line, "func %q of optional module %q outside modules/%s/: a build without %q cannot "+
						`load this file; move the template to modules/%s/ and reach it with {{ if .ModuleOn %q }}{{ include … }}{{ end }}`,
						name, mod, mod, mod, mod, mod)
					return
				}
				c.errorf(file, line, "func %q of module %q, which the theme does not require: add it to requires in "+
					"theme.json or move the template to modules/%s/", name, mod, mod)
			},
			include: func(name string, n parse.Node, guards []string) {
				mod := modTemplates[name]
				if mod == "" || mod == folder || slices.Contains(guards, mod) {
					return
				}
				c.warnf(file, nodeLine(tree, n), `include %q of modules/%s/ is outside {{ if .ModuleOn %q }}`, name, mod, mod)
			},
			key: func(key string, n parse.Node) {
				if c.a.isPublicString(key) {
					return // a module's string the theme may override
				}
				for _, loc := range locales {
					if !c.th.HasString(loc, key) {
						c.errorf(file, nodeLine(tree, n), "i18n key %q is missing in i18n/%s.json", key, loc)
					}
				}
			},
			sitePath: func(path string, n parse.Node, lines int) {
				c.warnf(file, nodeLine(tree, n)+lines, "a site path %q in the theme: use a menu slot or a setting", path)
			},
		}
		w.node(tree.Root, nil)
	}
}

// moduleTemplates maps the templates the theme defines under modules/<module>/ to that module, whether the module is
// in the build or not (the files are parsed here without their funcs).
func (c *checker) moduleTemplates() map[string]string {
	out := map[string]string{}
	fsys := os.DirFS(c.th.Dir)
	files, _ := fs.Glob(fsys, "modules/*/*.html")
	for _, file := range files {
		body, err := fs.ReadFile(fsys, file)
		if err != nil {
			continue
		}
		t := parse.New(file)
		t.Mode = parse.SkipFuncCheck
		set := map[string]*parse.Tree{}
		if _, err := t.Parse(string(body), "", "", set); err != nil {
			continue // a module in the build reports it at load; one outside it is not loaded
		}
		mod := strings.Split(file, "/")[1]
		for name := range set {
			if name != file {
				out[name] = mod
			}
		}
	}
	return out
}

// treeWalker visits the func calls of a template and its include calls with a literal name (each with the modules a
// {{ if .ModuleOn "m" }} around them switches on), the literal keys given to .T, and the literal paths of the site
// (sitePath; lines is the line of the path counted from the line of n).
type treeWalker struct {
	fn       func(name string, n parse.Node, guards []string)
	include  func(name string, n parse.Node, guards []string)
	key      func(key string, n parse.Node)
	sitePath func(path string, n parse.Node, lines int)
}

// hrefPath finds a literal site path in template text: href="/x", but not the home href="/" nor one that goes on in
// an action (href="/{{ … }}").
var hrefPath = regexp.MustCompile(`href="(/[^"{]+)"`)

func (w treeWalker) node(n parse.Node, guards []string) {
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, x := range n.Nodes {
			w.node(x, guards)
		}
	case *parse.TextNode:
		for _, m := range hrefPath.FindAllSubmatchIndex(n.Text, -1) {
			w.sitePath(string(n.Text[m[2]:m[3]]), n, bytes.Count(n.Text[:m[0]], []byte("\n")))
		}
	case *parse.ActionNode:
		w.node(n.Pipe, guards)
	case *parse.IfNode:
		w.node(n.Pipe, guards)
		w.node(n.List, append(slices.Clip(guards), moduleGuards(n.Pipe)...))
		w.node(n.ElseList, guards)
	case *parse.RangeNode:
		w.branch(&n.BranchNode, guards)
	case *parse.WithNode:
		w.branch(&n.BranchNode, guards)
	case *parse.TemplateNode:
		w.node(n.Pipe, guards)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		for _, cmd := range n.Cmds {
			w.node(cmd, guards)
		}
	case *parse.CommandNode:
		if key, ok := methodArg(n, "T"); ok {
			w.key(key, n)
		}
		if p := pathArg(n); p != "" {
			w.sitePath(p, n, 0)
		}
		if id, ok := n.Args[0].(*parse.IdentifierNode); ok && id.Ident == "include" && len(n.Args) > 1 {
			if s, ok := n.Args[1].(*parse.StringNode); ok {
				w.include(s.Text, n, guards)
			}
		}
		for _, arg := range n.Args {
			w.node(arg, guards)
		}
	case *parse.ChainNode:
		w.node(n.Node, guards)
	case *parse.IdentifierNode:
		if !strings.HasPrefix(n.Ident, "_html_template_") { // added by html/template's escaper
			w.fn(n.Ident, n, guards)
		}
	}
}

func (w treeWalker) branch(b *parse.BranchNode, guards []string) {
	w.node(b.Pipe, guards)
	w.node(b.List, guards)
	w.node(b.ElseList, guards)
}

// methodArg is the string literal given to method name of the view: `.T "key"`, `$.T "key"`.
func methodArg(cmd *parse.CommandNode, name string) (string, bool) {
	if len(cmd.Args) < 2 {
		return "", false
	}
	var ident []string
	switch n := cmd.Args[0].(type) {
	case *parse.FieldNode:
		ident = n.Ident
	case *parse.VariableNode:
		if len(n.Ident) > 1 {
			ident = n.Ident
		}
	}
	s, ok := cmd.Args[1].(*parse.StringNode)
	if !ok || len(ident) == 0 || ident[len(ident)-1] != name {
		return "", false
	}
	return s.Text, true
}

// pathArg is the literal path given to the conventional theme helper `localePath . "p"` or to the view's
// `.URL .Locale "p"`; "" when there is none or it is the home ("" or "/").
func pathArg(cmd *parse.CommandNode) string {
	if len(cmd.Args) != 3 {
		return ""
	}
	s, ok := cmd.Args[2].(*parse.StringNode)
	if !ok {
		return ""
	}
	var name string
	switch n := cmd.Args[0].(type) {
	case *parse.IdentifierNode:
		if n.Ident == "localePath" {
			name = n.Ident
		}
	case *parse.FieldNode:
		name = n.Ident[len(n.Ident)-1]
	case *parse.VariableNode:
		if len(n.Ident) > 1 {
			name = n.Ident[len(n.Ident)-1]
		}
	}
	if (name != "localePath" && name != "URL") || s.Text == "/" {
		return ""
	}
	return s.Text
}

// moduleGuards are the modules an if pipe tests with .ModuleOn "m", alone or among the operands of and.
func moduleGuards(p *parse.PipeNode) []string {
	if p == nil || len(p.Cmds) != 1 {
		return nil
	}
	cmd := p.Cmds[0]
	if m, ok := methodArg(cmd, "ModuleOn"); ok && len(cmd.Args) == 2 {
		return []string{m}
	}
	var out []string
	if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok && id.Ident == "and" {
		for _, arg := range cmd.Args[1:] {
			if sub, ok := arg.(*parse.PipeNode); ok {
				out = append(out, moduleGuards(sub)...)
			}
		}
	}
	return out
}

// nodeLine is the line of n in its template file; 0 when unknown.
func nodeLine(tree *parse.Tree, n parse.Node) int {
	loc, _ := tree.ErrorContext(n) // "<file>:<line>:<col>"
	loc = loc[:max(strings.LastIndexByte(loc, ':'), 0)]
	line, _ := strconv.Atoi(loc[strings.LastIndexByte(loc, ':')+1:])
	return line
}

// blocks checks the theme blocks: a schema that compiles and a template in blocks/<type>.html for each, no type of
// a module or another theme, and no blocks/<type>.html without a schema unless it overrides a module block.
func (c *checker) blocks() {
	own := c.th.Blocks()
	if len(own) > 0 && !c.a.built["blocks"] {
		c.warnf("blocks/"+own[0].Type+".schema.json", 1,
			`the "blocks" module is not in the build, so the theme's blocks are not used`)
	}
	defined := map[string]string{} // template name → its file
	for _, tree := range c.th.Trees() {
		defined[tree.Name] = tree.ParseName
	}
	modTypes := c.moduleBlockTypes()
	declared := map[string]bool{}
	for _, b := range own {
		declared[b.Type] = true
		file := "blocks/" + b.Type + ".schema.json"
		if _, err := compileSchema(b.Schema); err != nil {
			c.errorf(file, 1, "the schema does not compile: %s", oneLine(err.Error()))
		}
		if html := "blocks/" + b.Type + ".html"; defined["block/"+b.Type] != html {
			c.errorf(file, 1, "no %s: define %q there", html, "block/"+b.Type)
		}
		if modTypes[b.Type] {
			c.errorf(file, 1, "block type %q is also a module block", b.Type)
		}
		for _, other := range slices.Sorted(maps.Keys(c.a.themes())) {
			if other == c.id {
				continue
			}
			for _, ob := range c.a.themes()[other].Blocks() {
				if ob.Type == b.Type {
					c.errorf(file, 1, "block type %q is also a block of theme %q", b.Type, other)
				}
			}
		}
	}
	if modTypes == nil {
		return // no module has blocks: nothing to override
	}
	htmls, _ := fs.Glob(os.DirFS(c.th.Dir), "blocks/*.html")
	for _, html := range htmls {
		typ := strings.TrimSuffix(path.Base(html), ".html")
		if !declared[typ] && !modTypes[typ] {
			c.errorf(html, 1, "no blocks/%s.schema.json, and no module block %q to override", typ, typ)
		}
	}
}

// moduleBlockTypes are the block types the modules define (no theme's); nil when no content type has blocks.
func (c *checker) moduleBlockTypes() map[string]bool {
	var out map[string]bool
	for _, rc := range c.a.collections {
		if rc.def.Blocks == nil {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		for typ := range rc.def.Blocks("") { // a site with no theme sees only the modules' blocks
			out[typ] = true
		}
	}
	return out
}

// starters validates each block of each page starter against the block schemas of a site with the theme.
func (c *checker) starters() {
	for _, s := range c.th.Starters() {
		file := "starters/" + s.ID + ".json"
		raw := c.read(file)
		keys := keyLines(raw)
		def, ok := c.collection(s.Type)
		if !ok {
			if c.a.built["blocks"] {
				c.warnf(file, keys["type"], "content type %q is not in the build, so the starter is never offered", s.Type)
			}
			continue
		}
		if def.Blocks == nil {
			c.errorf(file, keys["type"], "content type %q has no blocks", s.Type)
			continue
		}
		c.blockList(file, raw, s.Blocks, def.Blocks(c.id))
	}
}

// patterns validates each block of each block pattern against the block schemas a site with the theme offers in any
// content type (the modules' and the theme's); a build with no content type with blocks checks none.
func (c *checker) patterns() {
	schemas := map[string]module.BlockSchema{}
	for _, rc := range c.a.collections {
		if rc.def.Blocks != nil {
			maps.Copy(schemas, rc.def.Blocks(c.id))
		}
	}
	if len(schemas) == 0 {
		return // no content type with blocks in the build: no pattern is ever offered
	}
	for _, p := range c.th.Patterns() {
		file := "patterns/" + p.ID + ".json"
		c.blockList(file, c.read(file), p.Blocks, schemas)
	}
}

// blockList validates blocks, the "blocks" array of file (raw), against schemas: each block's type must be one of
// them and its data valid.
func (c *checker) blockList(file string, raw []byte, blocks json.RawMessage, schemas map[string]module.BlockSchema) {
	keys := keyLines(raw)
	var bs []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(blocks, &bs); err != nil {
		c.errorf(file, keys["blocks"], "blocks: %v", err)
		return
	}
	lines := elemLines(raw, "blocks")
	for i, b := range bs {
		line := keys["blocks"]
		if i < len(lines) {
			line = lines[i]
		}
		bad := func(format string, args ...any) {
			c.errorf(file, line, "block %d (%s): %s", i, b.Type, fmt.Sprintf(format, args...))
		}
		bsch, ok := schemas[b.Type]
		if !ok {
			bad("no block type %q on a site with theme %q", b.Type, c.id)
			continue
		}
		sch, err := compileSchema(bsch.Schema)
		if err != nil {
			continue // the block's own problem, reported where it is defined
		}
		if len(b.Data) == 0 {
			bad("data is required")
			continue
		}
		data, err := jsonschema.UnmarshalJSON(bytes.NewReader(b.Data))
		if err != nil {
			bad("data is not valid JSON: %v", err)
			continue
		}
		if err := sch.Validate(data); err != nil {
			bad("%s", oneLine(err.Error()))
		}
	}
}

// supports reports the problems of the theme's supports (supportsFindings) at their lines.
func (c *checker) supports() {
	keys := keyLines(c.read("theme.json"))
	for _, f := range c.a.supportsFindings(c.id) {
		line := keys["supports"]
		if f.file != "theme.json" {
			raw := c.read(f.file)
			line = keyLines(raw)["blocks"]
			if lines := elemLines(raw, "blocks"); f.block >= 0 && f.block < len(lines) {
				line = lines[f.block]
			}
		}
		if f.warn {
			c.warnf(f.file, line, "%s", f.msg)
		} else {
			c.errorf(f.file, line, "%s", f.msg)
		}
	}
}

// fields reports the template reads of block data and entry fields the schemas do not have (errors), and the
// fields the editor offers that nothing renders (warnings): no template of the theme, no module default it does not
// override, no Go code of the theme.
func (c *checker) fields() {
	sup := c.a.themeSupports[c.id]
	own := map[string]bool{}
	blocks := map[string]module.BlockSchema{}
	for _, b := range c.th.Blocks() { // the theme's own, also without the blocks module in the build
		own[b.Type] = true
		if _, err := compileSchema(b.Schema); err == nil {
			blocks[b.Type] = module.BlockSchema{Schema: b.Schema, Prepared: c.reg != nil && c.reg.prepare[b.Type] != nil}
		}
	}
	types := map[string]json.RawMessage{}
	titles := map[string]string{}
	for _, rc := range c.a.collections {
		if len(rc.def.Fields) > 0 {
			types[rc.def.Type] = rc.def.Fields
			titles[rc.def.Type] = rc.def.TitleField
		}
		if rc.def.Blocks == nil {
			continue
		}
		for typ, b := range rc.def.Blocks(c.id) {
			if !own[typ] && module.BlockSupported(sup, typ) {
				if _, err := compileSchema(b.Schema); err == nil { // blocks() reports one that does not compile
					blocks[typ] = b
				}
			}
		}
	}
	fa := analyzeFields(c.th, blocks, types)
	for _, e := range fa.errors {
		c.errorf(e.file, e.line, "%s", e.msg)
	}
	goKeys := goFieldKeys(c.part.Files())
	supLine := keyLines(c.read("theme.json"))["supports"]
	unread := func(owner string, node *schemaNode, hidden []string, keep string) []string {
		var out []string
		for _, name := range slices.Sorted(maps.Keys(node.props)) {
			if node.required[name] || node.always[name] || name == keep || slices.Contains(hidden, name) ||
				goKeys[name] || fa.reads[fieldRead{owner, name}] {
				continue
			}
			out = append(out, name)
		}
		return out
	}
	for _, typ := range slices.Sorted(maps.Keys(blocks)) {
		b := blocks[typ]
		if b.Prepared {
			continue // the prepare step reads the stored fields
		}
		file, line := "theme.json", supLine
		if own[typ] {
			file, line = "blocks/"+typ+".schema.json", 1
		}
		for _, name := range unread("block:"+typ, parseSchemaNode(b.Schema), module.UnusedBlockFields(sup, typ, b.Schema), "") {
			c.warnf(file, line, "block %s: field %q is offered in the editor but nothing renders it", typ, name)
		}
	}
	if sup == nil {
		return
	}
	for _, typ := range slices.Sorted(maps.Keys(sup.Types)) {
		raw, ok := types[typ]
		if !ok {
			continue // supports() reports a type that is not in the build
		}
		hidden := module.UnusedTypeFields(sup, typ, raw, titles[typ])
		for _, name := range unread("type:"+typ, parseSchemaNode(raw), hidden, titles[typ]) {
			c.warnf("theme.json", supLine, "type %s: field %q is offered in the editor but nothing renders it", typ, name)
		}
	}
}

func (c *checker) collection(typ string) (module.CollectionDef, bool) {
	for _, rc := range c.a.collections {
		if rc.def.Type == typ {
			return rc.def, true
		}
	}
	return module.CollectionDef{}, false
}

// compileSchema compiles a block data schema the way the blocks module does.
func compileSchema(raw json.RawMessage) (*formschema.Schema, error) {
	return formschema.Compile("block", raw)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// goImports checks the imports of the theme's Go files (tests left out: they are not compiled into the theme)
// against the allow-list. A theme with no Go source in Files() is warned: what its Go code imports went unseen.
func (c *checker) goImports() {
	files := c.part.Files()
	sources := 0
	err := fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		sources++
		src, err := fs.ReadFile(files, p)
		if err != nil {
			c.errorf(p, 1, "%v", err)
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, src, parser.ImportsOnly)
		if err != nil {
			var list scanner.ErrorList
			if errors.As(err, &list) && len(list) > 0 {
				c.errorf(p, list[0].Pos.Line, "%s", list[0].Msg)
			} else {
				c.errorf(p, 1, "%v", err)
			}
			return nil
		}
		for _, imp := range f.Imports {
			ip, _ := strconv.Unquote(imp.Path.Value)
			if !importAllowed(ip) {
				c.errorf(p, fset.Position(imp.Path.Pos()).Line, "import %q is not allowed in a theme", ip)
			}
		}
		return nil
	})
	if err != nil {
		c.errorf(".", 1, "read the theme's Go files: %v", err)
	}
	if sources == 0 {
		c.warnf("theme.json", 1, "no Go sources embedded — use //go:embed * so theme check can scan imports")
	}
}

// deniedImports are the standard library packages (and their subpackages) a theme may not import: no network,
// files, environment, processes, databases, profiling or memory tricks. net/url is allowed.
var deniedImports = []string{"net", "os", "io/ioutil", "path/filepath", "database", "syscall", "unsafe", "plugin",
	"runtime/cgo", "debug", "C",
	// They reach the network, files, processes or the default mux by themselves.
	"crypto/tls", "log/syslog", "expvar", "runtime/pprof", "runtime/debug", "go/build"}

// importAllowed reports whether a theme may import package p: the standard library minus deniedImports, the core's
// module, theme and themekit, and openholm.com/modules.
func importAllowed(p string) bool {
	switch p {
	case "openholm.com/core/module", "openholm.com/core/theme",
		"openholm.com/core/themekit", "net/url":
		return true
	}
	if strings.HasPrefix(p, "openholm.com/modules/") {
		return true
	}
	if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") {
		return false // outside the standard library
	}
	for _, d := range deniedImports {
		if p == d || strings.HasPrefix(p, d+"/") {
			return false
		}
	}
	return true
}

// rawTypes are the html/template types whose content is not escaped.
var rawTypes = []reflect.Type{reflect.TypeFor[template.HTML](), reflect.TypeFor[template.HTMLAttr](),
	reflect.TypeFor[template.JS](), reflect.TypeFor[template.JSStr](), reflect.TypeFor[template.CSS](),
	reflect.TypeFor[template.URL](), reflect.TypeFor[template.Srcset]()}

// rawMarkup refuses a func of the theme's own Go code whose result is not escaped by html/template: raw markup
// comes only from the modules' block and inline renderers, for security.
func (c *checker) rawMarkup() {
	funcs := maps.Clone(c.reg.funcs)
	for _, build := range c.reg.bound {
		maps.Copy(funcs, build(probeHandle{}))
	}
	for _, name := range slices.Sorted(maps.Keys(funcs)) {
		v := reflect.ValueOf(funcs[name])
		if v.Kind() != reflect.Func || v.Type().NumOut() == 0 {
			continue
		}
		out := v.Type().Out(0)
		raw := rawIn(out, map[reflect.Type]bool{})
		if raw == nil {
			continue
		}
		what := raw.String()
		if raw != out {
			what = fmt.Sprintf("%s, which holds %s", out, raw)
		}
		file, line := c.funcPlace(v)
		c.errorf(file, line, "func %q returns %s: a theme must not make raw markup (module renderers do)", name, what)
	}
}

// rawIn is the first of rawTypes that t is or holds: through pointers, struct fields and the elements (and keys) of
// slices, arrays, maps and channels. An interface holds nothing as far as the type says.
func rawIn(t reflect.Type, seen map[reflect.Type]bool) reflect.Type {
	if slices.Contains(rawTypes, t) {
		return t
	}
	if seen[t] {
		return nil
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
		return rawIn(t.Elem(), seen)
	case reflect.Map:
		if r := rawIn(t.Key(), seen); r != nil {
			return r
		}
		return rawIn(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if r := rawIn(t.Field(i).Type, seen); r != nil {
				return r
			}
		}
	}
	return nil
}

// funcPlace is where func v is declared: relative to the theme's source dir when it is under it.
func (c *checker) funcPlace(v reflect.Value) (string, int) {
	f := runtime.FuncForPC(v.Pointer())
	if f == nil {
		return "theme.json", 1
	}
	file, line := f.FileLine(f.Entry())
	if src := c.part.SourceDir(); src != "" {
		if rel, err := filepath.Rel(src, file); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), line
		}
	}
	return file, line
}

// keyLines are the lines of the top-level keys of a JSON object (first occurrence); nil when raw is no object.
func keyLines(raw []byte) map[string]int {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	out := map[string]int{}
	for dec.More() {
		at := lineAt(raw, dec.InputOffset())
		tok, err := dec.Token()
		var skip json.RawMessage
		if err != nil || dec.Decode(&skip) != nil {
			return out
		}
		if k, ok := tok.(string); ok {
			if _, seen := out[k]; !seen {
				out[k] = at
			}
		}
	}
	return out
}

// elemLines are the lines of the elements of the array at top-level key of a JSON object.
func elemLines(raw []byte, key string) []int {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		if tok != key {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return nil
			}
			continue
		}
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			return nil
		}
		var out []int
		for dec.More() {
			at := lineAt(raw, dec.InputOffset())
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return out
			}
			out = append(out, at)
		}
		return out
	}
	return nil
}

// lineAt is the line of the first byte at or after off that is not white space or a comma.
func lineAt(raw []byte, off int64) int {
	i := int(min(off, int64(len(raw))))
	for i < len(raw) && strings.IndexByte(" \t\r\n,", raw[i]) >= 0 {
		i++
	}
	return 1 + bytes.Count(raw[:i], []byte("\n"))
}
