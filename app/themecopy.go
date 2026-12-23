package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// packageClause matches the package line of a Go file (one line: a raw string may hold "package" then a newline).
var packageClause = regexp.MustCompile(`(?m)^package[ \t]+\w+`)

// themeCopy runs "theme copy <theme> <dir> [--id NEW]": it writes the files of a theme of the
// build (the embedded tree, Go sources included, tests left out) into dir, gives the Go files the package name of
// dir, with --id the theme a new id, and prints the lines for main.go. It needs no data: no lock, no migration.
func (a *App) themeCopy(_ context.Context, args []string) error {
	flags := flag.NewFlagSet("theme copy", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	newID := flags.String("id", "", "give the copy this theme id")
	// Flags may come before or after the two arguments.
	var pos []string
	for {
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() == 0 {
			break
		}
		pos = append(pos, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(pos) != 2 {
		return errors.New("theme copy: usage: theme copy <theme> <dir> [--id NEW]")
	}
	id, dir := pos[0], pos[1]
	part := a.themeParts[id]
	if part == nil {
		return fmt.Errorf("theme %q is %w", id, site.ErrUnknownTheme)
	}
	if *newID != "" && !theme.SlotName.MatchString(*newID) {
		return fmt.Errorf("theme copy: invalid id %q (lower-case letters, digits, - and _)", *newID)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	modPath, modDir, err := nearestModule(abs)
	if err != nil {
		return fmt.Errorf("theme copy: %w", err)
	}
	if err := requireEmptyDir(abs); err != nil {
		return err
	}
	name := packageName(abs)
	renamed, err := writeTheme(part.Files(), abs, name, id, *newID)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(modDir, abs)
	if err != nil {
		return err
	}
	importPath := modPath
	if rel != "." {
		importPath = path.Join(modPath, filepath.ToSlash(rel))
	}
	fmt.Fprintf(a.stdout, "import %s %q\n%s.New()\n", name, importPath, name)
	for _, r := range renamed {
		fmt.Fprintf(a.stderr, "%s: block type %q is %q in the copy's blocks/, starters/ and patterns/: rename it here too\n",
			r.goFile, r.from, r.to)
	}
	return nil
}

// renamedType is a block type the copy renamed that a Go file of the theme still names (PrepareBlock).
type renamedType struct{ goFile, from, to string }

// requireEmptyDir accepts a dir that does not exist yet or has nothing in it.
func requireEmptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case len(entries) > 0:
		return fmt.Errorf("theme copy: %s is not empty", dir)
	}
	return nil
}

// writeTheme writes the files of src into dir, minus *_test.go. With a new id it renames the theme's own block
// types, those named "<oldID>-…" (type names are unique build-wide, so the copy can run beside the original): the
// blocks/ files, the "block/<type>" templates and the block types of the starters and patterns. It returns the renamed types the Go
// files still name. A failure removes what this call created.
func writeTheme(src fs.FS, dir, pkg, oldID, newID string) (renamed []renamedType, err error) {
	_, statErr := os.Stat(dir)
	created := errors.Is(statErr, fs.ErrNotExist)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	defer func() {
		if err == nil {
			return
		}
		if created {
			os.RemoveAll(dir)
			return
		}
		if entries, e := os.ReadDir(dir); e == nil {
			for _, en := range entries {
				os.RemoveAll(filepath.Join(dir, en.Name()))
			}
		}
	}()
	rename := newID != "" && newID != oldID
	types := map[string]string{} // old block type → new
	if rename {
		schemas, _ := fs.Glob(src, "blocks/"+oldID+"-*.schema.json")
		for _, f := range schemas {
			old := strings.TrimSuffix(path.Base(f), ".schema.json")
			types[old] = newID + strings.TrimPrefix(old, oldID)
		}
	}
	var goFiles []string
	err = fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		if strings.HasSuffix(p, "_test.go") {
			return nil
		}
		body, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		switch {
		case strings.HasSuffix(p, ".go"):
			body = packageClause.ReplaceAll(body, []byte("package "+pkg))
			goFiles = append(goFiles, p)
		case p == "theme.json" && newID != "":
			if body, err = setManifestString(body, "id", newID); err != nil {
				return err
			}
			if name := manifestName(body); name != "" {
				if body, err = setManifestString(body, "name", name+" (copy)"); err != nil {
					return err
				}
			}
		case len(types) > 0 && strings.HasSuffix(p, ".html"):
			for old, nu := range types {
				body = bytes.ReplaceAll(body, []byte(`"block/`+old+`"`), []byte(`"block/`+nu+`"`))
			}
		case len(types) > 0 && (strings.HasPrefix(p, "starters/") || strings.HasPrefix(p, "patterns/")) && strings.HasSuffix(p, ".json"):
			body = starterType.ReplaceAllFunc(body, func(m []byte) []byte {
				sub := starterType.FindSubmatch(m)
				if nu, ok := types[string(sub[2])]; ok {
					return append(append(slices.Clone(sub[1]), nu...), '"')
				}
				return m
			})
		}
		if base := path.Base(p); len(types) > 0 && path.Dir(p) == "blocks" {
			for old, nu := range types {
				if rest, ok := strings.CutPrefix(base, old+"."); ok {
					to = filepath.Join(dir, "blocks", nu+"."+rest)
				}
			}
		}
		return os.WriteFile(to, body, 0o644)
	})
	if err != nil {
		return nil, err
	}
	for _, f := range goFiles {
		body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		for _, old := range slices.Sorted(maps.Keys(types)) {
			if bytes.Contains(body, []byte(`"`+old+`"`)) {
				renamed = append(renamed, renamedType{goFile: f, from: old, to: types[old]})
			}
		}
	}
	return renamed, nil
}

// starterType matches a "type": "<block type>" pair of a starter's JSON.
var starterType = regexp.MustCompile(`("type"\s*:\s*")([^"]+)"`)

// manifestName is the top-level "name" of a theme.json; "" when it has none.
func manifestName(raw []byte) string {
	var m struct {
		Name string `json:"name"`
	}
	json.Unmarshal(raw, &m)
	return m.Name
}

// setManifestString replaces the top-level string field key of a theme.json, keeping every other byte as it was.
func setManifestString(raw []byte, key, val string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("theme.json is not a JSON object")
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("theme.json: %w", err)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("theme.json: %w", err)
		}
		if k != key {
			continue
		}
		valEnd := int(dec.InputOffset())
		valStart := valEnd - len(v)
		quoted, _ := json.Marshal(val)
		return append(append(append([]byte{}, raw[:valStart]...), quoted...), raw[valEnd:]...), nil
	}
	return nil, fmt.Errorf("theme.json has no %q", key)
}

// nearestModule finds the go.mod at dir or above it (dir itself may not exist yet) and returns its module path
// and its directory.
func nearestModule(dir string) (modPath, modDir string, err error) {
	for d := dir; ; d = filepath.Dir(d) {
		raw, rerr := os.ReadFile(filepath.Join(d, "go.mod"))
		if rerr == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				f := strings.Fields(line)
				if len(f) >= 2 && f[0] == "module" {
					return strings.Trim(f[1], `"`+"`"), d, nil
				}
			}
			return "", "", fmt.Errorf("%s has no module line", filepath.Join(d, "go.mod"))
		}
		if !errors.Is(rerr, fs.ErrNotExist) {
			return "", "", rerr
		}
		if filepath.Dir(d) == d {
			return "", "", fmt.Errorf("no go.mod at or above %s: copy into a Go module, the theme is compiled into it", dir)
		}
	}
}

// packageName is the Go package name for a theme copied into dir: the base name with every character that is not
// a letter, digit or _ dropped (so "my-theme" gives "mytheme"). A Go keyword, main, init or an empty name gets the
// suffix "theme" ("default" gives "defaulttheme": main would be a command, init cannot be imported); a name that
// starts with a digit gets the prefix "t".
func packageName(dir string) string {
	base := filepath.Base(filepath.Clean(dir))
	name := strings.Map(func(r rune) rune {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, base)
	if name == "" || name == "_" || name == "main" || name == "init" || token.IsKeyword(name) {
		name += "theme"
	}
	if !token.IsIdentifier(name) {
		name = "t" + name
	}
	return name
}
