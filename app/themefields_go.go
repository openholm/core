package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strconv"
	"strings"
)

// goFieldKeys returns the string literals the theme's Go files (tests left out) use as map index keys:
// d.Data["eyebrow"], m["title"]. Theme check counts such a name as read for every block and content type: Go code
// of the theme (plan, console helpers) reads fields the templates never name. A file that does not parse is skipped
// (the import check reports it).
func goFieldKeys(files fs.FS) map[string]bool {
	out := map[string]bool{}
	fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := fs.ReadFile(files, p)
		if err != nil {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if ix, ok := n.(*ast.IndexExpr); ok {
				if lit, ok := ix.Index.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						out[s] = true
					}
				}
			}
			return true
		})
		return nil
	})
	return out
}
