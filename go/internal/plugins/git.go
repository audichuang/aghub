package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

// Remote is a parsed repository reference (aghub_git::ResolvedRemoteSource).
type Remote struct {
	Source string // "owner/repo"
	URL    string // source_url, credentials stripped
	GitHub bool
}

// GitResult is a git command that ran.
type GitResult struct {
	Stdout, Stderr string
	OK             bool
}

// Git is what discovery and installation need from git.
type Git interface {
	// ResolveSource is aghub_git::resolve_remote_source.
	ResolveSource(reference string) (Remote, bool)
	// Run runs git in dir ("" is the cwd). It fails only when git did not run.
	Run(dir string, args ...string) (GitResult, error)
}

// SystemGit runs the git binary and parses references with Resolve.
type SystemGit struct {
	Resolve func(reference string) (Remote, bool)
}

// NewSystemGit reads references as go/internal/git does.
func NewSystemGit() SystemGit {
	return SystemGit{Resolve: func(reference string) (Remote, bool) {
		r, err := git.ResolveRemoteSource(reference)
		return Remote{Source: r.Source, URL: r.SourceURL, GitHub: r.SourceType == git.SourceGithub}, err == nil
	}}
}

// ResolveSource calls Resolve.
func (g SystemGit) ResolveSource(reference string) (Remote, bool) { return g.Resolve(reference) }

// External git commands fail instead of hanging a plugin flow.
const gitTimeout = 60 * time.Second

// Run runs git.
func (SystemGit) Run(dir string, args ...string) (GitResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if proxy := git.GitProxyEnv(); proxy != nil {
		cmd.Env = append(os.Environ(), proxy...)
	}
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return GitResult{}, errors.New("timed out")
	case err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay):
		return GitResult{}, osError(err)
	}
	return GitResult{stdout.String(), stderr.String(), cmd.ProcessState.Success()}, nil
}

// gitOutput is Run with what was being done added to a failure to run.
func gitOutput(git Git, dir, what string, args ...string) (GitResult, error) {
	out, err := git.Run(dir, args...)
	if err != nil {
		return out, wrap(err, "%s", what)
	}
	return out, nil
}

func gitClone(git Git, source, target, what string) error {
	out, err := gitOutput(git, "", what, "clone", "--depth", "1", source, target)
	if err == nil && !out.OK {
		err = fmt.Errorf("Git clone failed: %s", out.Stderr)
	}
	return err
}

func isGitRepository(path string) bool {
	_, err := os.Stat(path + string(os.PathSeparator) + ".git")
	return err == nil
}

// trimSuffixes is str::trim_end_matches: every trailing occurrence.
func trimSuffixes(s, suffix string) string {
	for strings.HasSuffix(s, suffix) {
		s = strings.TrimSuffix(s, suffix)
	}
	return s
}

func trimRepo(url string) string { return trimSuffixes(trimSuffixes(url, "/"), ".git") }

func normalizeRepositoryURL(git Git, url string) string {
	if r, ok := git.ResolveSource(url); ok {
		return trimRepo(r.URL)
	}
	return trimRepo(url)
}
