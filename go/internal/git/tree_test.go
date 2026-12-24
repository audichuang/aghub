package git

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Goldens from git hash-object --stdin.
const (
	helloOID = "ce013625030ba8dba906f756967f9e9ca394464a"
	emptyOID = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
)

func TestBlobHasher(t *testing.T) {
	h := NewBlobHasher(6)
	h.Update([]byte("hel"))
	h.Update([]byte("lo\n"))
	if oid, ok := h.Finish(); !ok || oid != helloOID {
		t.Error(oid)
	}
	if oid, _ := NewBlobHasher(0).Finish(); oid != emptyOID {
		t.Error(oid)
	}
	short := NewBlobHasher(7)
	short.Update([]byte("hello\n"))
	if _, ok := short.Finish(); ok {
		t.Error("length mismatch must yield no oid")
	}
}

func TestIsSafeTreeEntryName(t *testing.T) {
	for name, want := range map[string]bool{
		"SKILL.md": true, "skill_name-1.0": true, "": false, ".": false, "..": false,
		"a/b": false, "a\\b": false, "a\x00b": false,
		"C:": runtime.GOOS != "windows", "c:secret": runtime.GOOS != "windows", "a:b": runtime.GOOS != "windows",
	} {
		if got := IsSafeTreeEntryName([]byte(name)); got != want {
			t.Errorf("%q = %v", name, got)
		}
	}
}

func TestMaterializeTree(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	writeT(t, dir+"/a/b/c.txt", "deep\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "c")
	dest := t.TempDir()
	check(t, MaterializeTree(filepath.Join(dir, ".git"), gitT(t, dir, "rev-parse", "HEAD^{tree}"), dest))
	if got := string(must(os.ReadFile(dest + "/a/b/c.txt"))); got != "deep\n" {
		t.Error(got)
	}
	// The depth limit.
	writeT(t, dir+"/"+deepPath(maxTreeDepth+1)+"f", "x")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "d")
	err := MaterializeTree(filepath.Join(dir, ".git"), gitT(t, dir, "rev-parse", "HEAD^{tree}"), t.TempDir())
	if err == nil || err.Error() != "max git tree depth 64 exceeded" {
		t.Error(err)
	}
}

func deepPath(n int) string {
	s := ""
	for range n {
		s += "d/"
	}
	return s
}

// A hand-written tree whose entry name escapes: walking must refuse it.
func TestWalkTreeRejectsUnsafeNames(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	writeT(t, dir+"/f", "x")
	blob := gitT(t, dir, "hash-object", "-w", "f")
	raw := append([]byte("100644 ..\x00"), must(hex.DecodeString(blob))...)
	writeT(t, dir+"/tree.bin", string(raw))
	tree := gitT(t, dir, "hash-object", "-t", "tree", "-w", "--literally", "tree.bin")
	if _, err := walkTree(filepath.Join(dir, ".git"), tree); err == nil || err.Error() != "Git clone failed: unsafe git tree entry name: .." {
		t.Error(err)
	}
}
