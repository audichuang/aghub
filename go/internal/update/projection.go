package update

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/audichuang/aghub/go/internal/model"
	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill"
	"github.com/audichuang/aghub/go/internal/skill/lock"
	"github.com/audichuang/aghub/go/internal/skill/sanitize"
)

// Entry is a lock entry with what the installed copy says about it.
type Entry struct {
	Name, Scope     string // "global" or "project"
	UpstreamName    string // the source's name, for a skill renamed here
	Source          SourceRef
	SourceType      string
	SkillPath       *string
	StoredHash      *string
	LocalHash       string // "" when unknown
	LocalComparison string
	LocalAmbiguous  bool
	Manifest        *Manifest
	RefCommit       *string
	AmbiguousHost   bool
	dirs            []string // the installed copies
	scope           model.WriteScope
}

type localHashes struct {
	hashes, comparisons map[string]string
	manifests           map[string]*Manifest
	ambiguous           map[string]bool
	dirs                map[string][]string
}

// local reads the installed copies of the wanted skills, unless offline.
func (d Deps) local(scope model.ResourceScope, root string, wanted []string, offline bool) localHashes {
	out := localHashes{map[string]string{}, map[string]string{}, map[string]*Manifest{}, map[string]bool{}, map[string][]string{}}
	rawAmbiguous, seen, conflicts := map[string]bool{}, map[string]bool{}, map[string]bool{}
	want := map[string]bool{}
	for _, name := range wanted {
		want[name] = true
	}
	folders, reused := 0, 0
	started := time.Now()
	byRoot := map[string]*Manifest{}
	if !offline && len(want) > 0 {
		for _, s := range d.managedSkills(scope, root) {
			if !want[s.name] || out.ambiguous[s.name] {
				continue
			}
			seen[s.name] = true
			if !slices.Contains(out.dirs[s.name], s.root) {
				out.dirs[s.name] = append(out.dirs[s.name], s.root)
			}
			manifest := byRoot[s.root]
			if manifest != nil {
				reused++
			} else {
				folders++
				var err error
				if manifest, err = ReadManifest(s.root); err != nil {
					delete(out.hashes, s.name)
					delete(out.comparisons, s.name)
					out.ambiguous[s.name] = true
					continue
				}
				byRoot[s.root] = manifest
			}
			if existing := out.manifests[s.name]; existing == nil {
				out.manifests[s.name] = manifest
			} else if !existing.equal(manifest) {
				conflicts[s.name] = true
			}
			if existing, ok := out.hashes[s.name]; ok {
				if existing != manifest.Raw {
					delete(out.hashes, s.name)
					rawAmbiguous[s.name] = true
				}
			} else if !rawAmbiguous[s.name] {
				out.hashes[s.name] = manifest.Raw
			}
			if existing, ok := out.comparisons[s.name]; !ok {
				out.comparisons[s.name] = manifest.Comparison
			} else if existing != manifest.Comparison {
				delete(out.comparisons, s.name)
				out.ambiguous[s.name] = true
			}
		}
		// A skill no agent sees may still have its Master.
		for _, name := range wanted {
			if seen[name] {
				continue
			}
			master, ok := storedMaster(name, scope, root)
			if !ok {
				continue
			}
			folders++
			out.dirs[name] = []string{master}
			manifest, err := ReadManifest(master)
			if err != nil {
				continue
			}
			out.hashes[name], out.comparisons[name], out.manifests[name] = manifest.Raw, manifest.Comparison, manifest
		}
	}
	maps.DeleteFunc(out.manifests, func(name string, _ *Manifest) bool {
		_, hashed := out.hashes[name]
		return !hashed || out.ambiguous[name] || conflicts[name]
	})
	d.Log.Debugf("check-updates: local hashes wanted=%d folders_hashed=%d root_reused=%d distinct_names=%d ambiguous=%d took=%v",
		len(want), folders, reused, len(out.hashes), len(out.ambiguous), time.Since(started))
	return out
}

// storedMaster is the Master store folder of name, if it really is that skill's.
func storedMaster(name string, scope model.ResourceScope, root string) (string, bool) {
	base := root
	if scope == model.GlobalOnly {
		base = paths.Home()
	}
	if base == "" {
		return "", false
	}
	master := paths.Join(paths.Join(base, ".aghub"), sanitize.Name(name))
	if info, err := os.Lstat(master); err != nil || !info.IsDir() {
		return "", false
	}
	if parsed, err := skill.Parse(paths.Join(master, "SKILL.md")); err != nil || parsed.Name != name {
		return "", false
	}
	resolved, err := paths.Canonicalize(master)
	return resolved, err == nil
}

// identity is what a heal requires to be unchanged since the entry was read.
type identity struct {
	source, skillPath, ref, sourceType string
	contentHash, refCommit, folderHash string
}

// opt keeps "absent" apart from every value.
func opt(s *string) string {
	if s == nil {
		return ""
	}
	return "=" + *s
}

func identityOf(e lock.Entry) identity {
	source, ok := knownCloneSource(e.Source, e.SourceURL, e.SourceType)
	if !ok {
		source = e.Source
		if e.SourceURL != nil {
			source = *e.SourceURL
		}
	}
	return identity{source, opt(e.SkillPath), opt(e.Ref), e.SourceType, opt(e.Hash), opt(e.RefCommit), e.FolderHash}
}

// Identities is the global entries as they were judged, for Heal.
type Identities map[string]identity

// GlobalEntries projects the global lock. Offline reads no installed skill.
func (d Deps) GlobalEntries(offline bool, l *lock.GlobalFile) ([]Entry, Identities) {
	names := slices.Sorted(maps.Keys(l.Skills))
	local := d.local(model.GlobalOnly, "", names, offline)
	identities := Identities{}
	entries := make([]Entry, 0, len(names))
	for _, name := range names {
		e := l.Skills[name].Entry()
		identities[name] = identityOf(e)
		entries = append(entries, local.project(name, "global", e))
	}
	return entries, identities
}

// ProjectEntries projects a project lock.
func (d Deps) ProjectEntries(offline bool, root string, l *lock.LocalFile) []Entry {
	names := slices.Sorted(maps.Keys(l.Skills))
	local := d.local(model.ProjectOnly, root, names, offline)
	entries := make([]Entry, 0, len(names))
	for _, name := range names {
		entry := local.project(name, "project", l.Skills[name].Entry())
		entry.scope.ProjectRoot = root
		entries = append(entries, entry)
	}
	return entries
}

// project is the Entry of the locked skill name, recorded as e.
func (l localHashes) project(name, scope string, e lock.Entry) Entry {
	entry := l.entry(name, scope)
	entry.Source = sourceRef(entryCloneSource(e.Source, e.SourceURL, e.SourceType), e.Ref)
	entry.SourceType, entry.SkillPath, entry.StoredHash, entry.RefCommit = e.SourceType, e.SkillPath, e.Hash, e.RefCommit
	entry.UpstreamName = lock.UpstreamName(e.Extra)
	entry.AmbiguousHost = hostIsGuessed(e.Source, e.SourceURL, e.SourceType)
	return entry
}

func (l localHashes) entry(name, scope string) Entry {
	return Entry{Name: name, Scope: scope, LocalHash: l.hashes[name], LocalComparison: l.comparisons[name],
		LocalAmbiguous: l.ambiguous[name], Manifest: l.manifests[name], dirs: l.dirs[name]}
}

// ProjectIdentities is the project entries as they were judged, for Heal.
func ProjectIdentities(l *lock.LocalFile) Identities {
	out := Identities{}
	for name, e := range l.Skills {
		out[name] = identityOf(e.Entry())
	}
	return out
}

// Heal is what a check of the HTTP API records: HealRefCommits, and the hash of
// the installed copy on an entry of either lock that had none. One guard covers
// every lock it writes, so a busy one leaves them all alone.
func Heal(results []Result, global, project Identities, root string) error {
	type fix struct{ hash, oid string }
	globals, projects := map[string]fix{}, map[string]fix{}
	for _, r := range results {
		switch {
		case r.Scope == "global" && (r.HealHash != "" || r.HealOID != ""):
			globals[r.Name] = fix{r.HealHash, r.HealOID}
		case r.Scope == "project" && r.HealHash != "":
			projects[r.Name] = fix{hash: r.HealHash}
			if r.LockStale {
				projects[r.Name] = fix{r.HealHash, r.JudgedCommit}
			}
		}
	}
	var scopes []lock.Scope
	if len(globals) > 0 {
		scopes = append(scopes, lock.Global)
	}
	if len(projects) > 0 {
		scopes = append(scopes, lock.Project(root))
	}
	if len(scopes) == 0 {
		return nil
	}
	guard, err := lock.Acquire("auto-heal skill lock", scopes...)
	if err != nil {
		return err
	}
	defer guard.Release()
	apply := func(scope lock.Scope, fixes map[string]fix, judged Identities) error {
		if len(fixes) == 0 {
			return nil
		}
		return lock.Modify(scope, func(entries map[string]lock.Entry) {
			now := lock.Now()
			for name, f := range fixes {
				entry, ok := entries[name]
				if want, known := judged[name]; !ok || !known || want != identityOf(entry) {
					continue
				}
				if f.hash != "" {
					entry.ApplyHash(f.hash, now)
				}
				if f.oid != "" {
					entry.ApplyRefCommit(f.oid, now)
				}
				entries[name] = entry
			}
		})
	}
	if err := apply(lock.Global, globals, global); err != nil {
		return err
	}
	return apply(lock.Project(root), projects, project)
}

// HealRefCommits records the fetched tip on global entries found up to date,
// so the next check can skip their fetch. An entry that changed since it was
// judged is left alone. Project locks never preflight, so they are not written.
func HealRefCommits(results []Result, identities Identities) error {
	heals := map[string]string{}
	for _, r := range results {
		if r.Scope == "global" && r.HealOID != "" {
			heals[r.Name] = r.HealOID
		}
	}
	if len(heals) == 0 {
		return nil
	}
	guard, err := lock.Acquire("auto-heal skill lock", lock.Global)
	if err == nil {
		defer guard.Release()
		err = lock.Modify(lock.Global, func(entries map[string]lock.Entry) {
			now := lock.Now()
			for name, oid := range heals {
				entry, ok := entries[name]
				if want, known := identities[name]; !ok || !known || want != identityOf(entry) {
					continue
				}
				entry.ApplyRefCommit(oid, now)
				entries[name] = entry
			}
		})
	}
	if err != nil {
		return fmt.Errorf("IO error: %w", err)
	}
	return nil
}
