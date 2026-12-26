package cli

import (
	"errors"
	"fmt"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// ONE table (scopePolicies), ONE resolver (resolveScope), ONE resolved value
// (Scope). Commands read the Scope, never the three flags. Rules:
// .agents/skills/cli-surface-rules/SKILL.md "Scope funnel".

const noProjectRoot = "no project root found from the current directory; run this inside a " +
	"project (a directory with an agent config marker, e.g. .claude/, " +
	".mcp.json, or skills-lock.json) or pass -g/--global"

// scopePolicy is what one command accepts. An empty message means allowed.
type scopePolicy struct {
	rejectAll       string
	rejectProject   string
	requireExplicit string
	// With no flag, span both scopes when a project root exists.
	defaultBoth bool
	// Let -p without a project root through, so that transfer/reconcile
	// fail later with RESOURCE_NOT_FOUND instead of an untyped error.
	rootlessProject bool
}

const skillUsageScope = "skill-usage is Claude-global only; it does not accept -p/--project or --all"

var (
	readAnyScope      = &scopePolicy{}
	readBothByDefault = &scopePolicy{defaultBoth: true}
	singleWriteScope  = &scopePolicy{rejectAll: "generic mutation does not support --all; pass -g/--global or -p/--project"}
	transferScope     = &scopePolicy{rejectAll: "transfer/reconcile support only 'global' or 'project' scope, not 'all'; pass -g/--global or -p/--project", rootlessProject: true}
	coverageScope     = &scopePolicy{rejectAll: "coverage supports only 'global' or 'project' scope, not 'all'; pass -g/--global or -p/--project"}
	sourceSyncScope   = &scopePolicy{rejectAll: "`source sync` needs exactly one scope; --all is not allowed", requireExplicit: "`source sync` needs a scope: pass -g (global) or -p (project)"}
	applyUpdateScope  = &scopePolicy{rejectAll: "apply-update requires --global or --project, not --all"}
	acceptRenameScope = &scopePolicy{rejectAll: "`source accept-rename` needs exactly one scope; --all is not allowed"}
	claudeGlobalOnly  = &scopePolicy{rejectAll: skillUsageScope, rejectProject: skillUsageScope}
	scopeFree         *scopePolicy // shared stores: the scope flags are ignored
)

// scopePolicies classifies every command; a test fails on a missing one.
var scopePolicies = map[string]*scopePolicy{
	"get": readAnyScope, "describe": readAnyScope, "prune-lock": readAnyScope,
	"add": singleWriteScope, "update": singleWriteScope, "delete": singleWriteScope,
	"enable": singleWriteScope, "disable": singleWriteScope, "repair": singleWriteScope,
	"apply-update": applyUpdateScope,
	"check":        readBothByDefault, "doctor": readBothByDefault,
	"coverage":       coverageScope,
	"skill-usage":    claudeGlobalOnly,
	"transfer skill": transferScope, "transfer mcp": transferScope, "transfer sub-agent": transferScope,
	"reconcile skill": transferScope, "reconcile mcp": transferScope, "reconcile sub-agent": transferScope,
	"source list": readBothByDefault, "source diff": readBothByDefault,
	"source sync": sourceSyncScope, "source accept-rename": acceptRenameScope,

	"agents list": scopeFree, "agents enable": scopeFree, "agents disable": scopeFree,
	"inference list": scopeFree, "inference get": scopeFree, "inference add": scopeFree,
	"inference update": scopeFree, "inference delete": scopeFree, "inference key": scopeFree,
	"plugin list": scopeFree, "plugin install": scopeFree, "plugin uninstall": scopeFree,
	"plugin update": scopeFree, "plugin enable": scopeFree, "plugin disable": scopeFree,
	"plugin prune": scopeFree, "plugin validate": scopeFree,
	"plugin marketplace list": scopeFree, "plugin marketplace add": scopeFree,
	"plugin marketplace remove": scopeFree, "plugin marketplace update": scopeFree,
}

// Scope is a resolved, validated scope. Only resolveScope builds one.
type Scope struct {
	kind model.ResourceScope
	root string
}

func (s Scope) Kind() model.ResourceScope { return s.kind }

// ProjectRoot is "" when the scope has no project half.
func (s Scope) ProjectRoot() string { return s.root }

// Label is the scope string JSON payloads carry.
func (s Scope) Label() string { return s.kind.Label() }

// WritesGlobal says which config the single-agent path writes. Both writes the
// global one when a project root exists.
func (s Scope) WritesGlobal() bool {
	if s.kind == model.Both {
		return s.root != ""
	}
	return s.kind == model.GlobalOnly
}

// WriteScope is the one write target of a mutation. It never falls back to
// global for a scope that is not a single target.
func (s Scope) WriteScope() (model.WriteScope, error) {
	switch {
	case s.kind == model.GlobalOnly:
		return model.WriteScope{}, nil
	case s.kind == model.ProjectOnly && s.root != "":
		return model.WriteScope{ProjectRoot: s.root}, nil
	case s.kind == model.ProjectOnly:
		return model.WriteScope{}, errors.New(noProjectRoot)
	}
	return model.WriteScope{}, fmt.Errorf("internal: a single-write command resolved '%s' scope, which "+
		"is not one write target — the scope policy table should have refused it", s.Label())
}

// resolveScope applies policy to the flags. find is called only when the answer
// depends on the cwd: a global-only run must not die of a deleted cwd, so every
// rejection also comes first.
func resolveScope(flags globals, policy scopePolicy, find func() (string, error)) (Scope, error) {
	for _, r := range []struct {
		applies bool
		message string
	}{
		{flags.all, policy.rejectAll},
		{flags.project, policy.rejectProject},
		{!flags.global && !flags.project && !flags.all, policy.requireExplicit},
	} {
		if r.applies && r.message != "" {
			return Scope{}, errors.New(r.message)
		}
	}

	switch {
	case flags.all:
		root, err := find()
		return Scope{model.Both, root}, err
	case flags.project:
		root, err := find()
		// Reads included: otherwise -p from outside a project looks exactly
		// like an empty project.
		if err == nil && root == "" && !policy.rootlessProject {
			err = errors.New(noProjectRoot)
		}
		return Scope{model.ProjectOnly, root}, err
	case flags.global || !policy.defaultBoth:
		return Scope{kind: model.GlobalOnly}, nil
	}
	root, err := find()
	if root == "" {
		return Scope{kind: model.GlobalOnly}, err
	}
	return Scope{model.Both, root}, err
}

// findRoot resolves the project root of the real cwd.
func findRoot() (string, error) {
	wd, err := paths.Getwd()
	if err != nil {
		return "", errors.New(model.IOMessage(err))
	}
	return paths.FindProjectRoot(wd, agents.ProjectMarkers()), nil
}
