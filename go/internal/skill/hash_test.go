package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
	"github.com/audichuang/aghub/go/internal/skill/lock"
)

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:])
}

func folderHash(t *testing.T, dir string) string {
	t.Helper()
	h, err := FolderHash(dir)
	must(t, err)
	return h
}

// The parent of a fetched SKILL.md keeps its separator, on a Windows \\?\ path
// that nothing may double.
func TestFolderHashOfACanonicalDirWithASeparator(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "b", "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	canonical := lock.Verbatim(lock.ResolveExisting(dir))
	want := folderHash(t, filepath.Join(dir, "a"))
	for _, spelling := range []string{paths.Join(canonical, "a"), paths.Join(canonical, "a") + string(os.PathSeparator)} {
		if got := folderHash(t, spelling); got != want {
			t.Errorf("%q hashes to %s, want %s", spelling, got, want)
		}
	}
}

func TestFolderHashOrder(t *testing.T) {
	deep := "d0/d1/d2/d3/d4/d5/d6/d7/d8/d9/d10/d11/d12/d13/d14/SKILL.md"
	for name, c := range map[string]struct {
		files map[string]string
		want  []string // path, content, path, content, ...
	}{
		"empty":        {nil, nil},
		"single":       {map[string]string{"README.md": "hello world"}, []string{"README.md", "hello world"}},
		"collation":    {map[string]string{"zebra.txt": "z", "apple.txt": "a", "middle.txt": "m"}, []string{"apple.txt", "a", "middle.txt", "m", "zebra.txt", "z"}},
		"nested":       {map[string]string{"file0.txt": "0", "a/file1.txt": "1", "b/c/file2.txt": "2"}, []string{"a/file1.txt", "1", "b/c/file2.txt", "2", "file0.txt", "0"}},
		"skips":        {map[string]string{"SKILL.md": "x", ".git/objects/abc": "junk", "node_modules/pkg/index.js": "junk", "dist/out.js": "keep"}, []string{"dist/out.js", "keep", "SKILL.md", "x"}},
		"case primary": {map[string]string{"SKILL.md": "s", "scripts/run.sh": "r"}, []string{"scripts/run.sh", "r", "SKILL.md", "s"}},
		"punctuation":  {map[string]string{"a.txt": "a", "apple.txt": "apple"}, []string{"a.txt", "a", "apple.txt", "apple"}},
		"lower first":  {map[string]string{"z.md": "z", "ZEBRA.md": "zebra"}, []string{"z.md", "z", "ZEBRA.md", "zebra"}},
		"numbers":      {map[string]string{"1.md": "1", "2.md": "2", "10.md": "10"}, []string{"1.md", "1", "10.md", "10", "2.md", "2"}},
		"deep":         {map[string]string{deep: "deep"}, []string{deep, "deep"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := folderHash(t, tree(t, c.files)); got != digest(c.want...) {
				t.Errorf("got %s", got)
			}
		})
	}
}

// Goldens captured from the real npx computeSkillFolderHash.
func TestHashParityGoldens(t *testing.T) {
	const golden = "38a71af3e6146b33484d22a5ebd8fc9df2368d7da7eac1bd661baadcf60acad9"
	fixture := filepath.Join("testdata", "hash-parity-skill")
	if got := folderHash(t, fixture); got != golden {
		t.Errorf("fixture: %s", got)
	}
	copied := t.TempDir()
	must(t, os.CopyFS(copied, os.DirFS(fixture)))
	put(t, filepath.Join(copied, ".git", "HEAD"), "junk")
	put(t, filepath.Join(copied, "node_modules", "pkg", "index.js"), "junk")

	var seen []string
	var sizes, read []int
	raw, comparison, err := FolderHashesWith(copied, func(e FileEvent) {
		switch e.Kind {
		case FileBegin:
			seen, sizes, read = append(seen, e.Rel), append(sizes, int(e.Len)), append(read, 0)
		case FileBytes:
			read[len(read)-1] += len(e.Bytes)
		}
	})
	must(t, err)
	r2, c2, err := FolderHashes(copied)
	must(t, err)
	if raw != golden || raw != r2 || comparison != c2 || !slices.Equal(sizes, read) {
		t.Error(raw, comparison, sizes, read)
	}
	files, err := CollectFiles(copied)
	must(t, err)
	var expected []string
	for _, f := range files {
		expected = append(expected, f.Rel)
	}
	slices.Sort(expected)
	slices.Sort(seen)
	if !slices.Equal(expected, seen) {
		t.Error(expected, seen)
	}

	exotic := tree(t, map[string]string{"1.md": "1", "2.md": "2", "10.md": "10", "z.md": "z", "ZEBRA.md": "zebra"})
	if got := folderHash(t, exotic); got != "fee6325b514e7168672298bbac49237ec3a99350c0741c1cbc18accd038f7f9f" {
		t.Errorf("exotic: %s", got)
	}
}

func TestComparisonHash(t *testing.T) {
	ignored := []string{"__pycache__/orphan.cpython-312.pyc", "__pycache__/run.pyc", "__pycache__/instructions.md",
		"lib/__pycache__/deep.cpython-312.pyc", "__pypackages__/pkg/mod.py", "metadata.json", "lib/metadata.json"}
	compared := []string{"run.pyc", ".pytest_cache/x", "__pycache__.md"}
	if runtime.GOOS != "windows" {
		compared = append(compared, `__pycache__\payload`) // one file name on unix
	}
	for i, path := range append(ignored, compared...) {
		dir := tree(t, map[string]string{"run.py": "print('hello')"})
		before, err := ComparisonHash(dir)
		must(t, err)
		if strings.Contains(path, `\`) {
			must(t, os.WriteFile(filepath.Join(dir, path), []byte("extra"), 0o644))
		} else {
			put(t, filepath.Join(dir, filepath.FromSlash(path)), "extra content")
		}
		after, err := ComparisonHash(dir)
		must(t, err)
		raw, paired, err := FolderHashes(dir)
		must(t, err)
		if counts := i >= len(ignored); (after != before) != counts || paired != after || raw == before {
			t.Errorf("%s: counted=%v, paired agrees=%v, raw changed=%v", path, after != before, paired == after, raw != before)
		}
	}
}

func TestPlaceholder(t *testing.T) {
	empty, abc := "", "abc"
	placeholder := EmptySkillsLockDigest
	if placeholder != digest() || !IsPlaceholderDigest(placeholder) || IsPlaceholderDigest("abc") ||
		!LockHashUnknown(nil) || !LockHashUnknown(&empty) || !LockHashUnknown(&placeholder) || LockHashUnknown(&abc) {
		t.Error("placeholder detection")
	}
}

func TestByteCapAtReadTime(t *testing.T) {
	path := filepath.Join(tree(t, map[string]string{"large": "12345"}), "large")
	var total int64
	var bounds *BoundsError
	if err := readFile(path, &total, 4, func(uint64) {}, func([]byte) {}); !errors.As(err, &bounds) {
		t.Error(err)
	}
}

func TestCoveringAll(t *testing.T) {
	dir := tree(t, map[string]string{"a.txt": "a"})
	covered, err := FolderHashCoveringAll(dir)
	must(t, err)
	if covered != folderHash(t, dir) {
		t.Error("differs from the plain hash")
	}
	for _, skipped := range []string{"link", ".git", "node_modules", "socket"} {
		// A unix socket path must be short.
		dir, err := os.MkdirTemp("", "c")
		must(t, err)
		t.Cleanup(func() { os.RemoveAll(dir) })
		put(t, filepath.Join(dir, "a.txt"), "a")
		p := filepath.Join(dir, "sub", skipped)
		must(t, os.Mkdir(filepath.Dir(p), 0o755))
		switch {
		case runtime.GOOS == "windows" && skipped == "socket":
			// Not compared with Rust: its std should class an AF_UNIX reparse
			// point as a regular file where Go says socket.
			continue
		case skipped == "link":
			if err := os.Symlink(filepath.Join(dir, "a.txt"), p); err != nil {
				t.Skip("symlinks unavailable: ", err)
			}
		case skipped == "socket":
			l, err := net.Listen("unix", p)
			must(t, err)
			t.Cleanup(func() { l.Close() })
		default:
			must(t, os.Mkdir(p, 0o755))
		}
		if _, err := FolderHash(dir); err != nil {
			t.Error(skipped, err)
		}
		if _, err := FolderHashCoveringAll(dir); !errors.Is(err, ErrUncovered) {
			t.Error(skipped, err)
		}
	}
}

func TestHashErrors(t *testing.T) {
	_, err := FolderHash(filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil || !strings.HasPrefix(err.Error(), "io error hashing skill folder: ") {
		t.Error(err)
	}
	dir := t.TempDir()
	for i := range MaxFiles + 1 {
		must(t, os.WriteFile(filepath.Join(dir, "f"+strconv.Itoa(i)), nil, 0o644))
	}
	if _, err := FolderHash(dir); err == nil || err.Error() != "skill folder exceeds bounds: max files 10000 exceeded" {
		t.Error(err)
	}
}

func TestLossy(t *testing.T) {
	for in, want := range map[string]string{
		"a\xffb": "a\ufffdb", "\xe2\x82a": "\ufffda", "\xed\xa0\x80": "\ufffd\ufffd\ufffd", "\xf0\x80\x80": "\ufffd\ufffd\ufffd",
	} {
		if got := lossy(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
