package plugins

// The local copy of a marketplace, under the app data directory:
//
//	plugin-marketplaces/<name>/marketplace/   what claude is pointed at
//	plugin-marketplaces/<name>/origin.json    where it came from
//
// It is replaced by renaming the whole <name> directory, so the two stay
// together, and the one it replaced is put back when claude refuses the new one.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// OpenArchive makes the downloader of one repository; tests replace it, to serve
// ZIPs without a network.
var OpenArchive = func(git.SourceRef) *git.Archive { return git.NewArchive(nil) }

// errNotHere: the ZIP route has nothing to do for this request, so claude's own
// answer stands.
var errNotHere = errors.New("not a plugin the ZIP route can fetch")

// ── claude's registry ──

// market is an entry of claude's known_marketplaces.json, which is only read.
type market struct {
	Location         string
	Kind, Value, Ref string
}

func (m market) github() (repo, bool) {
	switch m.Kind {
	case "github":
		return repo{m.Value, m.Ref}, m.Value != ""
	case "git":
		r, ok := githubRepo(m.Value)
		if m.Ref != "" {
			r.Ref = m.Ref
		}
		return r, ok
	}
	return repo{}, false
}

// anthropic: claude takes the names of Anthropic's marketplaces from GitHub only,
// so a local copy could not be registered.
// shortcut: the whole owner, not claude's list of reserved names.
func (r repo) anthropic() bool {
	owner, _, _ := strings.Cut(r.Slug, "/")
	return strings.EqualFold(owner, "anthropics")
}

func stringOf(o *jsonc.Object, key string) string {
	if o == nil {
		return ""
	}
	v, _ := o.Get(key)
	s, _ := v.(string)
	return s
}

func objectOf(o *jsonc.Object, key string) *jsonc.Object {
	if o == nil {
		return nil
	}
	v, _ := o.Get(key)
	child, _ := v.(*jsonc.Object)
	return child
}

func claudeMarkets(log output.Log) map[string]market {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = paths.Join(userHome(), ".claude")
	}
	out := map[string]market{}
	path := paths.Join(dir, "plugins/known_marketplaces.json")
	data, err := readText(path)
	if err != nil {
		return out
	}
	v, err := parseJSON(data)
	if err != nil {
		log.Warnf("Failed to parse %s: %s", path, err)
		return out
	}
	all, _ := v.(*jsonc.Object)
	if all == nil {
		return out
	}
	for name, v := range all.All() {
		entry, _ := v.(*jsonc.Object)
		source := objectOf(entry, "source")
		m := market{Location: stringOf(entry, "installLocation"), Kind: stringOf(source, "source"), Ref: stringOf(source, "ref")}
		for _, key := range []string{"repo", "url", "path"} {
			if m.Value == "" {
				m.Value = stringOf(source, key)
			}
		}
		out[name] = m
	}
	return out
}

// ── our copies ──

// origin is what is remembered beside a copy.
type origin struct {
	Repo    string                  `json:"repo"`
	Ref     string                  `json:"ref,omitempty"`
	Commit  string                  `json:"commit"`
	Plugins map[string]originPlugin `json:"plugins,omitempty"` // those fetched from their own repository
}

// originPlugin is where the marketplace wants a plugin from, and the commit the
// copy holds of it, which may be an older one.
type originPlugin struct {
	Repo   string `json:"repo"`
	Ref    string `json:"ref,omitempty"`
	Path   string `json:"path,omitempty"`
	Commit string `json:"commit"`
}

func copiesRoot() string { return paths.Join(paths.AppDataDir(), "plugin-marketplaces") }

// safeName: a marketplace or plugin name that is one plain path component.
func safeName(name string) bool {
	return git.IsSafeTreeEntryName([]byte(name)) && !strings.HasPrefix(name, ".")
}

func copyDirOf(name string) string  { return paths.Join(copiesRoot(), name) }
func copyPathOf(name string) string { return paths.Join(copyDirOf(name), "marketplace") }
func movedAside(name string) string { return paths.Join(copiesRoot(), ".old-"+name) }

func readOrigin(name string) (origin, bool) {
	var o origin
	data, err := os.ReadFile(paths.Join(copyDirOf(name), "origin.json"))
	return o, err == nil && json.Unmarshal(data, &o) == nil && o.Repo != ""
}

// managed reports that claude reads the marketplace from our copy.
func managed(name string, markets map[string]market) bool {
	m := markets[name]
	if !safeName(name) || m.Kind != "directory" {
		return false
	}
	if _, ok := readOrigin(name); !ok {
		return false
	}
	ours, err1 := os.Stat(copyPathOf(name))
	theirs, err2 := os.Stat(m.Location)
	return err1 == nil && err2 == nil && os.SameFile(ours, theirs)
}

func copyNames() []string {
	entries, _ := os.ReadDir(copiesRoot())
	var out []string
	for _, e := range entries {
		if name := strings.TrimPrefix(e.Name(), ".old-"); safeName(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// holdsCopyOf reports that the reference is the repository of one of our copies,
// which git-backed "marketplace add" would be refused for.
func holdsCopyOf(reference string, markets map[string]market) bool {
	r, ok := githubRepo(reference)
	return ok && slices.ContainsFunc(copyNames(), func(name string) bool {
		o, _ := readOrigin(name)
		return managed(name, markets) && strings.EqualFold(o.Repo, r.Slug)
	})
}

func lockCopies() (*lock.Guard, error) { return lock.AcquireConfig("plugin marketplace copy", "") }

// recoverCopy puts a copy back that a crash left moved aside.
func recoverCopy(name string) error {
	if !safeName(name) || paths.Exists(copyDirOf(name)) {
		return nil
	}
	old := movedAside(name)
	if !paths.Exists(old) {
		return nil
	}
	held, err := lockCopies()
	if err != nil {
		return err
	}
	defer held.Release()
	if paths.Exists(copyDirOf(name)) {
		return nil
	}
	if err := os.Rename(old, copyDirOf(name)); err != nil {
		return osError(err)
	}
	return nil
}

// ── marketplace.json ──

type catalog struct {
	doc  *jsonc.Object
	root string // the marketplace's directory
}

func readCatalog(root string) (catalog, error) {
	data, err := readText(paths.Join(root, ".claude-plugin/marketplace.json"))
	if err != nil {
		return catalog{}, err
	}
	v, err := parseJSON(data)
	if err != nil {
		return catalog{}, err
	}
	doc, ok := v.(*jsonc.Object)
	if !ok {
		return catalog{}, errors.New("marketplace.json is not an object")
	}
	return catalog{doc, root}, nil
}

// entries are the plugins it lists; none without a doc.
func (c catalog) entries() (out []*jsonc.Object) {
	list, _ := c.doc.Get("plugins")
	values, _ := list.([]any)
	for _, v := range values {
		if e, _ := v.(*jsonc.Object); stringOf(e, "name") != "" {
			out = append(out, e)
		}
	}
	return out
}

func (c catalog) entry(plugin string) *jsonc.Object {
	for _, e := range c.entries() {
		if stringOf(e, "name") == plugin {
			return e
		}
	}
	return nil
}

func (c catalog) source(plugin string) (AvailableSource, bool) {
	e := c.entry(plugin)
	if e == nil {
		return AvailableSource{}, false
	}
	v, _ := e.Get("source")
	s, err := decodeAvailableSource(v)
	return s, err == nil
}

// entryRepo is the GitHub repository an entry's source names, and the folder in
// it.
func entryRepo(s AvailableSource) (r repo, folder string, ok bool) {
	switch s.Tag {
	case "github":
		r, ok = repo{Slug: s.Location}, strings.Count(s.Location, "/") == 1
	case "url", "git-subdir":
		r, ok = githubRepo(s.Location)
	default:
		return repo{}, "", false
	}
	if s.SHA != nil {
		r.Ref = *s.SHA
	} else if s.Ref != nil {
		r.Ref = *s.Ref
	}
	if s.Tag == "git-subdir" {
		folder = strings.Trim(stripDotSlash(s.Subdir), "/")
	}
	return r, folder, ok
}

// version is what the plugin's folder, else its entry, calls itself; "" for none.
func (c catalog) version(plugin string) (version string, present bool) {
	e := c.entry(plugin)
	source, ok := c.source(plugin)
	if e == nil || !ok || source.Tag != "" {
		return "", false
	}
	folder := filepath.FromSlash(source.Location)
	if !strings.HasPrefix(source.Location, "./") && source.Location != "." {
		folder = filepath.Join(filepath.FromSlash(stringOf(objectOf(c.doc, "metadata"), "pluginRoot")), folder)
	}
	if !filepath.IsLocal(filepath.Clean(folder)) {
		return "", false
	}
	if m, err := readManifest(paths.Join(c.root, folder)); err == nil && m != nil && m.Version != nil {
		return *m.Version, true
	}
	return stringOf(e, "version"), true
}

// parseVersion reads "1.2.3" or "v1.2-rc1"; false for a commit id, "unknown"…
func parseVersion(s string) (numbers [3]uint64, pre string, ok bool) {
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "v"), "+")
	s, pre, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > len(numbers) {
		return numbers, "", false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return numbers, "", false
		}
		numbers[i] = n
	}
	return numbers, pre, true
}

func versionLess(a, b string) bool {
	x, preX, _ := parseVersion(a)
	y, preY, _ := parseVersion(b)
	if c := slices.Compare(x[:], y[:]); c != 0 {
		return c < 0
	}
	if preX == "" || preY == "" {
		return preX != "" && preY == ""
	}
	return slices.CompareFunc(strings.Split(preX, "."), strings.Split(preY, "."), compareIdentifiers) < 0
}

// compareIdentifiers orders two parts of a prerelease as SemVer does: numbers by
// value and before words. They may be longer than any integer type.
func compareIdentifiers(a, b string) int {
	number := func(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
	switch x, y := number(a), number(b); {
	case x && y:
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	case x:
		return -1
	case y:
		return 1
	}
	return strings.Compare(a, b)
}

// installedFrom maps the installed plugins of a marketplace to their newest
// version in any scope.
func installedFrom(installed []InstalledPlugin, market string) map[string]string {
	out := map[string]string{}
	for _, p := range installed {
		id, err := ParseID(p.ID)
		if err != nil || id.Source != market {
			continue
		}
		if have, ok := out[id.Name]; !ok || versionLess(have, p.Version) {
			out[id.Name] = p.Version
		}
	}
	return out
}

// checkVersions refuses a copy that would take an installed plugin backwards,
// and names jumps of the major version.
func checkVersions(next catalog, installed map[string]string, market string) (notes []string, _ error) {
	for _, name := range slices.Sorted(maps.Keys(installed)) {
		old := installed[name]
		version, present := next.version(name)
		oldNumbers, _, was := parseVersion(old)
		if !present || !was {
			continue // gone, not in this copy, or tracked by commit
		}
		numbers, _, is := parseVersion(version)
		switch {
		case !is:
			return nil, &ZipError{Text: fmt.Sprintf("%s@%s: the ZIP gives no version, so it cannot be told whether it is older than the installed %s; nothing was changed", name, market, old)}
		case versionLess(version, old):
			return nil, &ZipError{Text: fmt.Sprintf("%s@%s: the ZIP holds version %s, older than the installed %s; nothing was changed", name, market, version, old)}
		case numbers[0] > oldNumbers[0]:
			notes = append(notes, fmt.Sprintf("%s@%s has a new major version: %s -> %s", name, market, old, version))
		}
	}
	return notes, nil
}

// ── the ZIP route ──

// fetcher is one run of the route.
type fetcher struct {
	in      *Installer
	req     Request
	why     error    // why git did not work; nil when that is not why
	fetched []string // "owner/repo@commit", for the note
}

func (f *fetcher) open(r repo) (*git.Archive, *git.Credentials) {
	switch {
	case f.req.Archive != "" && f.req.StrictArchive:
		return git.NewStrictFileArchive(f.req.Archive), nil
	case f.req.Archive != "":
		return git.NewFileArchive(f.req.Archive), nil
	}
	var auth *git.Credentials
	if f.in.Token != nil {
		if token := f.in.Token(r.source().URL); token != "" {
			auth = &git.Credentials{Username: "x-access-token", Password: token}
		}
	}
	a := OpenArchive(r.source())
	a.Deadline = time.Now().Add(spawnTimeout)
	return a, auth
}

// fetch writes folder of r into dest/folder and returns the commit. name is the
// marketplace it is for, "" when that is not known yet.
func (f *fetcher) fetch(r repo, folder, dest, name string) (commit string, _ error) {
	archive, auth := f.open(r)
	defer archive.Close()
	snapshot, err := archive.Resolve(r.source(), auth)
	if err == nil {
		err = archive.Verify(snapshot, []string{folder})
	}
	if err == nil {
		err = archive.Materialize(snapshot, []string{folder}, dest)
	}
	if err != nil {
		f.in.log.Debugf("ZIP of %s: %s", r.Slug, err)
		return "", f.failure(r, name, err)
	}
	commit = snapshot.CommitOID
	f.fetched = append(f.fetched, r.Slug+"@"+commit[:7])
	return commit, nil
}

// add puts a plugin of another repository into the copy.
func (f *fetcher) add(p, market string, r repo, folder, stage, tree string) (originPlugin, error) {
	scratch := paths.Join(stage, "plugin-"+p)
	commit, err := f.fetch(r, folder, scratch, market)
	if err != nil {
		return originPlugin{}, err
	}
	to := paths.Join(tree, "_aghub/"+p)
	if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o777), os.RemoveAll(to)); err != nil {
		return originPlugin{}, osError(err)
	}
	if err := os.Rename(filepath.Join(scratch, filepath.FromSlash(folder)), to); err != nil {
		return originPlugin{}, &ZipError{Text: fmt.Sprintf("%s holds no folder %q for %s@%s", r.Slug, folder, p, market)}
	}
	return originPlugin{r.Slug, r.Ref, folder, commit}, nil
}

// failure says what was tried and how to get r anyway: commands that end with
// what was asked for.
func (f *fetcher) failure(r repo, name string, zipErr error) error {
	// Only ArchiveError words are ours; the rest may name temp paths.
	reason := "the ZIP could not be unpacked"
	var archive *git.ArchiveError
	if errors.As(zipErr, &archive) && !strings.Contains(archive.Msg, filepath.Clean(os.TempDir())) {
		reason = archive.Msg
	}
	if f.req.Archive != "" {
		return &ZipError{Text: fmt.Sprintf("could not import %s from the ZIP: %s", r.Slug, strings.ReplaceAll(reason, f.req.Archive, "<file.zip>"))}
	}
	tried := ""
	if f.why != nil {
		tried = "\n  git: " + gitReason(f.why)
	}
	scope := ""
	if f.req.Scope != ScopeGlobal && f.req.Scope != "" {
		scope = " --scope " + f.req.Scope.cli()
	}
	then := byHand(r, name)
	switch f.req.Op {
	case OpAdd:
		source := r.Slug
		if r.Ref != "" {
			source += "#" + r.Ref
		}
		then = download(r) + "\n  aghub-cli plugin marketplace add " + source + scope + " --archive <file.zip>"
	case OpInstall:
		then += "\n  aghub-cli plugin install " + f.req.ID.String() + scope
	}
	address, _ := git.DownloadURL(r.source())
	blocked := &git.Blocked{Source: "https://github.com/" + r.Slug, Ref: r.Ref, Marketplace: name, Download: address}
	if f.why != nil {
		blocked.Routes = append(blocked.Routes, git.BlockedRoute{Route: "git-https", Reason: git.RedactURLUserinfo(gitReason(f.why))})
	}
	blocked.Routes = append(blocked.Routes, git.BlockedRoute{Route: "zip-download", Reason: git.RedactURLUserinfo(reason)})
	return &ZipError{Text: git.RedactURLUserinfo("could not fetch " + r.Slug + ". Routes tried:" + tried + "\n  ZIP download: " + reason + "\nDownload " + then), Blocked: blocked}
}

func download(r repo) string {
	address, _ := git.DownloadURL(r.source())
	return address + " in a browser, then run:"
}

// byHand is how to bring a repository's ZIP into the marketplace name.
func byHand(r repo, name string) string {
	return download(r) + "\n  aghub-cli plugin marketplace update " + name + " --archive <file.zip>"
}

// gitReason is the line of git's output that says what happened.
func gitReason(err error) string {
	lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
	for _, line := range lines {
		if i := strings.Index(line, "fatal: "); i >= 0 {
			return strings.TrimSpace(line[i:])
		}
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

func (f *fetcher) note() string {
	how := "Updated the local copy from the ZIP download: "
	switch {
	case f.req.Archive != "":
		how = "Imported from the ZIP file: "
	case errors.Is(f.why, git.ErrNoGit):
		how = "git is not installed; used the ZIP download: "
	case f.why != nil:
		how = "git could not reach github.com; used the ZIP download: "
	}
	return how + strings.Join(f.fetched, ", ")
}

func installedInfo(cli *CLI, id ID, scope InstallScope) (InstalledInfo, error) {
	p, found, err := findInstalled(cli, id, scope)
	if err == nil && !found {
		err = fmt.Errorf("plugin %s not found in CLI list after operation", id)
	}
	if err != nil {
		return InstalledInfo{}, err
	}
	return InstalledInfo{string(scope), p.InstallPath, p.Version, p.InstalledAt, p.LastUpdated}, nil
}

// content is the repository the marketplace name (of an add: not yet known)
// comes from.
func (f *fetcher) content(name string, markets map[string]market) (repo, bool) {
	if f.req.Op == OpAdd {
		return githubRepo(f.req.Source)
	}
	if managed(name, markets) {
		o, _ := readOrigin(name)
		return repo{o.Repo, o.Ref}, true
	}
	return markets[name].github()
}

// external is the repository an entry has to be fetched from on its own; false
// when the marketplace's copy already holds it.
func external(c catalog, plugin string, market repo) (r repo, folder string, ok bool) {
	source, found := c.source(plugin)
	if !found {
		return repo{}, "", false
	}
	r, folder, ok = entryRepo(source)
	if ok && sameRepo(r, market) {
		ok = false
	}
	return r, folder, ok
}

func sameRepo(entry, market repo) bool {
	return strings.EqualFold(entry.Slug, market.Slug) && (entry.Ref == "" || entry.Ref == market.Ref)
}

// unpoint turns the entries a copy rewrote back into the repositories they came
// from.
func (c catalog) unpoint(held map[string]originPlugin) {
	for name, o := range held {
		e := c.entry(name)
		if e == nil {
			continue
		}
		source := jsonc.NewObject()
		source.Set("source", "git-subdir")
		source.Set("url", repo{Slug: o.Repo}.source().URL)
		source.Set("path", o.Path)
		if o.Ref != "" {
			source.Set("ref", o.Ref)
		}
		e.Set("source", source)
	}
}

// pointAtCopy rewrites the sources of the entries the copy now holds.
func pointAtCopy(c catalog, market repo, held map[string]originPlugin) error {
	changed := false
	for _, e := range c.entries() {
		name := stringOf(e, "name")
		source, _ := c.source(name)
		r, folder, ok := entryRepo(source)
		switch _, fetched := held[name]; {
		case ok && sameRepo(r, market):
			e.Set("source", "./"+folder)
		case ok && fetched:
			e.Set("source", "./_aghub/"+name)
		default:
			continue
		}
		changed = true
	}
	if !changed {
		return nil // the file stays byte for byte
	}
	text, err := output.Marshal(c.doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(paths.Join(c.root, ".claude-plugin/marketplace.json"), text, 0o666); err != nil {
		return osError(err)
	}
	return nil
}

// viaZip builds a new copy of the marketplace, holding also the plugins it needs
// from other repositories, puts it in place of the old one and lets claude work
// from it. errNotHere means that nothing was done.
func (in *Installer) viaZip(cli *CLI, req Request, name string, markets map[string]market, why error) (Result, error) {
	f := &fetcher{in: in, req: req, why: why}
	src, ok := f.content(name, markets)
	switch {
	case req.Archive == "" && (!ok || src.anthropic()):
		return Result{}, errNotHere
	case !ok:
		return Result{}, &ZipError{Text: "--archive takes a ZIP of a GitHub marketplace, and " + strconv.Quote(cmp.Or(name, req.Source)) + " is not one"}
	case src.anthropic():
		return Result{}, &ZipError{Text: "claude takes Anthropic's marketplaces from GitHub only, so " + src.Slug + " cannot be imported from a ZIP"}
	}
	copyOf := func(name string) (o origin) { // else a leftover of a marketplace removed since
		if managed(name, markets) {
			o, _ = readOrigin(name)
		}
		return o
	}
	previous := copyOf(name)
	// The marketplace as claude has it, its plugins with their real sources.
	current, _ := readCatalog(markets[name].Location)
	current.unpoint(previous.Plugins)

	if req.Op == OpInstall && current.entry(req.ID.Name) != nil {
		source, known := current.source(req.ID.Name)
		if _, _, ok := entryRepo(source); !ok && !(known && source.Tag == "") {
			return Result{}, errNotHere // claude fetches it from elsewhere by itself
		}
	}

	root := copiesRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Result{}, osError(err)
	}
	stage, err := os.MkdirTemp(root, ".new-")
	if err != nil {
		return Result{}, osError(err)
	}
	defer os.RemoveAll(stage)
	next := paths.Join(stage, "out")
	tree := paths.Join(next, "marketplace")

	plugin := req.ID.Name // "" for all
	var wanted []string   // of other repositories
	if req.Archive != "" {
		wanted = current.pluginsOfZip(req.Archive, src)
	}
	byItself := len(wanted) > 0 // the ZIP is of plugins, not of the marketplace

	// An install works with the marketplace claude has, as claude does; so does an
	// update that cannot get the new one. Then only the plugin's own ZIP is missing.
	_, _, apart := external(current, plugin, src)
	asItIs := byItself || apart && req.Op == OpInstall
	fresh, commit := catalog{current.doc, tree}, previous.Commit
	if !asItIs {
		got, err := f.fetch(src, "", tree, name)
		if err != nil && !apart {
			return Result{}, err
		}
		if asItIs = err != nil; !asItIs {
			commit = got
			if fresh, err = readCatalog(tree); err != nil {
				return Result{}, &ZipError{Text: src.Slug + " holds no readable .claude-plugin/marketplace.json: it is not a marketplace"}
			}
		}
	}
	if asItIs {
		// What claude has, over what a refused ZIP may have left, without git's history.
		if err := errors.Join(os.RemoveAll(tree), os.CopyFS(tree, os.DirFS(current.root)), os.RemoveAll(paths.Join(tree, ".git"))); err != nil {
			return Result{}, osError(err)
		}
	}
	declared := stringOf(fresh.doc, "name")
	if !safeName(declared) || name != "" && declared != name {
		return Result{}, &ZipError{Text: fmt.Sprintf("the marketplace in %s calls itself %q, expected %q", src.Slug, declared, name)}
	}
	if name == "" {
		name = declared
		if err := recoverCopy(name); err != nil {
			return Result{}, err
		}
		if previous = copyOf(name); previous.Repo != "" && !strings.EqualFold(previous.Repo, src.Slug) {
			return Result{}, &ZipError{Text: fmt.Sprintf("the marketplace %s is a local copy of %s; remove it first", name, previous.Repo)}
		}
	}
	installed, err := cli.PluginList()
	if err != nil {
		return Result{}, err
	}
	mine := installedFrom(installed, name)

	switch {
	case plugin != "":
		wanted = []string{plugin}
	case req.Archive == "":
		wanted = slices.Sorted(maps.Keys(mine))
		for p := range previous.Plugins {
			if _, ok := mine[p]; !ok {
				wanted = append(wanted, p)
			}
		}
	}
	held := map[string]originPlugin{}
	var failed error
	for _, p := range wanted {
		r, folder, ok := external(fresh, p, src)
		if ok && safeName(p) {
			if o, err := f.add(p, name, r, folder, stage, tree); err == nil {
				held[p] = o
			} else {
				failed = err
			}
		}
	}
	if failed != nil && (plugin != "" || byItself && len(held) == 0) {
		return Result{}, failed
	}
	var notes []string
	if plugin == "" && !byItself {
		for _, p := range slices.Sorted(maps.Keys(mine)) {
			r, _, ok := external(fresh, p, src)
			if _, got := held[p]; ok && !got && (r.Ref == "" || r.Ref != previous.Plugins[p].Commit) {
				notes = append(notes, fmt.Sprintf("%s@%s comes from %s and still needs its own ZIP to be updated. Download %s", p, name, r.Slug, byHand(r, name)))
			}
		}
	}

	// From here on, under the lock: nothing is downloaded any more.
	if err := git.Stopped(); err != nil {
		return Result{}, err
	}
	guard, err := lockCopies()
	if err != nil {
		return Result{}, err
	}
	defer guard.Release()
	markets = claudeMarkets(in.log)
	registered := managed(name, markets)
	for p, o := range copyOf(name).Plugins {
		from, to := paths.Join(copyPathOf(name), "_aghub/"+p), paths.Join(tree, "_aghub/"+p)
		_, done := held[p]
		r, folder, ok := external(fresh, p, src)
		if done || !ok || !safeName(p) || !paths.IsDir(from) {
			continue
		}
		if !paths.Exists(to) {
			if err := os.CopyFS(to, os.DirFS(from)); err != nil {
				return Result{}, osError(err)
			}
		}
		// The old content, but where the marketplace now wants it from: the next ZIP
		// is judged by that.
		held[p] = originPlugin{r.Slug, r.Ref, folder, o.Commit}
	}
	if err := pointAtCopy(fresh, src, held); err != nil {
		return Result{}, err
	}
	state, err := json.MarshalIndent(origin{src.Slug, src.Ref, commit, held}, "", "  ")
	if err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(paths.Join(next, "origin.json"), state, 0o666); err != nil {
		return Result{}, osError(err)
	}
	jumps, err := checkVersions(fresh, mine, name)
	if err != nil {
		return Result{}, err
	}

	had, undo, err := swapIn(name, next)
	if err != nil {
		return Result{}, err
	}
	fresh.root = copyPathOf(name)
	out, err := in.fromCopy(cli, req, name, registered, installed, fresh)
	if err != nil {
		// Put the previous copy back, so that the next run starts over. A first
		// copy claude already points at has to stay: there is nothing to return to.
		if had || !managed(name, claudeMarkets(in.log)) {
			if err := undo(); err != nil {
				in.log.Warnf("Failed to restore the previous copy of %s: %s", name, err)
			}
		}
		if registered {
			if err := cli.MarketplaceUpdate(name); err != nil {
				in.log.Warnf("Failed to reload the previous copy of %s: %s", name, err)
			}
		}
		return Result{}, err
	}
	if err := os.RemoveAll(movedAside(name)); err != nil {
		in.log.Warnf("Failed to remove the replaced copy of %s: %s", name, err)
	}
	out.Notes = append(append([]string{f.note()}, jumps...), notes...)
	out.ViaZip = req.Archive == "" && len(f.fetched) > 0
	return out, nil
}

// swapIn puts next in place of the copy; undo goes back to what was there.
func swapIn(name, next string) (had bool, undo func() error, _ error) {
	dir, old := copyDirOf(name), movedAside(name)
	if err := os.RemoveAll(old); err != nil {
		return false, nil, osError(err)
	}
	if had = paths.Exists(dir); had {
		if err := os.Rename(dir, old); err != nil {
			return had, nil, osError(err)
		}
	}
	back := func() error {
		if !had {
			return nil
		}
		return os.Rename(old, dir)
	}
	if err := os.Rename(next, dir); err != nil {
		return had, nil, osError(errors.Join(err, back()))
	}
	return had, func() error {
		if err := os.Rename(dir, next); err != nil {
			return err
		}
		return back()
	}, nil
}

// fromCopy lets claude work from the copy that is now in place.
func (in *Installer) fromCopy(cli *CLI, req Request, name string, registered bool, before []InstalledPlugin, next catalog) (out Result, err error) {
	if registered {
		err = cli.MarketplaceUpdate(name)
	} else {
		scope := req.Scope
		if req.Op != OpAdd {
			scope = ScopeGlobal
		}
		err = cli.run("plugin", "marketplace", "add", copyPathOf(name), "--scope", scope.cli())
	}
	if err != nil {
		return out, err
	}
	switch req.Op {
	case OpInstall, OpUpdate:
		return in.claudeStep(cli, req)
	case OpAdd:
		list, err := cli.MarketplaceList()
		if err != nil {
			return out, err
		}
		i := slices.IndexFunc(list, func(m Marketplace) bool { return m.Name == name })
		if i < 0 {
			return out, fmt.Errorf("claude accepted the marketplace %s but does not list it", name)
		}
		out.Marketplace = list[i]
		return out, nil
	}
	if req.Archive == "" {
		return out, nil
	}
	// The last resort finishes the job: nothing later can download for it.
	for _, p := range before {
		id, err := ParseID(p.ID)
		if err != nil || id.Source != name {
			continue
		}
		// Without a version only claude can tell whether the files changed.
		if version, present := next.version(id.Name); !present || version != "" && version == p.Version {
			continue
		}
		scope := InstallScope(p.Scope)
		if p.Scope == "user" {
			scope = ScopeGlobal
		}
		if err := cli.PluginUpdate(id, scope); err != nil {
			return out, err
		}
	}
	return out, nil
}

// pluginsOfZip are the plugins of other repositories that the ZIP holds, none when
// it is the marketplace's.
func (c catalog) pluginsOfZip(file string, market repo) (out []string) {
	is := func(r repo) bool { // by the name of the ZIP's top folder
		archive := git.NewFileArchive(file)
		defer archive.Close()
		_, err := archive.Resolve(git.SourceRef{URL: r.source().URL}, nil)
		return err == nil
	}
	if is(market) {
		return nil
	}
	of := map[string]bool{} // reading a ZIP hashes all of it
	for _, e := range c.entries() {
		name := stringOf(e, "name")
		r, _, ok := external(c, name, market)
		if !ok {
			continue
		}
		if _, asked := of[r.Slug]; !asked {
			of[r.Slug] = is(r)
		}
		if of[r.Slug] {
			out = append(out, name)
		}
	}
	return out
}
