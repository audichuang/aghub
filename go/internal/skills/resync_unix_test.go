//go:build !windows

package skills_test

import (
	"os"
	"path/filepath"
	"testing"
)

func symlink(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

func TestResyncRefusesALinkedStore(t *testing.T) {
	m, root := project(t)
	outside := t.TempDir()
	manifest := filepath.Join(outside, "escaped", "SKILL.md")
	put(t, manifest, skillDoc("escaped", "old"))
	symlink(t, outside, filepath.Join(root, ".aghub"))
	symlink(t, filepath.Join(root, ".aghub", "escaped"), filepath.Join(root, ".claude", "skills", "escaped"))
	tracked(t, root, "escaped")
	_, _, err := resync(m, "escaped", fetched(t, "escaped", "new"))
	if resyncCode(err) != "SKILL_TARGET_OUT_OF_TREE" || read(t, manifest) != skillDoc("escaped", "old") {
		t.Fatal(err)
	}
}

func TestResyncRefusesALinkedMaster(t *testing.T) {
	m, root := project(t)
	foreign := t.TempDir()
	put(t, filepath.Join(foreign, "SKILL.md"), skillDoc("sync-me", "keep"))
	symlink(t, foreign, filepath.Join(root, ".aghub", "sync-me"))
	tracked(t, root, "sync-me")
	if _, _, err := resync(m, "sync-me", fetched(t, "sync-me", "new")); resyncCode(err) != "SKILL_UPDATE_CONFLICT" {
		t.Fatal(err)
	}
}

// The Master and every copy of it are updated; the links stay what they were.
func TestResyncShapes(t *testing.T) {
	cases := []struct {
		name          string
		master        bool
		copies, links []string
		copyBody      string
		extra         bool // the copy keeps files the Master copier drops
		code          string
	}{
		{name: "identical duplicate", master: true, copies: []string{".cursor"}, links: []string{".claude"}, copyBody: "old"},
		{name: "edited master", master: true, links: []string{".claude"}},
		{name: "legacy copies", copies: []string{".claude", ".cursor"}},
		{name: "files the copier drops", master: true, copies: []string{".cursor"}, links: []string{".claude"}, copyBody: "old", extra: true},
		{name: "different copy", master: true, copies: []string{".cursor"}, links: []string{".claude"}, copyBody: "foreign",
			code: "SKILL_UPDATE_CONFLICT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, root := project(t)
			master := filepath.Join(root, ".aghub", "sync-me")
			if c.master {
				put(t, filepath.Join(master, "SKILL.md"), skillDoc("sync-me", "old"))
			}
			var all []string
			for _, agent := range c.copies {
				dir := filepath.Join(root, agent, "skills", "sync-me")
				put(t, filepath.Join(dir, "SKILL.md"), skillDoc("sync-me", orElse(c.copyBody, "old")))
				if c.extra {
					put(t, filepath.Join(dir, "metadata.json"), "{}")
					put(t, filepath.Join(dir, "__pycache__", "x.pyc"), "x")
				}
				all = append(all, dir)
			}
			for _, agent := range c.links {
				symlink(t, master, filepath.Join(root, agent, "skills", "sync-me"))
			}
			tracked(t, root, "sync-me")
			_, _, err := resync(m, "sync-me", fetched(t, "sync-me", "new"))
			if resyncCode(err) != c.code || (err == nil) != (c.code == "") {
				t.Fatalf("code %q (%v), want %q", resyncCode(err), err, c.code)
			}
			if c.code != "" {
				if read(t, filepath.Join(master, "SKILL.md")) != skillDoc("sync-me", "old") ||
					read(t, filepath.Join(all[0], "SKILL.md")) != skillDoc("sync-me", c.copyBody) ||
					entryOf(root, "sync-me").ComputedHash != "old" {
					t.Error("a refused update changed something")
				}
				return
			}
			if c.master {
				all = append(all, master)
			} else if exists(master) {
				t.Error("an update made a Master")
			}
			for _, dir := range all {
				if read(t, filepath.Join(dir, "SKILL.md")) != skillDoc("sync-me", "new") {
					t.Error("not updated:", dir)
				}
			}
			for _, agent := range c.links {
				if got, err := os.Readlink(filepath.Join(root, agent, "skills", "sync-me")); err != nil || got != master {
					t.Error("link changed:", got, err)
				}
			}
		})
	}
}

func orElse(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// A failure at the lock write, after the swap, puts everything back; so does a
// swap that cannot start.
func TestResyncRollsBack(t *testing.T) {
	if os.Geteuid() == 0 {
		return // root ignores the read-only bit
	}
	for _, c := range []struct{ name, frozen, code string }{
		{"lock write fails", "", "SKILL_LOCK_ERROR"},
		{"swap fails", ".cursor/skills", "SKILL_SYNC_ERROR"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, root := project(t)
			master := filepath.Join(root, ".aghub", "sync-me")
			copied := filepath.Join(root, ".cursor", "skills", "sync-me")
			put(t, filepath.Join(master, "SKILL.md"), skillDoc("sync-me", "old"))
			put(t, filepath.Join(copied, "SKILL.md"), skillDoc("sync-me", "old"))
			symlink(t, master, filepath.Join(root, ".claude", "skills", "sync-me"))
			tracked(t, root, "sync-me")
			source := fetched(t, "sync-me", "new")
			frozen := filepath.Join(root, filepath.FromSlash(c.frozen))
			if err := os.Chmod(frozen, 0o500); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(frozen, 0o755)

			_, _, err := resync(m, "sync-me", source)
			if resyncCode(err) != c.code {
				t.Fatalf("code %q (%v), want %q", resyncCode(err), err, c.code)
			}
			for _, dir := range []string{master, copied} {
				if read(t, filepath.Join(dir, "SKILL.md")) != skillDoc("sync-me", "old") {
					t.Error("not restored:", dir)
				}
			}
			if e := entryOf(root, "sync-me"); e.ComputedHash != "old" || e.RefCommit != nil {
				t.Error("the lock advanced:", e)
			}
			os.Chmod(frozen, 0o755)
			if left, _ := filepath.Glob(filepath.Join(root, "*", "*", ".aghub-*")); len(left) > 0 {
				t.Error("temporary folders left:", left)
			}
		})
	}
}
