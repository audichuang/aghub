package plugins

// Plugins on networks where git is blocked but web downloads work: claude only
// installs through git, so a GitHub source is downloaded as a ZIP into one local
// copy of the marketplace, and claude is pointed at that directory. claude keeps
// installed plugins, their scope and enabled state when a marketplace of the
// same name changes source, and reads a directory marketplace without git.

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/paths"
)

// Op is what Apply does.
type Op int

// The claude operations that may need git.
const (
	OpAdd     Op = iota // marketplace add
	OpRefresh           // marketplace update
	OpInstall           // plugin install
	OpUpdate            // plugin update
)

// Request is one operation.
type Request struct {
	Op     Op
	Source string   // OpAdd
	Target string   // OpRefresh: the marketplace meant, "" for all
	Args   []string // OpRefresh: what claude is given; the server has it refresh all
	ID     ID       // OpInstall, OpUpdate
	Scope  InstallScope
	Sparse []string // OpAdd; the ZIP route takes the whole repository
	// Archive is a repository ZIP the user downloaded, read instead of fetching.
	Archive string
}

// Result is what an operation left behind.
type Result struct {
	Marketplace Marketplace   // OpAdd
	Info        InstalledInfo // OpInstall, OpUpdate
	Notes       []string      // lines for the user
}

// ZipError is a failure of the ZIP route. Its text names no local path, so a
// server may send it on.
type ZipError struct{ Text string }

func (e *ZipError) Error() string { return e.Text }

// reachTimeout is how long git gets to answer before claude is not even asked:
// behind a firewall that drops packets claude waits for minutes.
var reachTimeout = 6 * time.Second

// Once git was found blocked, later plugins go straight to the ZIP. That is
// forgotten again, because a server outlives the network it started on.
const blockedFor = 10 * time.Minute

var lastBlocked atomic.Pointer[blocked]

type blocked struct {
	why error
	at  time.Time
}

func rememberBlocked(why error) { lastBlocked.Store(&blocked{why, time.Now()}) }

func knownBlocked() error {
	if b := lastBlocked.Load(); b != nil && time.Since(b.at) < blockedFor {
		return b.why
	}
	return nil
}

// repo is a GitHub repository at a ref, "" for its default branch.
type repo struct{ Slug, Ref string }

func (r repo) source() git.SourceRef {
	s := git.SourceRef{URL: "https://github.com/" + r.Slug + ".git"}
	if r.Ref != "" {
		s.Ref = &r.Ref
	}
	return s
}

// githubRepo reads a reference claude accepts; ok only for a GitHub repository.
func githubRepo(reference string) (repo, bool) {
	reference, ref, _ := strings.Cut(reference, "#")
	if reference == "" || strings.HasPrefix(reference, ".") || strings.HasPrefix(reference, "~") || paths.Exists(reference) {
		return repo{}, false
	}
	r, err := git.ResolveRemoteSource(reference)
	if err != nil || r.SourceType != git.SourceGithub || strings.Count(r.Source, "/") != 1 {
		return repo{}, false
	}
	return repo{r.Source, ref}, true
}

// reach is nil when git answers for r over either transport claude uses.
var reach = func(r repo) (hung bool, _ error) {
	return git.Reach(reachTimeout, r.source().URL, "git@github.com:"+r.Slug+".git")
}

// claudeText is what claude said, without the command line in front of it, which
// holds names that could read as anything.
func claudeText(err error) string {
	if _, said, ok := strings.Cut(err.Error(), ": "); ok {
		return strings.ToLower(said)
	}
	return strings.ToLower(err.Error())
}

func mentions(text string, markers ...string) bool {
	return slices.ContainsFunc(markers, func(m string) bool { return strings.Contains(text, m) })
}

var networkWords = []string{"unable to access", "could not resolve", "failed to connect", "connection timed out",
	"connection refused", "connection reset", "timed out", "deadline has elapsed", "connect tunnel"}

func blamesGit(err error) bool {
	text := claudeText(err)
	return mentions(text, networkWords...) || mentions(text, "clone", "fetch", "could not be refreshed", "enoent: git", "git ")
}

// blockedAfter says why git cannot reach r, once claude failed with err; nil when
// the failure has another reason.
func blockedAfter(err error, r repo) error {
	if !blamesGit(err) || !git.Obstructed(errors.New(claudeText(err)), false) {
		return nil
	}
	// git's own answer is the better reason; claude's counts when it says the
	// network and git's listing still passes, as a filtering firewall allows.
	if _, why := reach(r); why != nil || !mentions(claudeText(err), networkWords...) {
		return why
	}
	return err
}

// Apply runs one claude operation, and goes by the ZIP route when git cannot
// reach a GitHub source. Both the command line and the server go through here.
func (in *Installer) Apply(req Request) (Result, error) {
	cli, err := NewCLI(in.log)
	if err != nil {
		return Result{}, err
	}
	cli.KillTree = in.KillTree
	if req.Op == OpRefresh && req.Target == "" && req.Archive == "" {
		return in.refreshAll(cli, req)
	}
	name := req.ID.Source
	if req.Op == OpRefresh {
		name = req.Target
	}
	if err := recoverCopy(name); err != nil {
		return Result{}, err
	}
	markets := claudeMarkets(in.log)
	held := req.Op != OpAdd && managed(name, markets)
	if req.Archive != "" || req.Op == OpAdd && holdsCopyOf(req.Source, markets) ||
		held && !(req.Op == OpInstall && in.inCopy(req.ID, markets)) {
		out, err := in.viaZip(cli, req, name, markets, nil)
		if errors.Is(err, errNotHere) {
			return in.claudeStep(cli, req)
		}
		return out, err
	}
	// What the copy already holds, claude installs as it would from a clone.
	need, ok := in.needsGit(req, markets)
	if ok {
		why := knownBlocked()
		if why == nil {
			if hung, err := reach(need); hung {
				why = err
			}
		}
		if why != nil {
			rememberBlocked(why)
			out, err := in.viaZip(cli, req, name, markets, why)
			if !errors.Is(err, errNotHere) {
				return out, err
			}
			ok = false // and claude's answer stands, whatever it is
		}
	}
	out, err := in.claudeStep(cli, req)
	if err == nil || !ok {
		return out, err
	}
	why := blockedAfter(err, need)
	if why == nil {
		return out, err
	}
	rememberBlocked(why)
	viaZip, zipErr := in.viaZip(cli, req, name, markets, why)
	if errors.Is(zipErr, errNotHere) {
		return out, err
	}
	return viaZip, zipErr
}

// inCopy reports that the marketplace's directory holds the plugin itself.
func (in *Installer) inCopy(id ID, markets map[string]market) bool {
	c, err := readCatalog(markets[id.Source].Location, in.log)
	if err != nil {
		return false
	}
	source, ok := c.source(id.Name)
	return ok && source.Tag == ""
}

// claudeStep is the operation as claude does it.
func (in *Installer) claudeStep(cli *CLI, req Request) (out Result, err error) {
	switch req.Op {
	case OpAdd:
		out.Marketplace, err = cli.MarketplaceAdd(req.Source, req.Scope, req.Sparse)
		return out, err
	case OpRefresh:
		return out, cli.MarketplaceUpdate(req.Args...)
	case OpInstall:
		err = cli.PluginInstall(req.ID, req.Scope)
	case OpUpdate:
		err = cli.PluginUpdate(req.ID, req.Scope)
	}
	if err == nil {
		out.Info, err = installedInfo(cli, req.ID, req.Scope)
	}
	return out, err
}

// refreshAll is "marketplace update" with no name: the local ZIP copies are
// fetched over their own route, GitHub marketplaces git cannot reach become
// copies, and claude does the rest.
func (in *Installer) refreshAll(cli *CLI, req Request) (Result, error) {
	var out Result
	var first error
	refresh := func(name string, markets map[string]market, why error) {
		got, err := in.viaZip(cli, Request{Op: OpRefresh, Target: name, Args: []string{name}, Scope: ScopeGlobal}, name, markets, why)
		out.Notes = append(out.Notes, got.Notes...)
		// errNotHere: no copy can stand in for it, so claude's answer counts.
		if err != nil && !errors.Is(err, errNotHere) && first == nil {
			first = err
		}
	}
	for _, name := range copyNames() {
		if err := recoverCopy(name); err != nil {
			return out, err
		}
	}
	markets := claudeMarkets(in.log)
	var github []string
	for _, name := range slices.Sorted(maps.Keys(markets)) {
		if _, ok := markets[name].github(); ok {
			github = append(github, name)
		} else if managed(name, markets) {
			refresh(name, markets, nil)
		}
	}
	// convert makes copies of the marketplaces blocked names and drops them.
	convert := func(obstacle func(repo) error) (converted int) {
		github = slices.DeleteFunc(github, func(name string) bool {
			r, _ := markets[name].github()
			why := obstacle(r)
			if why == nil {
				return false
			}
			rememberBlocked(why)
			refresh(name, markets, why)
			converted++
			return true
		})
		return converted
	}
	convert(func(r repo) error {
		if why := knownBlocked(); why != nil {
			return why
		}
		if hung, why := reach(r); hung {
			return why
		}
		return nil
	})
	err := cli.MarketplaceUpdate(req.Args...)
	if err != nil && blamesGit(err) {
		if convert(func(r repo) error { _, why := reach(r); return why }) > 0 && first == nil {
			err = cli.MarketplaceUpdate(req.Args...)
		}
	}
	if first == nil {
		first = err
	}
	return out, first
}

// needsGit is the GitHub repository claude has to reach with git for req.
func (in *Installer) needsGit(req Request, markets map[string]market) (repo, bool) {
	switch req.Op {
	case OpAdd:
		return githubRepo(req.Source)
	case OpRefresh:
		return markets[req.Target].github()
	}
	m := markets[req.ID.Source]
	if m.Location == "" {
		return repo{}, false
	}
	doc, err := readCatalog(m.Location, in.log)
	if err != nil {
		return repo{}, false
	}
	source, ok := doc.source(req.ID.Name)
	if !ok {
		return repo{}, false
	}
	r, _, ok := entryRepo(source)
	return r, ok
}
