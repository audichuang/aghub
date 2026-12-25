package skills

import (
	"os"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// Owner is what a lock entry records about where a skill came from.
type Owner struct {
	Source, SourceType, SourceURL string
	Ref, Path, Commit             *string
}

// LockOwner is the owner of name in the scope's lock, false when untracked.
func LockOwner(name string, scope model.WriteScope) (Owner, bool) {
	if scope.ProjectRoot == "" {
		e, ok := lock.ReadGlobal().Skills[name]
		return Owner{e.Source, e.SourceType, e.SourceURL, e.Ref, e.SkillPath, e.RefCommit}, ok
	}
	e, ok := lock.ReadLocal(scope.ProjectRoot).Skills[name]
	url := ""
	if e.SourceURL != nil {
		url = *e.SourceURL
	}
	return Owner{e.Source, e.SourceType, url, e.Ref, e.SkillPath, e.RefCommit}, ok
}

// remoteOwner is "host/path" of a remote URL, false for anything else.
func remoteOwner(url string) (string, bool) {
	url = strings.TrimSpace(url)
	if url == "" || strings.HasPrefix(url, "file:") {
		return "", false
	}
	var authority, path, port string
	if scheme, rest, ok := strings.Cut(url, "://"); ok {
		switch asciiLower(scheme) {
		case "http":
			port = ":80"
		case "https":
			port = ":443"
		case "ssh":
			port = ":22"
		case "git":
			port = ":9418"
		default:
			return "", false
		}
		authority, path, _ = strings.Cut(rest, "/")
	} else {
		// SCP-like: [user@]host:path/to/repo.git
		rest := url[strings.LastIndex(url, "@")+1:]
		if authority, path, ok = strings.Cut(rest, ":"); !ok {
			return "", false
		}
	}
	authority = asciiLower(authority[strings.LastIndex(authority, "@")+1:])
	// An explicit default port names the same endpoint as none.
	if port != "" {
		authority = strings.TrimSuffix(authority, port)
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimRight(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if authority == "" || path == "" {
		return "", false
	}
	return authority + "/" + path, true
}

func sameOwner(existing Owner, requested skill.LockSource) bool {
	if asciiLower(existing.SourceType) != asciiLower(requested.SourceType) {
		return false
	}
	if strings.TrimSpace(existing.SourceURL) != "" {
		a, okA := remoteOwner(existing.SourceURL)
		b, okB := remoteOwner(requested.SourceURL)
		if okA && okB {
			return a == b
		}
		return strings.TrimSpace(existing.SourceURL) == strings.TrimSpace(requested.SourceURL)
	}
	// Project GitHub and local entries omit the URL their provider implies. Any
	// other URL-less entry has lost its host, so nothing may claim it.
	kind := asciiLower(existing.SourceType)
	return (kind == "github" || kind == "local") && existing.Source == requested.Source
}

// sourceText is a lock's source for a message: a local one is a path.
func sourceText(sourceType, source string) string {
	if sourceType == "local" {
		return paths.Native(source)
	}
	return git.RedactSourceCredentials(source)
}

// ensureLinkFree refuses a Master holding a link or junction anywhere.
func ensureLinkFree(name, master string) error {
	fail := func(err error) error {
		return model.ValidationFailed("Master for skill '" + name + "' could not be inspected for links: " + model.IOMessage(err))
	}
	for pending := []string{master}; len(pending) > 0; {
		path := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		info, err := os.Lstat(path)
		if err != nil {
			return fail(err)
		}
		if isLink(path) {
			return model.ValidationFailed("Master for skill '" + name + "' contains a link or junction; refusing to adopt it")
		}
		if !info.IsDir() {
			continue
		}
		entries, err := paths.ReadDir(path)
		if err != nil {
			return fail(err)
		}
		for _, e := range entries {
			pending = append(pending, paths.Join(path, e.Name()))
		}
	}
	return nil
}

// Adoption asks whether name may be installed from sourceRoot.
type Adoption struct {
	Name, SourceRoot string
	Scope            model.WriteScope
	Source           skill.LockSource
	AlreadyInstalled bool
	// Fetched: the content came from a remote checkout, so an existing Master
	// must always match it; local content is only compared on adoption.
	Fetched bool
	// KeepOwner: a same-scope regrant reassigns nothing, so the recorded owner
	// is not compared.
	KeepOwner bool
}

// Guard refuses a source that does not own the lock entry or a Master holding
// other content. adopts says an untracked Master holds the source's content, so
// the lock may take it over.
func (a Adoption) Guard() (adopts bool, err error) {
	_, _, adopts, err = a.check()
	return adopts, err
}

// check is Guard that also returns the lock entry it read, so an install reads
// the lock once and warns about a damaged one as often as Rust does.
func (a Adoption) check() (owner Owner, tracked, adopts bool, err error) {
	if _, err := skill.FolderHash(a.SourceRoot); err != nil {
		return owner, tracked, false, model.InvalidConfig("Failed to hash skill: " + err.Error())
	}
	master := ""
	if store := MasterStoreDir(a.Scope); store != "" {
		master = paths.Join(store, sanitize.Name(a.Name))
	}
	owner, tracked = LockOwner(a.Name, a.Scope)
	regrant := !a.Fetched && master != "" && paths.Same(master, a.SourceRoot)
	if tracked && !a.KeepOwner && !regrant && !sameOwner(owner, a.Source) {
		return owner, tracked, false, model.ValidationFailed("Skill '" + a.Name + "' is already owned by source '" + owner.SourceType + ":" +
			sourceText(owner.SourceType, owner.Source) + "'; its canonical source owner differs from requested source '" +
			a.Source.SourceType + ":" + sourceText(a.Source.SourceType, a.Source.Source) + "', so reassignment was refused")
	}
	if master == "" {
		return owner, tracked, false, nil
	}
	if isLink(master) {
		return owner, tracked, false, model.ValidationFailed("Master slot for skill '" + a.Name + "' is a link; refusing to follow or adopt it")
	}
	if !paths.Exists(master) {
		return owner, tracked, false, nil
	}
	if err := ensureLinkFree(a.Name, master); err != nil {
		return owner, tracked, false, err
	}
	if !a.Fetched {
		if _, err := skill.Parse(master); err != nil {
			return owner, tracked, false, model.InvalidConfig("the master at '" + paths.Native(master) + "' does not parse")
		}
	}
	if !a.Fetched && tracked {
		return owner, tracked, false, nil
	}
	// Only what the copier carries: a Master lacks what npx leaves out.
	var hashes [2]string
	for i, dir := range []string{master, a.SourceRoot} {
		if hashes[i], err = skill.ComparisonHash(dir); err != nil {
			return owner, tracked, false, model.ValidationFailed("Skill '" + a.Name + "' could not be verified: " + err.Error())
		}
	}
	equal := hashes[0] == hashes[1]
	if !equal && (a.Fetched || !a.AlreadyInstalled) {
		kind := ""
		if a.Fetched {
			kind = "fetched "
		}
		return owner, tracked, false, model.ValidationFailed("Pre-existing Master for skill '" + a.Name + "' has different content; " +
			"refusing to adopt it for " + kind + "source '" + sourceText(a.Source.SourceType, a.Source.Source) + "'")
	}
	return owner, tracked, !tracked && equal, nil
}
