package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

// Every key the app can ask for is in every locale, and every placeholder of
// its strings is filled: either miss shows raw text on screen.
func TestEveryKeyIsTranslated(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, "../../cmd/uishots/main.go")
	var files []*ast.File
	for _, p := range paths {
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name.Name != "app_test" && !regexp.MustCompile(`_test\.go$`).MatchString(p) {
			files = append(files, f)
		}
	}
	lit := func(e ast.Expr) (string, bool) {
		b, ok := e.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			return "", false
		}
		s, _ := strconv.Unquote(b.Value)
		return s, true
	}

	// The keys that reach T through something other than a literal.
	dynamic := map[string][]string{}
	add := func(source string, e ast.Expr) {
		if s, ok := lit(e); ok {
			dynamic[source] = append(dynamic[source], s)
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					if id, ok := l.(*ast.Ident); ok && (id.Name == "key" || id.Name == "tip") && i < len(n.Rhs) {
						add(id.Name, n.Rhs[i])
					}
				}
			case *ast.FuncDecl:
				if n.Name.Name == "uncheckableKey" {
					ast.Inspect(n, func(n ast.Node) bool {
						if r, ok := n.(*ast.ReturnStmt); ok {
							add("uncheckableKey", r.Results[0])
						}
						return true
					})
				}
			case *ast.ValueSpec:
				if n.Names[0].Name == "navItems" {
					for _, item := range n.Values[0].(*ast.CompositeLit).Elts {
						add("item.key", item.(*ast.CompositeLit).Elts[0])
					}
				}
			}
			return true
		})
	}

	tables := map[string]i18n.Table{}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		tables[lang] = i18n.Load(lang)
	}
	seen := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "T" {
				return true
			}
			var keys []string
			switch arg := call.Args[0].(type) {
			case *ast.BasicLit:
				s, _ := lit(arg)
				keys = []string{s}
			case *ast.Ident:
				keys = dynamic[arg.Name]
			case *ast.CallExpr:
				if id, ok := arg.Fun.(*ast.Ident); ok {
					keys = dynamic[id.Name]
				}
			case *ast.SelectorExpr:
				if x, ok := arg.X.(*ast.Ident); ok {
					keys = dynamic[x.Name+"."+arg.Sel.Name]
				}
			}
			if len(keys) == 0 {
				t.Errorf("a T call takes its key from somewhere this test does not read: %#v", call.Args[0])
			}
			var filled []string
			for i := 1; i < len(call.Args); i += 2 {
				name, _ := lit(call.Args[i])
				filled = append(filled, name)
			}
			for _, key := range keys {
				seen[key] = true
				for lang, table := range tables {
					if !table.Has(key) {
						t.Errorf("%s has no %q", lang, key)
						continue
					}
					for _, p := range placeholder.FindAllStringSubmatch(table.String(key), -1) {
						if !slices.Contains(filled, p[1]) {
							t.Errorf("%s %q: nothing fills {{%s}}", lang, key, p[1])
						}
					}
				}
			}
			return true
		})
	}
	// So that a change of shape cannot leave the test checking nothing.
	if len(seen) < 60 {
		t.Errorf("only %d keys found", len(seen))
	}
}
