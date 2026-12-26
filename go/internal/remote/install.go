package remote

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// TestResult is what a look at the machine found.
type TestResult struct {
	Reachable                    bool // ssh got in
	APIPresent                   bool
	APIVersion                   *string
	Compatible                   bool // the same major.minor as this app
	Message                      string
	SupportsCredentialForwarding bool
	InstallAttempted             bool
	InstallSucceeded             bool
	InstallMessage               *string
}

// shellPath is path as a word of a script: "~/" is the machine's home, which no
// shell expands inside quotes.
func shellPath(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return `"$HOME"/` + quote(rest)
	}
	return quote(path)
}

// find is a script setting name to the aghub-api of c. Without a path of its own
// that is the first of PATH, which ssh's shells often lack parts of, and of dirs.
func (c Connection) find(name, fallback string, dirs ...string) string {
	if c.RemoteAghubPath != "" {
		return name + "=" + shellPath(c.RemoteAghubPath) + "\n"
	}
	return name + `="$(command -v aghub-api || for d in ` + strings.Join(dirs, " ") + `; do
	if [ -x "$d/aghub-api" ]; then printf '%s\n' "$d/aghub-api"; break; fi
done)"
` + name + `="${` + name + `:-` + fallback + "}\"\n"
}

const homeDirs = `"$HOME/.cargo/bin" "$HOME/.local/bin"`

func (c Connection) findAPI() string {
	return c.find("bin", "aghub-api", homeDirs, "/home/linuxbrew/.linuxbrew/bin", `"$HOME/.linuxbrew/bin"`)
}

// findTarget sets target to where an install goes: over what findAPI finds, but
// not into Homebrew's folders.
func (c Connection) findTarget() string {
	return c.find("target", "$HOME/.local/bin/aghub-api", homeDirs)
}

// probe looks at the machine without changing it. platform is its "os/arch" in
// Go's names, "" when unknown.
func (m *Manager) probe(ctx context.Context, c Connection) (t TestResult, platform string) {
	r := c.ssh(ctx, "echo; echo \"PLATFORM=$(uname -sm)\"\n"+c.findAPI()+
		// A version without --capabilities takes it for an error.
		`"$bin" --version || exit
"$bin" --capabilities 2>/dev/null || true`, nil)
	if r.unreachable() {
		return TestResult{Message: r.detail("ssh")}, ""
	}
	t.Reachable = true
	platform = goPlatform(value(r.stdout, "PLATFORM="))
	if r.code != 0 {
		t.Message = cmp.Or(strings.TrimSpace(r.stderr), fmt.Sprintf("aghub-api exited with status %d", r.code))
		return t, platform
	}
	version := value(r.stdout, "aghub-api ")
	if version == "" {
		t.Message = "aghub-api responded without a parseable version"
		return t, platform
	}
	t.APIPresent, t.APIVersion = true, &version
	t.Compatible = compatible(m.o.Version, version)
	t.Message = "aghub-api " + version + " (compatible)"
	if !t.Compatible {
		t.Message = "aghub-api " + version + " (incompatible with " + m.o.Version + ")"
	}
	for word := range strings.FieldsSeq(value(r.stdout, "AGHUB_API_CAPABILITIES=")) {
		t.SupportsCredentialForwarding = t.SupportsCredentialForwarding || word == "git-credential-forwarding"
	}
	return t, platform
}

// goPlatform turns "uname -sm" into GOOS/GOARCH.
func goPlatform(uname string) string {
	system, machine, _ := strings.Cut(strings.TrimSpace(uname), " ")
	goos := map[string]string{"Darwin": "darwin", "Linux": "linux"}[system]
	arch := map[string]string{"arm64": "arm64", "aarch64": "arm64", "x86_64": "amd64", "amd64": "amd64"}[machine]
	if goos == "" || arch == "" {
		return ""
	}
	return goos + "/" + arch
}

// numbers reads major, minor and patch; what follows them, as in a "-3-gabc" of
// git describe, does not count.
func numbers(version string) (n [3]int, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(version), ".", 3)
	for i, part := range parts {
		if i == 2 {
			end := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' })
			if end >= 0 {
				part = part[:end]
			}
			n[2], _ = strconv.Atoi(part)
			break
		}
		var err error
		if n[i], err = strconv.Atoi(part); err != nil {
			return n, false
		}
	}
	return n, len(parts) > 1
}

// compatible is the wire contract: the same major.minor.
func compatible(local, remote string) bool {
	l, ok1 := numbers(local)
	r, ok2 := numbers(remote)
	return ok1 && ok2 && l[0] == r[0] && l[1] == r[1]
}

// upToDate reports that remote is local or newer.
func upToDate(local, remote string) bool {
	l, ok1 := numbers(local)
	r, ok2 := numbers(remote)
	return ok1 && ok2 && cmp.Or(cmp.Compare(r[0], l[0]), cmp.Compare(r[1], l[1]), cmp.Compare(r[2], l[2])) >= 0
}

const defaultGitURL = "https://github.com/audichuang/aghub.git"

// releases is where the archives of aghub-api are, for the tests to move.
var releases = "https://github.com/audichuang/aghub/releases/download"

// triples names the release's archive of aghub-api for a platform. go/ci/pack.sh
// makes them; the releases of the Rust build have the one of linux/amd64 only.
var triples = map[string]string{
	"darwin/arm64": "aarch64-apple-darwin", "linux/amd64": "x86_64-unknown-linux-gnu", "linux/arm64": "aarch64-unknown-linux-gnu",
}

// install puts this app's version of aghub-api on the machine: the binary at
// hand where it runs there, else the release's, else, as for an Intel Mac, a
// build of the Rust one with cargo.
// What is there stays until the new one has run.
func (m *Manager) install(ctx context.Context, c Connection, platform string) *Error {
	binary := cmp.Or(m.o.Binary, strings.TrimSpace(os.Getenv("AGHUB_REMOTE_API_BINARY")))
	switch {
	case binary != "" && platform == runtime.GOOS+"/"+runtime.GOARCH:
		slog.Info("remote: uploading aghub-api", "connection", c.ID)
		data, err := os.ReadFile(binary)
		if err != nil {
			return failed("deployFailed", err.Error())
		}
		_, e := c.run(ctx, "remote install", c.replaceAPI("", fmt.Sprintf(`cat >"$stage"
if [ "$(wc -c <"$stage")" -ne %d ]; then echo 'the upload was cut short' >&2; exit 1; fi`, len(data))), data)
		return e
	case triples[platform] != "":
		slog.Info("remote: installing aghub-api from the release", "connection", c.ID, "version", m.o.Version)
		url := fmt.Sprintf("%s/v%s/aghub-api-%s.tar.gz", releases, m.o.Version, triples[platform])
		_, e := c.run(ctx, "remote install", c.replaceAPI(`tmp="$(mktemp -d)"
url=`+quote(url)+`
if command -v curl >/dev/null; then curl -fsSL --connect-timeout 10 --max-time 120 -o "$tmp/archive" "$url"
elif command -v wget >/dev/null; then wget -nv -T 120 -O "$tmp/archive" "$url"
else echo 'curl or wget not found' >&2; exit 127; fi
tar -xzf "$tmp/archive" -C "$tmp" aghub-api`, `cp -- "$tmp/aghub-api" "$stage"`), nil)
		return e
	}
	// cargo writes to its own folder only, where the look afterwards would not
	// find it.
	if c.RemoteAghubPath != "" {
		return failed("deployFailed", fmt.Sprintf("cannot install aghub-api at the custom path '%[1]s': there is no ready-made one for this machine, "+
			"and cargo install only writes to ~/.cargo/bin/aghub-api. Clear the custom path, or install aghub-api at '%[1]s' on the VM manually.", c.RemoteAghubPath))
	}
	slog.Info("remote: building aghub-api with cargo", "connection", c.ID, "version", m.o.Version)
	_, e := c.run(ctx, "remote install", cargoInstall(m.o.Version), nil)
	return e
}

// replaceAPI is a script that has fill write the new binary to $stage, beside
// the installed one so that the rename is atomic, and swaps it in once it ran.
func (c Connection) replaceAPI(fetch, fill string) string {
	return `set -e
tmp= stage=
trap '[ -z "$tmp" ] || rm -rf -- "$tmp"; [ -z "$stage" ] || rm -f -- "$stage"' EXIT
` + c.findTarget() + fetch + `
dir="$(dirname -- "$target")"
mkdir -p -- "$dir"
dir="$(cd -- "$dir" && pwd)"
stage="$(mktemp "$dir/.aghub-api.XXXXXX")"
` + fill + `
chmod 755 "$stage"
"$stage" --version
mv -f -- "$stage" "$target"
stage=`
}

// cargoInstall builds on the machine. The checkout has no tags to take a version
// from, and one without a version is never compatible: it is stamped with the
// tag's, or with this app's when a branch is built.
func cargoInstall(version string) string {
	env := func(name string) string { return strings.TrimSpace(os.Getenv("AGHUB_REMOTE_INSTALL_GIT_" + name)) }
	url, branch := cmp.Or(env("URL"), defaultGitURL), env("BRANCH")
	tag := cmp.Or(env("TAG"), "v"+version)
	ref := "--branch=" + quote(branch)
	if branch == "" {
		ref, version = "--tag="+quote(tag), strings.TrimPrefix(tag, "v")
	}
	return `cargo="$(command -v cargo || true)"
if [ -z "$cargo" ] && [ -x "$HOME/.cargo/bin/cargo" ]; then cargo="$HOME/.cargo/bin/cargo"; fi
if [ -z "$cargo" ]; then echo 'cargo not found' >&2; exit 127; fi
command -v git >/dev/null || { echo 'git not found' >&2; exit 127; }
AGHUB_RELEASE_VERSION=` + quote(version) + ` "$cargo" install --git=` + quote(url) + " " + ref + " aghub-api --bin aghub-api --force"
}

// ensure has a usable aghub-api on the machine. One that is older gets this
// app's version; when that fails, a compatible one goes on being used. A newer
// one is left alone: another desktop put it there.
func (m *Manager) ensure(ctx context.Context, c Connection) (TestResult, *Error) {
	t, platform := m.probe(ctx, c)
	switch {
	case !t.Reachable:
		return t, unreachable(t.Message)
	case t.APIPresent && upToDate(m.o.Version, *t.APIVersion):
		return t, nil
	}
	if e := m.install(ctx, c, platform); e != nil {
		if t.Compatible && ctx.Err() == nil {
			slog.Warn("remote: aghub-api not upgraded, going on with the compatible one", "connection", c.ID, "version", *t.APIVersion)
			return t, nil
		}
		return t, e
	}
	return m.installed(ctx, c, "aghub-api installed/upgraded")
}

// reinstall replaces the aghub-api of the machine whatever its version. A server
// that runs goes on with the old one: it may be another desktop's.
func (m *Manager) reinstall(ctx context.Context, c Connection) (TestResult, *Error) {
	t, platform := m.probe(ctx, c)
	if !t.Reachable {
		return t, unreachable(t.Message)
	}
	if e := m.install(ctx, c, platform); e != nil {
		return t, e
	}
	return m.installed(ctx, c, "aghub-api reinstalled")
}

// installed looks at the machine after an install.
func (m *Manager) installed(ctx context.Context, c Connection, message string) (TestResult, *Error) {
	t, _ := m.probe(ctx, c)
	t.InstallAttempted, t.InstallSucceeded, t.InstallMessage = true, true, &message
	switch {
	case !t.Reachable:
		return t, unreachable(t.Message)
	case !t.APIPresent:
		return t, failed("deployFailed", "the install ran, but aghub-api is still unavailable: "+t.Message)
	}
	return t, nil
}

// plain is a nil error for a nil *Error.
func plain(e *Error) error {
	if e == nil {
		return nil
	}
	return e
}

// Test looks at the machine without changing it.
func (m *Manager) Test(ctx context.Context, c Connection) TestResult {
	t, _ := m.probe(ctx, c)
	return t
}

// Reinstall replaces the machine's aghub-api and looks at it again. It refuses
// while the connection is up or being made.
func (m *Manager) Reinstall(ctx context.Context, c Connection) (TestResult, error) {
	busy := &Error{Kind: "alreadyConnecting"}
	m.mu.Lock()
	if m.sessions[c.ID] != nil {
		m.mu.Unlock()
		return TestResult{}, busy
	}
	// It holds the connection's place, already failed for whoever connects.
	run, cancel := context.WithCancel(m.ctx)
	defer context.AfterFunc(ctx, cancel)()
	s := &session{c: c, cancel: cancel, ready: make(chan struct{}), done: make(chan struct{}), err: busy}
	close(s.ready)
	m.sessions[c.ID] = s
	var t TestResult
	var e *Error
	m.running.Go(func() {
		defer close(s.done)
		defer cancel()
		defer m.forget(c.ID, s)
		t, e = m.reinstall(run, c)
	})
	m.mu.Unlock()
	<-s.done
	return t, plain(e)
}
