package update

// The bookkeeping of the three routes: which failures the ZIP download can get
// around, what already failed for a host, and what to say when all did.

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
)

// FetchTimeout bounds a git fetch.
var FetchTimeout = 30 * time.Second

// blocked holds, per route and host, the failure of a network that will fail the
// same way again, so later sources of the run do not wait for it. A server
// outlives the network it started on, so it counts for blockedFor.
var blocked sync.Map

const blockedFor = 10 * time.Minute

type blockedRoute struct {
	why   error
	since time.Time
}

func blockKey(route string, source git.SourceRef) string { return route + " " + urlHost(source.URL) }

func (r *Repository) blockedBy(route string, source git.SourceRef) error {
	if r.Archive == nil {
		return nil
	}
	if b, ok := blocked.Load(blockKey(route, source)); ok && time.Since(b.(blockedRoute).since) < blockedFor {
		return b.(blockedRoute).why
	}
	if route == "git" {
		if hang, _ := git.Hangs(source.URL); hang.After > 0 {
			return hang
		}
	}
	return nil
}

// block remembers a failure that is the network's, not the repository's.
// internal/git remembers a git that hangs.
func (r *Repository) block(route string, source git.SourceRef, err error) {
	message := err.Error()
	for _, marker := range []string{"Failed to run git: ", "timed out", "unable to access", "Could not resolve",
		"Failed to connect", "Connection ", "CONNECT tunnel", "transport error: "} {
		if strings.Contains(message, marker) {
			blocked.Store(blockKey(route, source), blockedRoute{err, time.Now()})
			return
		}
	}
}

// noteREST remembers that the API could not be reached at all; an HTTP status
// answers fast and may differ per repository.
func (r *Repository) noteREST(source git.SourceRef, err error) {
	if r.Archive != nil && strings.Contains(err.Error(), "transport error: ") {
		r.block("rest", source, err)
	}
}

// archiveCanHelp: git was stopped by something a plain download gets around.
func (r *Repository) archiveCanHelp(source git.SourceRef, auth *git.Credentials, err error) bool {
	if r.Archive == nil || !strings.HasPrefix(source.URL, "https://") || diskFull(err) {
		return false
	}
	var local *git.Error
	if errors.As(err, &local) && local.Kind == git.KindTempDirFailed {
		return false
	}
	var downloads func() bool
	if auth != nil {
		downloads = func() bool {
			_, err := r.Archive.AdvertiseTip(source, auth)
			return err == nil
		}
	}
	return git.Obstructed(source.URL, err, downloads)
}

// gitOrZip asks git, and the web's ZIP when git was stopped by something a plain
// download gets around. A git that was cut short may just be slow: where the ZIP
// is no help, it gets all its time after all. gitErr is why the ZIP was needed.
func gitOrZip[T any](r *Repository, source git.SourceRef, auth *git.Credentials, restErr error,
	viaGit, viaZip func() (T, error)) (out T, gitErr, err error) {
	if gitErr = r.blockedBy("git", source); gitErr == nil {
		if out, gitErr = viaGit(); gitErr == nil {
			return out, nil, nil
		}
	}
	var zipErr error // nil when a ZIP was never the answer
	if r.archiveCanHelp(source, auth, gitErr) {
		r.block("git", source, gitErr)
		if out, zipErr = viaZip(); zipErr == nil {
			return out, gitErr, nil
		}
	}
	if git.CutShort(source.URL, gitErr) {
		r.Log.Debugf("skill repo: git was cut short and nothing else helps, giving it all its time")
		if gitErr = git.Unhurried(source.URL, func() (err error) { out, err = viaGit(); return err }); gitErr == nil {
			return out, nil, nil
		}
		if r.archiveCanHelp(source, auth, gitErr) {
			r.block("git", source, gitErr)
		} else {
			zipErr = nil
		}
	}
	if zipErr == nil {
		return out, gitErr, mapGitError(gitErr)
	}
	return out, gitErr, r.everyRouteFailed(source, restErr, gitErr, zipErr)
}

// everyRouteFailed says what was tried and how to get the skills anyway.
func (r *Repository) everyRouteFailed(source git.SourceRef, restErr, gitErr, zipErr error) error {
	if diskFull(zipErr) {
		return errDiskFull
	}
	var b strings.Builder
	blocked := &git.Blocked{Source: git.RedactURLUserinfo(strings.TrimSuffix(source.URL, ".git"))}
	if source.Ref != nil {
		blocked.Ref = *source.Ref
	}
	tried := func(route, reason string) {
		blocked.Routes = append(blocked.Routes, git.BlockedRoute{Route: route, Reason: git.RedactURLUserinfo(reason)})
	}
	b.WriteString("could not fetch the source. Routes tried:")
	if restErr != nil {
		tried("github-api", restReason(restErr))
		b.WriteString("\n  GitHub API: " + restReason(restErr))
	}
	tried("git-https", gitReason(gitErr))
	b.WriteString("\n  git: " + gitReason(gitErr))
	address, known := git.DownloadURL(source)
	blocked.Download = git.RedactURLUserinfo(address)
	zip := zipErr.Error()
	var archive *git.ArchiveError
	if errors.As(zipErr, &archive) {
		zip = archive.Msg
	}
	where := "Download " + address + " in a browser"
	if !known {
		// A 404 at a guessed address does not mean that the repository is missing.
		if strings.HasPrefix(zip, "HTTP 404") {
			zip = "HTTP 404 at the address Gitea and Forgejo use"
		}
		where = "aghub does not know where this host offers ZIP downloads. If the repository's page has one, download it in a browser"
	}
	tried("zip-download", zip)
	b.WriteString("\n  ZIP download: " + zip)
	ref := ""
	if source.Ref != nil {
		ref = " --ref " + *source.Ref
	}
	b.WriteString("\n" + where + ", then run:\n  aghub-cli <-g|-p> source sync " +
		strings.TrimSuffix(source.URL, ".git") + " --archive <file.zip>" + ref + " --install-missing --yes")
	r.observe(blocked)
	return &FetchError{Detail: git.RedactURLUserinfo(b.String()), Blocked: blocked}
}

func gitReason(err error) string {
	if strings.Contains(err.Error(), "executable file not found") {
		return "git is not installed (not on PATH)"
	}
	message := err.Error()
	var e *git.Error
	if errors.As(err, &e) {
		message = strings.TrimPrefix(e.Msg, "Fetch failed: ")
	}
	// git's own output leads with progress lines and temp paths.
	lines := strings.Split(strings.TrimSpace(message), "\n")
	reason := lines[len(lines)-1]
	// "error: " is how an older git refuses an option, above its usage text.
	for _, prefix := range []string{"fatal: ", "error: unknown option"} {
		if i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, prefix) }); i >= 0 {
			reason = lines[i]
			break
		}
	}
	return git.RedactURLUserinfo(strings.TrimSpace(reason))
}

// selectedFolders are the folders whose content a fetch answers for.
func selectedFolders(installed []Folder, paths []string) []string {
	out := []string{}
	for _, item := range installed {
		out = append(out, string(item.Path))
	}
	for _, p := range paths {
		if p == "CHANGELOG.md" {
			continue
		}
		// plan asks for single SKILL.md files too; their folder is what counts.
		if isSkillMD(p) || strings.HasSuffix(p, "/.ignore") || p == ".ignore" {
			p = p[:max(strings.LastIndex(p, "/"), 0)]
		}
		out = append(out, p)
	}
	return out
}
