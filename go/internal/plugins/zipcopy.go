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
	"io/fs"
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
	old := paths.Join(copiesRoot(), ".old-"+name)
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

func readCatalog(root string, log output.Log) (catalog, error) {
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

func (c catalog) entry(plugin string) *jsonc.Object {
	list, _ := c.doc.Get("plugins")
	entries, _ := list.([]any)
	for _, v := range entries {
		if e, _ := v.(*jsonc.Object); stringOf(e, "name") == plugin {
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
	return preX != preY && preX != "" && (preY == "" || preX < preY)
}

// checkVersions refuses a copy that would take an installed plugin backwards,
// and names jumps of the major version.
func checkVersions(next catalog, installed []InstalledPlugin, market string) (notes []string, _ error) {
	newest := map[string]string{}
	var names []string
	for _, p := range installed {
		id, err := ParseID(p.ID)
		if err != nil || id.Source != market {
			continue
		}
		if _, ok := newest[id.Name]; !ok {
			names = append(names, id.Name)
			newest[id.Name] = p.Version
		} else if versionLess(newest[id.Name], p.Version) {
			newest[id.Name] = p.Version
		}
	}
	for _, name := range names {
		old := newest[name]
		version, present := next.version(name)
		oldNumbers, _, was := parseVersion(old)
		if !present || !was {
			continue // gone, not in this copy, or tracked by commit
		}
		numbers, _, is := parseVersion(version)
		switch {
		case !is:
			return nil, &ZipError{fmt.Sprintf("%s@%s: the ZIP gives no version, so it cannot be told whether it is older than the installed %s; nothing was changed", name, market, old)}
		case versionLess(version, old):
			return nil, &ZipError{fmt.Sprintf("%s@%s: the ZIP holds version %s, older than the installed %s; nothing was changed", name, market, version, old)}
		case numbers[0] > oldNumbers[0]:
			notes = append(notes, fmt.Sprintf("%s@%s moves to a new major version: %s -> %s", name, market, old, version))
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
	source := r.source()
	if f.req.Archive != "" {
		return git.NewFileArchive(f.req.Archive), nil
	}
	var auth *git.Credentials
	if f.in.Token != nil {
		if token := f.in.Token(source.URL); token != "" {
			auth = &git.Credentials{Username: "x-access-token", Password: token}
		}
	}
	a := OpenArchive(source)
	a.Deadline = time.Now().Add(spawnTimeout)
	return a, auth
}

// fetch writes folder of r into dest/folder and returns the commit.
func (f *fetcher) fetch(r repo, folder, dest, command string) (commit string, _ error) {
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
		return "", f.routes(r, command, err)
	}
	commit = snapshot.CommitOID
	f.fetched = append(f.fetched, r.Slug+"@"+commit[:7])
	return commit, nil
}

// routes says what was tried and how to get the plugin anyway.
func (f *fetcher) routes(r repo, command string, zipErr error) error {
	// Only ArchiveError words are ours; the rest may name temp paths.
	reason := "the ZIP could not be unpacked"
	var archive *git.ArchiveError
	if errors.As(zipErr, &archive) && !strings.Contains(archive.Msg, filepath.Clean(os.TempDir())) {
		reason = archive.Msg
	}
	if f.req.Archive != "" {
		return &ZipError{fmt.Sprintf("could not import %s from the ZIP: %s", r.Slug, strings.ReplaceAll(reason, f.req.Archive, "<file.zip>"))}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "could not fetch %s. Routes tried:", r.Slug)
	if f.why != nil {
		b.WriteString("\n  git: " + gitReason(f.why))
	}
	b.WriteString("\n  ZIP download: " + reason)
	address, _ := git.DownloadURL(r.source())
	fmt.Fprintf(&b, "\nDownload %s in a browser, then run:\n  aghub-cli %s --archive <file.zip>", address, command)
	return &ZipError{git.RedactURLUserinfo(b.String())}
}

// gitReason is the line of git's or claude's output that says what happened.
func gitReason(err error) string {
	message := strings.TrimSpace(err.Error())
	lines := strings.Split(message, "\n")
	for _, line := range lines {
		if i := strings.Index(line, "fatal: "); i >= 0 {
			return git.RedactURLUserinfo(strings.TrimSpace(line[i:]))
		}
	}
	if errors.Is(err, git.ErrNoGit) || strings.Contains(message, "ENOENT") || strings.HasSuffix(message, "Failed to clone repository:") {
		return "git could not be run"
	}
	return git.RedactURLUserinfo(strings.TrimSpace(lines[len(lines)-1]))
}

func (f *fetcher) note() []string {
	if len(f.fetched) == 0 {
		return nil
	}
	list := strings.Join(f.fetched, ", ")
	switch {
	case f.req.Archive != "":
		return []string{"Imported from the ZIP file: " + list}
	case errors.Is(f.why, git.ErrNoGit):
		return []string{"git is not installed; used the ZIP download: " + list}
	case f.why != nil:
		return []string{"git could not reach github.com; used the ZIP download: " + list}
	}
	return []string{"Updated the local copy from the ZIP download: " + list}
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
	list, _ := c.doc.Get("plugins")
	entries, _ := list.([]any)
	for _, v := range entries {
		e, _ := v.(*jsonc.Object)
		name := stringOf(e, "name")
		source, found := c.source(name)
		if !found {
			continue
		}
		r, folder, ok := entryRepo(source)
		switch _, fetched := held[name]; {
		case ok && sameRepo(r, market):
			e.Set("source", "./"+folder)
		case ok && fetched:
			e.Set("source", "./_aghub/"+name)
		}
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

// viaZip fetches the marketplace, and the plugins it needs, as ZIPs into a new
// copy, puts that in place of the old one and lets claude work from it.
func (in *Installer) viaZip(cli *CLI, req Request, name string, markets map[string]market, why error) (Result, error) {
	f := &fetcher{in: in, req: req, why: why}
	src, ok := f.content(name, markets)
	if !ok {
		if req.Archive != "" {
			return Result{}, &ZipError{"--archive takes a ZIP of a GitHub marketplace, and " + strconv.Quote(cmp.Or(name, req.Source)) + " is not one"}
		}
		return Result{}, errNotHere
	}
	// claude takes the names of Anthropic's marketplaces from GitHub only, so a
	// local copy could not be registered.
	// shortcut: the whole owner, not claude's list of reserved names.
	if owner, _, _ := strings.Cut(src.Slug, "/"); strings.EqualFold(owner, "anthropics") {
		if req.Archive != "" {
			return Result{}, &ZipError{"claude takes Anthropic's marketplaces from GitHub only, so " + src.Slug + " cannot be imported from a ZIP"}
		}
		return Result{}, errNotHere
	}
	// Before a download: claude may be asked again about an unknown plugin.
	if req.Op == OpInstall || req.Op == OpUpdate {
		if c, err := readCatalog(markets[name].Location, in.log); err == nil && c.entry(req.ID.Name) == nil && !managed(name, markets) {
			return Result{}, errNotHere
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

	command := "plugin marketplace add " + src.Slug
	if req.Op != OpAdd {
		command = "plugin marketplace update " + name
	}

	// A ZIP given by hand may be of one plugin's own repository instead of the
	// marketplace's; then the marketplace stays what claude has.
	plugin, onlyPlugin := "", false
	if req.Op == OpInstall || req.Op == OpUpdate {
		plugin = req.ID.Name
	}
	var commit string
	if req.Archive != "" && req.Op == OpRefresh {
		if current, err := readCatalog(markets[name].Location, in.log); err == nil {
			if o, ok := readOrigin(name); ok && managed(name, markets) {
				current.unpoint(o.Plugins)
			}
			if p := current.pluginOfZip(req.Archive, src); p != "" {
				plugin, onlyPlugin = p, true
				if err := copyTree(current.root, tree); err != nil {
					return Result{}, err
				}
				if err := os.RemoveAll(paths.Join(tree, ".git")); err != nil {
					return Result{}, osError(err)
				}
				if o, ok := readOrigin(name); ok {
					commit = o.Commit
				}
			}
		}
	}
	if !onlyPlugin {
		if commit, err = f.fetch(src, "", tree, command); err != nil {
			return Result{}, err
		}
	}

	fresh, err := readCatalog(tree, in.log)
	if err != nil {
		return Result{}, &ZipError{src.Slug + " holds no readable .claude-plugin/marketplace.json: it is not a marketplace"}
	}
	if o, ok := readOrigin(name); ok && onlyPlugin && managed(name, markets) {
		fresh.unpoint(o.Plugins)
	}
	declared := stringOf(fresh.doc, "name")
	if !safeName(declared) || name != "" && declared != name {
		return Result{}, &ZipError{fmt.Sprintf("the marketplace in %s calls itself %q, expected %q", src.Slug, declared, name)}
	}
	name = declared
	command = "plugin marketplace update " + name
	if err := recoverCopy(name); err != nil {
		return Result{}, err
	}

	installed, err := cli.PluginList()
	if err != nil {
		return Result{}, err
	}
	previous, _ := readOrigin(name)
	switch {
	case !managed(name, markets):
		previous.Plugins = nil // a leftover of a marketplace removed since
	case req.Op == OpAdd && !strings.EqualFold(previous.Repo, src.Slug):
		return Result{}, &ZipError{fmt.Sprintf("the marketplace %s is a local copy of %s; remove it first", name, previous.Repo)}
	}

	var wanted []string
	if plugin != "" {
		wanted = append(wanted, plugin)
	}
	if (req.Op == OpAdd || req.Op == OpRefresh) && req.Archive == "" {
		for p := range previous.Plugins {
			wanted = append(wanted, p)
		}
		for _, p := range installed {
			if id, err := ParseID(p.ID); err == nil && id.Source == name {
				wanted = append(wanted, id.Name)
			}
		}
		slices.Sort(wanted)
		wanted = slices.Compact(wanted)
	}

	held := map[string]originPlugin{}
	for _, p := range wanted {
		r, folder, ok := external(fresh, p, src)
		if !ok || !safeName(p) {
			if p == plugin && fresh.entry(p) == nil {
				return Result{}, errNotHere
			}
			if source, found := fresh.source(p); p == plugin && found && source.Tag != "" {
				if r, _, github := entryRepo(source); !github || !sameRepo(r, src) {
					return Result{}, errNotHere // not on GitHub
				}
			}
			continue
		}
		if req.Archive != "" && !onlyPlugin {
			if _, have := previous.Plugins[p]; have {
				continue
			}
			address, _ := git.DownloadURL(r.source())
			return Result{}, &ZipError{fmt.Sprintf("%s@%s comes from %s, which is not in the marketplace's ZIP. Download %s in a browser, then run:\n  aghub-cli %s --archive <file.zip>",
				p, name, r.Slug, address, command)}
		}
		scratch := paths.Join(stage, "plugin-"+p)
		c, err := f.fetch(r, folder, scratch, command)
		if err != nil {
			return Result{}, err
		}
		from := scratch
		if folder != "" {
			from = paths.Join(scratch, folder)
		}
		to := paths.Join(tree, "_aghub/"+p)
		if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
			return Result{}, osError(err)
		}
		if err := os.RemoveAll(to); err != nil {
			return Result{}, osError(err)
		}
		if err := os.Rename(from, to); err != nil {
			return Result{}, &ZipError{fmt.Sprintf("%s holds no folder %q for %s@%s", r.Slug, folder, p, name)}
		}
		held[p] = originPlugin{r.Slug, r.Ref, folder, c}
	}

	// From here on, under the lock: nothing is downloaded any more.
	guard, err := lockCopies()
	if err != nil {
		return Result{}, err
	}
	defer guard.Release()
	markets = claudeMarkets(in.log)
	registered := managed(name, markets)
	if current, ok := readOrigin(name); ok && registered {
		for p, o := range current.Plugins {
			from := paths.Join(copyPathOf(name), "_aghub/"+p)
			if _, done := held[p]; done || !safeName(p) || !isDir(from) {
				continue
			}
			if _, _, ok := external(fresh, p, src); !ok {
				continue
			}
			to := paths.Join(tree, "_aghub/"+p)
			if !paths.Exists(to) {
				if err := copyTree(from, to); err != nil {
					return Result{}, err
				}
			}
			held[p] = o
		}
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
	notes, err := checkVersions(fresh, installed, name)
	if err != nil {
		return Result{}, err
	}

	// Swap.
	dir, old := copyDirOf(name), paths.Join(root, ".old-"+name)
	if err := os.RemoveAll(old); err != nil {
		return Result{}, osError(err)
	}
	had := paths.Exists(dir)
	if had {
		if err := os.Rename(dir, old); err != nil {
			return Result{}, osError(err)
		}
	}
	if err := os.Rename(next, dir); err != nil {
		if had {
			err = errors.Join(err, os.Rename(old, dir))
		}
		return Result{}, osError(err)
	}

	fresh.root = copyPathOf(name)
	out, err := in.fromCopy(cli, req, name, registered, installed, fresh)
	if err != nil {
		// Put the previous copy back, so that the next run starts over. A first
		// copy claude already points at has to stay: there is nothing to return to.
		if had || !managed(name, claudeMarkets(in.log)) {
			if undo := os.Rename(dir, paths.Join(stage, "refused")); undo != nil {
				in.log.Warnf("Failed to take back the new copy of %s: %s", name, undo)
			} else if had {
				if undo := os.Rename(old, dir); undo != nil {
					in.log.Warnf("Failed to restore the previous copy of %s: %s", name, undo)
				}
			}
		}
		if registered {
			if undo := cli.MarketplaceUpdate(name); undo != nil {
				in.log.Warnf("Failed to reload the previous copy of %s: %s", name, undo)
			}
		}
		return Result{}, err
	}
	if err := os.RemoveAll(old); err != nil {
		in.log.Warnf("Failed to remove the replaced copy of %s: %s", name, err)
	}
	out.Notes = append(append(out.Notes, f.note()...), notes...)
	return out, nil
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
		if version, ok := at(next, id.Name); !ok || version == p.Version {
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

func at(c catalog, plugin string) (string, bool) {
	version, present := c.version(plugin)
	return version, present && version != ""
}

// pluginOfZip is the plugin of another repository that the ZIP is of, "" when it
// is the marketplace's or cannot be told.
func (c catalog) pluginOfZip(file string, market repo) string {
	// openZip compares the top folder with the repository's name, so asking it is
	// how that name is matched everywhere.
	is := func(r repo) bool {
		archive := git.NewFileArchive(file)
		defer archive.Close()
		_, err := archive.Resolve(git.SourceRef{URL: r.source().URL}, nil)
		return err == nil
	}
	if is(market) {
		return ""
	}
	list, _ := c.doc.Get("plugins")
	entries, _ := list.([]any)
	for _, v := range entries {
		e, _ := v.(*jsonc.Object)
		name := stringOf(e, "name")
		if r, _, ok := external(c, name, market); ok && is(r) {
			return name
		}
	}
	return ""
}

// copyTree copies a directory, links as links.
func copyTree(from, to string) error {
	if err := os.CopyFS(to, os.DirFS(from)); err != nil && !errors.Is(err, fs.ErrExist) {
		return osError(err)
	}
	return nil
}
