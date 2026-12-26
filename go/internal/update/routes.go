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
// same way again, so later sources of the run do not wait for it.
var blocked sync.Map

func blockKey(route string, source git.SourceRef) string { return route + " " + urlHost(source.URL) }

func (r *Repository) blockedBy(route string, source git.SourceRef) error {
	if r.Archive == nil {
		return nil
	}
	if err, ok := blocked.Load(blockKey(route, source)); ok {
		return err.(error)
	}
	return nil
}

// block remembers a failure that is the network's, not the repository's.
func (r *Repository) block(route string, source git.SourceRef, err error) {
	message := err.Error()
	for _, marker := range []string{"Failed to run git: ", "timed out", "unable to access", "Could not resolve",
		"Failed to connect", "Connection ", "CONNECT tunnel", "transport error: "} {
		if strings.Contains(message, marker) {
			blocked.Store(blockKey(route, source), err)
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

// archiveCanHelp: git was stopped by something a plain download gets around. A
// refused credential or a ref that does not exist are answers, not obstacles.
func (r *Repository) archiveCanHelp(source git.SourceRef, auth *git.Credentials, err error) bool {
	if r.Archive == nil || !strings.HasPrefix(source.URL, "https://") || diskFull(err) {
		return false
	}
	var local *git.Error
	if errors.As(err, &local) && local.Kind == git.KindTempDirFailed {
		return false
	}
	// Not with quoted parts cut out, as mapGitError does: git's "didn't" would
	// open a quote and swallow the words looked for.
	text := strings.ToLower(err.Error())
	has := func(markers ...string) bool {
		return slices.ContainsFunc(markers, func(m string) bool { return strings.Contains(text, m) })
	}
	switch {
	case has("connect tunnel failed", "from proxy", "after connect"), git.AsksForProxyPassword(source.URL, err):
		return true
	case auth != nil && has("error: 403"):
		// A proxy that refuses git says what a server that refuses the token does.
		// Only the server refuses the download as well.
		_, err := r.Archive.AdvertiseTip(source, auth)
		return err == nil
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

// everyRouteFailed says what was tried and how to get the skills anyway.
func (r *Repository) everyRouteFailed(source git.SourceRef, restErr, gitErr, zipErr error) error {
	if diskFull(zipErr) {
		return errDiskFull
	}
	var b strings.Builder
	b.WriteString("could not fetch the source. Routes tried:")
	if restErr != nil {
		b.WriteString("\n  GitHub API: " + restReason(restErr))
	}
	b.WriteString("\n  git: " + gitReason(gitErr))
	address, known := git.DownloadURL(source)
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
	b.WriteString("\n  ZIP download: " + zip)
	ref := ""
	if source.Ref != nil {
		ref = " --ref " + *source.Ref
	}
	b.WriteString("\n" + where + ", then run:\n  aghub-cli <-g|-p> source sync " +
		strings.TrimSuffix(source.URL, ".git") + " --archive <file.zip>" + ref + " --install-missing --yes")
	return &FetchError{Detail: git.RedactURLUserinfo(b.String()), Routes: true}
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
