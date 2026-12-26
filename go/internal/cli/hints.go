package cli

// After a command, at most one line on stderr names the next useful one, for a
// person at a terminal. Go only. A hint never changes stdout, a file or the exit
// code, and is worked out only once it is known that it will be shown.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/audichuang/aghub/go/internal/agents"
	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/load"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/plugins"
	"github.com/audichuang/aghub/go/internal/settings"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skills"
	"github.com/audichuang/aghub/go/internal/update"
)

// hintLines is all that can be said. {words} are filled in, and what stands in
// backquotes is a command line: a test runs each through the parser.
var hintLines = map[string]string{
	"updates": "{count} skill(s) have an update. Preview it, then add --yes: `aghub-cli {scope} apply-update skills --outdated`",
	"links":   "{count} skill(s) have a broken link. Preview the fix, then add --yes: `aghub-cli {scope} repair`",
	"blocked": "this network seems to block git. See what works: `aghub-cli doctor --network`. " +
		"Or import a ZIP downloaded in a browser: `aghub-cli {scope} source sync {source} --update --install-missing --archive <file.zip>`",
	// The error above it already says how to import the ZIP.
	"blockedPlugin": "this network seems to block git. See what works: `aghub-cli doctor --network`",
	"copies":        "{count} other agent(s) still have '{name}'. List them: `aghub-cli --all -a all get {resource}`",
	"oneAgent": "only {from} has '{name}'. Give it to another agent: " +
		"`aghub-cli {scope} transfer skill --from-agent {from} --name {name} --to {to}`",
}

// Names and sources come from other people's repositories, and a hint is made to
// be pasted into a shell.
var pasteSafe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._:/@+-]*$`)

// hintLine fills in the line of kind from word, value pairs. It is "" when a
// value could do harm in a shell.
func hintLine(kind string, pairs ...string) string {
	line := hintLines[kind]
	for i := 0; i < len(pairs); i += 2 {
		if value := pairs[i+1]; pairs[i] != "scope" && !pasteSafe.MatchString(value) {
			return ""
		}
		line = strings.ReplaceAll(line, "{"+pairs[i]+"}", pairs[i+1])
	}
	return line
}

var isTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (a *app) hintsOn() bool {
	return !a.json && isTerminal(a.stderr) && os.Getenv("CI") == "" && os.Getenv("AGHUB_NO_HINTS") == "" && !settings.HintsOff()
}

// hint has find asked for a line once the command is over.
func (c *Context) hint(find func() string) { c.app.hint = find }

// blockedHint is for update.Repository.Observe: every way to a source failed.
func (c *Context) blockedHint(b *git.Blocked) {
	if b != nil {
		line := hintLine("blocked", "scope", scopeFlag(c.Scope.Kind() == model.ProjectOnly), "source", b.Source)
		c.app.blocked.Store(&line)
	}
}

// sayHint prints the line, if any. After a failure without an answer only a
// blocked network has a next step that is not in the error.
func (a *app) sayHint(err error) {
	if !a.hintsOn() {
		return
	}
	line := ""
	var zip *plugins.ZipError
	switch blocked := a.blocked.Load(); {
	case blocked != nil:
		line = *blocked
	case errors.As(err, &zip) && zip.Blocked != nil:
		line = hintLine("blockedPlugin")
	case a.hint != nil && (err == nil || a.answered):
		// Whatever there was to warn about, the command has.
		warnf := lock.Warnf
		lock.Warnf = func(string, ...any) {}
		line = a.hint()
		lock.Warnf = warnf
	}
	if line != "" {
		fmt.Fprintln(a.stderr, "hint: "+line)
	}
}

func scopeFlag(project bool) string {
	if project {
		return "-p"
	}
	return "-g"
}

// updatesHint is about one scope, as apply-update is.
func updatesHint(views []checkView) string {
	counts, first := map[string]int{}, ""
	for _, v := range views {
		if v.Status == update.StatusUpdateAvailable {
			counts[v.Scope]++
			if first == "" {
				first = v.Scope
			}
		}
	}
	if first == "" {
		return ""
	}
	return hintLine("updates", "count", strconv.Itoa(counts[first]), "scope", scopeFlag(first == "project"))
}

// linksHint asks repair itself, so that it is never named in vain.
func linksHint(c *Context) string {
	for _, scope := range readScopes(c.Scope) {
		reports, err := skills.Mutation{Scope: scope}.Repair(nil, true)
		if err != nil {
			continue
		}
		reports = slices.DeleteFunc(reports, func(r skills.RepairReport) bool { return r.Outcome.Kind != skills.Relinked })
		if len(reports) > 0 {
			return hintLine("links", "count", strconv.Itoa(len(reports)), "scope", scopeFlag(scope.ProjectRoot != ""))
		}
	}
	return ""
}

// skillsHint is what a list of skills leads to.
func skillsHint(c *Context) string {
	if line := linksHint(c); line != "" {
		return line
	}
	root := c.Scope.ProjectRoot()
	managed := load.Managed(c.Scope.Kind(), root, output.Log{})
	holders := map[string]int{}
	for _, a := range managed {
		for _, s := range a.Skills {
			holders[s.Name]++
		}
	}
	for _, a := range managed {
		if !c.Agents.All && !slices.Contains(c.Agents.List, a.Agent) {
			continue
		}
		for _, s := range a.Skills {
			// Codex ships skills of its own in .system: nothing to share.
			own := s.SourcePath != nil && strings.Contains(filepath.ToSlash(*s.SourcePath), "/.system/")
			if holders[s.Name] != 1 || own || !pasteSafe.MatchString(s.Name) {
				continue
			}
			project := s.Source != nil && *s.Source == model.SourceProject
			kind := model.GlobalOnly
			if project {
				kind = model.ProjectOnly
			}
			for _, other := range managed {
				d := agents.Get(other.Agent)
				if other.Agent != a.Agent && d.SkillWritePath(root, kind) != "" && onThisMachine(d) {
					return hintLine("oneAgent", "scope", scopeFlag(project), "from", string(a.Agent), "name", s.Name, "to", string(other.Agent))
				}
			}
		}
	}
	return ""
}

func onThisMachine(d *agents.Descriptor) bool {
	dir, cli := availability(d)
	return dir || cli
}

// copiesHint looks for name where the delete was not asked to look.
func copiesHint(c *Context, kind resource, name string) string {
	scope := model.GlobalOnly
	root, err := findRoot()
	if err == nil && root != "" {
		scope = model.Both
	}
	holders := 0
	for _, a := range load.All(scope, root, output.Log{}) {
		var names []string
		switch kind {
		case resSkills:
			for _, s := range a.Skills {
				names = append(names, s.Name)
			}
		case resMcps:
			for _, m := range a.Mcps {
				names = append(names, m.Name)
			}
		default:
			for _, s := range a.SubAgents {
				names = append(names, s.Name)
			}
		}
		if slices.Contains(names, name) {
			holders++
		}
	}
	if holders == 0 {
		return ""
	}
	plural := [...]string{resSkills: "skills", resMcps: "mcps", resSubAgents: "sub-agents"}[kind]
	return hintLine("copies", "count", strconv.Itoa(holders), "name", name, "resource", plural)
}
