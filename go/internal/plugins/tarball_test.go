package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/output"
)

type tarEntry struct {
	name, body, link string
	kind             byte // 0 is a regular file
}

func tarball(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		header := &tar.Header{Name: e.name, Linkname: e.link, Typeflag: kind, Mode: 0o644, Size: int64(len(e.body))}
		if err := w.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var rootManifest = tarEntry{name: "repo-root-abc123/.claude-plugin/plugin.json", body: `{"name":"repo-root"}`}

func TestExtractTarballRejectsUnsafeEntries(t *testing.T) {
	for _, c := range []struct {
		entry   tarEntry
		want    string
		escaped string
	}{
		{tarEntry{name: "repo-root-abc123/../escape.txt", body: "escape"}, "Unsafe archive path", "../escape.txt"},
		{tarEntry{name: "/repo-root-abc123/absolute.txt", body: "absolute"}, "Unsafe archive path", "absolute.txt"},
		{tarEntry{name: "repo-root-abc123/link", link: "../../outside", kind: tar.TypeSymlink}, "Unsafe archive entry type", "link"},
		{tarEntry{name: "repo-root-abc123/hard-link", link: rootManifest.name, kind: tar.TypeLink}, "Unsafe archive entry type", "hard-link"},
	} {
		target := filepath.Join(t.TempDir(), "target")
		_, err := extractTarball(tarball(t, rootManifest, c.entry), target)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.entry.name, err)
		}
		for _, path := range []string{c.escaped, c.entry.name} {
			if _, err := os.Lstat(filepath.Join(target, path)); err == nil {
				t.Errorf("%s was written", path)
			}
		}
	}
}

// A symlink already in the target must not redirect a write outside it.
func TestExtractTarballStaysInsideTheTarget(t *testing.T) {
	tmp := t.TempDir()
	target, outside := filepath.Join(tmp, "target"), filepath.Join(tmp, "outside")
	for _, dir := range []string{target, outside} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(target, "deep")); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	_, err := extractTarball(tarball(t, rootManifest, tarEntry{name: "repo-root-abc123/deep/file", body: "x"}), target)
	if entries, _ := os.ReadDir(outside); err == nil || len(entries) != 0 {
		t.Errorf("%v %v", err, entries)
	}
}

func TestExtractTarball(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	const manifest = `{"name":"repo-root","description":"test","author":{"name":"A"}}`
	data := tarball(t, tarEntry{name: "repo-root-abc123/.claude-plugin/plugin.json", body: manifest},
		tarEntry{name: "repo-root-abc123/README.md", body: "# Test"},
		tarEntry{name: "repo-root-abc123/deep/nested/dir/file.txt", body: "nested content"})
	commit, err := extractTarball(data, target)
	if err != nil || commit != "abc123" {
		t.Fatalf("%q %v", commit, err)
	}
	if readFile(t, filepath.Join(target, ".claude-plugin/plugin.json")) != manifest ||
		readFile(t, filepath.Join(target, "deep/nested/dir/file.txt")) != "nested content" ||
		readFile(t, filepath.Join(target, "README.md")) != "# Test" {
		t.Error("content")
	}
	if _, err := extractTarball([]byte("short"), target); err == nil || !strings.Contains(err.Error(), "too small") {
		t.Error(err)
	}

}

// The target's real path differs from the one given, as under macOS's /var.
func TestExtractTarballIntoSymlinkedTargetDir(t *testing.T) {
	tmp := t.TempDir()
	real, link := filepath.Join(tmp, "real"), filepath.Join(tmp, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	data := tarball(t, rootManifest, tarEntry{name: "repo-root-abc123/deep/nested/file.txt", body: "nested"})
	if _, err := extractTarball(data, filepath.Join(link, "extract")); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(real, "extract/.claude-plugin/plugin.json")) != rootManifest.body ||
		readFile(t, filepath.Join(real, "extract/deep/nested/file.txt")) != "nested" {
		t.Error("content")
	}
	if _, err := extractTarball(data, link); err == nil {
		t.Error("symlinked target accepted")
	}
}

func TestCommonPrefix(t *testing.T) {
	if got := commonPrefix([]string{
		"anthropics-claude-plugins-abc123/plugins/vercel/plugin.json",
		"anthropics-claude-plugins-abc123/plugins/vercel/README.md",
		"anthropics-claude-plugins-abc123/plugins/vercel/skills/",
	}); got != "anthropics-claude-plugins-abc123/plugins/vercel/" {
		t.Error(got)
	}
	// Pins the Rust behaviour with a listed top directory: nothing matches.
	if got := commonPrefix([]string{"repo-abc", "repo-abc/file"}); got != "/" {
		t.Error(got)
	}
}

func TestInstallFromAnArchive(t *testing.T) {
	data := tarball(t, tarEntry{name: "w-abc/plugin.json", body: `{"name":"p","version":"9"}`})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repo.tar.gz" || r.UserAgent() != userAgent {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip") // must not be decoded twice
		w.Write(data)
	}))
	defer server.Close()
	root := t.TempDir()
	writeMarketplace(t, root, `{"name":"p","source":{"source":"url","url":"`+server.URL+`/repo.tar.gz"}},
		{"name":"gone","source":{"source":"url","url":"`+server.URL+`/gone"}}`)
	catalog := NewMarketplaceRegistry(root, nil, "", SystemGit{Resolve: func(string) (Remote, bool) { return Remote{}, false }}, output.Log{})
	target := filepath.Join(root, "out")
	commit, err := catalog.Install("p", target)
	if err != nil || commit != "abc" || !strings.Contains(readFile(t, filepath.Join(target, "plugin.json")), "9") {
		t.Fatalf("%q %v", commit, err)
	}
	m, err := catalog.Manifest("p")
	if err != nil || *m.Version != "9" {
		t.Errorf("%+v %v", m, err)
	}
	want := "Failed to download repository archive from " + server.URL + "/gone: Failed to download: HTTP 404 Not Found"
	if _, err := catalog.Install("gone", target); err == nil || err.Error() != want {
		t.Error(err)
	}
}
