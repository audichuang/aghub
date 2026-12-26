package git

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Prints the credential from the environment, so argv never carries it.
const envCredentialHelper = `!f() { test "$1" = get && printf '%s\n' "username=$AGHUB_GIT_USERNAME" "password=$AGHUB_GIT_PASSWORD"; :; }; f`

// remote is a git URL made safe for argv, plus the config and environment that
// carry what was removed from it.
type remote struct {
	url    string
	config []string // -c values
	env    []string
	// username is a bare https userinfo name; it may be a token.
	username, origin string
}

// remoteFor moves URL userinfo out of argv. A password goes to an environment
// backed credential helper scoped to the URL's origin, so a redirect to another
// host cannot collect it.
func remoteFor(url string) remote {
	u, err := parseWebURL(url)
	if err != nil || !u.hasHost {
		if s, ok := stripSCPLikePassword(url); ok {
			url = s
		} else if strings.Contains(url, "://") && SourceHasCredentials(url) {
			// Unparseable or remote-helper URL: git will reject the redacted
			// form, which beats showing the secret in the process list.
			url = RedactSourceCredentials(url)
		} else if g, err := parseGitURL(url); err == nil && g.alternative && g.isFile() && !filepath.IsAbs(url) {
			// ls-remote runs in another directory. Not filepath.Join: it would
			// resolve ".." without following symlinks.
			// As Path::join: a drive of its own stays, and a rooted Windows
			// path takes only the drive of the working directory.
			if cwd, err := os.Getwd(); err == nil && filepath.VolumeName(url) == "" {
				if os.IsPathSeparator(url[0]) {
					url = filepath.VolumeName(cwd) + url
				} else {
					url = cwd + string(filepath.Separator) + url
				}
			}
		}
		return remote{url: url}
	}
	if u.username == "" && u.password == "" {
		return remote{url: url}
	}
	user, password := percentDecode(u.username), percentDecode(u.password)
	if u.scheme != "http" && u.scheme != "https" {
		if password == "" {
			return remote{url: url}
		}
		u.password = ""
		return remote{url: u.String()}
	}
	u.username, u.password = "", ""
	r := remote{url: u.String()}
	r.origin = u.scheme + "://" + u.host
	if u.port != "" {
		r.origin += ":" + u.port
	}
	if password == "" {
		r.username = user
		return r
	}
	r.config = []string{"credential.helper=", "credential." + r.origin + ".helper=" + envCredentialHelper}
	r.env = []string{"AGHUB_GIT_USERNAME=" + user, "AGHUB_GIT_PASSWORD=" + password}
	return r
}

// Env is the environment without the variables that would retarget git at
// another repository, as a git hook sets them, or make it print HTTP headers
// into stderr, which ends up in errors.
func Env() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name) // Windows does not tell them apart
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
			"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CURL_VERBOSE":
			return true
		}
		return strings.HasPrefix(name, "GIT_TRACE")
	})
}

var (
	lifeLock      sync.Mutex
	life, endLife = context.WithCancel(context.Background())
)

// Life is what the downloads and remote git commands of this process run under.
// Work on what was already fetched does not, so that a write can finish.
func Life() context.Context {
	lifeLock.Lock()
	defer lifeLock.Unlock()
	return life
}

// ErrStopped is why a write that had not begun when Stop came does not begin.
var ErrStopped = errors.New("interrupted; nothing was written")

// Stopped is ErrStopped after Stop. The mutation lock asks it, so no write that
// needs the lock begins; a flow without that lock asks before it writes.
func Stopped() error {
	if Life().Err() != nil {
		return ErrStopped
	}
	return nil
}

// Stop ends all of them, and refuses new ones until resume. Whoever waits for one
// then fails and removes its temp files.
func Stop() (resume func()) {
	lifeLock.Lock()
	defer lifeLock.Unlock()
	endLife()
	return func() {
		lifeLock.Lock()
		defer lifeLock.Unlock()
		if life.Err() != nil {
			life, endLife = context.WithCancel(context.Background())
		}
	}
}

// PipeWait bounds the wait for a child of git that still holds its pipes.
var PipeWait = time.Second

func command(ctx context.Context, config, env, args []string) *exec.Cmd {
	var argv []string
	for _, c := range config {
		argv = append(argv, "-c", c)
	}
	cmd := exec.CommandContext(ctx, "git", append(argv, args...)...)
	cmd.Env = append(Env(), GitProxyEnv()...)
	// Killing git on a timeout leaves git-remote-https behind; this ends it too
	// when nothing arrives at all.
	if os.Getenv("GIT_HTTP_LOW_SPEED_LIMIT") == "" && os.Getenv("GIT_HTTP_LOW_SPEED_TIME") == "" {
		cmd.Env = append(cmd.Env, "GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME=60")
	}
	// Last, as the last value of a name is the one that counts.
	cmd.Env = append(cmd.Env, env...)
	cmd.WaitDelay = PipeWait
	hideWindow(cmd)
	KillDescendants(cmd)
	return cmd
}

// plumbing builds a command standing in for gix: no prompts, no OS credential
// helpers, no hooks, no eol conversion, only the protocols gix speaks.
func plumbing(ctx context.Context, r remote, args ...string) *exec.Cmd {
	cmd := worktreePlumbing(ctx, r, args...)
	cmd.Args = slices.Insert(cmd.Args, 1, "-c", "core.autocrlf=false")
	return cmd
}

// worktreePlumbing is plumbing for the commands that write a user's worktree:
// gix checkout honours core.autocrlf there.
func worktreePlumbing(ctx context.Context, r remote, args ...string) *exec.Cmd {
	config := append([]string{
		"credential.helper=",
		"core.hooksPath=" + os.DevNull,
	}, r.config...)
	env := append([]string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"GCM_INTERACTIVE=Never",
		"GIT_ALLOW_PROTOCOL=file:git:ssh:http:https",
		"LC_ALL=C",
	}, r.env...)
	return command(ctx, config, env, args)
}

// lossy is Rust's from_utf8_lossy: one U+FFFD per maximal invalid sequence.
// strings.ToValidUTF8 collapses a run of them, ranging gives one per byte.
func lossy(s string) string {
	if utf8.ValidString(s) {
		return s
	}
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

// run returns stdout; on failure the error text is git's stderr.
func run(cmd *exec.Cmd, stdin io.Reader) ([]byte, error) {
	var stdout bytes.Buffer
	if err := runTo(cmd, stdin, &stdout); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

// runTo is run with stdout going to the caller's writer.
func runTo(cmd *exec.Cmd, stdin io.Reader, stdout io.Writer) error {
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState.Success():
		return nil
	case errors.As(err, &exit):
		msg := strings.TrimSpace(lossy(stderr.String()))
		if msg == "" {
			msg = "git exited with status " + strconv.Itoa(exit.ExitCode())
		}
		return errors.New(msg)
	default:
		return errors.New("Failed to run git: " + err.Error())
	}
}

// runPlumbing is run for network commands. A missing credential must still read
// as an auth failure ("credential"), as gix's did: callers classify on the text.
func runPlumbing(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	out, err := run(cmd, nil)
	var hang Hang
	switch {
	case err == nil:
		return out, nil
	case errors.As(context.Cause(ctx), &hang):
		return nil, hang
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		if answers, ok := ctx.Value(hostAnswers{}).(*atomic.Bool); ok && answers.Load() {
			return nil, errors.New("operation timed out" + ButAnswers)
		}
		return nil, errors.New("operation timed out")
	}
	for _, s := range []string{"could not read Username", "could not read Password", "terminal prompts disabled"} {
		if strings.Contains(err.Error(), s) {
			return nil, errors.New("could not obtain credentials: " + err.Error())
		}
	}
	return nil, err
}
