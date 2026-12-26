package logic

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go-desktop/internal/api"
	"github.com/audichuang/aghub/go-desktop/internal/i18n"
)

// The audit is another module's internal package, so its rules are read from
// its source: a new one without words for it fails here.
func TestEveryAuditRuleHasText(t *testing.T) {
	files, err := filepath.Glob("../../../go/internal/audit/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no audit source", err)
	}
	found := map[string]bool{}
	literal := func(e ast.Expr) {
		if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
			rule, _ := strconv.Unquote(b.Value)
			found[rule] = true
		}
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec: // the tables keyed by rule
				if n.Names[0].Name != "why" && n.Names[0].Name != "opaqueRules" {
					break
				}
				for _, e := range n.Values[0].(*ast.CompositeLit).Elts {
					literal(e.(*ast.KeyValueExpr).Key)
				}
			case *ast.KeyValueExpr: // Finding{Rule: "..."}
				if id, ok := n.Key.(*ast.Ident); ok && id.Name == "Rule" {
					literal(n.Value)
				}
			}
			return true
		})
	}
	if len(found) < 20 {
		t.Fatalf("only %d rules found: the audit's shape changed", len(found))
	}
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		table := i18n.Load(lang)
		for rule := range found {
			if !table.Has(AuditRuleKey(rule)) || AuditRuleKey(rule) == "auditRuleOther" {
				t.Errorf("%s: no text for the audit rule %q", lang, rule)
			}
		}
	}
	for _, rule := range AuditRules {
		if !found[rule] {
			t.Errorf("%q is no longer a rule of the audit", rule)
		}
	}
}

func TestRefusalsAreNoFailures(t *testing.T) {
	code := func(s string) *string { return &s }
	o := ApplyAllOutcome{Failures: []api.ApplySkillUpdateResponse{
		{Name: "mine", Code: code(CodeLocallyEdited)}, {Name: "bad", Code: code(CodeAuditFailed)}, {Name: "broken"},
	}}
	edited, stopped := SplitRefusals(&o)
	if !slices.Equal(edited, []string{"mine"}) || len(stopped) != 1 || stopped[0].Skill != "bad" ||
		len(o.Failures) != 1 || o.Failures[0].Name != "broken" {
		t.Errorf("edited %v, stopped %+v, failures %+v", edited, stopped, o.Failures)
	}
	rows := []api.GitInstallResultEntry{
		{Name: "skills/a", Agent: "claude", Code: CodeAuditBlocked, Skill: "a"},
		{Name: "skills/a", Agent: "codex", Code: CodeAuditBlocked, Skill: "a"},
		{Name: "b", Agent: "claude", Success: true},
	}
	stopped, labels := StoppedInstalls(rows)
	if len(stopped) != 1 || stopped[0].Skill != "a" || !slices.Equal(labels, []string{"skills/a"}) {
		t.Fatalf("stopped %+v, labels %v", stopped, labels)
	}
	if JudgedInstalls(rows) != nil {
		t.Error("a server that names no content gets one back")
	}
	rows[0].Judged, rows[1].Judged = map[string]string{"a": "h"}, map[string]string{"b": "i"}
	if j := JudgedInstalls(rows); len(j) != 2 || j["a"] != "h" || j["b"] != "i" {
		t.Errorf("judged %v", j)
	}
	got := MergeInstall(rows, []api.GitInstallResultEntry{{Name: "a", Agent: "claude", Success: true}}, labels)
	if len(got) != 2 || got[0].Name != "b" || got[1].Name != "a" {
		t.Errorf("merged %+v", got)
	}
}
