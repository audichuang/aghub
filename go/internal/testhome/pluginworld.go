package testhome

// A network that blocks git, as the plugin flows see it: a claude that keeps
// marketplaces and plugins the way the real one does, and a git that answers,
// fails or hangs. Both are the test binary under those names.

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const pluginWorld = "AGHUB_TEST_PLUGIN_WORLD"

// PluginWorld is one test's claude and git.
type PluginWorld struct {
	t *testing.T
	// Dir holds the state; Config is CLAUDE_CONFIG_DIR.
	Dir, Config, bin string
}

// NewPluginWorld puts the two programs alone on PATH. git is "ok", "fail",
// "no pack" (see fakeGit), "gone", "hang", "slow" (answers late), "slow once" (hangs the first time it is asked
// about a repository) or "none" (not installed).
func NewPluginWorld(t *testing.T, git string) *PluginWorld {
	t.Helper()
	dir := t.TempDir()
	w := &PluginWorld{t, dir, filepath.Join(dir, "claude-config"), filepath.Join(dir, "bin")}
	w.must(os.MkdirAll(w.bin, 0o755))
	w.fake("claude")
	t.Setenv("PATH", w.bin)
	t.Setenv("PATHEXT", ".COM;.EXE")
	t.Setenv(pluginWorld, dir)
	t.Setenv("CLAUDE_CONFIG_DIR", w.Config)
	t.Setenv("GIT_SSH_COMMAND", "")
	w.Git(git)
	return w
}

func (w *PluginWorld) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *PluginWorld) fake(name string) {
	w.t.Helper()
	self, err := os.Executable()
	w.must(err)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(w.bin, name)
	if os.Link(self, bin) == nil {
		return
	}
	in, err := os.Open(self)
	w.must(err)
	defer in.Close()
	out, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
	w.must(err)
	_, err = io.Copy(out, in)
	w.must(err)
	w.must(out.Close())
}

// Git changes what git does from now on.
func (w *PluginWorld) Git(mode string) {
	w.t.Helper()
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	w.must(os.RemoveAll(filepath.Join(w.bin, name)))
	if mode != "none" {
		w.fake("git")
	}
	os.Remove(filepath.Join(w.Dir, "asked"))
	w.must(os.WriteFile(filepath.Join(w.Dir, "git"), []byte(mode), 0o644))
}

// Fail makes the claude commands that contain part fail for an unrelated
// reason; "" makes none.
func (w *PluginWorld) Fail(part string) {
	w.must(os.WriteFile(filepath.Join(w.Dir, "fail"), []byte(part), 0o644))
}

// Calls are the claude commands run so far.
func (w *PluginWorld) Calls() []string {
	data, _ := os.ReadFile(filepath.Join(w.Dir, "calls"))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

// GitCalls are the git commands of aghub itself.
func (w *PluginWorld) GitCalls() []string {
	data, _ := os.ReadFile(filepath.Join(w.Dir, "git-calls"))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

// Installed maps plugin id to the version claude has.
func (w *PluginWorld) Installed() map[string]string {
	return readState[string](filepath.Join(w.Config, "installed.json"))
}

// Marketplaces maps name to the directory claude reads it from.
func (w *PluginWorld) Marketplaces() map[string]string {
	out := map[string]string{}
	for name, m := range readState[knownMarket](w.known()) {
		out[name] = m.InstallLocation
	}
	return out
}

func (w *PluginWorld) known() string {
	return filepath.Join(w.Config, "plugins", "known_marketplaces.json")
}

// Cloned registers a GitHub marketplace claude cloned while git still worked.
func (w *PluginWorld) Cloned(name, repo string, files map[string]string) {
	w.t.Helper()
	dir := filepath.Join(w.Config, "plugins", "marketplaces", name)
	for path, content := range files {
		path = filepath.Join(dir, filepath.FromSlash(path))
		w.must(os.MkdirAll(filepath.Dir(path), 0o755))
		w.must(os.WriteFile(path, []byte(content), 0o644))
	}
	known := readState[knownMarket](w.known())
	known[name] = knownMarket{map[string]string{"source": "github", "repo": repo}, dir}
	writeState(w.known(), known)
}

// Zip writes a repository ZIP as GitHub serves one: files under one top folder,
// the commit in the comment.
func (w *PluginWorld) Zip(repo string, commit byte, files map[string]string) string {
	w.t.Helper()
	return w.ZipOf(repo, "main", commit, files)
}

// ZipOf is Zip with what the server puts behind the name of the top folder.
func (w *PluginWorld) ZipOf(repo, suffix string, commit byte, files map[string]string) string {
	w.t.Helper()
	_, name, _ := strings.Cut(repo, "/")
	dir := w.t.TempDir()
	path := filepath.Join(dir, name+"-"+suffix+".zip")
	out, err := os.Create(path)
	w.must(err)
	defer out.Close()
	z := zip.NewWriter(out)
	z.SetComment(strings.Repeat(string(commit), 40))
	for _, file := range slices.Sorted(maps.Keys(files)) {
		entry, err := z.Create(name + "-" + suffix + "/" + file)
		w.must(err)
		_, err = entry.Write([]byte(files[file]))
		w.must(err)
	}
	w.must(z.Close())
	return path
}

// Tree is every file under root with its content, to compare before and after.
func Tree(root string) map[string]string {
	out := map[string]string{}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			rel, _ := filepath.Rel(root, path)
			out[filepath.ToSlash(rel)] = string(data)
		}
		return nil
	})
	return out
}

// ── the programs ──

type knownMarket struct {
	Source          map[string]string `json:"source"`
	InstallLocation string            `json:"installLocation"`
}

func readState[T any](path string) map[string]T {
	out := map[string]T{}
	data, _ := os.ReadFile(path)
	json.Unmarshal(data, &out)
	return out
}

func writeState(path string, v any) {
	data, err := json.Marshal(v)
	if err == nil {
		os.MkdirAll(filepath.Dir(path), 0o755)
		err = os.WriteFile(path, data, 0o644)
	}
	if err != nil {
		panic(err)
	}
}

func actInPluginWorld() {
	dir := os.Getenv(pluginWorld)
	if dir == "" {
		return
	}
	mode, _ := os.ReadFile(filepath.Join(dir, "git"))
	switch name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); name {
	case "git":
		fakeGit(dir, string(mode))
	case "claude":
		fakeClaudeCLI(dir, string(mode), os.Args[1:])
	}
}

func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	fmt.Fprintln(f, line)
	f.Close()
}

func fakeGit(dir, mode string) {
	line := strings.Join(os.Args[1:], " ")
	appendLine(filepath.Join(dir, "git-calls"), line)
	switch mode {
	case "hang":
		time.Sleep(time.Minute)
	case "slow":
		time.Sleep(3 * time.Second)
	case "slow once":
		asked, _ := os.ReadFile(filepath.Join(dir, "asked"))
		appendLine(filepath.Join(dir, "asked"), line)
		if !strings.Contains(string(asked), line+"\n") {
			time.Sleep(time.Minute)
		}
	// Refs are listed, the download breaks; "gone" says the repository is
	// missing, "pack:" whatever follows, and "pack sleeps" never ends.
	default:
		if said, ok := downloadFailure(mode); ok && !strings.Contains(line, " ls-remote ") && !strings.Contains(line, " init ") {
			if said == "sleep" {
				time.Sleep(time.Minute)
			}
			fmt.Fprintln(os.Stderr, said)
			os.Exit(128)
		}
	case "fail":
		fmt.Fprintln(os.Stderr, "fatal: unable to access 'https://github.com/': Failed to connect to github.com port 443")
		os.Exit(128)
	}
	fmt.Println(strings.Repeat("1", 40) + "\tHEAD")
	os.Exit(0)
}

// downloadFailure is what git says of a download in mode, false for a mode
// whose downloads are not what fails.
func downloadFailure(mode string) (string, bool) {
	if said, ok := strings.CutPrefix(mode, "pack:"); ok {
		return said, true
	}
	switch mode {
	case "no pack":
		return "error: RPC failed; curl 56 Recv failure: Connection reset by peer\nfatal: early EOF", true
	case "gone":
		return "fatal: repository 'https://github.com/acme/market.git/' not found", true
	case "pack sleeps":
		return "sleep", true
	}
	return "", false
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "✘ "+format+"\n", args...)
	os.Exit(1)
}

func fakeClaudeCLI(dir, git string, args []string) {
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	knownPath := filepath.Join(config, "plugins", "known_marketplaces.json")
	installedPath := filepath.Join(config, "installed.json")
	known := readState[knownMarket](knownPath)
	installed := readState[string](installedPath)
	line := strings.Join(args, " ")
	appendLine(filepath.Join(dir, "calls"), line)
	if part, _ := os.ReadFile(filepath.Join(dir, "fail")); len(part) > 0 && strings.Contains(line, string(part)) {
		die("boom")
	}
	if _, err := exec.LookPath("git"); err != nil {
		git = "none"
	}
	if strings.HasPrefix(git, "slow") {
		time.Sleep(4 * time.Second)
		git = "ok"
	}
	blocked := git != "ok"
	// Like the real one, it waits for the git it started.
	needGit := func(format string, args ...any) {
		if git == "hang" {
			time.Sleep(time.Minute)
		}
		die(format, args...)
	}
	catalog := func(market string) (doc struct {
		Name    string
		Plugins []struct {
			Name    string
			Version string
			Source  any
		}
	}) {
		data, err := os.ReadFile(filepath.Join(known[market].InstallLocation, ".claude-plugin", "marketplace.json"))
		if err != nil || json.Unmarshal(data, &doc) != nil {
			die("Marketplace %q not found", market)
		}
		return doc
	}
	switch {
	case line == "plugin marketplace list --json":
		out := []map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(known)) {
			entry := maps.Clone(known[name].Source)
			entry["name"], entry["installLocation"] = name, known[name].InstallLocation
			out = append(out, entry)
		}
		json.NewEncoder(os.Stdout).Encode(out)
	case strings.HasPrefix(line, "plugin marketplace add "):
		source := args[3]
		if info, err := os.Stat(source); err == nil && info.IsDir() {
			known["new"] = knownMarket{InstallLocation: source}
			name := catalog("new").Name
			delete(known, "new")
			known[name] = knownMarket{map[string]string{"source": "directory", "path": source}, source}
			writeState(knownPath, known)
			break
		}
		if blocked {
			// As the real one puts it, sign-in and all, when port 22 is closed.
			needGit("Failed to add marketplace: Fetching the marketplace from GitHub failed on both attempts. SSH (git@github.com:%[1]s.git): "+
				"Failed to clone marketplace repository: SSH authentication failed. Please ensure your SSH keys are configured for GitHub, "+
				"or use an HTTPS URL instead.\n\nOriginal error: fatal: Could not read from remote repository.\n\nHTTPS (https://github.com/%[1]s.git): "+
				"Failed to clone marketplace repository: fatal: unable to access 'https://github.com/%[1]s.git/'", source)
		}
		die("Failed to add marketplace: this fake clones nothing")
	case strings.HasPrefix(line, "plugin marketplace update"):
		for name, m := range known {
			if (len(args) < 4 || args[3] == name) && m.Source["source"] == "github" && blocked {
				needGit("Failed to update marketplace(s): Failed to clone marketplace repository: fatal: unable to access")
			}
		}
	case strings.HasPrefix(line, "plugin install "), strings.HasPrefix(line, "plugin update "):
		plugin, market, _ := strings.Cut(args[2], "@")
		doc := catalog(market)
		for _, p := range doc.Plugins {
			if p.Name != plugin {
				continue
			}
			source, local := p.Source.(string)
			if from, _ := p.Source.(map[string]any); from["source"] == "archive" { // over the web
				installed[args[2]] = p.Version
				writeState(installedPath, installed)
				os.Exit(0)
			}
			if !local {
				if blocked {
					needGit("Failed to install plugin: Failed to clone repository: ")
				}
				installed[args[2]] = "from-git"
				writeState(installedPath, installed)
				os.Exit(0)
			}
			var manifest struct{ Version string }
			data, err := os.ReadFile(filepath.Join(known[market].InstallLocation, filepath.FromSlash(source), ".claude-plugin", "plugin.json"))
			if err != nil {
				die("no plugin at %s", source)
			}
			json.Unmarshal(data, &manifest)
			installed[args[2]] = manifest.Version
			if manifest.Version == "" {
				installed[args[2]] = "unknown"
			}
			writeState(installedPath, installed)
			os.Exit(0)
		}
		die("Plugin %q not found in marketplace %q", plugin, market)
	case line == "plugin list --json":
		out := []map[string]any{}
		for _, id := range slices.Sorted(maps.Keys(installed)) {
			out = append(out, map[string]any{"id": id, "version": installed[id], "scope": "user", "enabled": true,
				"installPath": filepath.Join(config, "plugins", "cache", id)})
		}
		json.NewEncoder(os.Stdout).Encode(out)
	default:
		die("unknown command %s", line)
	}
	os.Exit(0)
}
