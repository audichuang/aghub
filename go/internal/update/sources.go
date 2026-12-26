package update

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// Summary is one installed source of one scope.
type Summary struct {
	Source     string
	Scope      string
	SkillCount int
	SourceURL  string
	SourceType string
}

// lockEntry is what the source commands read from either lock.
type lockEntry struct {
	name, source, sourceType string
	sourceURL, ref, path     *string
	hash                     string
	upstream                 string // the source's name, for a skill renamed here
}

// entriesOf reads a scope's lock, fail-open, in name order.
func entriesOf(s model.WriteScope) []lockEntry {
	var out []lockEntry
	if s.ProjectRoot == "" {
		l := lock.ReadGlobal()
		for _, name := range slices.Sorted(maps.Keys(l.Skills)) {
			e := l.Skills[name]
			hash := ""
			if e.ContentHash != nil {
				hash = *e.ContentHash
			}
			out = append(out, lockEntry{name, e.Source, e.SourceType, &e.SourceURL, e.Ref, e.SkillPath, hash, lock.UpstreamName(e.Extra)})
		}
		return out
	}
	l := lock.ReadLocal(s.ProjectRoot)
	for _, name := range slices.Sorted(maps.Keys(l.Skills)) {
		e := l.Skills[name]
		out = append(out, lockEntry{name, e.Source, e.SourceType, e.SourceURL, e.Ref, e.SkillPath, e.ComputedHash, lock.UpstreamName(e.Extra)})
	}
	return out
}

// fetchableBeats: a later entry of one repository replaces an unfetchable URL.
func fetchableBeats(currentType, currentURL, candidateType, candidateURL string) bool {
	return precheck(currentType, currentURL) != "" && precheck(candidateType, candidateURL) == ""
}

// ListSources groups each scope's lock by repository.
func ListSources(scopes []model.WriteScope) []Summary {
	var out []Summary
	for _, scope := range scopes {
		byOrigin := map[string]*Summary{}
		for _, e := range entriesOf(scope) {
			origin := sourceOrigin(e.source, e.sourceURL, e.sourceType)
			url := entryCloneSource(e.source, e.sourceURL, e.sourceType)
			agg := byOrigin[origin]
			if agg == nil {
				agg = &Summary{Source: e.source, Scope: scope.Kind().Label(), SourceURL: url, SourceType: e.sourceType}
				byOrigin[origin] = agg
			}
			if fetchableBeats(agg.SourceType, agg.SourceURL, e.sourceType, url) {
				agg.Source, agg.SourceURL, agg.SourceType = e.source, url, e.sourceType
			}
			agg.SkillCount++
		}
		for _, origin := range slices.Sorted(maps.Keys(byOrigin)) {
			out = append(out, *byOrigin[origin])
		}
	}
	return out
}

// States of a SkillDiff, in the wire spelling.
const (
	StateNotInstalled      = "notInstalled"
	StateInstalledCurrent  = "installedCurrent"
	StateInstalledOutdated = "installedOutdated"
	StateRenamed           = "renamed"
	StateRemoved           = "removed"
	StateDeprecated        = "deprecated"
	StateUncheckable       = "uncheckable"
)

// SkillDiff is one row of a source diff. Empty strings are absent.
type SkillDiff struct {
	Name, SkillPath    string
	State              string
	Reason             string
	PreviousName       string
	Installed          bool
	UpstreamCommitTime string
	// What the HTTP API shows beside the verdict; "" and nil are absent.
	Description     string
	Version, Author *string
	InstalledIn     string // scope label of the installed copy
	LockStale       bool   // as in Result
	Edited          bool   // as in Result
	Uncompared      string // as in Result
}

// RefusalKind is why a source could not be diffed.
type RefusalKind int

// The refusals.
const (
	NeedsCredential RefusalKind = iota
	FetchFailed
	Uncheckable
	Ambiguous
)

// Refusal is returned instead of rows; each surface words it itself.
type Refusal struct {
	Kind    RefusalKind
	Origins []string // Ambiguous
	Reason  string   // Uncheckable
	Detail  string   // FetchFailed
}

func (r *Refusal) Error() string { return "source refused: " + r.Reason + r.Detail }

type baselineEntry struct {
	name, storedHash, localComparison string
	scope                             string
	manifest                          *Manifest
	ref                               *string
	upstream                          string   // the source's name, for a skill renamed here
	dirs                              []string // the installed copies
	in                                model.WriteScope
}

// baseline is one scope's installed skills of source, by lock skillPath.
func (d Deps) baseline(scope model.WriteScope, source string) map[string]baselineEntry {
	var matching []lockEntry
	var wanted []string
	for _, e := range entriesOf(scope) {
		if sourceMatches(source, e.source, e.sourceURL, e.sourceType) {
			matching = append(matching, e)
			if e.path != nil {
				wanted = append(wanted, e.name)
			}
		}
	}
	local := d.local(scope.Kind(), scope.ProjectRoot, wanted, false)
	out := map[string]baselineEntry{}
	for _, e := range matching {
		if e.path != nil {
			out[*e.path] = baselineEntry{e.name, e.hash, local.comparisons[e.name], scope.Kind().Label(), local.manifests[e.name], e.ref, e.upstream, local.dirs[e.name], scope}
		}
	}
	return out
}

type prepared struct {
	ref    *string
	source string // what to fetch
}

// prepare resolves what the user typed against the scope's lock.
func prepare(source string, scope model.WriteScope, explicit *string) (prepared, error) {
	return prepareEntries(source, entriesOf(scope), explicit)
}

func prepareEntries(source string, entries []lockEntry, explicit *string) (prepared, error) {
	sourceType, recordedURL, recordedOrigin := "", "", ""
	var ref *string
	origins := map[string]bool{}
	ambiguousHost := false
	for _, e := range entries {
		if !sourceMatches(source, e.source, e.sourceURL, e.sourceType) {
			continue
		}
		origin := sourceOrigin(e.source, e.sourceURL, e.sourceType)
		origins[origin] = true
		candidate := entryCloneSource(e.source, e.sourceURL, e.sourceType)
		ambiguousHost = ambiguousHost || hostIsGuessed(e.source, e.sourceURL, e.sourceType)
		if recordedOrigin == origin && recordedURL != "" && fetchableBeats(sourceType, recordedURL, e.sourceType, candidate) {
			sourceType, recordedURL = e.sourceType, candidate
		}
		if sourceType == "" {
			sourceType = e.sourceType
		}
		if ref == nil {
			ref = e.ref
		}
		if recordedURL == "" {
			recordedURL, recordedOrigin = candidate, origin
		}
	}
	if len(origins) > 1 {
		return prepared{}, &Refusal{Kind: Ambiguous, Origins: slices.Sorted(maps.Keys(origins))}
	}
	if explicit != nil {
		ref = explicit
	}
	if ambiguousHost {
		return prepared{ref: ref}, &Refusal{Kind: Uncheckable, Reason: ReasonAmbiguousHost}
	}
	if sourceType == "" {
		sourceType = "github"
	}
	if recordedURL == "" {
		recordedURL = source
	}
	if reason := precheck(sourceType, recordedURL); reason != "" {
		return prepared{ref: ref}, &Refusal{Kind: Uncheckable, Reason: reason}
	}
	return prepared{ref, recordedURL}, nil
}

type fetchKey struct {
	host, repo, ref string
	hasRef          bool
}

// Differ diffs one source against several scopes, fetching each (repository,
// ref) once. Close removes what it fetched.
type Differ struct {
	Deps
	seen  map[fetchKey]*Fetched
	trees []*Fetched
	repos []*Repository
}

// RestFallback is the coarse reason REST declined a fetch that git then served,
// "" when it never did.
func (d *Differ) RestFallback() string {
	for _, repo := range d.repos {
		if reason := repo.RestFallback(); reason != "" {
			return reason
		}
	}
	return ""
}

// Close removes the fetched trees and clones.
func (d *Differ) Close() {
	for _, tree := range d.trees {
		tree.Remove()
	}
	for _, repo := range d.repos {
		repo.Close()
	}
}

func (d *Differ) fetch(sr SourceRef, installed []Folder) (*Fetched, error) {
	if d.unavailable(sr.Source) {
		return nil, ErrCredentialsUnavailable
	}
	token := d.Token(sr.Source)
	key := fetchKey{repo: sr.Source, ref: sr.Ref, hasRef: sr.HasRef}
	if resolved, err := git.ResolveRemoteSource(sr.Source); err == nil {
		key.host, key.repo = resolved.Host, resolved.Source
	}
	// A verified tree serves only the folders it has judged.
	if hit := d.seen[key]; hit != nil && hit.covers(installed) {
		return hit, nil
	}
	repo := d.repository()
	d.repos = append(d.repos, repo)
	pinned, err := repo.Resolve(sr, token)
	if err != nil {
		return nil, err
	}
	fetched, err := repo.Fetch(pinned, installed, true)
	if err != nil {
		return nil, err
	}
	d.trees = append(d.trees, fetched)
	if d.seen == nil {
		d.seen = map[fetchKey]*Fetched{}
	}
	d.seen[key] = fetched
	return fetched, nil
}

// Source compares what source offers with what scope has installed. origin is
// the repository the rows were judged against, without credentials.
func (d *Differ) Source(source string, ref *string, scope model.WriteScope) (origin string, rows []SkillDiff, err error) {
	p, rows, err := d.diff(source, ref, []model.WriteScope{scope})
	if err != nil {
		return "", nil, err
	}
	return git.RedactSourceCredentials(p.source), rows, nil
}

// Merged is Source over several scopes at once, the global one first: their
// installed skills form one baseline, a later scope shadowing an earlier one.
// recorded is the ref the rows were judged against, also set when the fetch
// failed.
func (d *Differ) Merged(source string, ref *string, scopes []model.WriteScope) (recorded *string, rows []SkillDiff, err error) {
	p, rows, err := d.diff(source, ref, scopes)
	return p.ref, rows, err
}

func (d *Differ) diff(source string, ref *string, scopes []model.WriteScope) (p prepared, rows []SkillDiff, err error) {
	logged := git.RedactSourceCredentials(source)
	started := time.Now()
	var entries []lockEntry
	for _, scope := range scopes {
		entries = append(entries, entriesOf(scope)...)
	}
	if p, err = prepareEntries(source, entries, ref); err != nil {
		return p, nil, err
	}

	baselineStarted := time.Now()
	baseline := map[string]baselineEntry{}
	for _, scope := range scopes {
		maps.Copy(baseline, d.baseline(scope, source))
	}
	d.Log.Debugf("source diff [%s]: baseline entries=%d took=%v", logged, len(baseline), time.Since(baselineStarted))

	// Entries pinned to another ref are judged against that ref.
	cohorts := map[SourceRef]map[string]baselineEntry{}
	primary := sourceRef(p.source, p.ref)
	cohorts[primary] = map[string]baselineEntry{}
	for path, entry := range baseline {
		key := sourceRef(p.source, entry.ref)
		if ref != nil {
			key = primary
		}
		if cohorts[key] == nil {
			cohorts[key] = map[string]baselineEntry{}
		}
		cohorts[key][path] = entry
	}
	order := slices.SortedFunc(maps.Keys(cohorts), func(a, b SourceRef) int {
		rank := func(s SourceRef) int {
			switch {
			case s == primary:
				return 0
			case !s.HasRef:
				return 1
			}
			return 2
		}
		return cmp.Or(rank(a)-rank(b), strings.Compare(a.Ref, b.Ref))
	})

	var verdicts, offers []SkillDiff
	for index, sr := range order {
		cohort := cohorts[sr]
		var installed []Folder
		for _, path := range slices.Sorted(maps.Keys(cohort)) {
			if folder, ok := folderOf(path); ok {
				installed = append(installed, Folder{folder, cohort[path].manifest})
			}
		}
		fetchStarted := time.Now()
		fetched, err := d.fetch(sr, installed)
		status := "ok"
		var failure *FetchError
		if errors.As(err, &failure) {
			status = "network-failed"
			if failure.Auth {
				status = "auth-failed"
			}
		}
		d.Log.Debugf("source diff [%s]: cohort %d ref=%s fetch %s took=%v", logged, index, debugRef(sr.refPtr()), status, time.Since(fetchStarted))
		if err != nil {
			if failure != nil && failure.Auth {
				return p, nil, &Refusal{Kind: NeedsCredential}
			}
			if errors.Is(err, ErrCredentialsUnavailable) {
				return p, nil, err
			}
			if d.imported && index > 0 {
				for _, path := range slices.Sorted(maps.Keys(cohort)) {
					verdicts = append(verdicts, SkillDiff{Name: cohort[path].name, SkillPath: path, State: StateUncheckable,
						Reason: ReasonNetwork, Installed: true, InstalledIn: cohort[path].scope})
				}
				continue
			}
			return p, nil, &Refusal{Kind: FetchFailed, Detail: err.Error()}
		}
		classifyStarted := time.Now()
		classified := d.classifyRepo(fetched, cohort)
		d.Log.Debugf("source diff [%s]: cohort %d classify skills=%d took=%v", logged, index, len(classified), time.Since(classifyStarted))
		for _, row := range classified {
			if row.Installed {
				verdicts = append(verdicts, row)
			} else if index == 0 {
				offers = append(offers, row)
			}
		}
	}

	claimed := map[string]bool{}
	for _, row := range verdicts {
		claimed[row.SkillPath] = true
	}
	rows = append([]SkillDiff{}, verdicts...)
	for _, row := range offers {
		if !claimed[row.SkillPath] {
			rows = append(rows, row)
		}
	}
	d.Log.Debugf("source diff [%s]: done skills=%d total=%v", logged, len(rows), time.Since(started))
	return p, rows, nil
}

// classifyRepo judges a fetched tree against the installed skills.
func (d Deps) classifyRepo(repo *Fetched, baseline map[string]baselineEntry) []SkillDiff {
	discovered, err := skill.DiscoverRepoSkills(repo.Root, nil, true)
	if err != nil && !errors.Is(err, skill.ErrNoSkillsFound) {
		return nil
	}
	var out []SkillDiff
	seenPaths := map[string]bool{}
	byName, ambiguous := map[string]int{}, map[string]bool{}
	for _, found := range discovered {
		row := SkillDiff{Name: found.Name, SkillPath: skill.LockSkillFilePath(found.RelativeDir), State: StateNotInstalled}
		seenPaths[row.SkillPath] = true
		if parsed, err := skill.Parse(found.FullPath); err == nil {
			row.Description, row.Version, row.Author = parsed.Description, parsed.Version, parsed.Author
		}
		entry, installed := baseline[row.SkillPath]
		if installed {
			row.InstalledIn = entry.scope
		}
		switch {
		case !installed:
			if slices.Contains(strings.Split(row.SkillPath, "/"), "deprecated") {
				row.State = StateDeprecated
			}
		case found.Name != entry.name && found.Name != cmp.Or(entry.upstream, entry.name):
			row.State, row.PreviousName, row.Installed = StateRenamed, entry.name, true
		default:
			// The writes a row drives go by the name installed here.
			row.Installed, row.Name = true, entry.name
			folder, _ := folderOf(row.SkillPath)
			raw, comparison, err := repo.FolderHashes(folder, found.FullPath)
			state := uncheckable
			switch {
			case err != nil:
			case entry.upstream == "":
				state, _, _ = judge(&entry.storedHash, entry.localComparison, raw, comparison)
				row.LockStale = state == upToDate && !skill.LockHashUnknown(&entry.storedHash) && entry.storedHash != raw
			// As in classify: the copy differs by its name, so the stored hash decides.
			case skill.LockHashUnknown(&entry.storedHash):
			case entry.storedHash != raw:
				state = updateAvailable
			default:
				state = upToDate
			}
			switch state {
			case upToDate:
				row.State = StateInstalledCurrent
			case updateAvailable:
				row.State, row.UpstreamCommitTime = StateInstalledOutdated, repo.Snapshot.CommitTime
				row.Edited, row.Uncompared = d.edited(repo, entry.name, entry.in, entry.dirs, found.FullPath)
			default:
				row.State, row.Reason = StateUncheckable, ReasonLocal
			}
		}
		if _, seen := byName[row.Name]; seen {
			ambiguous[row.Name] = true
		}
		byName[row.Name] = len(out)
		out = append(out, row)
	}

	successors := successorsFromChangelog(repo.Root)
	for _, path := range slices.Sorted(maps.Keys(baseline)) {
		if seenPaths[path] {
			continue
		}
		name := baseline[path].name
		if successor, ok := successors[cmp.Or(baseline[path].upstream, name)]; ok && !ambiguous[successor] {
			if i, ok := byName[successor]; ok && !out[i].Installed && out[i].State != StateDeprecated {
				out[i].State, out[i].PreviousName, out[i].Reason, out[i].Installed = StateRenamed, name, "", true
				out[i].InstalledIn = baseline[path].scope
				continue
			}
		}
		out = append(out, SkillDiff{Name: name, SkillPath: path, State: StateRemoved, Reason: ReasonNoPath,
			Installed: true, InstalledIn: baseline[path].scope})
	}
	return out
}

// successorsFromChangelog reads "rename `a` to `b`" and "replace `a` with
// `b`" lines.
func successorsFromChangelog(root string) map[string]string {
	out := map[string]string{}
	content, err := os.ReadFile(root + string(os.PathSeparator) + "CHANGELOG.md")
	if err != nil || !utf8.Valid(content) {
		return out
	}
	for line := range strings.Lines(string(content)) {
		for _, r := range renamesInLine(strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")) {
			if _, ok := out[r[0]]; !ok {
				out[r[0]] = r[1]
			}
		}
	}
	return out
}

type span struct {
	start, end int
	term       string
}

func backtickSpans(line string) (spans []span) {
	for i := 0; i < len(line); i++ {
		if line[i] != '`' {
			continue
		}
		rel := strings.IndexByte(line[i+1:], '`')
		if rel < 0 {
			break
		}
		end := i + 1 + rel
		if term := strings.TrimSpace(line[i+1 : end]); term != "" {
			spans = append(spans, span{i, end + 1, term})
		}
		i = end
	}
	return spans
}

func renamesInLine(line string) (out [][2]string) {
	spans := backtickSpans(line)
	if len(spans) < 2 {
		return nil
	}
	lower := asciiLower(line)
	insideSpan := func(pos int) bool {
		return slices.ContainsFunc(spans, func(s span) bool { return s.start < pos && pos < s.end })
	}
	for _, form := range [][2]string{{"rename", " to "}, {"replace", " with "}} {
		verb, connective := form[0], form[1]
		for from := 0; ; {
			rel := strings.Index(lower[from:], verb)
			if rel < 0 {
				break
			}
			start := from + rel
			after := start + len(verb)
			from = after
			if insideSpan(start) {
				continue
			}
			clauseEnd := len(lower)
			if i := strings.IndexAny(lower[after:], ";."); i >= 0 {
				clauseEnd = after + i
			}
			i := strings.Index(lower[after:clauseEnd], connective)
			if i < 0 || insideSpan(after+i) {
				continue
			}
			connStart, connEnd := after+i, after+i+len(connective)
			old, next := "", ""
			for _, s := range spans {
				if s.start >= start && s.end <= connStart {
					old = s.term
				}
				if next == "" && s.start >= connEnd {
					next = s.term
				}
			}
			if old != "" && next != "" && old != next {
				out = append(out, [2]string{old, next})
			}
		}
	}
	return out
}
