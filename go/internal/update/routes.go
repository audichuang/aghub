package update

// The bookkeeping of the three routes: which failures the ZIP download can get
// around, what already failed for a host, and what to say when all did.

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/skills"
)

// FetchTimeout bounds a git fetch.
var FetchTimeout = 30 * time.Second

// Repositories opens the repositories of one run: a command or a request. They
// share what of the network failed, so that later sources do not wait for it
// again. The next run asks anew: a server outlives an outage.
func Repositories(cacheDir string, log output.Log) func() *Repository {
	failed := new(sync.Map)
	return func() *Repository {
		r := NewRepository(cacheDir, log)
		r.failed = failed
		return r
	}
}

// ForgetFailures starts a new run with a repository kept from another.
func (r *Repository) ForgetFailures() { r.failed = new(sync.Map) }

func failedKey(route string, source git.SourceRef) string {
	u, err := url.Parse(source.URL)
	if err != nil {
		return route + " " + source.URL
	}
	return route + " " + strings.ToLower(u.Host)
}

func (r *Repository) blockedBy(route string, source git.SourceRef) error {
	if r.Archive == nil {
		return nil
	}
	why, _ := r.failed.Load(failedKey(route, source))
	err, _ := why.(error)
	return err
}

// block remembers a failure of the network itself, which every repository of the
// host would meet and wait for. An answer of the server is about one repository.
// internal/git remembers a git that hangs.
func (r *Repository) block(route string, source git.SourceRef, err error) {
	if ofTheNetwork(err) {
		r.failed.Store(failedKey(route, source), err)
	}
}

func ofTheNetwork(err error) bool {
	for line := range strings.Lines(err.Error()) {
		if strings.HasPrefix(line, "remote:") || strings.Contains(line, "The requested URL returned error") ||
			strings.Contains(line, git.ButAnswers) {
			continue
		}
		for _, marker := range []string{"Failed to run git: ", "timed out", "Operation too slow", "Could not resolve",
			"Failed to connect", "CONNECT tunnel", "after CONNECT", "transport error: "} {
			if strings.Contains(line, marker) {
				return true
			}
		}
	}
	return false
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
// is no help, it gets all its time after all. So does one that hung in an earlier
// run and was not asked in this one. gitErr is why the ZIP was needed.
func gitOrZip[T any](r *Repository, source git.SourceRef, auth *git.Credentials, restErr error,
	viaGit, viaZip func() (T, error)) (out T, gitErr, err error) {
	unasked := false
	if gitErr = r.blockedBy("git", source); gitErr == nil {
		if hang, _ := git.Hangs(source.URL); hang.After > 0 && r.Archive != nil {
			gitErr, unasked = hang, true
		} else if out, gitErr = viaGit(); gitErr == nil {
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
	if unasked || git.CutShort(source.URL, gitErr) {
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

// ByHand is what the user wanted, in the words of the command that does it from a
// ZIP they downloaded: "source sync <url> --archive <file.zip>".
type ByHand struct {
	Global string // -g or -p and -a, "" when not known
	Action string // "" only shows what the ZIP offers
	Flags  string // what the user said yes to
	None   bool   // that command cannot do it
}

// skillFlag names one skill in Action.
func skillFlag(name string) string {
	if !skills.PasteSafe.MatchString(name) {
		name = "<NAME>"
	}
	return " --skill " + name
}

// ImportAction is the Action of a source sync with these flags.
func ImportAction(install, update bool, names []string) string {
	action := setFlags([]bool{install, update}, " --install-missing", " --update")
	for _, name := range names {
		action += skillFlag(name)
	}
	return action
}

// ImportFlags is the Flags of a command that writes if yes, as m.
func ImportFlags(yes bool, m skills.Mutation) string {
	return setFlags([]bool{yes, m.OverwriteEdits, m.AcceptFindings}, " --yes", " --overwrite-edits", " --accept-findings")
}

func setFlags(set []bool, flags ...string) (out string) {
	for i, flag := range flags {
		if set[i] {
			out += flag
		}
	}
	return out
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
	if r.ByHand.None {
		b.WriteString("\nA downloaded ZIP cannot do this: try again on a network where one of these works.")
	} else {
		b.WriteString("\n" + where + ", then run:\n  aghub-cli " + cmp.Or(r.ByHand.Global, "<-g|-p>") + " source sync " +
			strings.TrimSuffix(source.URL, ".git") + " --archive <file.zip>")
		if source.Ref != nil {
			b.WriteString(" --ref " + *source.Ref)
		}
		b.WriteString(r.ByHand.Action + r.ByHand.Flags)
	}
	r.observe(blocked)
	return &FetchError{Detail: git.RedactURLUserinfo(b.String()), Blocked: blocked, Network: ofTheNetwork(gitErr)}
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
