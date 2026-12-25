package lock

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
)

// DefaultTimeout bounds the wait for other processes, one deadline for all scopes.
const DefaultTimeout = 10 * time.Second

const (
	pollInterval = 25 * time.Millisecond
	// Same file name and primitive as the Rust build, so the two exclude each other.
	mutationLockFile = ".aghub-mutation.lock"
)

// Scope is what a mutation lock protects: the global lock file and ~/.agents,
// or one project.
type Scope struct {
	project string
	local   bool
}

// Global is the global scope.
var Global = Scope{}

// Project is the scope of the project at root.
func Project(root string) Scope { return Scope{project: root, local: true} }

// LockPath is the file whose OS lock guards the scope, and the scope's one identity.
func (s Scope) LockPath() string {
	if !s.local {
		return join(parent(GlobalPath()), mutationLockFile)
	}
	return join(join(Verbatim(ResolveExisting(s.project)), ".agents"), mutationLockFile)
}

// Verbatim spells a canonical path as std::fs::canonicalize returns it on
// Windows, which is what the Rust build prints and works on.
func Verbatim(path string) string {
	if runtime.GOOS != "windows" || !filepath.IsAbs(path) || strings.HasPrefix(path, `\\?\`) {
		return path
	}
	if share, ok := strings.CutPrefix(path, `\\`); ok {
		return `\\?\UNC\` + share
	}
	return `\\?\` + path
}

// ResolveExisting canonicalizes the longest existing prefix of path, so the
// filesystem answers ".." after a symlink, and treats only the rest lexically.
func ResolveExisting(path string) string {
	if path == "" {
		return ""
	}
	root, parts := components(path)
	apply := func(base string, tail []string) string {
		for _, part := range tail {
			if part == ".." {
				base = filepath.Dir(base)
			} else {
				base = join(base, part)
			}
		}
		return base
	}
	for split := len(parts); split >= 0; split-- {
		prefix := root + strings.Join(parts[:split], string(os.PathSeparator))
		if resolved, err := canonicalize(prefix); err == nil {
			return apply(resolved, parts[split:])
		}
	}
	return apply(root, parts)
}

// components splits path, made absolute, into its root and names. Unix keeps
// ".." (std::path::absolute does); Windows resolves it lexically, likewise.
func components(path string) (root string, parts []string) {
	if runtime.GOOS == "windows" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	} else if !strings.HasPrefix(path, "/") {
		if wd, err := os.Getwd(); err == nil {
			path = wd + "/" + path
		}
	}
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	root = volume
	if rest != "" && os.IsPathSeparator(rest[0]) {
		root += string(os.PathSeparator)
	}
	for _, part := range strings.FieldsFunc(rest, func(r rune) bool { return r < 128 && os.IsPathSeparator(byte(r)) }) {
		if part != "." {
			parts = append(parts, part)
		}
	}
	return root, parts
}

type rank struct {
	local int
	path  string
}

func (s Scope) rank() rank {
	if s.local {
		return rank{1, s.LockPath()}
	}
	return rank{0, s.LockPath()}
}

// compare orders global first, then by path component as Rust's PathBuf does,
// so both builds take two project locks in the same order.
func (r rank) compare(other rank) int {
	split := func(p string) []string { return strings.Split(filepath.ToSlash(p), "/") }
	return cmp.Or(cmp.Compare(r.local, other.local), slices.Compare(split(r.path), split(other.path)))
}

// process queues the goroutines of this process behind each other, without a
// bound: it waits on our own code, where a timeout would fail ordinary queued
// work. Its holder is owner, and only the owner touches state.
var (
	process sync.Mutex
	owner   atomic.Uint64
	state   struct {
		held    map[string]*os.File
		depth   int
		highest *rank
	}
)

// goroutineID is what Rust's thread-locals are here: it tells a nested acquire
// from another request's. The runtime offers it only as the first line of a
// stack trace, "goroutine 7 [running]:".
func goroutineID() uint64 {
	var buf [64]byte
	fields := bytes.Fields(buf[:runtime.Stack(buf[:], false)])
	id, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		panic("lock: unknown stack trace header")
	}
	return id
}

// Guard holds the mutation lock until released. It belongs to the goroutine that
// acquired it: a nested acquire must happen there, not in a goroutine it waits for.
type Guard struct{ released bool }

// Acquire takes the interprocess mutation lock of every scope, waiting up to
// DefaultTimeout for other processes, after any other goroutine of this one. op
// names the operation in errors. Scopes this goroutine already holds are free, so
// lock writers compose with a flow that holds the guard.
func Acquire(op string, scopes ...Scope) (*Guard, error) {
	return AcquireTimeout(op, DefaultTimeout, scopes...)
}

// AcquireTimeout is Acquire with an explicit bound on the wait.
func AcquireTimeout(op string, timeout time.Duration, scopes ...Scope) (*Guard, error) {
	return acquire(op, timeout, Warnf, scopes)
}

// AcquireOptional is Acquire for a write that goes on without the lock where no
// lock file can be made: only a busy lock is an error, and nothing is warned of.
func AcquireOptional(op string, scopes ...Scope) (*Guard, error) {
	guard, err := acquire(op, DefaultTimeout, func(string, ...any) {}, scopes)
	if err != nil && IOError(err).Kind != KindWouldBlock {
		return &Guard{released: true}, nil
	}
	return guard, err
}

// AcquireConfig is Acquire for a write of an agent's own config file, or of the
// providers behind it, in the project at root or globally if that is "". A
// project root can be $HOME, where a project write is the global file, so a
// global write takes both. A failure is one a surface can show.
func AcquireConfig(op, root string) (*Guard, error) {
	scopes := []Scope{Project(root)}
	if root == "" {
		scopes = []Scope{Global}
		if home := paths.Home(); home != "" {
			scopes = append(scopes, Project(home))
		}
	}
	guard, err := Acquire(op, scopes...)
	if err != nil {
		return nil, Coded(err)
	}
	return guard, nil
}

// Coded is err with its wire code: a busy lock is the one retryable failure.
func Coded(err error) error {
	e := IOError(err)
	code := model.CodeIO
	if e.Kind == KindWouldBlock {
		code = model.CodeMutationLockBusy
	}
	return &model.Error{Code: code, Message: "IO error: " + e.Msg}
}

func acquire(op string, timeout time.Duration, warnf func(string, ...any), scopes []Scope) (*Guard, error) {
	if me := goroutineID(); owner.Load() != me {
		process.Lock()
		owner.Store(me)
	}
	state.depth++
	if state.held == nil {
		state.held = map[string]*os.File{}
	}
	deadline := time.Now().Add(timeout)
	ranks := make([]rank, len(scopes))
	for i, s := range scopes {
		ranks[i] = s.rank()
	}
	slices.SortFunc(ranks, rank.compare)
	for _, r := range ranks {
		// One file can be two scopes: only a project's path is resolved, and it can be $HOME.
		key := Verbatim(ResolveExisting(r.path))
		if state.held[key] != nil {
			continue
		}
		err := checkOrder(r, op)
		var file *os.File
		if err == nil {
			file, err = lockFile(r.path, op, deadline, warnf)
		}
		if err != nil {
			release()
			return nil, err
		}
		state.held[key] = file
		state.highest = &r
	}
	return &Guard{}, nil
}

func checkOrder(r rank, op string) error {
	if state.highest == nil || r.compare(*state.highest) >= 0 {
		return nil
	}
	return &Error{Kind: KindOther, Msg: fmt.Sprintf("'%s' tried to take a lower-ordered skill mutation lock while "+
		"already holding a higher one; acquire every scope in ONE `mutation_guard` call instead, "+
		"so the ordering is applied for you", op)}
}

// Release drops the guard; the last one releases everything. Safe to call twice.
func (g *Guard) Release() {
	if !g.released {
		g.released = true
		release()
	}
}

func release() {
	if state.depth--; state.depth > 0 {
		return
	}
	for path, file := range state.held {
		file.Close() // closing the handle releases the lock
		delete(state.held, path)
	}
	state.highest = nil
	owner.Store(0)
	process.Unlock()
}

// lockFile opens path and takes its OS lock before deadline. Every failure is an
// error: there is no "proceed unlocked".
func lockFile(path, op string, deadline time.Time, warnf func(string, ...any)) (*os.File, error) {
	unavailable := func(detail string, err error) error {
		warnf("skill mutation lock unavailable for '%s' at '%s': %s: %v", op, path, detail, IOError(err))
		return &Error{Kind: KindOther, err: err, Msg: fmt.Sprintf("the skill mutation lock could not be acquired, "+
			"so '%s' was refused rather than run without protecting concurrent aghub processes; "+
			"check that aghub's state directory is writable and supports file locking", op)}
	}
	if err := MkdirAll(parent(path)); err != nil {
		return nil, unavailable("cannot create its directory", err)
	}
	// Read+write, never truncated: the file stays empty and may be locked by another process.
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, unavailable("cannot open it", err)
	}
	for {
		ok, err := tryLock(file)
		if err != nil {
			file.Close()
			return nil, unavailable("this filesystem rejected the lock", err)
		}
		if ok {
			return file, nil
		}
		if !time.Now().Before(deadline) {
			file.Close()
			warnf("skill mutation lock held, '%s' gave up on '%s'", op, path)
			return nil, &Error{Kind: KindWouldBlock, Msg: fmt.Sprintf("another aghub mutation is still in progress, "+
				"so '%s' timed out waiting for the skill mutation lock; retry once it finishes", op)}
		}
		time.Sleep(pollInterval)
	}
}
