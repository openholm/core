package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openholm.com/core/themekit"
)

// copyDir is a themes dir inside a Go module, as the CLI expects.
func copyDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/site\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "themes")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func themeID(t *testing.T, dir string) string {
	t.Helper()
	var m struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, "theme.json"))), &m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func TestThemeCopyRewrites(t *testing.T) {
	a := newBareApp(t)
	var out strings.Builder
	a.stdout = &out
	ctx := context.Background()

	// Copy default to themes/default: package defaulttheme, id unchanged.
	dir := filepath.Join(copyDir(t), "default")
	if err := a.RunCommand(ctx, []string{"theme", "copy", "default", dir}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "theme.go")); !strings.Contains(got, "\npackage defaulttheme\n") {
		t.Errorf("theme.go lacks package defaulttheme:\n%s", got)
	}
	if id := themeID(t, dir); id != "default" {
		t.Errorf("id = %q, want default", id)
	}
	for _, f := range []string{"templates/layout.html", "starters/landing.json", "assets/css/site.css", "modules/blocks/hero.html"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("copy lacks %s: %v", f, err)
		}
	}
	if want := "import defaulttheme \"example.com/site/themes/default\"\ndefaulttheme.New()\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}

	// --id renames the theme in theme.json only (flags may come after the arguments).
	out.Reset()
	dir = filepath.Join(copyDir(t), "site")
	if err := a.RunCommand(ctx, []string{"theme", "copy", "default", dir, "--id", "site"}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "theme.go")); !strings.Contains(got, "\npackage site\n") {
		t.Errorf("theme.go = %s", got)
	}
	if id := themeID(t, dir); id != "site" {
		t.Errorf("id = %q, want site", id)
	}
	raw := readFile(t, filepath.Join(dir, "theme.json"))
	if !strings.Contains(raw, `"name":"Default (copy)"`) || !strings.Contains(raw, `"version":"0.3.3"`) {
		t.Errorf("theme.json: want the name marked as a copy and the other fields kept: %s", raw)
	}
	if want := "import site \"example.com/site/themes/site\"\nsite.New()\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
}

func TestThemeCopyLeavesOutTests(t *testing.T) {
	a := newBareApp(t, testTheme(t, "x", map[string]string{
		"theme.go":      "package x\n\nfunc New() {}\n",
		"theme_test.go": "package x\n",
		"sub/a_test.go": "package sub\n",
		"sub/a.go":      "package sub\n",
	}))
	dir := filepath.Join(copyDir(t), "x")
	if err := a.RunCommand(context.Background(), []string{"theme", "copy", "x", dir}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"theme_test.go", "sub/a_test.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s was copied", f)
		}
	}
	if got := readFile(t, filepath.Join(dir, "sub/a.go")); got != "package x\n" {
		t.Errorf("sub/a.go = %q: every package line takes the new name", got)
	}
}

func TestThemeCopyRefusesNonEmpty(t *testing.T) {
	a := newBareApp(t)
	dir := filepath.Join(copyDir(t), "default")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "mine.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := a.RunCommand(context.Background(), []string{"theme", "copy", "default", dir})
	if err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "theme.json")); err == nil {
		t.Error("files were written into a non-empty dir")
	}
	// An empty dir is fine.
	if err := os.Remove(keep); err != nil {
		t.Fatal(err)
	}
	if err := a.RunCommand(context.Background(), []string{"theme", "copy", "default", dir}); err != nil {
		t.Fatal(err)
	}
}

func TestThemeCopyErrors(t *testing.T) {
	a := newBareApp(t)
	ctx := context.Background()
	dir := filepath.Join(copyDir(t), "d")
	for name, args := range map[string][]string{
		"unknown theme": {"theme", "copy", "nope", dir},
		"no dir":        {"theme", "copy", "default"},
		"bad id":        {"theme", "copy", "default", dir, "--id", "Bad Id"},
		"no go.mod":     {"theme", "copy", "default", filepath.Join(t.TempDir(), "d")},
	} {
		if err := a.RunCommand(ctx, args); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a failed copy left its dir behind")
	}
}

func TestThemeCopyRenamesOwnBlockTypes(t *testing.T) {
	withoutCoreDefault(t)
	acme := goTheme(t, "acme", map[string]string{
		"theme.go":                    "package acme\n\nfunc register() { prepare(\"acme-box\") }\n",
		"blocks/acme-box.schema.json": `{"label":"Box","schema":{"type":"object"}}`,
		"blocks/acme-box.html":        `{{define "block/acme-box"}}<div>acme-box</div>{{end}}`,
		"blocks/plain.schema.json":    `{"label":"Plain","schema":{"type":"object"}}`,
		"blocks/plain.html":           `{{define "block/plain"}}<p></p>{{end}}`,
		"starters/landing.json":       `{"label":"L","type":"pages.page","blocks":[{"type": "acme-box","data":{"x":"acme-box"}},{"type":"hero","data":{"title":"t"}}]}`,
		"patterns/offer.json":         `{"label":"O","blocks":[{"type":"acme-box","data":{"x":"acme-box"}}]}`,
	}, nil)
	a := newBareApp(t, blocksMod(), acme)
	var out, errOut strings.Builder
	a.stdout, a.stderr = &out, &errOut
	dir := filepath.Join(copyDir(t), "mine")
	if err := a.RunCommand(context.Background(), []string{"theme", "copy", "acme", dir, "--id", "mine"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blocks/acme-box.html")); err == nil {
		t.Error("blocks/acme-box.html kept its old name")
	}
	if got := readFile(t, filepath.Join(dir, "blocks/mine-box.html")); got != `{{define "block/mine-box"}}<div>acme-box</div>{{end}}` {
		t.Errorf("blocks/mine-box.html = %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "blocks/mine-box.schema.json")); err != nil {
		t.Errorf("schema not renamed: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "starters/landing.json")); !strings.Contains(got, `{"type": "mine-box","data":{"x":"acme-box"}}`) {
		t.Errorf("starter: want the block type renamed, the data kept: %s", got)
	}
	if got := readFile(t, filepath.Join(dir, "patterns/offer.json")); !strings.Contains(got, `{"type":"mine-box","data":{"x":"acme-box"}}`) {
		t.Errorf("pattern: want the block type renamed, the data kept: %s", got)
	}
	if got := readFile(t, filepath.Join(dir, "theme.go")); !strings.Contains(got, `"acme-box"`) {
		t.Errorf("theme.go changed: %s", got)
	}
	if got := errOut.String(); !strings.Contains(got, `theme.go`) || !strings.Contains(got, `"acme-box"`) || !strings.Contains(got, `"mine-box"`) {
		t.Errorf("stderr lacks the reminder for the Go code: %q", got)
	}

	// The original and the copy build together: no block type of both. plain has no prefix and still clashes.
	// The stand-in blocks module knows no theme's own types, so the starter and the pattern are left out of this check.
	for _, sub := range []string{"starters", "patterns"} {
		if err := os.RemoveAll(filepath.Join(dir, sub)); err != nil {
			t.Fatal(err)
		}
	}
	b := checkApp(t, blocksMod(), acme, themekit.Dir(dir))
	sameLines(t, checkLines(t, b, "mine"), []string{
		`blocks/plain.schema.json:1: block type "plain" is also a block of theme "acme"`,
	})
}

// TestThemeCopyOfDefaultChecksClean loads a copy of default the way a site does in dev (from its folder) and
// runs theme check on it: with and without --id, no finding.
func TestThemeCopyOfDefaultChecksClean(t *testing.T) {
	a := newBareApp(t)
	a.stdout = &strings.Builder{}
	for _, id := range []string{"", "site"} {
		name := "default"
		args := []string{"theme", "copy", "default"}
		if id != "" {
			name = id
		}
		dir := filepath.Join(copyDir(t), name)
		args = append(args, dir)
		if id != "" {
			args = append(args, "--id", id)
		}
		if err := a.RunCommand(context.Background(), args); err != nil {
			t.Fatal(err)
		}
		b := checkApp(t, themekit.Dir(dir))
		sameLines(t, checkLines(t, b, name), nil)
	}
}

func TestPackageName(t *testing.T) {
	for in, want := range map[string]string{
		"default":  "defaulttheme",
		"my-theme": "mytheme",
		"site":     "site",
		"go":       "gotheme",
		"main":     "maintheme",
		"init":     "inittheme",
		"2fast":    "t2fast",
		"my.theme": "mytheme",
		"-":        "theme",
	} {
		if got := packageName(in); got != want {
			t.Errorf("packageName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := packageName("/a/b/c-d/"); got != "cd" {
		t.Errorf("packageName of a path = %q, want cd", got)
	}
}

func TestPackageClauseOneLine(t *testing.T) {
	src := "package a\n\nconst s = `\npackage\nb`\n"
	want := "package x\n\nconst s = `\npackage\nb`\n"
	if got := string(packageClause.ReplaceAll([]byte(src), []byte("package x"))); got != want {
		t.Errorf("got %q, want %q: a package clause never spans lines", got, want)
	}
}
