package cove

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

// TestNoBookPathsInMessages: no Go string literal outside tests names a
// path in the removed git copy of the books (metafore/books/, metafore/requests/,
// metafore/map.yml). Comments may still cite owner pages by name.
func TestNoBookPathsInMessages(t *testing.T) {
	re := regexp.MustCompile(`metafore/(books|requests)/|metafore/map\.yml`)
	for _, rel := range gitLsFiles(t, "*.go") {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if _, ok := n.(*ast.ImportSpec); ok {
				return false
			}
			lit, ok := n.(*ast.BasicLit)
			if ok && lit.Kind == token.STRING && re.MatchString(lit.Value) {
				t.Errorf("%s:%d: %s", rel, fset.Position(lit.Pos()).Line, lit.Value)
			}
			return true
		})
	}
}
