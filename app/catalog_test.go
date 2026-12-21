package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"openholm.com/core/catalog"
	"openholm.com/core/config"
	"openholm.com/core/db"
	"openholm.com/core/module"
	"openholm.com/core/themekit"
)

const fixtureAIDoc = `---
fits: [test-fixture]
industries: [any]
setup: S
---
## For the client
A fixture module for the catalog tests.

## Gives
- One public route.

## Limits
- Nothing real.

## Extension points
- none
`

// fixtureMod is described (ai.md) and provides a block, like blocks does for other modules.
type fixtureMod struct{}

func (fixtureMod) Info() module.Info {
	return module.Info{Name: "fixture", Version: "0.2.0", Description: "Catalog fixture module"}
}

func (fixtureMod) Register(r module.Registrar) error {
	r.Permission(module.Permission{ID: "fixture.edit", Label: "Edit fixtures", Group: "Fixture"})
	r.PublicRoute("GET", "/fixture", func(http.ResponseWriter, *http.Request) {})
	r.Settings(module.SettingsGroup{ID: "fixture", Label: "Fixture", Perm: "fixture.edit",
		Schema: json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}}}`)})
	r.Command("fixture run", "do nothing", func(context.Context, []string) error { return nil })
	return nil
}

func (fixtureMod) AIDoc() []byte { return []byte(fixtureAIDoc) }

func (fixtureMod) Provided() []module.Provided {
	return []module.Provided{{Kind: "block", Name: "fixture-card", Label: "Card", Owner: "fixture",
		Schema: json.RawMessage(`{"type":"object"}`)}}
}

// plainMod has no ai.md.
type plainMod struct{}

func (plainMod) Info() module.Info               { return module.Info{Name: "plain", Version: "0.1.0"} }
func (plainMod) Register(module.Registrar) error { return nil }

func catalogTheme(id string) module.Theme { return themekit.Dir("testdata/themes/" + id) }

// catalogApp builds an App (not migrated) over parts in a fresh data dir, with a fixed clock.
func catalogApp(t *testing.T, parts ...module.Module) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a, err := New(context.Background(), cfg, parts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	var stdout, stderr bytes.Buffer
	a.stdout, a.stderr = &stdout, &stderr
	a.now = func() time.Time { return time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC) }
	return a, &stdout, &stderr
}

func findPart(t *testing.T, parts []catalog.Part, name string) catalog.Part {
	t.Helper()
	for _, p := range parts {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no part %q", name)
	return catalog.Part{}
}

func schemaNames(in []catalog.Schema) []string {
	var out []string
	for _, s := range in {
		out = append(out, s.Name)
	}
	return out
}

func TestCatalogFacts(t *testing.T) {
	a, _, _ := catalogApp(t, fixtureMod{}, plainMod{}, catalogTheme("cat"))
	c := a.Catalog(a.now())

	if c.Generated != "2026-12-05 10:30" {
		t.Errorf("Generated = %q", c.Generated)
	}
	if c.Core.Name != "core" || c.Core.Doc == nil || len(c.Core.Problems) > 0 {
		t.Errorf("core part = %+v", c.Core)
	}
	if !slices.IsSortedFunc(c.Modules, func(x, y catalog.Part) int { return strings.Compare(x.Name, y.Name) }) ||
		!slices.IsSortedFunc(c.Themes, func(x, y catalog.Part) int { return strings.Compare(x.Name, y.Name) }) {
		t.Error("modules or themes not sorted by name")
	}

	p := findPart(t, c.Modules, "fixture")
	if p.Version != "0.2.0" || p.Description != "Catalog fixture module" || p.Doc == nil {
		t.Errorf("fixture part = %+v", p)
	}
	f := p.Facts
	if !slices.Contains(f.Permissions, "fixture.edit") {
		t.Errorf("permissions = %v", f.Permissions)
	}
	if !slices.Contains(f.Routes, "GET /fixture") {
		t.Errorf("routes = %v", f.Routes)
	}
	if !slices.Contains(schemaNames(f.Settings), "fixture") {
		t.Errorf("settings = %v", schemaNames(f.Settings))
	}
	if !slices.Contains(f.Commands, "fixture run") {
		t.Errorf("commands = %v", f.Commands)
	}
	if len(f.Blocks) != 1 || f.Blocks[0].Name != "fixture-card" || f.Blocks[0].Label != "Card" {
		t.Errorf("blocks = %+v", f.Blocks)
	}

	plain := findPart(t, c.Modules, "plain")
	if plain.Doc != nil || !slices.Equal(plain.Problems, []string{"no ai.md"}) {
		t.Errorf("plain part = %+v", plain)
	}
	// Core permissions belong to the core, not to a module.
	if slices.Contains(p.Facts.Permissions, "users.manage") || !slices.Contains(c.Core.Facts.Permissions, "users.manage") {
		t.Errorf("users.manage: core %v, fixture %v", c.Core.Facts.Permissions, p.Facts.Permissions)
	}
}

func TestCatalogThemeFacts(t *testing.T) {
	a, _, _ := catalogApp(t, fixtureMod{}, catalogTheme("cat"))
	c := a.Catalog(a.now())

	p := findPart(t, c.Themes, "cat")
	if p.Version != "0.1.0" || p.Description != "Catalog fixture theme" {
		t.Errorf("cat part = %+v", p)
	}
	if p.Doc == nil || p.Doc.Character != "plain test fixture" {
		t.Errorf("cat doc = %+v, problems %v", p.Doc, p.Problems)
	}
	f := p.Facts
	if !slices.Equal(f.MenuSlots, []string{"header", "footer"}) {
		t.Errorf("menu slots = %v", f.MenuSlots)
	}
	if len(f.Starters) != 1 || f.Starters[0].ID != "landing" || f.Starters[0].Type != "pages.page" ||
		!slices.Equal(f.Starters[0].Blocks, []string{"hero", "fixture-card"}) {
		t.Errorf("starters = %+v", f.Starters)
	}
	// modules/ files and blocks/<type>.html without a schema (an override of a module block) are module templates;
	// blocks/cat-note.html has a schema, so it is the theme's own block.
	if !slices.Equal(f.ModuleTemplates, []string{"blocks/fixture-card.html", "modules/fixture/card.html"}) {
		t.Errorf("module templates = %v", f.ModuleTemplates)
	}
	if len(f.Blocks) != 1 || f.Blocks[0].Name != "cat-note" || f.Blocks[0].Label != "Note" {
		t.Errorf("blocks = %+v", f.Blocks)
	}
	if f.Presets["card"] != "fill 800x500 webp q80" {
		t.Errorf("presets = %v", f.Presets)
	}
	if len(f.Settings) != 1 || len(f.Settings[0].Schema) == 0 {
		t.Errorf("settings = %+v", f.Settings)
	}
	// The core's default theme is in every build.
	if d := findPart(t, c.Themes, "default"); d.Doc == nil {
		t.Errorf("default theme: no doc, problems %v", d.Problems)
	}
}

func TestCatalogStrictListsAllProblems(t *testing.T) {
	a, stdout, stderr := catalogApp(t, plainMod{}, catalogTheme("catbad"))
	out := t.TempDir()
	md, js := filepath.Join(out, "catalog.md"), filepath.Join(out, "catalog.json")

	err := a.RunCommand(context.Background(), []string{"catalog", "--strict", "--md", md, "--json", js})
	if err == nil || err.Error() != "catalog: 3 problems" {
		t.Fatalf("err = %v, want catalog: 3 problems", err)
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("stderr has %d lines, want 3:\n%s", len(lines), stderr)
	}
	var plain, bad int
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "plain: "):
			plain++
		case strings.HasPrefix(l, "catbad: "):
			bad++
		}
	}
	if plain != 1 || bad != 2 {
		t.Errorf("stderr:\n%s", stderr)
	}
	for _, p := range []string{md, js} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s written in strict mode with problems (err %v)", p, err)
		}
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestCatalogLenient(t *testing.T) {
	a, stdout, stderr := catalogApp(t, plainMod{}, catalogTheme("catbad"))

	if err := a.RunCommand(context.Background(), []string{"catalog"}); err != nil {
		t.Fatal(err)
	}
	md := stdout.String()
	if !strings.HasPrefix(md, "# openholm catalog\n") {
		t.Errorf("stdout is not the Markdown catalog:\n%s", md)
	}
	if n := strings.Count(md, "_no description_"); n != 2 {
		t.Errorf("_no description_ appears %d times, want 2", n)
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("stderr has %d lines, want 2:\n%s", len(lines), stderr)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "warning: catbad: ") {
			t.Errorf("stderr line %q", l)
		}
	}
}

func TestCatalogWritesFiles(t *testing.T) {
	a, stdout, _ := catalogApp(t, fixtureMod{}, catalogTheme("cat"))
	out := t.TempDir()
	md, js := filepath.Join(out, "catalog.md"), filepath.Join(out, "catalog.json")

	if err := a.RunCommand(context.Background(), []string{"catalog", "--strict", "--md", md, "--json", js}); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing when files are given", stdout)
	}
	rawMD, err := os.ReadFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawMD), "### fixture 0.2.0") {
		t.Errorf("Markdown has no fixture part:\n%s", rawMD)
	}
	rawJS, err := os.ReadFile(js)
	if err != nil {
		t.Fatal(err)
	}
	var c catalog.Catalog
	if err := json.Unmarshal(rawJS, &c); err != nil {
		t.Fatal(err)
	}
	if c.Generated != "2026-12-05 10:30" || len(c.Modules) != 1 || c.Modules[0].Name != "fixture" {
		t.Errorf("JSON catalog = %+v", c)
	}
}

// gooseRows counts the rows of every migration version table.
func gooseRows(t *testing.T, a *App) int {
	t.Helper()
	ctx := context.Background()
	tables, err := db.Tables(ctx, a.db, "openholm_migrations_")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) == 0 {
		t.Fatal("no migration tables")
	}
	total := 0
	for _, tb := range tables {
		var n int
		if err := a.db.QueryRowContext(ctx, "SELECT count(*) FROM "+tb).Scan(&n); err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

func TestCatalogReadOnly(t *testing.T) {
	ctx := context.Background()
	a, _, _ := catalogApp(t, fixtureMod{}, catalogTheme("cat"))
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	before := gooseRows(t, a)

	if err := a.RunCommand(ctx, []string{"catalog", "--md", filepath.Join(t.TempDir(), "c.md")}); err != nil {
		t.Fatal(err)
	}

	if after := gooseRows(t, a); after != before {
		t.Errorf("migration rows %d → %d", before, after)
	}
	if n := flushRows(t, a); n != 0 {
		t.Errorf("catalog appended %d flush rows", n)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, lockFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock file left (err %v)", err)
	}
	if a.lock != nil {
		t.Error("lock still held")
	}
}

// The catalog runs on a data dir nothing migrated: it reads no site data.
func TestCatalogUnmigrated(t *testing.T) {
	a, stdout, _ := catalogApp(t, fixtureMod{}, catalogTheme("cat"))
	if err := a.RunCommand(context.Background(), []string{"catalog", "--strict"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "### cat 0.1.0") {
		t.Errorf("stdout:\n%s", stdout)
	}
	tables, err := db.Tables(context.Background(), a.db, "openholm_migrations_")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 0 {
		t.Errorf("migration tables after catalog: %v, want none", tables)
	}
}

func TestCoreDocsParse(t *testing.T) {
	if _, problems := catalog.Parse(catalog.CoreDoc, catalog.KindModule); len(problems) > 0 {
		t.Errorf("core.ai.md: %v", problems)
	}
	raw, err := fs.ReadFile(coreDefault().Files(), "ai.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, problems := catalog.Parse(raw, catalog.KindTheme); len(problems) > 0 {
		t.Errorf("themes/default/ai.md: %v", problems)
	}
}
