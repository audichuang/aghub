package update

// The writes a source drives: what a sync may install or refresh, a resync of
// locked skills and an accepted rename. Fetches finish before any lock is taken.

import (
	"errors"
	"os"
	"strings"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skills"
)

// Entry identity: the coordinates a lock entry named when they were read, so a
// write after a fetch can prove they are still the same.
type Coordinates struct {
	source, sourceType string
	path, ref          string // "" is absent, else "=" and the value
}

func coordinatesOf(e lockEntry) Coordinates {
	// An unproven host keeps the recorded value rather than guess one.
	source, ok := knownCloneSource(e.Source, e.SourceURL, e.SourceType)
	if !ok {
		source = e.Source
		if e.SourceURL != nil {
			source = *e.SourceURL
		}
	}
	return Coordinates{source, e.SourceType, opt(e.SkillPath), opt(e.Ref)}
}

func captureCoordinates(name string, scope model.WriteScope) (Coordinates, bool) {
	for _, e := range entriesOf(scope) {
		if e.name == name {
			return coordinatesOf(e), true
		}
	}
	return Coordinates{}, false
}

// Describes reports whether content fetched from source at skillPath may
// overwrite this entry. Only a provable mismatch refuses.
func (c Coordinates) Describes(source, skillPath string) bool {
	folder := func(path string) string {
		path = strings.TrimSpace(path)
		if path == "SKILL.md" {
			return ""
		}
		return strings.TrimSuffix(path, "/SKILL.md")
	}
	if recorded, ok := strings.CutPrefix(c.path, "="); ok && folder(recorded) != folder(skillPath) {
		return false
	}
	host := map[string]string{"github": "github.com", "gitlab": "gitlab.com"}[asciiLower(c.sourceType)]
	recorded, a := comparableRemote(c.source, host)
	claimed, b := comparableRemote(source, "github.com")
	return !a || !b || recorded == claimed
}

// comparableRemote is "host/path" of any spelling that names one, a bare
// owner/repo taking shorthandHost.
func comparableRemote(source, shorthandHost string) (string, bool) {
	source = strings.TrimSpace(source)
	if !strings.Contains(source, ":") && strings.Count(source, "/") == 1 {
		if shorthandHost == "" {
			return "", false
		}
		source = "https://" + shorthandHost + "/" + source
	}
	return skills.RemoteOwner(source)
}

// Unchanged refuses unless name's entry is still the one c was read from.
func (c Coordinates) Unchanged(name string, scope model.WriteScope) error {
	current, ok := captureCoordinates(name, scope)
	switch {
	case !ok:
		return errors.New("'" + name + "' is no longer in the lock; another aghub process changed it while this operation was fetching, so nothing was written")
	case current != c:
		return errors.New("'" + name + "' now points at a different source, skill path or ref than the one this operation started from; " +
			"another aghub process changed it in the meantime, so nothing was written. Re-run to use the current coordinates.")
	}
	return nil
}

// projectLockSource is source as a project lock records it: the URL is left out
// only for a github shorthand every reader rebuilds, as npx writes it.
func projectLockSource(source skill.LockSource) skill.LockSource {
	url := strings.TrimSpace(source.SourceURL)
	rebuilt := reconstructSourceURL(source.Source, source.SourceType)
	same := rebuilt == url || (!strings.HasSuffix(url, ".git") && rebuilt == strings.TrimRight(url, "/")+".git")
	if same && asciiLower(source.SourceType) == "github" && !strings.ContainsAny(source.Source, ":@") {
		source.SourceURL = ""
	}
	return source
}

// open resolves and fetches one source. The clone is gone when it returns; the
// caller removes the tree.
func (d Deps) open(sr SourceRef, installed []Folder, whole bool) (*Fetched, error) {
	if d.unavailable(sr.Source) {
		return nil, ErrCredentialsUnavailable
	}
	token := d.Token(sr.Source)
	repo := d.repository()
	defer repo.Close()
	pinned, err := repo.Resolve(sr, token)
	if err != nil {
		return nil, err
	}
	if whole {
		return repo.FetchCatalog(pinned)
	}
	return repo.FetchSkills(pinned, installed)
}

// CaptureCoordinates is what name's lock entry names now, nil when there is
// none.
func CaptureCoordinates(name string, scope model.WriteScope) *Coordinates {
	if c, ok := captureCoordinates(name, scope); ok {
		return &c
	}
	return nil
}

// HasSkill reports whether tree holds the SKILL.md a lock path names.
func (f *Fetched) HasSkill(skillPath string) bool {
	file, ok := skillFile(f.Root, skillPath)
	return ok && paths.Exists(file)
}

// skillFile is the SKILL.md a lock path names inside root, false when it is not
// there or leaves root.
func skillFile(root, skillPath string) (string, bool) {
	folder, ok := folderOf(skillPath)
	if !ok {
		return "", false
	}
	marker := "SKILL.md"
	if folder != "" {
		marker = string(folder) + "/SKILL.md"
	}
	realRoot, err := paths.Canonicalize(root)
	if err != nil {
		return "", false
	}
	joined := paths.Join(root, marker)
	within := func(path string) bool {
		return strings.HasPrefix(path, realRoot+string(os.PathSeparator)) || path == realRoot
	}
	if real, err := paths.Canonicalize(joined); err != nil || !within(real) {
		return "", false
	}
	// Containment is decided on the resolved file; the folder keeps its name.
	parent := joined[:strings.LastIndexAny(joined, "/"+string(os.PathSeparator))]
	real, err := paths.Canonicalize(parent)
	if err != nil || !within(real) {
		return "", false
	}
	return paths.Join(real, "SKILL.md"), true
}

// MultipleRefs refuses a sync one tree cannot serve.
type MultipleRefs struct{ Refs []*string }

func (e *MultipleRefs) Error() string { return "multiple refs" }

// Plan is one fetched source judged against the write scope.
type Plan struct {
	// Source is what was fetched and Ref the ref it records.
	Source string
	Ref    *string
	Rows   []SkillDiff
	// Before are the entries' coordinates as read before the fetch.
	Before map[string]Coordinates
	Tree   *Fetched
}

// PlanSync reads the scope's lock once, fetches source once and classifies it.
// The caller removes plan.Tree.
func (d Deps) PlanSync(source string, scope model.WriteScope, explicit *string) (*Plan, error) {
	entries := entriesOf(scope)
	plan := &Plan{Before: map[string]Coordinates{}}
	for _, e := range entries {
		plan.Before[e.name] = coordinatesOf(e)
	}
	p, err := prepareEntries(source, entries, explicit)
	if err != nil {
		return nil, err
	}
	plan.Source = p.source
	recorded := recordedRefs(entries, source)
	if explicit == nil && len(recorded) >= 2 {
		return nil, &MultipleRefs{Refs: recorded}
	}
	plan.Ref = importRef(explicit, recorded, func() *string {
		repo := d.NewRepository()
		defer repo.Close()
		return branchName(repo.DefaultBranch(sourceRef(p.source, nil), d.Token(p.source)))
	})

	sr := sourceRef(p.source, plan.Ref)
	tree, err := d.open(sr, nil, true)
	status := "ok"
	var failure *FetchError
	if errors.As(err, &failure) {
		status = "network-failed"
		if failure.Auth {
			status = "auth-failed"
		}
	}
	d.Log.Debugf("source sync [%s]: ref=%s fetch %s", git.RedactSourceCredentials(source), debugRef(plan.Ref), status)
	switch {
	case failure != nil && failure.Auth:
		return nil, &Refusal{Kind: NeedsCredential}
	case err != nil:
		return nil, &Refusal{Kind: FetchFailed, Detail: err.Error()}
	}
	plan.Tree = tree
	plan.Rows = d.classifyRepo(tree, d.baseline(scope, source))
	return plan, nil
}

// Fetched is one row of a plan as an install request.
func (p *Plan) Fetched(row SkillDiff) (skills.Fetched, error) {
	source, err := git.ResolveRemoteSource(p.Source)
	if err != nil {
		return skills.Fetched{}, errors.New("invalid source '" + git.RedactSourceCredentials(p.Source) + "': " + err.Error())
	}
	file, _ := skillFile(p.Tree.Root, row.SkillPath)
	name := row.Name
	return fetchedSkill(file, installLockSource(source, p.Ref), row.SkillPath, p.Tree.Snapshot.CommitOID, &name), nil
}

func fetchedSkill(file string, source skill.LockSource, skillPath, oid string, expected *string) skills.Fetched {
	return skills.Fetched{SkillFile: file, Source: source, ProjectSource: projectLockSource(source),
		SkillPath: skillPath, RefCommit: &oid, ExpectedName: expected}
}

// Why a locked skill could not be refreshed, besides a FetchError or a
// skills.ResyncError.
var (
	ErrInvalidSkillPath = errors.New("locked skillPath is not a valid skill folder")
	ErrSkillNotFound    = errors.New("locked skillPath was not found in source")
	ErrSourceAppeared   = errors.New("skill appeared in the lock while this sync was fetching; nothing was written")
	ErrSourceMismatch   = errors.New("source mismatch")
	ErrEntryNotFound    = errors.New("lock entry not found")
	ErrMissingSkillPath = errors.New("locked skill has no skillPath")
	ErrAmbiguousHost    = errors.New("ambiguous host")
	ErrNotInstalled     = errors.New("no installed copy")
	ErrSourceGroup      = errors.New("the entry belongs to another source")
)

// Resync replaces what is installed of name with the fetched tree's content.
// expected is nil when there was no entry before the fetch, and then nothing
// gives this call the right to overwrite one.
func (d Deps) ResyncFetched(m skills.Mutation, tree *Fetched, name, source, skillPath string, expected *Coordinates,
	scan func() []skills.Holder) (paths []string, hash string, err error) {
	switch {
	case expected == nil:
		return nil, "", ErrSourceAppeared
	case !expected.Describes(source, skillPath):
		return nil, "", ErrSourceMismatch
	}
	file, ok := skillFile(tree.Root, skillPath)
	if !ok {
		return nil, "", ErrInvalidSkillPath
	}
	oid := tree.Snapshot.CommitOID
	err = d.decided(tree, name, m.Scope, func(recorded string, ask bool) (err error) {
		paths, hash, err = m.Resync(skills.Resync{
			Name:      name,
			SourceDir: file[:len(file)-len("SKILL.md")-1],
			RefCommit: &oid,
			Unchanged: func() error { return expected.Unchanged(name, m.Scope) },
			Scan:      scan,
			Recorded:  recorded, Ask: ask,
		})
		return err
	})
	return paths, hash, err
}

// Applied is the outcome of refreshing one locked skill.
type Applied struct {
	Name, Hash string
	Paths      []string
	Err        error
}

// ApplyLocked refreshes the named skills of a scope, fetching each (source, ref)
// once and every one of them before the first write. judged holds, per name, the
// commit a check saw, which the fetch must still be.
func (d Deps) ApplyLocked(m skills.Mutation, names []string, judged map[string]string, scan func() []skills.Holder) []Applied {
	return d.ApplyLockedFrom(m, nil, names, judged, scan)
}

// ApplyLockedFrom is ApplyLocked for names picked from one source's row: an
// entry that no longer belongs to group is refused.
func (d Deps) ApplyLockedFrom(m skills.Mutation, sourceGroup *string, names []string, judged map[string]string,
	scan func() []skills.Holder) []Applied {
	skills.Recover(m.Scope)
	entries := map[string]lockEntry{}
	for _, e := range entriesOf(m.Scope) {
		entries[e.name] = e
	}
	holders := scan()

	type pending struct {
		row         int
		coordinates Coordinates
		source      SourceRef
		path        string
		folder      skill.Path
	}
	var out []Applied
	var work []pending
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, Applied{Name: name})
		row := &out[len(out)-1]
		e, ok := entries[name]
		if !ok {
			row.Err = ErrEntryNotFound
			continue
		}
		if hostIsGuessed(e.Source, e.SourceURL, e.SourceType) {
			row.Err = ErrAmbiguousHost
			continue
		}
		if e.SkillPath == nil {
			row.Err = ErrMissingSkillPath
			continue
		}
		targets, err := skills.ResyncTargets(holders, name, m.Scope)
		switch {
		case err != nil:
			row.Err = err
			continue
		case len(targets) == 0:
			row.Err = ErrNotInstalled
			continue
		}
		if sourceGroup != nil && !sourceMatches(*sourceGroup, e.Source, e.SourceURL, e.SourceType) {
			row.Err = ErrSourceGroup
			continue
		}
		folder, ok := folderOf(*e.SkillPath)
		if !ok {
			row.Err = ErrInvalidSkillPath
			continue
		}
		work = append(work, pending{len(out) - 1, coordinatesOf(e),
			sourceRef(entryCloneSource(e.Source, e.SourceURL, e.SourceType), e.Ref), *e.SkillPath, folder})
	}

	type group struct {
		tree *Fetched
		err  error
	}
	groups := map[SourceRef]*group{}
	var order []SourceRef
	folders := map[SourceRef][]Folder{}
	for _, p := range work {
		if _, ok := folders[p.source]; !ok {
			order = append(order, p.source)
		}
		folders[p.source] = append(folders[p.source], Folder{Path: p.folder})
	}
	d.ByHand.Flags = ImportFlags(true, m)
	for _, sr := range order {
		var named []string
		for _, p := range work {
			if p.source == sr {
				named = append(named, out[p.row].Name)
			}
		}
		d.ByHand.Action = ImportAction(false, true, named)
		tree, err := d.open(sr, folders[sr], false)
		groups[sr] = &group{tree, err}
		if tree != nil {
			defer tree.Remove()
		}
	}
	for _, p := range work {
		row, g := &out[p.row], groups[p.source]
		if g.err != nil {
			row.Err = g.err
			continue
		}
		if want, ok := judged[row.Name]; ok && want != g.tree.Snapshot.CommitOID {
			row.Err = &skills.ResyncError{Code: skills.CodeSourceChanged, Message: "upstream moved from " + want + " to " +
				g.tree.Snapshot.CommitOID + " since the check; nothing was written, re-run the check"}
			continue
		}
		file, ok := skillFile(g.tree.Root, p.path)
		if !ok || !paths.Exists(file) {
			row.Err = ErrSkillNotFound
			continue
		}
		row.Paths, row.Hash, row.Err = d.ResyncFetched(m, g.tree, row.Name, p.source.Source, p.path, &p.coordinates, scan)
	}
	return out
}
