package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
)

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

// Every key the app can ask for is in every locale, and every placeholder of
// its strings is filled: either miss shows raw text on screen.
func TestEveryKeyIsTranslated(t *testing.T) {
	var paths []string
	for _, glob := range []string{"*.go", "../page/*.go", "../page/*/*.go", "../../cmd/uishots/*.go"} {
		found, err := filepath.Glob(glob)
		if err != nil || len(found) == 0 {
			t.Fatal(glob, found, err)
		}
		paths = append(paths, found...)
	}
	fset := token.NewFileSet()
	// The keys a "//keys: a b" comment names, by file and line.
	noted := map[string][]string{}
	line := func(p token.Pos) string {
		at := fset.Position(p)
		return at.Filename + ":" + strconv.Itoa(at.Line)
	}
	var files []*ast.File
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name.Name != "app_test" && !regexp.MustCompile(`_test\.go$`).MatchString(p) {
			files = append(files, f)
			for _, group := range f.Comments {
				for _, c := range group.List {
					if keys, ok := strings.CutPrefix(c.Text, "//keys:"); ok {
						noted[line(c.Pos())] = strings.Fields(keys)
					}
				}
			}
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
	// A local variable is told apart by its package, or the keys of one page
	// would be tried on the calls of another.
	local := func(f *ast.File, name string) string {
		return filepath.Dir(fset.Position(f.Pos()).Filename) + "\x00" + name
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					if id, ok := l.(*ast.Ident); ok && (id.Name == "key" || id.Name == "tip") && i < len(n.Rhs) {
						add(local(f, id.Name), n.Rhs[i])
					}
				}
			case *ast.CallExpr:
				// page.NotPorted(e, key) translates its title.
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "NotPorted" {
					add("titleKey", n.Args[1])
				}
			}
			return true
		})
	}

	tables := map[string]i18n.Table{}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		tables[lang] = i18n.Load(lang)
	}
	for _, why := range []string{"auth", "network", "local", "ssh", "unsupportedScheme", "noPath", "notUpstream", "timeout", "ambiguousHost", "other"} {
		dynamic["UncheckableTooltipKey"] = append(dynamic["UncheckableTooltipKey"], logic.UncheckableTooltipKey(why))
	}
	for _, entry := range logic.SidebarEntries {
		dynamic["item.LabelKey"] = append(dynamic["item.LabelKey"], entry.LabelKey)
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
			keys := noted[line(call.Pos())]
			switch arg := call.Args[0].(type) {
			case *ast.BasicLit:
				s, _ := lit(arg)
				keys = []string{s}
			case *ast.Ident:
				keys = slices.Concat(keys, dynamic[arg.Name], dynamic[local(f, arg.Name)])
			case *ast.CallExpr:
				switch fun := arg.Fun.(type) {
				case *ast.Ident:
					keys = append(keys, dynamic[fun.Name]...)
				case *ast.SelectorExpr:
					keys = append(keys, dynamic[fun.Sel.Name]...)
				}
			case *ast.SelectorExpr:
				if x, ok := arg.X.(*ast.Ident); ok {
					keys = append(keys, dynamic[x.Name+"."+arg.Sel.Name]...)
				}
			}
			if len(keys) == 0 {
				t.Errorf("%s: this test cannot read where the key comes from; end the line with \"//keys: \" and every key it can be", line(call.Pos()))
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
