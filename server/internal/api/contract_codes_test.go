package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// serverErrorCodes reads the codes the server can answer with from its source: the first argument of the
// apierr constructors and of the archive errors, and the Code of error literals. Each comes with the names of
// the functions that use it, which tell its status.
func serverErrorCodes(t *testing.T) map[string][]string {
	t.Helper()
	codes := map[string][]string{}
	fset := token.NewFileSet()
	add := func(e ast.Expr, kind string) {
		lit, ok := e.(*ast.BasicLit)
		if !ok {
			// The archive errors pass their own code on.
			if sel, ok := e.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Code" {
				t.Errorf("%s: write the error code as a literal", fset.Position(e.Pos()))
			}
			return
		}
		code, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(codes[code], kind) {
			codes[code] = append(codes[code], kind)
		}
	}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Name == "apierr" && fn.Sel.Name != "As" {
						add(n.Args[0], fn.Sel.Name)
					}
				case *ast.Ident:
					if fn.Name == "extractErr" || fn.Name == "limitErr" {
						add(n.Args[0], fn.Name)
					}
				}
			case *ast.CompositeLit:
				name := ""
				switch typ := n.Type.(type) {
				case *ast.SelectorExpr:
					if pkg, ok := typ.X.(*ast.Ident); ok && pkg.Name == "apierr" {
						name = typ.Sel.Name
					}
				case *ast.Ident:
					name = typ.Name
				}
				if name != "Error" && name != "ExtractError" {
					break
				}
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "Code" {
						if lit, ok := kv.Value.(*ast.BasicLit); ok {
							add(lit, "literal")
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return codes
}
