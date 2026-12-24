package git

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func unixOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit and symlinks are unix semantics")
	}
}

func TestStageModes(t *testing.T) {
	unixOnly(t)
	dest := filepath.Join(t.TempDir(), "staged")
	check(t, StageTreeEntries([]StagedEntry{
		{"plain.txt", []byte("plain"), Regular},
		{"run.sh", []byte("#!/bin/sh\necho hi\n"), Executable},
		{"nested/dir/deep.txt", []byte("deep"), Regular},
		{"skills/a/link.md", []byte("SKILL.md"), Symlink},
		{"vendored", nil, Gitlink},
	}, []string{""}, dest))
	for path, want := range map[string]string{"plain.txt": "plain", "nested/dir/deep.txt": "deep"} {
		if got := string(must(os.ReadFile(filepath.Join(dest, path)))); got != want {
			t.Error(path, got)
		}
	}
	if must(os.Stat(dest+"/run.sh")).Mode()&0o111 == 0 || must(os.Stat(dest+"/plain.txt")).Mode()&0o111 != 0 {
		t.Error("exec bit")
	}
	if got := must(os.Readlink(dest + "/skills/a/link.md")); got != "SKILL.md" {
		t.Error(got)
	}
	if _, err := os.Lstat(dest + "/vendored"); err == nil {
		t.Error("gitlink written")
	}
}

// Each rejection happens before any write.
func TestStageRejects(t *testing.T) {
	for _, c := range []struct {
		name    string
		entries []StagedEntry
		roots   []string
		want    string
	}{
		{"dotdot target", []StagedEntry{{"pwn", []byte("../outside/secret.txt"), Symlink}}, []string{""},
			"symlink target escapes its selected root: pwn"},
		{"absolute target", []StagedEntry{{"pwn", []byte("/etc/passwd"), Symlink}}, []string{""},
			"symlink target is absolute: pwn"},
		{"entry path", []StagedEntry{{"../outside/victim.txt", []byte("pwned"), Regular}}, []string{""},
			"unsafe or escaping entry path: ../outside/victim.txt"},
		{"collision", []StagedEntry{{"dup", []byte("first"), Regular}, {"dup", []byte("second"), Regular}}, []string{""},
			"destination already exists: dup"},
		{"sibling skill", []StagedEntry{{"skills/a/leak", []byte("../b/secret"), Symlink}, {"skills/b/secret", nil, Regular}}, []string{"skills/a", "skills/b"},
			"symlink target escapes its selected root: skills/a/leak"},
		{"cycle", []StagedEntry{{"skills/a/one", []byte("two"), Symlink}, {"skills/a/two", []byte("one"), Symlink}}, []string{"skills/a"},
			"symlink cycle detected: skills/a/one"},
		{"self", []StagedEntry{{"a", []byte("a"), Symlink}}, []string{""}, "symlink target is self-referential: a"},
		{"ancestor", []StagedEntry{{"d/a", []byte(".."), Symlink}}, []string{""}, "symlink cycle detected: d/a"},
	} {
		dest := filepath.Join(t.TempDir(), "staged")
		err := StageTreeEntries(c.entries, c.roots, dest)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := os.Lstat(dest); err == nil {
			t.Errorf("%s: wrote before validating", c.name)
		}
	}
}
