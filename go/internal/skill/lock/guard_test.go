package lock

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/profiletest"
)

// TestHolderChild is the other process: goroutines queue on the in-process mutex,
// so only a second process tests the OS lock.
func TestHolderChild(t *testing.T) {
	root := os.Getenv("LOCK_TEST_ROOT")
	if root == "" {
		return
	}
	hold, err := time.ParseDuration(os.Getenv("LOCK_TEST_HOLD"))
	must(t, err)
	g, err := Acquire("child hold", Project(root))
	must(t, err)
	defer g.Release()
	put(t, filepath.Join(root, "lock-acquired"), "")
	time.Sleep(hold)
}

func spawnHolder(t *testing.T, root string, hold time.Duration) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHolderChild$")
	cmd.Env = append(os.Environ(), "LOCK_TEST_ROOT="+root, "LOCK_TEST_HOLD="+hold.String())
	must(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(root, "lock-acquired")); err == nil {
			return cmd
		}
		if time.Now().After(deadline) {
			t.Fatal("holder child never acquired the lock")
		}
	}
}

func TestSecondProcessWaits(t *testing.T) {
	root := t.TempDir()
	spawnHolder(t, root, 1200*time.Millisecond)
	started := time.Now()
	g, err := Acquire("install", Project(root))
	must(t, err)
	g.Release()
	if waited := time.Since(started); waited < 700*time.Millisecond {
		t.Errorf("waited only %v", waited)
	}
}

// A stop ends the wait and nothing is locked, but a transaction that holds the lock
// goes on.
func TestStopRefusesWhatHasNotBegun(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	spawnHolder(t, root, 5*time.Second)
	begun, err := Acquire("begun", Project(other))
	must(t, err)
	resume := git.Stop()
	defer func() { resume() }()
	nested, err := Acquire("its next step", Project(other))
	must(t, err)
	nested.Release()
	begun.Release()
	if _, err := Acquire("new", Project(other)); !errors.Is(err, git.ErrStopped) {
		t.Error(err)
	}
	if _, err := AcquireOptional("optional", Project(other)); !errors.Is(err, git.ErrStopped) {
		t.Error(err)
	}
	resume()

	time.AfterFunc(300*time.Millisecond, func() { resume = git.Stop() })
	started := time.Now()
	if _, err := Acquire("waits", Project(root)); !errors.Is(err, git.ErrStopped) || time.Since(started) > 2*time.Second {
		t.Errorf("%v after %v", err, time.Since(started))
	}
}

func TestKilledHolderReleases(t *testing.T) {
	root := t.TempDir()
	cmd := spawnHolder(t, root, time.Minute)
	must(t, cmd.Process.Kill())
	cmd.Wait()
	g, err := AcquireTimeout("prune", 1500*time.Millisecond, Project(root))
	must(t, err)
	g.Release()
}

// guard.rs: a_relative_root_resolves_through_the_cwd.
func TestRelativeRootResolvesThroughCwd(t *testing.T) {
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Mkdir(filepath.Join(cwd, "sub"), 0o755))
	t.Chdir(filepath.Join(cwd, "sub"))
	for path, want := range map[string]string{"..": cwd, ".": filepath.Join(cwd, "sub")} {
		want, err := paths.Canonicalize(want) // on Windows with its \\?\ prefix
		must(t, err)
		if got := paths.ResolveExisting(path); got != want {
			t.Errorf("%q resolved to %q, want %q", path, got, want)
		}
	}
}

func TestHeldLockTimesOut(t *testing.T) {
	root := t.TempDir()
	spawnHolder(t, root, 30*time.Second)
	_, err := AcquireTimeout("source sync", 200*time.Millisecond, Project(root))
	var own *Error
	want := "another aghub mutation is still in progress, so 'source sync' timed out waiting for the skill mutation lock; retry once it finishes"
	if !errors.As(err, &own) || own.Kind != KindWouldBlock || err.Error() != want {
		t.Fatalf("got %v", err)
	}
	if state.depth != 0 || len(state.held) != 0 {
		t.Error("a failed acquire left state behind")
	}
}

func TestNestedAcquireAndPartialRelease(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	outer, err := Acquire("rename", Project(a), Project(b))
	must(t, err)
	inner, err := AcquireTimeout("modify project lock", 200*time.Millisecond, Project(a))
	must(t, err)
	outer.Release()
	outer.Release()
	if len(state.held) != 2 {
		t.Error("the inner guard still relies on the locks")
	}
	inner.Release()
	if len(state.held) != 0 {
		t.Error("the last release frees everything")
	}
}

// Another goroutine is not a nested acquire: it waits for the whole flow, with no
// bound, and its own timeout starts only then.
func TestGoroutinesExcludeEachOther(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	outer, err := Acquire("first", Project(a))
	must(t, err)
	got := make(chan error, 2)
	for _, root := range []string{a, b} {
		go func() {
			g, err := AcquireTimeout("second", 0, Project(root))
			if err == nil {
				g.Release()
			}
			got <- err
		}()
	}
	time.Sleep(100 * time.Millisecond)
	inner, err := Acquire("nested", Project(a))
	must(t, err)
	inner.Release()
	if len(got) != 0 {
		t.Error("ran inside another goroutine's guard")
	}
	outer.Release()
	must(t, <-got)
	must(t, <-got)
}

func TestWrongOrderRefused(t *testing.T) {
	dir := t.TempDir()
	outer, err := Acquire("outer", Project(filepath.Join(dir, "b-project")))
	must(t, err)
	defer outer.Release()
	_, err = Acquire("inner", Project(filepath.Join(dir, "a-project")))
	if err == nil || !strings.Contains(err.Error(), "lower-ordered") {
		t.Errorf("got %v", err)
	}
	_, err = Acquire("inner", Global)
	if err == nil {
		t.Error("global orders first")
	}
}

func TestUnlockableLocationRefuses(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, ".agents"), "not a directory")
	_, err := Acquire("degrade", Project(root))
	want := "the skill mutation lock could not be acquired, so 'degrade' was refused rather than run without protecting concurrent aghub processes; check that aghub's state directory is writable and supports file locking"
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}
}

func TestDuplicateScopes(t *testing.T) {
	root := t.TempDir()
	g, err := AcquireTimeout("dup", 200*time.Millisecond, Project(root), Project(root))
	must(t, err)
	g.Release()
}

func TestLockPaths(t *testing.T) {
	root := t.TempDir()
	real, err := paths.Canonicalize(root)
	must(t, err)
	want := filepath.Join(real, ".agents", ".aghub-mutation.lock")
	sep := string(os.PathSeparator)
	must(t, os.Mkdir(filepath.Join(root, "sub"), 0o755))
	spellings := []string{root, root + sep, root + sep + "sub" + sep + "..", root + sep + "never-created" + sep + ".."}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	spellings = append(spellings, link)
	hop := filepath.Join(t.TempDir(), "hop")
	must(t, os.Symlink(filepath.Join(root, "sub"), hop))
	if runtime.GOOS != "windows" {
		// ".." after a symlink is the parent of its target.
		spellings = append(spellings, hop+"/..")
	} else if got := Project(hop + `\..`).LockPath(); got == want {
		t.Error(`Windows resolves ".." before it follows a link`)
	}
	for _, s := range spellings {
		if got := Project(s).LockPath(); got != want {
			t.Errorf("Project(%q) = %q, want %q", s, got, want)
		}
	}
	missing := Project(filepath.Join(root, "not-yet"))
	before := missing.LockPath()
	g, err := Acquire("create", missing)
	must(t, err)
	defer g.Release()
	if after := missing.LockPath(); after != before {
		t.Errorf("identity moved: %q -> %q", before, after)
	}
	if got, want := Global.LockPath(), filepath.Join(filepath.Dir(GlobalPath()), ".aghub-mutation.lock"); got != want {
		t.Errorf("global = %q, want %q", got, want)
	}
	if (rank{1, "/p/a/x"}).compare(rank{1, "/p/a-b/x"}) >= 0 {
		t.Error("order must be by component, as Rust's PathBuf")
	}
}

// Interop with the released Rust binary: set AGHUB_ORACLE to its path.
func TestInteropWithRust(t *testing.T) {
	oracle := os.Getenv("AGHUB_ORACLE")
	if oracle == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("AGHUB_ORACLE is not set")
		}
		t.Skip("set AGHUB_ORACLE to the released aghub-cli")
	}
	t.Run("project", func(t *testing.T) { interop(t, oracle, false) })
	t.Run("global", func(t *testing.T) {
		// A global install writes into the home.
		if runtime.GOOS == "windows" {
			profiletest.Claim(t)
		}
		interop(t, oracle, true)
	})
}

// interop proves one lock excludes in both directions between this build and
// the Rust one.
func interop(t *testing.T, oracle string, global bool) {
	home, project := t.TempDir(), t.TempDir()
	must(t, os.Mkdir(filepath.Join(project, ".claude"), 0o755))
	env := []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"),
		"AGHUB_DATA_DIR=" + filepath.Join(home, "aghub")}
	if runtime.GOOS == "windows" {
		env = append(env, "PATH="+filepath.Join(os.Getenv("SystemRoot"), "System32"))
		for _, key := range []string{"SystemRoot", "TEMP", "TMP"} {
			env = append(env, key+"="+os.Getenv(key))
		}
	} else {
		env = append(env, "PATH=/usr/bin:/bin")
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	scope, flag, dir := Project(project), "-p", project
	if global {
		scope, flag, dir = Global, "-g", home
	}
	source := filepath.Join(t.TempDir(), "interop")
	put(t, filepath.Join(source, "SKILL.md"), "---\nname: interop\ndescription: lock interop probe\n---\n")
	add := func() *exec.Cmd {
		cmd := exec.Command(oracle, flag, "-a", "claude", "add", "skill", "--from", source)
		cmd.Env, cmd.Dir = env, dir
		return cmd
	}
	wouldBlock := func(err error) bool {
		var own *Error
		return errors.As(err, &own) && own.Kind == KindWouldBlock
	}

	// Go holds, Rust is refused after its own 10s bound.
	g, err := Acquire("interop", scope)
	must(t, err)
	started := time.Now()
	out, err := add().CombinedOutput()
	g.Release()
	t.Logf("Go holds %s; oracle after %v: %v\n%s", scope.LockPath(), time.Since(started).Round(time.Millisecond), err, out)
	if err == nil || !strings.Contains(string(out), "another aghub mutation is still in progress") {
		t.Fatal("the Rust process did not respect the Go lock")
	}

	// Rust holds, Go is refused. Make the install long by giving it bulk, catch
	// it holding the lock and freeze it there.
	big := filepath.Join(source, "assets", "big.bin")
	put(t, big, "")
	must(t, os.Truncate(big, 200<<20))
	cmd := add()
	var output strings.Builder
	cmd.Stdout, cmd.Stderr = &output, &output
	must(t, cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill() }) // a failure may leave it frozen
	for {
		select {
		case err := <-exited:
			t.Fatalf("oracle finished (%v) before it was seen holding the lock\n%s", err, output.String())
		default:
		}
		probe, err := AcquireTimeout("probe", 0, scope)
		if wouldBlock(err) {
			break
		}
		must(t, err)
		probe.Release()
		time.Sleep(time.Millisecond)
	}
	must(t, freeze(cmd.Process))
	_, err = AcquireTimeout("interop", 500*time.Millisecond, scope)
	t.Logf("oracle (pid %d) frozen while holding; Go: %v", cmd.Process.Pid, err)
	must(t, thaw(cmd.Process))
	if !wouldBlock(err) {
		t.Fatal("Go was not refused a lock the Rust process holds")
	}
	after, err := Acquire("after", scope)
	must(t, err)
	after.Release()
	if err := <-exited; err != nil {
		t.Fatalf("%v\n%s", err, output.String())
	}
}

// $HOME is the global scope and a project at once, and may be spelled through a link.
func TestConfigLockOnALinkedHome(t *testing.T) {
	home := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(home, link); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		link = home // no right to make links; the two scopes still differ in spelling
	}
	t.Setenv("HOME", link)
	t.Setenv("USERPROFILE", link)
	t.Setenv("XDG_STATE_HOME", "") // restored afterwards
	os.Unsetenv("XDG_STATE_HOME")
	outer, err := AcquireTimeout("outer", 0, Global, Project(link), Project(home))
	must(t, err)
	defer outer.Release()
	inner, err := AcquireConfig("inner", "")
	must(t, err)
	inner.Release()
	if len(state.held) != 1 {
		t.Errorf("one file is locked as %d", len(state.held))
	}
}
