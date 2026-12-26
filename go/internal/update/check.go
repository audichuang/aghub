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
	ByHand    ByHand // what the caller is about, for Repository.ByHand

	imported bool      // everything comes from one ZIP, which holds one ref
	deadline time.Time // of a whole Check
}

func (d Deps) repository() *Repository {
	r := d.NewRepository()
	r.ByHand = d.ByHand
	return r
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
	// Uncompared: why nobody can tell whether it is edited, which counts as Edited.
	Uncompared string
	// Refused is the answer of Deps.Preflight.
	Refused error
}

// ErrCredentialsUnavailable is why nothing was fetched when Deps.Unavailable.
var ErrCredentialsUnavailable = errors.New("credential backend unavailable")

func (d Deps) unavailable(source string) bool { return d.Unavailable != nil && d.Unavailable(source) }

// perFetch is a variable for a test to shorten.
var perFetch = 30 * time.Second

const (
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

// until is limit from now, but not past what the whole check has.
func (d Deps) until(limit time.Duration) time.Time {
	end := time.Now().Add(limit)
	if !d.deadline.IsZero() && d.deadline.Before(end) {
		return d.deadline
	}
	return end
}

// checkGroup judges the entries of one source. The repository and the fetched
// tree are released before it returns.
func (d Deps) checkGroup(sr SourceRef, members []Entry, token string, fetching *sync.Mutex) []Result {
	var names []string
	for _, m := range members {
		if !slices.Contains(names, m.Name) { // it can be in both scopes
			names = append(names, m.Name)
		}
	}
	d.ByHand.Action = ImportAction(false, true, names)
	repo := d.repository()
	defer repo.Close()
	all := func(status, reason string) []Result {
		out := make([]Result, len(members))
		for i, m := range members {
			out[i] = m.terminal(status, reason)
		}
		return out
	}
	failed := func(err error, deadline time.Time) []Result {
		var fetch *FetchError
		errors.As(err, &fetch)
		// The rows only say "network" or "timeout"; the way out is in the report.
		if fetch != nil && fetch.Blocked != nil {
			d.Log.Warnf("%s: %s", git.RedactSourceCredentials(sr.Source), fetch.Detail)
		}
		switch {
		case !time.Now().Before(deadline):
			return all(StatusUncheckable, ReasonTimeout)
		case fetch != nil && fetch.Auth:
			return all(StatusUncheckable, ReasonAuth)
		case fetch != nil && fetch.DiskFull || git.DiskFull(err):
			return all(StatusUncheckable, ReasonDiskFull)
		}
		return all(StatusUncheckable, ReasonNetwork)
	}
	over := func() bool { return !time.Now().Before(d.deadline) } // its turn never came
	if over() {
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
		deadline := d.until(limit)
		repo.Until(deadline)
		tip, resolved, err := repo.Tip(sr, token)
		decision := "resolve-failed"
		skip := false
		if err == nil {
			skip = true
			for _, m := range members {
				skip = skip && *m.RefCommit == tip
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
		var fetch *FetchError
		if errors.As(err, &fetch) && fetch.Network {
			return failed(err, deadline)
		}
		pinned = resolved
	}

	// One fetch at a time: each is its own git processes, and Rust's four at
	// once would break the memory budget.
	fetching.Lock()
	defer fetching.Unlock()
	if over() {
		return all(StatusUncheckable, ReasonTimeout)
	}

	var folders []Folder
	for _, m := range members {
		if m.SkillPath == nil {
			continue
		}
		if folder, ok := folderOf(*m.SkillPath); ok {
			folders = append(folders, Folder{folder, m.Manifest})
		}
	}
	deadline := d.until(limit)
	repo.Until(deadline)
	var err error
	if pinned == nil {
		pinned, err = repo.Resolve(sr, token)
	}
	var fetched *Fetched
	if err == nil {
		fetched, err = repo.Fetch(pinned, folders, false)
	}
	if err != nil {
		return failed(err, deadline)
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
			if p.dir != "" {
				out[i].Edited, out[i].Uncompared = d.edited(fetched, m.Name, m.scope, m.dirs, p.dir)
			}
		}
		if d.Preflight != nil && p.dir != "" && (out[i].Status == StatusUpdateAvailable || out[i].LockStale) {
			out[i].Refused = d.Preflight(out[i], p.dir)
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
	d.deadline = time.Now().Add(overallDeadline)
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

	// Whatever is late ends at the deadline, so nothing is left behind here.
	var fetching sync.Mutex
	done := make([][]Result, len(jobs))
	queue := make(chan int)
	var workers sync.WaitGroup
	for range min(concurrency, len(jobs)) {
		workers.Go(func() {
			for i := range queue {
				j := jobs[i]
				done[i] = d.checkGroup(j.source, j.members, j.token, &fetching)
			}
		})
	}
	for i := range jobs {
		queue <- i
	}
	close(queue)
	workers.Wait()
	for _, results := range done {
		out = append(out, results...)
	}
	return out
}
