package git

// Whether the git program gets through to a repository, for flows that hand git
// to another program and want to know before, or why, it failed.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Obstructed reports that err, git's on its way to address, is git being stopped
// by something a plain download gets around. A refused credential or a ref that
// does not exist are answers, not obstacles. downloads tries such a download
// when a token went with the request, else nil.
func Obstructed(address string, err error, downloads func() bool) bool {
	// Not with quoted parts cut out, as mapGitError does: git's "didn't" would
	// open a quote and swallow the words looked for.
	text := strings.ToLower(err.Error())
	has := func(markers ...string) bool {
		return slices.ContainsFunc(markers, func(m string) bool { return strings.Contains(text, m) })
	}
	switch {
	case has("connect tunnel failed", "from proxy", "after connect"), AsksForProxyPassword(address, err):
		return true
	case downloads != nil && has("error: 403"):
		// A proxy that refuses git says what a server that refuses the token does.
		// Only the server refuses the download as well.
		return downloads()
	case has("authentication failed", "could not obtain credentials", "could not read username",
		"could not read password", "error: 401"):
		return false
	case has("any ref that matched", "couldn't find remote ref", "not found in upstream", "invalid ref name",
		"repository not found", "not exported", "does not appear to be a git repository"),
		has("fatal: repository") && has(" not found"):
		return false
	}
	return true
}

// ErrNoGit is Reach without a git program.
var ErrNoGit = errors.New("git is not installed (not on PATH)")

// Reach lists the refs of each address at once and returns nil as soon as one
// answers, or when a failure is not the network's. hung reports that nothing
// answered within timeout, as behind a firewall that drops packets.
func Reach(timeout time.Duration, addresses ...string) (hung bool, _ error) {
	if _, err := exec.LookPath("git"); err != nil && !errors.Is(err, exec.ErrDot) {
		return false, ErrNoGit
	}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), ownGroup{}, true), timeout)
	defer cancel()
	var env []string
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		env = []string{"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes"}
	}
	type answer struct {
		i   int
		err error
	}
	answers := make(chan answer)
	for i, address := range addresses {
		go func() {
			_, err := lsRemote(ctx, remoteFor(address), env...)
			answers <- answer{i, err}
		}()
	}
	errs := make([]error, len(addresses))
	reached := false
	for range addresses {
		a := <-answers
		errs[a.i] = a.err
		if a.err == nil {
			reached = true
			cancel() // one way through is enough
		}
	}
	switch {
	case reached:
		return false, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return true, errors.New("no answer within " + timeout.String())
	case !Obstructed(addresses[0], errs[0], nil):
		return false, nil
	}
	return false, errs[0]
}
