package lock

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

// The unit tests of crates/skill/src/lock whose literals the other tests here do
// not carry; each subtest has its Rust test's name.

func typesEntry() GlobalEntry {
	return GlobalEntry{Source: "o/r", SourceType: "github", SourceURL: "https://github.com/o/r", InstalledAt: "t", UpdatedAt: "t"}
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v) // compact, as serde_json::to_string
	must(t, err)
	return string(data)
}

func decoded(t *testing.T, raw string) map[string]any {
	t.Helper()
	var v map[string]any
	must(t, json.Unmarshal([]byte(raw), &v))
	return v
}

func skillOf(v map[string]any, name string) map[string]any {
	e, _ := v["skills"].(map[string]any)[name].(map[string]any)
	return e
}

func TestRustTypes(t *testing.T) {
	const npx = `{"source":"o/r","sourceType":"github","sourceUrl":"https://github.com/o/r","skillFolderHash":"","installedAt":"t","updatedAt":"t"}`
	parse := func(t *testing.T, raw string) GlobalEntry {
		v, err := jsonc.Decode([]byte(raw), globalEntryType)
		must(t, err)
		return decodeGlobalEntry(v.(*jsonc.Object))
	}
	t.Run("entry_serializes_content_hash_as_camel_case", func(t *testing.T) {
		e := typesEntry()
		e.ContentHash = ptr("abc123")
		if got := marshal(t, e); !strings.Contains(got, `"contentHash":"abc123"`) {
			t.Error(got)
		}
	})
	t.Run("entry_serializes_ref_commit_as_camel_case", func(t *testing.T) {
		e := typesEntry()
		e.RefCommit = ptr("deadbeef")
		if got := marshal(t, e); !strings.Contains(got, `"refCommit":"deadbeef"`) {
			t.Error(got)
		}
	})
	t.Run("entry_omits_content_hash_when_none+entry_omits_ref_commit_when_none", func(t *testing.T) {
		if got := marshal(t, typesEntry()); got != npx {
			t.Error(got)
		}
	})
	t.Run("entry_deserializes_without_content_hash_to_none+entry_deserializes_without_ref_commit_to_none", func(t *testing.T) {
		if e := parse(t, npx); e.ContentHash != nil || e.RefCommit != nil || e.SkillFolderHash != "" {
			t.Errorf("%+v", e)
		}
	})
	t.Run("apply_content_hash_sets_content_clears_folder_bumps_time", func(t *testing.T) {
		e := typesEntry()
		e.SkillFolderHash, e.InstalledAt, e.UpdatedAt = "gh-tree-sha", "first", "old"
		if !e.ApplyContentHash("source-sha", "2026-01-01T00:00:00Z") || *e.ContentHash != "source-sha" || e.SkillFolderHash != "" ||
			e.UpdatedAt != "2026-01-01T00:00:00Z" || e.InstalledAt != "first" {
			t.Errorf("%+v", e)
		}
	})
	t.Run("apply_content_hash_is_idempotent_when_already_in_desired_state", func(t *testing.T) {
		e := typesEntry()
		e.ContentHash, e.UpdatedAt = ptr("source-sha"), "old"
		if e.ApplyContentHash("source-sha", "2026-02-02T00:00:00Z") || e.UpdatedAt != "old" {
			t.Errorf("%+v", e)
		}
	})
	t.Run("apply_content_hash_changes_when_only_folder_hash_dirty", func(t *testing.T) {
		e := typesEntry()
		e.SkillFolderHash, e.ContentHash = "stale", ptr("source-sha")
		if !e.ApplyContentHash("source-sha", "2026-03-03T00:00:00Z") || e.SkillFolderHash != "" || e.UpdatedAt != "2026-03-03T00:00:00Z" {
			t.Errorf("%+v", e)
		}
	})
}

func TestRustGlobal(t *testing.T) {
	run := func(name string, f func(*testing.T)) {
		t.Run(name, func(t *testing.T) { isolate(t); f(t) })
	}
	add := func(t *testing.T, name string, e GlobalEntry) *GlobalEntry {
		t.Helper()
		replaced, err := AddSkill(name, e)
		must(t, err)
		return replaced
	}
	run("add_skill_to_lock_keeps_unmodelled_fields", func(t *testing.T) {
		e := marshal(t, entry())
		with := func(extra string) string { return strings.TrimSuffix(e, "}") + "," + extra + "}" }
		raw := `{"version":3,"providerSetting":{"enabled":true},"dismissed":{"otherPrompt":true},"skills":{"external":` +
			with(`"providerData":[1,2]`) + `,"mine":` + with(`"pinnedRef":"v1.2.3","providerData":"old"`) + "}}"
		put(t, GlobalPath(), raw)
		incoming := entry()
		incoming.Extra = map[string]any{"providerData": "new"}
		add(t, "mine", incoming)
		before, after := decoded(t, raw), decoded(t, read(t, GlobalPath()))
		for _, key := range []string{"providerSetting", "dismissed"} {
			if !reflect.DeepEqual(before[key], after[key]) {
				t.Error(key, after[key])
			}
		}
		if !reflect.DeepEqual(skillOf(before, "external"), skillOf(after, "external")) {
			t.Error(skillOf(after, "external"))
		}
		if mine := skillOf(after, "mine"); mine["pinnedRef"] != "v1.2.3" || mine["providerData"] != "new" {
			t.Error(mine)
		}
	})
	run("test_add_skill_to_lock_new", func(t *testing.T) {
		add(t, "new-skill", entry())
		if e, ok := ReadGlobal().Skills["new-skill"]; !ok || e.InstalledAt == "" || e.UpdatedAt == "" {
			t.Errorf("%+v", e)
		}
	})
	run("add_skill_to_lock_reports_what_it_replaced", func(t *testing.T) {
		first, second := entry(), entry()
		first.Ref, second.Ref = ptr("main"), ptr("v2")
		if got := add(t, "s", first); got != nil {
			t.Error("a new entry replaces nothing")
		}
		if got := add(t, "s", second); got == nil || *got.Ref != "main" {
			t.Errorf("%+v", got)
		}
	})
	run("add_skill_to_lock_preserves_plugin_name_on_rewrite", func(t *testing.T) {
		managed, rewrite := entry(), entry()
		managed.PluginName, rewrite.Ref = ptr("some-plugin"), ptr("v2")
		add(t, "managed", managed)
		add(t, "managed", rewrite)
		if e := ReadGlobal().Skills["managed"]; *e.PluginName != "some-plugin" || *e.Ref != "v2" {
			t.Errorf("%+v", e)
		}
	})
	run("add_skill_to_lock_lets_an_explicit_plugin_name_win", func(t *testing.T) {
		first, second := entry(), entry()
		first.PluginName, second.PluginName = ptr("old-plugin"), ptr("new-plugin")
		add(t, "managed", first)
		add(t, "managed", second)
		if got := *ReadGlobal().Skills["managed"].PluginName; got != "new-plugin" {
			t.Error(got)
		}
	})
	run("test_add_skill_to_lock_preserves_installed_at", func(t *testing.T) {
		add(t, "my-skill", entry())
		original := ReadGlobal().Skills["my-skill"].InstalledAt
		time.Sleep(2 * time.Millisecond) // Windows clocks are coarse
		second := entry()
		second.SkillFolderHash = "hash2"
		add(t, "my-skill", second)
		if e := ReadGlobal().Skills["my-skill"]; e.InstalledAt != original || e.UpdatedAt == original || e.SkillFolderHash != "hash2" {
			t.Errorf("%+v", e)
		}
	})
	run("test_get_skill_from_lock+test_remove_skill_from_lock", func(t *testing.T) {
		add(t, "my-skill", entry())
		if e := GetSkill("my-skill"); e == nil || e.Source != "owner/repo" || GetSkill("nonexistent") != nil {
			t.Errorf("%+v", e)
		}
		removed, err := RemoveSkill("my-skill")
		must(t, err)
		if _, ok := ReadGlobal().Skills["my-skill"]; !removed || ok {
			t.Error("not removed")
		}
	})
	run("retain_locked_skills_noop_when_all_present_does_not_rewrite", func(t *testing.T) {
		add(t, "a", entry())
		before := read(t, GlobalPath())
		removed, err := RetainSkills(map[string]bool{"a": true})
		must(t, err)
		if len(removed) != 0 || read(t, GlobalPath()) != before {
			t.Error("unchanged lock must keep exact bytes")
		}
	})
	run("retain_locked_skills_preserves_surviving_entry_fields_byte_identical", func(t *testing.T) {
		keep := entry()
		keep.SkillFolderHash = "deadbeefdeadbeef"
		add(t, "keep", keep)
		add(t, "gone", entry())
		removed, err := RetainSkills(map[string]bool{"keep": true})
		must(t, err)
		l := ReadGlobal()
		if strings.Contains(read(t, GlobalPath()), "contentHash") || l.Skills["keep"].SkillFolderHash != "deadbeefdeadbeef" ||
			l.Skills["keep"].ContentHash != nil || l.Version != 3 || !slices.Equal(removed, []string{"gone"}) {
			t.Errorf("%v %+v", removed, l)
		}
	})
	run("concurrent_rmw_no_lost_update", func(t *testing.T) {
		start, done := make(chan bool), make(chan error)
		for i := range 16 {
			go func() {
				<-start
				_, err := AddSkill("skill-"+strconv.Itoa(i), entry())
				done <- err
			}()
		}
		close(start)
		for range 16 {
			must(t, <-done)
		}
		skills := ReadGlobal().Skills
		for i := range 16 {
			if _, ok := skills["skill-"+strconv.Itoa(i)]; !ok {
				t.Error("lost", i)
			}
		}
	})
}

func TestRustIO(t *testing.T) {
	run := func(name string, f func(*testing.T)) {
		t.Run(name, func(t *testing.T) { isolate(t); f(t) })
	}
	with := func(name string) *GlobalFile {
		l := NewGlobalFile()
		l.Skills[name] = typesEntry()
		return l
	}
	run("write_skill_lock_leaves_a_parseable_file+test_write_skill_lock_creates_directory", func(t *testing.T) {
		must(t, WriteGlobal(with("a")))
		l, err := decodeGlobal([]byte(read(t, GlobalPath())))
		must(t, err)
		if !reflect.DeepEqual(marshal(t, l), marshal(t, with("a"))) {
			t.Error(marshal(t, l))
		}
	})
	run("write_skill_lock_replaces_the_file_rather_than_truncating_it", func(t *testing.T) {
		path := GlobalPath()
		must(t, WriteGlobal(with("before")))
		before := read(t, path)
		witness := strings.TrimSuffix(path, ".json") + ".witness"
		must(t, os.Link(path, witness))
		must(t, WriteGlobal(with("after")))
		if !strings.Contains(read(t, path), "after") || read(t, witness) != before {
			t.Error("the lock was rewritten in place")
		}
	})
	run("write_skill_lock_uses_unique_tmp_no_fixed_collision", func(t *testing.T) {
		legacy := strings.TrimSuffix(GlobalPath(), "json") + "json.tmp"
		must(t, os.MkdirAll(legacy, 0o755))
		must(t, WriteGlobal(NewGlobalFile()))
		info, err := os.Stat(legacy)
		must(t, err)
		if !info.IsDir() || read(t, GlobalPath()) != "{\n  \"version\": 3,\n  \"skills\": {}\n}\n" {
			t.Error("legacy tmp path touched or lock not written")
		}
	})
	run("atomic_write_json_preserves_existing_mode", func(t *testing.T) {
		if os.PathSeparator != '/' {
			t.Skip("unix modes")
		}
		put(t, GlobalPath(), "{}\n")
		must(t, os.Chmod(GlobalPath(), 0o640))
		must(t, AtomicWrite(GlobalPath(), []byte("{\"version\":3,\"skills\":{}}\n")))
		info, err := os.Stat(GlobalPath())
		must(t, err)
		if info.Mode().Perm() != 0o640 {
			t.Errorf("%o", info.Mode().Perm())
		}
	})
	run("test_read_skill_lock_old_version_wipes", func(t *testing.T) {
		put(t, GlobalPath(), `{
  "version": 2,
  "skills": {
    "old-skill": {
      "source": "org/repo",
      "sourceType": "github",
      "sourceUrl": "https://github.com/org/repo",
      "skillFolderHash": "old",
      "installedAt": "2024-01-01T00:00:00Z",
      "updatedAt": "2024-01-01T00:00:00Z"
    }
  }
}`)
		checked, err := ReadGlobalChecked()
		must(t, err)
		for _, l := range []*GlobalFile{ReadGlobal(), checked} {
			if l.Version != 3 || len(l.Skills) != 0 {
				t.Errorf("%+v", l)
			}
		}
	})
	// tests/npx_interop.rs
	run("lock_wipe_boundary_old_version_returns_empty_not_panic", func(t *testing.T) {
		l, err := decodeGlobal([]byte(`{"version":2,"skills":{}}`))
		must(t, err)
		if l.Version != 2 {
			t.Error(l.Version)
		}
	})
	run("reads_npx_lock_and_preserves_unknown_and_versions", func(t *testing.T) {
		l, err := decodeGlobal([]byte(read(t, filepath.Join("..", "testdata", "global-lock-npx-written.json"))))
		must(t, err)
		if e := l.Skills["alpha"]; l.Version != 3 || e.ContentHash != nil || e.SkillFolderHash != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
			t.Errorf("%+v", l)
		}
	})
}

func TestRustLocal(t *testing.T) {
	add := func(t *testing.T, root, name string, e LocalEntry) {
		t.Helper()
		_, err := AddLocalSkill(name, e, root)
		must(t, err)
	}
	hashed := func(source, hash string) LocalEntry {
		return LocalEntry{Source: source, SourceType: "github", ComputedHash: hash}
	}
	parse := func(t *testing.T, raw string) LocalEntry {
		v, err := jsonc.Decode([]byte(raw), localEntryType)
		must(t, err)
		return decodeLocalEntry(v.(*jsonc.Object))
	}
	t.Run("add_skill_to_local_lock_keeps_unmodelled_fields", func(t *testing.T) {
		root := t.TempDir()
		e := marshal(t, localEntry())
		with := func(extra string) string { return strings.TrimSuffix(e, "}") + "," + extra + "}" }
		raw := `{"version":1,"providerSetting":{"enabled":true},"skills":{"external":` + with(`"providerData":[1,2]`) +
			`,"mine":` + with(`"pinnedRef":"v1.2.3"`) + "}}"
		put(t, LocalPath(root), raw)
		add(t, root, "mine", hashed("org/repo", "def456"))
		before, after := decoded(t, raw), decoded(t, read(t, LocalPath(root)))
		mine := skillOf(after, "mine")
		if !reflect.DeepEqual(before["providerSetting"], after["providerSetting"]) ||
			!reflect.DeepEqual(skillOf(before, "external"), skillOf(after, "external")) ||
			mine["computedHash"] != "def456" || mine["pinnedRef"] != "v1.2.3" {
			t.Error(after)
		}
	})
	t.Run("local_entry_serializes_skill_path_camel_case", func(t *testing.T) {
		e := localEntry()
		e.SkillPath = ptr("skills/pdf/SKILL.md")
		if got := marshal(t, e); !strings.Contains(got, `"skillPath":"skills/pdf/SKILL.md"`) {
			t.Error(got)
		}
	})
	t.Run("local_entry_source_url_round_trips_and_is_npx_invisible", func(t *testing.T) {
		if got := marshal(t, localEntry()); strings.Contains(got, "sourceUrl") {
			t.Error(got)
		}
		e := localEntry()
		e.SourceURL = ptr("https://dev.azure.example/org/_git/repo")
		got := marshal(t, e)
		if !strings.Contains(got, `"sourceUrl":"https://dev.azure.example/org/_git/repo"`) || *parse(t, got).SourceURL != *e.SourceURL {
			t.Error(got)
		}
		if parse(t, `{"source":"o/r","sourceType":"github","computedHash":"h"}`).SourceURL != nil {
			t.Error("legacy entry")
		}
	})
	t.Run("local_entry_key_order_matches_npx", func(t *testing.T) {
		e := LocalEntry{Source: "org/repo", Ref: ptr("main"), SourceType: "github", SkillPath: ptr("skills/pdf/SKILL.md"), ComputedHash: "abc123"}
		want := `{"source":"org/repo","ref":"main","sourceType":"github","skillPath":"skills/pdf/SKILL.md","computedHash":"abc123"}`
		if got := marshal(t, e); got != want {
			t.Error(got)
		}
	})
	t.Run("local_entry_omits_skill_path_when_none+local_entry_omits_ref_commit_when_none", func(t *testing.T) {
		if got := marshal(t, localEntry()); got != `{"source":"org/repo","sourceType":"github","computedHash":"abc123"}` {
			t.Error(got)
		}
	})
	t.Run("apply_computed_hash_sets_hash_and_reports_changed+apply_computed_hash_is_idempotent", func(t *testing.T) {
		e := hashed("org/repo", "old")
		if !e.ApplyComputedHash("new-source-sha") || e.ComputedHash != "new-source-sha" {
			t.Error(e.ComputedHash)
		}
		e.ComputedHash = "same"
		if e.ApplyComputedHash("same") || e.ComputedHash != "same" {
			t.Error(e.ComputedHash)
		}
	})
	t.Run("local_entry_serializes_ref_commit_as_camel_case", func(t *testing.T) {
		e := localEntry()
		e.RefCommit = ptr("deadbeef")
		if got := marshal(t, e); !strings.Contains(got, `"refCommit":"deadbeef"`) {
			t.Error(got)
		}
	})
	t.Run("local_entry_deserializes_without_ref_commit_to_none", func(t *testing.T) {
		if parse(t, `{"source":"o/r","sourceType":"github","computedHash":"abc"}`).RefCommit != nil {
			t.Error("want nil")
		}
	})
	t.Run("write_local_lock_uses_unique_tmp_no_fixed_collision", func(t *testing.T) {
		root := t.TempDir()
		legacy := filepath.Join(root, "skills-lock.json.tmp")
		must(t, os.MkdirAll(legacy, 0o755))
		must(t, WriteLocal(NewLocalFile(), root))
		info, err := os.Stat(legacy)
		must(t, err)
		if !info.IsDir() || read(t, filepath.Join(root, "skills-lock.json")) != "{\n  \"version\": 1,\n  \"skills\": {}\n}\n" {
			t.Error("legacy tmp path touched or lock not written")
		}
	})
	t.Run("modify_local_lock_noop_does_not_rewrite", func(t *testing.T) {
		root := t.TempDir()
		must(t, WriteLocal(NewLocalFile(), root))
		before := read(t, LocalPath(root))
		must(t, ModifyLocal(root, func(*LocalFile) {}))
		if read(t, LocalPath(root)) != before {
			t.Error("rewritten")
		}
	})
	insert := func(l *LocalFile) { l.Skills["newcomer"] = localEntry() }
	// broken writes a lock holding keep-me, lets damage it and checks that a
	// modify refuses with kind and leaves the bytes alone.
	broken := func(name string, kind Kind, damage func(raw string) string) {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			must(t, WriteLocal(&LocalFile{Version: 1, Skills: map[string]LocalEntry{"keep-me": localEntry()}}, root))
			raw := damage(read(t, LocalPath(root)))
			must(t, os.WriteFile(LocalPath(root), []byte(raw), 0o644))
			if kind == KindPermissionDenied {
				must(t, os.Chmod(LocalPath(root), 0))
				if _, err := os.ReadFile(LocalPath(root)); err == nil {
					t.Skip("permissions not enforced (root or Windows)")
				}
			}
			err := ModifyLocal(root, insert)
			_, checked := ReadLocalChecked(root)
			must(t, os.Chmod(LocalPath(root), 0o644))
			var own *Error
			if !errors.As(err, &own) || own.Kind != kind || checked == nil {
				t.Errorf("modify: %v, checked read: %v", err, checked)
			}
			if read(t, LocalPath(root)) != raw {
				t.Error("the lock was overwritten")
			}
		})
	}
	broken("modify_local_lock_refuses_to_overwrite_an_unparseable_lock", KindInvalidData, func(raw string) string { return "<<<<<<< HEAD\n" + raw })
	broken("modify_local_lock_refuses_to_overwrite_a_non_utf8_lock", KindInvalidData, func(raw string) string { return raw + "\xff" })
	broken("modify_local_lock_refuses_to_overwrite_an_unreadable_lock", KindPermissionDenied, func(raw string) string { return raw })
	// Every reader below fails open to an empty version 1 lock.
	for name, raw := range map[string]string{
		"read_local_lock_still_falls_open_on_an_unparseable_lock": "<<<<<<< HEAD\n",
		"test_read_local_lock_invalid_structure":                  `{"version": 1}`,
		"test_read_local_lock_corrupted_json_merge_conflict": strings.Join([]string{
			"{", `  "version": 1,`, `  "skills": {`, "<<<<<<< HEAD",
			`    "skill-a": { "source": "org/repo-a", "sourceType": "github", "computedHash": "aaa" }`, "=======",
			`    "skill-b": { "source": "org/repo-b", "sourceType": "github", "computedHash": "bbb" }`,
			">>>>>>> feature-branch", "  }", "}"}, "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			put(t, LocalPath(root), raw)
			if l := ReadLocal(root); l.Version != 1 || len(l.Skills) != 0 {
				t.Errorf("%+v", l)
			}
		})
	}
	t.Run("test_get_local_lock_path_with_cwd", func(t *testing.T) {
		if got := filepath.ToSlash(LocalPath("/some/project")); got != "/some/project/skills-lock.json" {
			t.Error(got)
		}
	})
	t.Run("test_read_local_lock_missing_file", func(t *testing.T) {
		if l := ReadLocal(t.TempDir()); l.Version != 1 || len(l.Skills) != 0 {
			t.Errorf("%+v", l)
		}
	})
	t.Run("test_read_local_lock_valid_file", func(t *testing.T) {
		root := t.TempDir()
		put(t, LocalPath(root), `{
  "version": 1,
  "skills": {
    "my-skill": {
      "source": "vercel-labs/skills",
      "sourceType": "github",
      "computedHash": "abc123"
    }
  }
}`)
		l := ReadLocal(root)
		if e := l.Skills["my-skill"]; l.Version != 1 || e.Source != "vercel-labs/skills" || e.SourceType != "github" || e.ComputedHash != "abc123" {
			t.Errorf("%+v", l)
		}
	})
	t.Run("test_write_local_lock_sorted_with_newline", func(t *testing.T) {
		root := t.TempDir()
		must(t, WriteLocal(&LocalFile{Version: 1, Skills: map[string]LocalEntry{"zebra-skill": hashed("org/z", "zzz"),
			"alpha-skill": hashed("org/a", "aaa"), "middle-skill": hashed("org/m", "mmm")}}, root))
		raw := read(t, LocalPath(root))
		a, m, z := strings.Index(raw, "alpha-skill"), strings.Index(raw, "middle-skill"), strings.Index(raw, "zebra-skill")
		if a < 0 || a > m || m > z || !strings.HasSuffix(raw, "}\n") {
			t.Error(raw)
		}
	})
	t.Run("test_add_skill_to_local_lock_new", func(t *testing.T) {
		root := t.TempDir()
		add(t, root, "new-skill", hashed("org/repo", "hash123"))
		if got := ReadLocal(root).Skills["new-skill"].ComputedHash; got != "hash123" {
			t.Error(got)
		}
	})
	t.Run("test_add_skill_to_local_lock_update_hash", func(t *testing.T) {
		root := t.TempDir()
		add(t, root, "my-skill", hashed("org/repo", "old-hash"))
		add(t, root, "my-skill", hashed("org/repo", "new-hash"))
		if got := ReadLocal(root).Skills["my-skill"].ComputedHash; got != "new-hash" {
			t.Error(got)
		}
	})
	t.Run("test_add_skill_to_local_lock_preserves_others", func(t *testing.T) {
		root := t.TempDir()
		add(t, root, "skill-a", hashed("org/a", "aaa"))
		add(t, root, "skill-b", hashed("org/b", "bbb"))
		if s := ReadLocal(root).Skills; len(s) != 2 || s["skill-a"].ComputedHash != "aaa" || s["skill-b"].ComputedHash != "bbb" {
			t.Errorf("%+v", s)
		}
	})
	t.Run("test_remove_skill_from_local_lock_existing+nonexistent", func(t *testing.T) {
		root := t.TempDir()
		add(t, root, "my-skill", hashed("org/repo", "hash"))
		for name, want := range map[string]bool{"my-skill": true, "no-such-skill": false} {
			if removed, err := RemoveLocalSkill(name, root); err != nil || removed != want {
				t.Error(name, removed, err)
			}
		}
		if s := ReadLocal(root).Skills; len(s) != 0 {
			t.Error(s)
		}
	})
	t.Run("retain_local_noop_when_all_present_keeps_exact_bytes+retain_local_matches_legacy_sanitized_key", func(t *testing.T) {
		for name, folder := range map[string]string{"a": "a", "İstanbul": "stanbul"} {
			root := t.TempDir()
			add(t, root, name, localEntry())
			before := read(t, LocalPath(root))
			removed, err := RetainLocalSkills(map[string]bool{folder: true}, root)
			must(t, err)
			if len(removed) != 0 || read(t, LocalPath(root)) != before {
				t.Error(name, removed)
			}
		}
	})
	t.Run("test_merge_conflict_friendliness", func(t *testing.T) {
		for name, e := range map[string]LocalEntry{"skill-a": hashed("org/a", "aaa"), "skill-b": hashed("org/b", "bbb")} {
			root := t.TempDir()
			add(t, root, name, e)
			got := skillOf(decoded(t, read(t, LocalPath(root))), name)
			want := map[string]any{"source": e.Source, "sourceType": "github", "computedHash": e.ComputedHash}
			if !reflect.DeepEqual(got, want) {
				t.Error("timestamps would conflict on every merge:", got)
			}
		}
	})
}

func TestRustGuard(t *testing.T) {
	const short = 200 * time.Millisecond
	t.Run("scopes_order_global_first_then_by_lock_path", func(t *testing.T) {
		isolate(t)
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		must(t, os.Mkdir(a, 0o755))
		must(t, os.Mkdir(b, 0o755))
		scopes := []Scope{Project(b), Global, Project(a)}
		slices.SortFunc(scopes, func(x, y Scope) int { return x.rank().compare(y.rank()) })
		if !slices.Equal(scopes, []Scope{Global, Project(a), Project(b)}) {
			t.Error(scopes)
		}
		alias := filepath.Join(dir, "z-alias-outranking-b")
		if err := os.Symlink(a, alias); err != nil {
			t.Skip("no symlinks here:", err)
		}
		if Project(a).rank() != Project(alias).rank() {
			t.Error("an alias must not get its own rank")
		}
	})
	t.Run("a_failed_acquire_leaves_no_depth_behind", func(t *testing.T) {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "bad", ".agents"), "not a directory")
		for range 3 {
			if _, err := AcquireTimeout("fail", 50*time.Millisecond, Project(filepath.Join(dir, "bad"))); err == nil {
				t.Fatal("acquired")
			}
		}
		if state.depth != 0 {
			t.Error("depth leaked:", state.depth)
		}
		good := filepath.Join(dir, "good")
		must(t, os.Mkdir(good, 0o755))
		g, err := AcquireTimeout("after", short, Project(good))
		must(t, err)
		g.Release()
		if len(state.held) != 0 {
			t.Error("the outermost release never ran")
		}
	})
	t.Run("a_root_that_does_not_exist_yet_keys_the_same_after_creation", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "not-yet")
		before := Project(root).LockPath()
		g, err := AcquireTimeout("create", short, Project(root))
		must(t, err)
		defer g.Release()
		if _, err := os.Stat(root); err != nil {
			t.Error("the root was not created:", err)
		}
		if after := Project(root).LockPath(); after != before {
			t.Errorf("identity moved: %q -> %q", before, after)
		}
		nested, err := AcquireTimeout("nested", short, Project(root))
		must(t, err)
		nested.Release()
	})
	t.Run("a_nested_acquire_in_the_wrong_order_is_refused", func(t *testing.T) {
		dir := t.TempDir()
		lower, higher := filepath.Join(dir, "a-project"), filepath.Join(dir, "b-project")
		must(t, os.Mkdir(lower, 0o755))
		must(t, os.Mkdir(higher, 0o755))
		outer, err := AcquireTimeout("outer", short, Project(higher))
		must(t, err)
		defer outer.Release()
		if _, err := AcquireTimeout("inner", short, Project(lower)); err == nil || !strings.Contains(err.Error(), "lower-ordered") {
			t.Error(err)
		}
	})
}

// serde decodes every value of a repeated map key, so an invalid earlier one
// makes the lock unreadable; a repeated valid key keeps the last value.
func TestRepeatedSkillKeys(t *testing.T) {
	const local = `{"source":"s","sourceType":"github","computedHash":"h"}`
	const global = `{"source":"s","sourceType":"github","sourceUrl":"u","skillFolderHash":"","installedAt":"i","updatedAt":"u"}`
	isolate(t)
	root := t.TempDir()
	for _, c := range []struct {
		path, version, entry string
		modify               func() error
		read                 func() int
	}{
		{GlobalPath(), "3", global, func() error { return SaveSelectedAgents([]string{"x"}) },
			func() int { return len(ReadGlobal().Skills) }},
		{LocalPath(root), "1", local, func() error { return ModifyLocal(root, func(l *LocalFile) { l.Skills["b"] = localEntry() }) },
			func() int { return len(ReadLocal(root).Skills) }},
	} {
		for first, refused := range map[string]bool{"{}": true, "1": true, c.entry: false} {
			raw := `{"version":` + c.version + `,"skills":{"a":` + first + `,"a":` + c.entry + "}}"
			put(t, c.path, raw)
			err := c.modify()
			if (err != nil) != refused || (read(t, c.path) == raw) != refused {
				t.Errorf("%s: err=%v, file %s", raw, err, read(t, c.path))
			}
			if refused && !strings.HasSuffix(err.Error(), "is not valid JSON; refusing to overwrite it. Resolve it (unresolved merge conflict?) and retry.") {
				t.Error(err)
			}
		}
		put(t, c.path, `{"version":`+c.version+`,"skills":{"a":{},"a":`+c.entry+"}}")
		if n := c.read(); n != 0 {
			t.Error("a lock with an invalid repeated entry reads as empty, got", n)
		}
	}
}
