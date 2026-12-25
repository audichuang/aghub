package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
)

// InstallScope is one of the `--scope` values; "global" is aghub's name for
// what the claude CLI calls "user".
type InstallScope string

const (
	ScopeGlobal  InstallScope = "global"
	ScopeProject InstallScope = "project"
	ScopeLocal   InstallScope = "local"
	ScopeManaged InstallScope = "managed"
)

// ParseInstallScope falls back to global, with a warning, on an unknown name.
func ParseInstallScope(s string, log output.Log) InstallScope {
	switch s {
	case "global", "user":
		return ScopeGlobal
	case "project", "local", "managed":
		return InstallScope(s)
	}
	log.Warnf("Unknown install scope '%s', defaulting to global", s)
	return ScopeGlobal
}

func (s InstallScope) cli() string {
	if s == ScopeGlobal {
		return "user"
	}
	return string(s)
}

// InstalledPlugin is an entry of `claude plugin list --json`.
type InstalledPlugin struct {
	ID, Version, Scope string
	Enabled            bool
	InstallPath        string
	// Empty for plugins Claude Code loads from a skills dir.
	InstalledAt, LastUpdated string
}

func decodeInstalled(v any) (p InstalledPlugin, err error) {
	err = decodeStruct(v, "CliInstalledPlugin", []field{
		{name: "id", set: intoString(&p.ID)},
		{name: "version", set: intoString(&p.Version)},
		{name: "scope", set: intoString(&p.Scope)},
		{name: "enabled", set: intoBool(&p.Enabled)},
		{name: "installPath", set: intoString(&p.InstallPath)},
		{name: "installedAt", optional: true, set: intoString(&p.InstalledAt)},
		{name: "lastUpdated", optional: true, set: intoString(&p.LastUpdated)},
	})
	return p, err
}

// MarketplaceRef is where a configured marketplace comes from. Kind is
// "github", "git", "url" or "directory".
type MarketplaceRef struct{ Kind, Value string }

func (r MarketplaceRef) String() string {
	switch r.Kind {
	case "github":
		return "github:" + r.Value
	case "git":
		return "git:" + r.Value
	case "directory":
		return "local:" + r.Value
	}
	return r.Value
}

// Marketplace is an entry of `claude plugin marketplace list --json`.
type Marketplace struct {
	Name            string
	Source          MarketplaceRef
	InstallLocation string
}

var marketplaceKinds = []struct{ kind, member string }{
	{"github", "repo"}, {"git", "url"}, {"url", "url"}, {"directory", "path"},
}

// decodeMarketplace follows a struct with a flattened tagged enum: the other
// members first, then the tag, then the variant's own member.
func decodeMarketplace(v any) (m Marketplace, err error) {
	o, ok := v.(*jsonc.Object)
	if !ok {
		return m, invalidType(v, "struct CliMarketplace")
	}
	if err := decodeFields(o, []field{
		{name: "name", set: intoString(&m.Name)},
		{name: "installLocation", set: intoString(&m.InstallLocation)},
	}); err != nil {
		return m, err
	}
	tag, ok := o.Get("source")
	if !ok {
		return m, missingField("source")
	}
	i, err := variantIndex(tag)
	if err != nil {
		return m, err
	}
	m.Source.Kind = marketplaceKinds[i].kind
	err = decodeFields(o, []field{{name: marketplaceKinds[i].member, set: intoString(&m.Source.Value)}})
	return m, err
}

// variantIndex reads the tag of a marketplace source, a name or an index.
func variantIndex(tag any) (int, error) {
	switch t := tag.(type) {
	case string:
		if t == "local" {
			t = "directory"
		}
		for i, k := range marketplaceKinds {
			if k.kind == t {
				return i, nil
			}
		}
		return 0, fmt.Errorf("unknown variant, expected one of `github`, `git`, `url`, `directory`, `local`")
	case jsonc.Number:
		if u, err := strconv.ParseUint(string(t), 10, 64); err == nil {
			if u < uint64(len(marketplaceKinds)) {
				return int(u), nil
			}
			return 0, fmt.Errorf("invalid value: %s, expected variant index 0 <= i < 4", jsonc.Describe(t))
		}
	}
	return 0, invalidType(tag, "variant identifier")
}

// AvailableSource is a catalog entry's source: a relative path, or a tagged
// object ("github", "url", "git-subdir", "npm").
type AvailableSource struct {
	Tag                                string // "" for a bare path
	Location                           string // path, repo, url or package
	Subdir                             string
	Ref, SHA, PackageVersion, Registry *string
}

// String is the "source" column of `plugin list --available`.
func (s AvailableSource) String() string {
	base := s.Location
	switch s.Tag {
	case "":
		return base
	case "npm":
		if s.PackageVersion != nil {
			return "npm:" + base + "@" + *s.PackageVersion
		}
		return "npm:" + base
	case "github":
		base = "github:" + base
	case "git-subdir":
		base += "#" + s.Subdir
	}
	return gitRef(base, s.Ref, s.SHA)
}

func gitRef(base string, ref, sha *string) string {
	switch {
	case sha != nil:
		return base + "@" + (*sha)[:min(len(*sha), 12)]
	case ref != nil:
		return base + "@" + *ref
	}
	return base
}

func (s *AvailableSource) members(tag string) []field {
	option := func(name string, p **string) field { return field{name: name, optional: true, set: intoOption(p)} }
	switch tag {
	case "github":
		return []field{{name: "repo", set: intoString(&s.Location)}, option("ref", &s.Ref), option("sha", &s.SHA)}
	case "url":
		return []field{{name: "url", set: intoString(&s.Location)}, option("ref", &s.Ref), option("sha", &s.SHA)}
	case "git-subdir":
		return []field{{name: "url", set: intoString(&s.Location)}, {name: "path", set: intoString(&s.Subdir)},
			option("ref", &s.Ref), option("sha", &s.SHA)}
	case "npm":
		return []field{{name: "package", set: intoString(&s.Location)}, option("version", &s.PackageVersion),
			option("registry", &s.Registry)}
	}
	return nil
}

// decodeAvailableSource is serde's untagged enum: every failure is the same.
func decodeAvailableSource(v any) (s AvailableSource, err error) {
	mismatch := errors.New("data did not match any variant of untagged enum CliPluginSource")
	switch v := v.(type) {
	case string:
		s.Location = v
		return s, nil
	case *jsonc.Object:
		tag, _ := v.Get("source")
		s.Tag, _ = tag.(string)
		if members := s.members(s.Tag); members != nil && decodeFields(v, members) == nil {
			return s, nil
		}
	case []any: // [tag, members...]
		if len(v) == 0 {
			break
		}
		s.Tag, _ = v[0].(string)
		members := s.members(s.Tag)
		if members == nil || len(v)-1 != len(members) {
			break
		}
		for i, m := range members {
			if m.set(v[i+1]) != nil {
				return s, mismatch
			}
		}
		return s, nil
	}
	return s, mismatch
}

// AvailablePlugin is an `available[]` entry of `plugin list --json --available`.
type AvailablePlugin struct {
	PluginID, Name, Description, Marketplace string
	Source                                   AvailableSource
	InstallCount                             uint64
}

func decodeAvailable(v any) (p AvailablePlugin, err error) {
	err = decodeStruct(v, "CliAvailablePlugin", []field{
		{name: "pluginId", set: intoString(&p.PluginID)},
		{name: "name", set: intoString(&p.Name)},
		{name: "description", optional: true, set: intoString(&p.Description)},
		{name: "marketplaceName", set: intoString(&p.Marketplace)},
		{name: "source", set: func(v any) (err error) {
			p.Source, err = decodeAvailableSource(v)
			return err
		}},
		{name: "installCount", optional: true, set: intoUint(&p.InstallCount, 64)},
	})
	return p, err
}

// Catalog is the answer of `plugin list --json --available`.
type Catalog struct {
	Installed []InstalledPlugin
	Available []AvailablePlugin
}

// lenient reads each element on its own: claude adds entry shapes faster than
// these views do, and one unreadable entry must not blank the list.
func lenient[T any](values []any, what string, log output.Log, decode func(any) (T, error)) []T {
	out := []T{}
	for _, v := range values {
		parsed, err := decode(v)
		if err != nil {
			log.Warnf("skipping unparseable %s entry: %s", what, err)
			continue
		}
		out = append(out, parsed)
	}
	return out
}

// spawnTimeout guards against a claude process that never returns.
const spawnTimeout = 300 * time.Second

// CLI runs the official `claude` binary.
type CLI struct {
	Binary string
	Log    output.Log
	// KillTree also ends what claude started, such as a hanging git, when it
	// times out. For a server: a terminal's Ctrl-C then misses claude.
	KillTree bool
	// ctx, when set, ends the claude that runs.
	ctx context.Context
}

// NewCLI finds claude on PATH or in the usual install locations.
func NewCLI(log output.Log) (*CLI, error) {
	// A relative PATH entry is accepted, as the Rust `which` does.
	if path, err := exec.LookPath("claude"); err == nil || errors.Is(err, exec.ErrDot) {
		return &CLI{Binary: path, Log: log}, nil
	}
	for _, path := range claudeCandidates() {
		if isExecutableFile(path) {
			return &CLI{Binary: path, Log: log}, nil
		}
	}
	return nil, errors.New("claude CLI not found in PATH or common install locations. " +
		"Install Claude Code: https://code.claude.com/docs/setup")
}

func claudeCandidates() []string {
	var out []string
	if home := userHome(); home != "" {
		for _, dir := range []string{".local", ".npm-global", ".bun", ".volta", ".nvm/current"} {
			out = append(out, paths.Join(home, dir+"/bin/claude"))
		}
	}
	return append(out, "/opt/homebrew/bin/claude", "/usr/local/bin/claude", "/home/linuxbrew/.linuxbrew/bin/claude")
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0)
}

// Unlike Rust's, Go's argument quoting is not safe for batch files, which
// cmd.exe re-parses.
func unsafeForBatch(binary string, args []string) bool {
	ext := strings.ToLower(filepath.Ext(binary))
	if runtime.GOOS != "windows" || ext != ".cmd" && ext != ".bat" {
		return false
	}
	return strings.ContainsAny(strings.Join(args, ""), "&|<>^%!\"\r\n")
}

func (c *CLI) spawn(args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	if unsafeForBatch(c.Binary, args) {
		return nil, wrap(errors.New("batch file arguments are invalid"), "failed to spawn claude %s", line)
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, spawnTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Binary, args...)
	// claude's git goes the way ours does.
	cmd.Env = append(os.Environ(), git.GitProxyEnv()...)
	// Do not wait forever on a grandchild that kept the pipes.
	cmd.WaitDelay = time.Second
	if c.KillTree || runtime.GOOS == "windows" { // where a launcher may be in front of claude
		git.KillDescendants(cmd)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, wrap(errors.New("deadline has elapsed"), "claude %s timed out", line)
	case err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay):
		return nil, wrap(osError(err), "failed to spawn claude %s", line)
	case !cmd.ProcessState.Success():
		text := Lossy(stderr.String())
		message := cliError(text)
		if message == "" {
			message = strings.TrimSpace(text)
		}
		return nil, fmt.Errorf("claude %s: %s", line, message)
	}
	return stdout.Bytes(), nil
}

// Lossy is Rust's from_utf8_lossy: one U+FFFD per maximal invalid sequence.
// strings.ToValidUTF8 collapses a run of them, ranging gives one per byte.
func Lossy(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			for n < len(s) && !utf8.FullRuneInString(s[:n+1]) {
				n++
			}
		}
		b.WriteRune(r)
		s = s[n:]
	}
	return b.String()
}

// cliError extracts the message after the "✘" of a claude error line.
func cliError(stderr string) string {
	for line := range strings.Lines(stderr) {
		if _, rest, ok := strings.Cut(line, "✘"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func (c *CLI) run(args ...string) error {
	_, err := c.spawn(args...)
	return err
}

// Version is `claude --version`.
func (c *CLI) Version() (string, error) {
	out, err := c.spawn("--version")
	return strings.TrimSpace(string(out)), err
}

// PluginInstall installs id.
func (c *CLI) PluginInstall(id ID, scope InstallScope) error {
	return c.run("plugin", "install", id.String(), "--scope", scope.cli())
}

// PluginUninstall removes id.
func (c *CLI) PluginUninstall(id ID, scope InstallScope, keepData, prune bool) error {
	// -y is required when stdin is not a terminal, which is always our case.
	args := []string{"plugin", "uninstall", id.String(), "--scope", scope.cli(), "-y"}
	if keepData {
		args = append(args, "--keep-data")
	}
	if prune {
		args = append(args, "--prune")
	}
	return c.run(args...)
}

// PluginUpdate updates id to its latest version.
func (c *CLI) PluginUpdate(id ID, scope InstallScope) error {
	return c.run("plugin", "update", id.String(), "--scope", scope.cli())
}

// PluginList lists the installed plugins.
func (c *CLI) PluginList() ([]InstalledPlugin, error) {
	out, err := c.spawn("plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	values, err := parseJSONArray(out)
	if err != nil {
		return nil, wrap(err, "failed to parse `claude plugin list --json` output")
	}
	return lenient(values, "installed plugin", c.Log, decodeInstalled), nil
}

// PluginListAvailable lists the installed plugins and the catalog.
func (c *CLI) PluginListAvailable() (Catalog, error) {
	out, err := c.spawn("plugin", "list", "--json", "--available")
	if err != nil {
		return Catalog{}, err
	}
	root, err := parseJSON(out)
	if err != nil {
		return Catalog{}, wrap(err, "failed to parse `claude plugin list --json --available` output")
	}
	take := func(key string) []any {
		o, _ := root.(*jsonc.Object)
		v, _ := o.Get(key)
		list, _ := v.([]any)
		return list
	}
	return Catalog{
		Installed: lenient(take("installed"), "installed plugin", c.Log, decodeInstalled),
		Available: lenient(take("available"), "available plugin", c.Log, decodeAvailable),
	}, nil
}

func (c *CLI) toggle(verb string, id ID, scope InstallScope) error {
	args := []string{"plugin", verb, id.String()}
	if scope != "" {
		args = append(args, "--scope", scope.cli())
	}
	return c.run(args...)
}

// PluginEnable enables id; an empty scope leaves the choice to claude.
func (c *CLI) PluginEnable(id ID, scope InstallScope) error { return c.toggle("enable", id, scope) }

// PluginDisable disables id; an empty scope leaves the choice to claude.
func (c *CLI) PluginDisable(id ID, scope InstallScope) error { return c.toggle("disable", id, scope) }

// PluginPrune returns claude's summary.
func (c *CLI) PluginPrune(scope InstallScope, dryRun bool) (string, error) {
	args := []string{"plugin", "prune", "--scope", scope.cli(), "-y"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	out, err := c.spawn(args...)
	return strings.TrimSpace(Lossy(string(out))), err
}

// PluginValidate checks the manifest at path.
func (c *CLI) PluginValidate(path string) error { return c.run("plugin", "validate", path) }

// MarketplaceList lists the configured marketplaces.
func (c *CLI) MarketplaceList() ([]Marketplace, error) {
	out, err := c.spawn("plugin", "marketplace", "list", "--json")
	if err != nil {
		return nil, err
	}
	values, err := parseJSONArray(out)
	if err != nil {
		return nil, wrap(err, "failed to parse `claude plugin marketplace list --json` output")
	}
	return lenient(values, "marketplace", c.Log, decodeMarketplace), nil
}

// MarketplaceAdd adds source and returns the new entry. claude's success line
// is prose, so the entry is found by diffing the list.
func (c *CLI) MarketplaceAdd(source string, scope InstallScope, sparse []string) (Marketplace, error) {
	before, err := c.MarketplaceList()
	if err != nil {
		return Marketplace{}, err
	}
	known := map[string]bool{}
	for _, m := range before {
		known[m.Name] = true
	}
	args := []string{"plugin", "marketplace", "add", source, "--scope", scope.cli()}
	if len(sparse) > 0 {
		args = append(append(args, "--sparse"), sparse...)
	}
	if err := c.run(args...); err != nil {
		return Marketplace{}, err
	}
	after, err := c.MarketplaceList()
	if err != nil {
		return Marketplace{}, err
	}
	for _, m := range after {
		if !known[m.Name] {
			return m, nil
		}
	}
	return Marketplace{}, fmt.Errorf("`claude plugin marketplace add %s` finished but the marketplace list shows no new entry", source)
}

// MarketplaceRemove removes a marketplace.
func (c *CLI) MarketplaceRemove(name string) error {
	return c.run("plugin", "marketplace", "remove", name)
}

// MarketplaceUpdate refreshes the named marketplace, or all when none is named.
// An empty name is still a name, as the Rust build passes it on.
func (c *CLI) MarketplaceUpdate(name ...string) error {
	return c.run(append([]string{"plugin", "marketplace", "update"}, name...)...)
}
