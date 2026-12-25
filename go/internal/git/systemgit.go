package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// systemCommand runs git with the user's own credential helpers, for hosts gix
// could not authenticate to (Git Credential Manager, TFS).
func systemCommand(ctx context.Context, env []string, args ...string) *exec.Cmd {
	// The full repo path goes into the helper query: TFS stores credentials per
	// collection. Terminal prompts are off so a headless run fails fast.
	return command(ctx, []string{"credential.useHttpPath=true"},
		append([]string{"GIT_TERMINAL_PROMPT=0"}, env...), args)
}

// systemRemote is systemCommand for a URL that may carry userinfo.
func systemRemote(ctx context.Context, r remote, args ...string) *exec.Cmd {
	env := r.env
	if r.username != "" {
		// Through the environment: the name may be a token.
		n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
		i := strconv.Itoa(n)
		env = append(env,
			"GIT_CONFIG_KEY_"+i+"=credential."+r.origin+".username",
			"GIT_CONFIG_VALUE_"+i+"="+r.username,
			"GIT_CONFIG_COUNT="+strconv.Itoa(n+1))
	}
	cmd := systemCommand(ctx, env, args...)
	for _, c := range slices.Backward(r.config) {
		cmd.Args = slices.Insert(cmd.Args, 1, "-c", c)
	}
	return cmd
}

// ProbeCredential reports whether the helpers can return a credential for url
// without any prompt.
func ProbeCredential(url string) bool {
	_, ok := CredentialFillPassword(url)
	return ok
}

// HelperTimeout is how long git's credential helpers get: a hung one must not
// keep a download waiting for a token it may not need. HungHelperTimeout is for
// the commands after that: enough for one that only waited for the user to unlock
// something.
var (
	HelperTimeout     = 10 * time.Second
	HungHelperTimeout = 2 * time.Second
)

// helpersHung is when a helper last ran out of time. One run asks once per
// repository, so they are left alone for a minute.
var helpersHung atomic.Pointer[time.Time]

// CredentialFillPassword asks git's credential helpers for url's password,
// never interactively.
func CredentialFillPassword(url string) (string, bool) {
	// The protocol is line based: a control character could inject fields.
	if strings.IndexFunc(url, unicode.IsControl) >= 0 {
		return "", false
	}
	if at := helpersHung.Load(); at != nil && time.Since(*at) < time.Minute {
		return "", false
	}
	timeout := HelperTimeout
	hang, _ := hangOf(helpersKey)
	if hang.After > 0 {
		timeout = min(timeout, HungHelperTimeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := systemCommand(ctx, []string{"GCM_INTERACTIVE=Never"},
		"-c", "credential.interactive=false", "credential", "fill")
	out, err := run(cmd, strings.NewReader("url="+url+"\n\n"))
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		helpersHung.Store(new(time.Now()))
		if hang.After == 0 { // not again and again: a slow one gets its full time some day
			rememberHang(helpersKey, timeout, false)
		}
		return "", false
	}
	forgetHang(helpersKey)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(lossy(string(out)), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "password="); ok {
			return v, v != ""
		}
	}
	return "", false
}

// SystemGitAvailable reports whether git is on PATH and runs.
func SystemGitAvailable() bool {
	_, err := run(systemCommand(context.Background(), nil, "--version"), nil)
	return err == nil
}

// CloneToTempSystemGit makes a depth-1 clone with the system helpers (branch nil =
// default). The caller removes the directory.
func CloneToTempSystemGit(url string, branch *string) (string, error) {
	return cloneToTempSystemGit(context.Background(), url, branch)
}

func cloneToTempSystemGit(ctx context.Context, url string, branch *string) (string, error) {
	dir, err := tempDir()
	if err != nil {
		return "", err
	}
	args := []string{"clone", "--depth", "1"}
	if branch != nil {
		args = append(args, "--branch", *branch)
	}
	r := remoteFor(url)
	if _, err := run(systemRemote(ctx, r, append(args, "--", r.url, dir)...), nil); err != nil {
		os.RemoveAll(dir)
		return "", systemFailure(err)
	}
	return dir, nil
}

func systemFailure(err error) error {
	if strings.HasPrefix(err.Error(), "Failed to run git: ") {
		return cloneFailed(err.Error())
	}
	return cloneFailed("Fetch failed: " + err.Error())
}

// ListRemoteBranchesSystemGit lists branches with the system helpers.
func ListRemoteBranchesSystemGit(ctx context.Context, url string) ([]string, error) {
	r := remoteFor(url)
	out, err := run(systemRemote(ctx, r, "ls-remote", "--heads", "--", r.url), nil)
	if err != nil {
		return nil, systemFailure(err)
	}
	return parseLsRemoteHeads(string(out)), nil
}

func parseLsRemoteHeads(stdout string) []string {
	var branches []string
	for _, line := range strings.Split(lossy(stdout), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 {
			if name, ok := strings.CutPrefix(fields[1], "refs/heads/"); ok {
				branches = append(branches, name)
			}
		}
	}
	slices.Sort(branches)
	return slices.Compact(branches)
}
