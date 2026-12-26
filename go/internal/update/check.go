package update

import (
	"cmp"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
)

// Deps are what a run needs from its caller.
type Deps struct {
	Token func(source string) string // "" = anonymous
	// Unavailable reports that whether source has a token cannot be told, and
	// then nothing is fetched. nil = it always can.
	Unavailable   func(source string) bool
	NewRepository func() *Repository
	Log           output.Log // written to by several goroutines
	// Preflight, when set, looks at the content of each available update, one at a
	// time, for a preview to say what the write would refuse.
	Preflight func(r Result, dir string) error

	imported bool // everything comes from one ZIP, which holds one ref
}

// Statuses of a Result, in the wire spelling.
const (
	StatusUpToDate        = "upToDate"
	StatusUpdateAvailable = "updateAvailable"
	StatusRenamed         = "renamed"
	StatusUncheckable     = "uncheckable"
)

// Result is the verdict on one entry.
type Result struct {
	Name, Scope        string
	Status             string
	Current, Available string // updateAvailable
	NewName            string // renamed
	Reason             string // uncheckable
	HealOID            string // global, up to date: the commit to record
	HealHash           string // the installed copy's hash, for an entry that records none
	UpstreamCommitTime string // updateAvailable
	JudgedCommit       string // the commit this row was judged against
	// LockStale: up to date by its content, but the lock records another hash, as
	// an update killed before its lock write leaves it. Whoever writes records it.
	LockStale bool
	// Edited: an available update would replace the user's own edits, so it is
	// refused unless they say so.
	Edited bool
	// Refused is the answer of Deps.Preflight.
	Refused error
}

// ErrCredentialsUnavailable is why nothing was fetched when Deps.Unavailable.
var ErrCredentialsUnavailable = errors.New("credential backend unavailable")

func (d Deps) unavailable(source string) bool { return d.Unavailable != nil && d.Unavailable(source) }

const (
	perFetch        = 30 * time.Second
	overallDeadline = 120 * time.Second
	// Tip preflights of this many sources run at once.
	concurrency = 2
)

func (e Entry) terminal(status, reason string) Result {
	return Result{Name: e.Name, Scope: e.Scope, Status: status, Reason: reason}
}

func locallyIntact(m Entry) bool {
	return !skill.LockHashUnknown(m.StoredHash) && m.LocalHash != "" && m.LocalComparison != "" && m.LocalHash == *m.StoredHash
}

// canSkip: a tip preflight is only worth a request when every member recorded
// the same commit and its copy is unmodified.
func canSkip(members []Entry) bool {
	for _, m := range members {
		if m.RefCommit == nil || *m.RefCommit != *members[0].RefCommit || !locallyIntact(m) {
			return false
		}
	}
	return true
}

func isPinnedSHA(ref string) bool {
	_, err := hex.DecodeString(ref)
	return len(ref) == 40 && err == nil
}

// probe is what upstream holds at one skillPath.
type probe struct {
	raw, comparison string
	name            *string
	dir             string // "" when it was not fetched, being what is installed
	reason          string // uncheckable
}

func classify(m Entry, p probe) Result {
	if p.reason != "" {
		return m.terminal(StatusUncheckable, p.reason)
	}
	out := m.terminal(StatusUpToDate, "")
	if p.name != nil && *p.name != m.Name && *p.name != cmp.Or(m.UpstreamName, m.Name) {
		out.Status, out.NewName = StatusRenamed, *p.name
		return out
	}
	// A copy renamed here differs from its source by that name, so only the
	// stored hash says whether the source moved.
	if m.UpstreamName != "" {
		switch {
		case skill.LockHashUnknown(m.StoredHash):
			out.Status, out.Reason = StatusUncheckable, ReasonLocal
		case *m.StoredHash != p.raw:
			out.Status, out.Current, out.Available = StatusUpdateAvailable, *m.StoredHash, p.raw
		}
		return out
	}
	if skill.LockHashUnknown(m.StoredHash) {
		out.HealHash = m.LocalHash
	}
	switch v, current, available := judge(m.StoredHash, m.LocalComparison, p.raw, p.comparison); v {
	case updateAvailable:
		out.Status, out.Current, out.Available = StatusUpdateAvailable, current, available
	case uncheckable:
		out.Status, out.Reason = StatusUncheckable, ReasonLocal
	default:
		if out.LockStale = !skill.LockHashUnknown(m.StoredHash) && *m.StoredHash != p.raw; out.LockStale {
			out.HealHash = p.raw
		}
	}
	return out
}

func probeRepo(repo *Fetched, skillPath *string) probe {
	if skillPath == nil {
		return probe{reason: ReasonNoPath}
	}
	folder, ok := folderOf(*skillPath)
	if !ok {
		return probe{reason: ReasonNoPath}
	}
	if m := repo.proven[string(folder)]; m != nil {
		p := probe{raw: m.Raw, comparison: m.Comparison}
		if m.HasName {
			p.name = &m.SkillName
		}
		return p
	}
	marker := "SKILL.md"
	if folder != "" {
		marker = string(folder) + "/SKILL.md"
	}
	file, ok := containedFile(repo.Root, marker)
	if !ok {
		if _, err := os.Lstat(paths.Join(repo.Root, string(folder))); folder != "" && err != nil {
			return probe{reason: ReasonNotUpstream}
		}
		return probe{reason: ReasonNoPath}
	}
	p := probe{dir: filepath.Dir(file)}
	if parsed, err := skill.Parse(file); err == nil {
		p.name = &parsed.Name
	}
	var err error
	if p.raw, p.comparison, err = repo.FolderHashes(folder, filepath.Dir(file)); err != nil {
		return probe{reason: ReasonLocal}
	}
	return p
}

// containedFile is rel under root, refusing anything that resolves outside it.
func containedFile(root, rel string) (string, bool) {
	if filepath.IsAbs(rel) || slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), "..") {
		return "", false
	}
	joined := paths.Join(root, rel)
	base, err := paths.Canonicalize(root)
	if err != nil {
		return "", false
	}
	inside := func(path string) bool {
		return path == base || strings.HasPrefix(path, base+string(os.PathSeparator))
	}
	if resolved, err := paths.Canonicalize(joined); err != nil || !inside(resolved) {
		return "", false
	}
	parent, err := paths.Canonicalize(filepath.Dir(joined))
	if err != nil || !inside(parent) {
		return "", false
	}
	return paths.Join(parent, filepath.Base(joined)), true
}

// within bounds f. An abandoned f keeps running and then hands its value to late.
// shortcut: if the process exits first, its temp dirs stay; needs cancellable
// backends to do better.
func within[T any](d time.Duration, f func() (T, error), late func(T)) (T, error, bool) {
	type answer struct {
		value T
		err   error
	}
	done, abandoned := make(chan answer), make(chan struct{})
	go func() {
		v, err := f()
		select {
		case done <- answer{v, err}:
		case <-abandoned:
			late(v)
		}
	}()
	select {
	case a := <-done:
		return a.value, a.err, false
	case <-time.After(d):
		close(abandoned)
		var zero T
		return zero, nil, true
	}
}

// checkGroup judges the entries of one source. The repository and the fetched
// tree are released before it returns.
func (d Deps) checkGroup(sr SourceRef, members []Entry, token string, fetching *sync.Mutex) []Result {
	repo := d.NewRepository()
	release := repo.Close
	defer func() {
		if release != nil {
			release()
		}
	}()
	all := func(status, reason string) []Result {
		out := make([]Result, len(members))
		for i, m := range members {
			out[i] = m.terminal(status, reason)
		}
		return out
	}
	// timedOut leaves the repository to the abandoned call.
	timedOut := func() []Result {
		release = nil
		return all(StatusUncheckable, ReasonTimeout)
	}

	// The ZIP download comes after the other routes have run out their own
	// timeouts, and is one itself.
	limit := perFetch
	if repo.Archive != nil {
		limit = 3 * perFetch
	}

	var pinned *Pinned
	if canSkip(members) {
		started := time.Now()
		type tip struct {
			oid    string
			pinned *Pinned
		}
		current := repo
		t, err, expired := within(limit, func() (tip, error) {
			oid, pinned, err := current.Tip(sr, token)
			return tip{oid, pinned}, err
		}, func(tip) { current.Close() })
		decision := "resolve-failed"
		skip := false
		if !expired && err == nil {
			skip = true
			for _, m := range members {
				skip = skip && *m.RefCommit == t.oid
			}
			decision = map[bool]string{true: "skip", false: "fetch"}[skip]
		}
		d.Log.Debugf("check-updates preflight [%s]: ref=%s %s took=%v",
			git.RedactSourceCredentials(sr.Source), debugRef(sr.refPtr()), decision, time.Since(started))
		if skip {
			byPath := map[string]probe{}
			for _, m := range members {
				if _, ok := byPath[opt(m.SkillPath)]; !ok && m.StoredHash != nil {
					byPath[opt(m.SkillPath)] = probe{raw: *m.StoredHash, comparison: m.LocalComparison}
				}
			}
			out := make([]Result, len(members))
			for i, m := range members {
				out[i] = classify(m, byPath[opt(m.SkillPath)])
			}
			return out
		}
		if expired {
			// Do not share the repository with the abandoned resolve.
			repo = d.NewRepository()
			release = repo.Close
		} else if err == nil {
			pinned = t.pinned
		}
	}

	// One fetch at a time: each is its own git processes, and Rust's four at
	// once would break the memory budget.
	fetching.Lock()
	defer fetching.Unlock()

	var folders []Folder
	for _, m := range members {
		if m.SkillPath == nil {
			continue
		}
		if folder, ok := folderOf(*m.SkillPath); ok {
			folders = append(folders, Folder{folder, m.Manifest})
		}
	}
	current := repo
	fetched, err, expired := within(limit, func() (*Fetched, error) {
		p := pinned
		if p == nil {
			var err error
			if p, err = current.Resolve(sr, token); err != nil {
				return nil, err
			}
		}
		return current.Fetch(p, folders, false)
	}, func(f *Fetched) {
		if f != nil {
			f.Remove()
		}
		current.Close()
	})
	if expired {
		return timedOut()
	}
	if err != nil {
		var fetch *FetchError
		if errors.As(err, &fetch) && fetch.Auth {
			return all(StatusUncheckable, ReasonAuth)
		}
		if fetch != nil && fetch.DiskFull || diskFull(err) {
			return all(StatusUncheckable, ReasonDiskFull)
		}
		// The rows only say "network"; the way out is in the report.
		if fetch != nil && fetch.Blocked != nil {
			d.Log.Warnf("%s: %s", git.RedactSourceCredentials(sr.Source), fetch.Detail)
		}
		return all(StatusUncheckable, ReasonNetwork)
	}
	defer fetched.Remove()

	byPath := map[string]probe{}
	out := make([]Result, len(members))
	for i, m := range members {
		p, ok := byPath[opt(m.SkillPath)]
		if !ok {
			p = probeRepo(fetched, m.SkillPath)
			byPath[opt(m.SkillPath)] = p
		}
		out[i] = classify(m, p)
		out[i].JudgedCommit = fetched.Snapshot.CommitOID
		if out[i].Status == StatusUpdateAvailable {
			out[i].UpstreamCommitTime = fetched.Snapshot.CommitTime
			out[i].Edited = p.dir != "" && d.edited(fetched, m.Name, m.scope, m.dirs, p.dir)
			if d.Preflight != nil && p.dir != "" {
				out[i].Refused = d.Preflight(out[i], p.dir)
			}
		}
		if m.Scope == "global" && out[i].Status == StatusUpToDate {
			out[i].HealOID = fetched.Snapshot.CommitOID
		}
	}
	return out
}

// Check judges every entry, fetching each source at most once and only a few at
// a time. The results are unordered.
func (d Deps) Check(entries []Entry, offline bool) []Result {
	groups := map[SourceRef][]Entry{}
	for _, e := range entries {
		groups[e.Source] = append(groups[e.Source], e)
	}
	var out []Result
	type job struct {
		source  SourceRef
		members []Entry
		token   string
	}
	var jobs []job
	for sr, members := range groups {
		var fetch []Entry
		for _, m := range members {
			reason := ""
			if m.AmbiguousHost {
				reason = ReasonAmbiguousHost
			} else {
				reason = precheck(m.SourceType, sr.Source)
			}
			if reason != "" {
				out = append(out, m.terminal(StatusUncheckable, reason))
			} else {
				fetch = append(fetch, m)
			}
		}
		if len(fetch) == 0 {
			continue
		}
		status, reason := "", ""
		if offline {
			status, reason = StatusUncheckable, ReasonNetwork
		} else if sr.HasRef && isPinnedSHA(sr.Ref) {
			status = StatusUpToDate
			for _, m := range fetch {
				if !locallyIntact(m) {
					status = ""
				}
			}
		}
		if status != "" {
			for _, m := range fetch {
				out = append(out, m.terminal(status, reason))
			}
			continue
		}
		if d.unavailable(sr.Source) {
			for _, m := range fetch {
				out = append(out, m.terminal(StatusUncheckable, ReasonNetwork))
			}
			continue
		}
		jobs = append(jobs, job{sr, fetch, d.Token(sr.Source)})
	}

	var mu, fetching sync.Mutex
	done := map[int][]Result{}
	queue := make(chan int)
	var workers sync.WaitGroup
	expired := make(chan struct{})
	for range min(concurrency, len(jobs)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range queue {
				j := jobs[i]
				results := d.checkGroup(j.source, j.members, j.token, &fetching)
				mu.Lock()
				done[i] = results
				mu.Unlock()
			}
		}()
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for i := range jobs {
			select {
			case queue <- i:
			case <-expired:
				close(queue)
				return
			}
		}
		close(queue)
		workers.Wait()
	}()
	select {
	case <-finished:
	case <-time.After(overallDeadline):
		close(expired)
	}
	mu.Lock()
	defer mu.Unlock()
	for i, j := range jobs {
		if results, ok := done[i]; ok {
			out = append(out, results...)
			continue
		}
		for _, m := range j.members {
			out = append(out, m.terminal(StatusUncheckable, ReasonTimeout))
		}
	}
	return out
}
