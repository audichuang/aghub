package plugins

// Plugins on networks where git is blocked but web downloads work: claude only
// installs through git, so a GitHub source is downloaded as a ZIP into one local
// copy of the marketplace, and claude is pointed at that directory. claude keeps
// installed plugins, their scope and enabled state when a marketplace of the
// same name changes source, and reads a directory marketplace without git.
//
// It never changes the source back, so a marketplace becomes a copy only when git
// is missing, or failed for claude and once more for us (git.Reach, or the
// git.Download after it), or hung for a patient git.Reach.

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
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
	// Archive is a repository ZIP the user downloaded, read instead of fetching
	// (OpAdd, OpRefresh).
	Archive string
	// StrictArchive refuses a ZIP named after another ref than the default
	// branch that is wanted.
	StrictArchive bool
}

// Result is what an operation left behind.
type Result struct {
	Marketplace Marketplace   // OpAdd
	Info        InstalledInfo // OpInstall, OpUpdate
	Notes       []string      // lines for the user
	ViaZip      bool          // the web's ZIP stood in for git
}

// ZipError is a failure of the ZIP route. Its text names no local path, so a
// server may send it on.
type ZipError struct {
	Text string
	// Blocked, when a download got nothing through either, is what to fetch by hand.
	Blocked *git.Blocked
}

func (e *ZipError) Error() string { return e.Text }

// knownHangTimeout is what claude gets where git is known to hang and no ZIP can
// stand in: enough for what it does without git, such as reading the web mirror
// of the official marketplace. By itself it waits for git for many minutes.
var knownHangTimeout = 20 * time.Second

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

// reach is nil when git answers for r over either transport claude uses. It is
// patient, unless that already ended with a hang some minutes ago.
func reach(ctx context.Context, r repo) error {
	_, sure := git.Hangs(r.source().URL)
	return git.Reach(ctx, !sure, r.source().URL, "git@github.com:"+r.Slug+".git")
}

// through is why claude cannot get r through git: reach, and then a real
// download, as a git that lists the refs may still break every pack. Only a
// broken pack counts there: every other failure of the download is nil, which
// keeps claude's own answer.
func through(ctx context.Context, r repo) error {
	if err := reach(ctx, r); err != nil {
		return err
	}
	var ref *string
	if r.Ref != "" && !git.ClassifyRef(&r.Ref).Pinned {
		ref = &r.Ref
	}
	url := r.source().URL
	err := git.Download(ctx, ref, url, "git@github.com:"+r.Slug+".git")
	if err == nil || ctx.Err() != nil || !packBroke(url, err) {
		return nil
	}
	return errors.New(git.Reason(err))
}

var rpcStatus = regexp.MustCompile(`RPC failed;.*?HTTP (?:code = )?(\d{3})`)

// packBroke reports positive evidence in err, git.Download's, that the network
// broke the transfer of the pack: git's RPC failed, and not by an answer that a
// server gives (5xx, 429, 401) or by this machine or git's own checks. A copy is
// never turned back, so anything else does not count.
func packBroke(url string, err error) bool {
	var local *git.Error
	text := err.Error()
	if errors.As(err, &local) && local.Kind == git.KindTempDirFailed || !strings.Contains(text, "RPC failed") ||
		strings.Contains(text, "fsck error") || !git.Obstructed(url, err, nil) {
		return false
	}
	status := rpcStatus.FindStringSubmatch(text)
	return status == nil || slices.Contains([]string{"200", "403", "407"}, status[1])
}

// hangs is why git cannot reach r when it hangs. What reach found some minutes
// ago will do unless ask is set.
func hangs(ctx context.Context, r repo, ask bool) error {
	last, sure := git.Hangs(r.source().URL)
	if sure && !ask || errors.As(reach(ctx, r), &last) {
		return last
	}
	return nil
}

// throughGit has claude take a step for which it needs git to reach r. why is set
// when git is what stopped it. A git that hangs is noticed beside claude, which
// is then ended; so it is when ctx ends.
func throughGit(ctx context.Context, cli *CLI, r repo, step func(*CLI) error) (why, err error) {
	wait := git.WatchAfter
	if hang, _ := git.Hangs(r.source().URL); hang.After > 0 {
		wait = knownHangTimeout
	}
	ctx, cancel := context.WithCancelCause(ctx)
	watched := make(chan struct{})
	defer func() { // or this program could end before the git beside claude does
		cancel(nil)
		<-watched
	}()
	go func() {
		defer close(watched)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if why := hangs(ctx, r, true); why != nil {
			cancel(why)
		}
	}()
	ending := *cli
	ending.ctx = ctx
	err = step(&ending)
	if err == nil {
		return nil, nil
	}
	if ctx.Err() != nil {
		return context.Cause(ctx), err
	}
	if !blamesGit(err) {
		return nil, err
	}
	return through(git.Life(), r), err
}

// blamesGit reports that claude failed on something it needs git for; whether git
// gets through is then asked of git.
func blamesGit(err error) bool {
	// Without the command line in front, which holds names that could read as
	// anything.
	text := strings.ToLower(err.Error())
	if _, said, ok := strings.Cut(text, ": "); ok {
		text = said
	}
	return slices.ContainsFunc([]string{"unable to access", "could not resolve", "failed to connect", "timed out",
		"connection refused", "connection reset", "deadline has elapsed", "connect tunnel", "clone", "fetch",
		"could not be refreshed", "git ", "enoent: git"}, func(m string) bool { return strings.Contains(text, m) })
}

// noWay is the answer where git hangs and no ZIP can stand in.
func noWay(r repo, why error) error {
	return &ZipError{Text: "claude needs git to fetch " + r.Slug + " from GitHub, and git got " + why.Error() +
		". The ZIP download cannot replace it here: that works only for marketplaces from GitHub, and not for Anthropic's, " +
		"which claude takes only through git. Try again on a network where git works"}
}

// Apply runs one claude operation, and goes by the ZIP route when git cannot
// reach a GitHub source. Both the command line and the server go through here.
func (in *Installer) Apply(req Request) (Result, error) {
	cli, err := NewCLI(in.log)
	if err != nil {
		return Result{}, err
	}
	if req.Op == OpRefresh && req.Target == "" {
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
	ours := req.Op != OpAdd && managed(name, markets)
	if req.Archive != "" || req.Op == OpAdd && holdsCopyOf(req.Source, markets) ||
		ours && !(req.Op == OpInstall && in.inCopy(req.ID, markets)) {
		out, err := in.viaZip(cli, req, name, markets, nil)
		if errors.Is(err, errNotHere) {
			return in.claudeStep(cli, req)
		}
		return out, err
	}
	// What the copy already holds, claude installs as it would from a clone.
	need, ok := in.needsGit(req, markets)
	if !ok {
		return in.claudeStep(cli, req)
	}
	market, zips := need, true
	if req.Op != OpAdd {
		market, zips = markets[name].github()
	}
	zips = zips && !market.anthropic()

	var out Result
	var why error
	hang, _ := git.Hangs(need.source().URL)
	// An install that is cut short leaves the plugin enabled, and every later
	// claude command then tries to clone it: this one is not started.
	if req.Op == OpInstall || zips && hang.After > 0 {
		why = hangs(git.Life(), need, !zips)
	}
	if err := git.Stopped(); err != nil { // Reach has no answer then, which is no hang
		return Result{}, err
	}
	if why == nil {
		life := git.Life()
		if req.Op == OpInstall { // cut short it would leave that plugin, so it may finish
			life = context.Background()
		}
		why, err = throughGit(life, cli, need, func(cli *CLI) (err error) {
			out, err = in.claudeStep(cli, req)
			return err
		})
		if why == nil {
			return out, err
		}
	}
	if zips {
		if out, zipErr := in.viaZip(cli, req, name, markets, why); !errors.Is(zipErr, errNotHere) {
			return out, zipErr
		}
	}
	if errors.As(why, new(git.Hang)) {
		err = noWay(need, why)
	}
	return Result{}, err
}

// inCopy reports that the marketplace's directory holds the plugin itself.
func (in *Installer) inCopy(id ID, markets map[string]market) bool {
	c, err := readCatalog(markets[id.Source].Location)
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

// refreshAll is "marketplace update" with no name: our copies are fetched as
// ZIPs, claude refreshes the rest, and the GitHub marketplaces git cannot reach
// for it become copies too.
func (in *Installer) refreshAll(cli *CLI, req Request) (Result, error) {
	var out Result
	var first error
	refresh := func(name string, markets map[string]market, why error) {
		got, err := in.viaZip(cli, Request{Op: OpRefresh, Target: name, Scope: ScopeGlobal}, name, markets, why)
		out.Notes = append(out.Notes, got.Notes...)
		out.ViaZip = out.ViaZip || got.ViaZip
		if first == nil {
			first = err
		}
	}
	for _, name := range copyNames() {
		if err := recoverCopy(name); err != nil {
			return out, err
		}
	}
	markets := claudeMarkets(in.log)
	var zips, gitOnly []string // the GitHub marketplaces, by what can fetch them
	for _, name := range slices.Sorted(maps.Keys(markets)) {
		if r, ok := markets[name].github(); ok && r.anthropic() {
			gitOnly = append(gitOnly, name)
		} else if ok {
			zips = append(zips, name)
		} else if managed(name, markets) {
			refresh(name, markets, nil)
		}
	}
	repoOf := func(name string) repo { r, _ := markets[name].github(); return r }
	update := func(cli *CLI) error { return cli.MarketplaceUpdate(req.Args...) }

	var why, err error
	if len(zips) > 0 {
		if hang, _ := git.Hangs(repoOf(zips[0]).source().URL); hang.After > 0 {
			why = hangs(git.Life(), repoOf(zips[0]), false)
		}
		if why == nil {
			if why, err = throughGit(git.Life(), cli, repoOf(zips[0]), update); err == nil {
				return out, first
			}
		}
		hung := errors.As(why, new(git.Hang))
		if !hung && !blamesGit(err) {
			return out, cmp.Or(first, err)
		}
		converted := false
		for _, name := range zips {
			if !hung && name != zips[0] {
				why = through(git.Life(), repoOf(name))
			}
			if why != nil {
				refresh(name, markets, why)
				converted = true
			}
		}
		if !converted || first != nil {
			return out, cmp.Or(first, err)
		}
	}
	if err := git.Stopped(); err != nil {
		return out, err
	}
	if len(gitOnly) == 0 {
		return out, cmp.Or(first, update(cli))
	}
	if why, err = throughGit(git.Life(), cli, repoOf(gitOnly[0]), update); errors.As(why, new(git.Hang)) {
		err = noWay(repoOf(gitOnly[0]), why)
	}
	return out, cmp.Or(first, err)
}

// needsGit is the GitHub repository claude has to reach with git for req.
func (in *Installer) needsGit(req Request, markets map[string]market) (repo, bool) {
	switch req.Op {
	case OpAdd:
		return githubRepo(req.Source)
	case OpRefresh:
		return markets[req.Target].github()
	}
	c, err := readCatalog(markets[req.ID.Source].Location)
	if err != nil {
		return repo{}, false
	}
	source, _ := c.source(req.ID.Name)
	r, _, ok := entryRepo(source)
	return r, ok
}
