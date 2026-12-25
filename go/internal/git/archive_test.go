package git

import (
	"archive/zip"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type zipFile struct {
	name, content string
	mode          fs.FileMode
}

func writeZip(t *testing.T, comment string, files ...zipFile) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "r-main.zip")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	w := zip.NewWriter(out)
	w.SetComment(comment)
	for _, f := range files {
		header := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.mode != 0 {
			header.SetMode(f.mode)
		}
		entry, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		entry.Write([]byte(f.content))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

var zipSHA = strings.Repeat("a", 40)

func TestHostileZips(t *testing.T) {
	ok := zipFile{name: "r-main/SKILL.md", content: "x"}
	for name, c := range map[string]struct {
		comment string
		files   []zipFile
		want    string
	}{
		"no commit":     {"", []zipFile{ok}, "does not name its commit"},
		"short commit":  {"abc123", []zipFile{ok}, "does not name its commit"},
		"two folders":   {zipSHA, []zipFile{ok, {name: "other/x"}}, "not under one top folder"},
		"no folder":     {zipSHA, []zipFile{{name: "SKILL.md"}}, "not under one top folder"},
		"absolute":      {zipSHA, []zipFile{{name: "/etc/passwd"}}, "not under one top folder"},
		"dot dot":       {zipSHA, []zipFile{{name: "r-main/../x"}}, "entry name"},
		"backslash":     {zipSHA, []zipFile{{name: `r-main/..\x`}}, "entry name"},
		"dot git":       {zipSHA, []zipFile{{name: "r-main/.git/config"}}, "entry name"},
		"twice":         {zipSHA, []zipFile{ok, ok}, "twice"},
		"other project": {zipSHA, []zipFile{{name: "rx-main/SKILL.md"}}, "another repository"},
		"long link":     {zipSHA, []zipFile{{name: "r-main/l", content: strings.Repeat("a", 5000), mode: fs.ModeSymlink | 0o777}}, "link target"},
	} {
		_, err := openZip(writeZip(t, c.comment, c.files...), "r")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// A drive letter is a plain name elsewhere, as it is to git.
	if runtime.GOOS == "windows" {
		if _, err := openZip(writeZip(t, zipSHA, zipFile{name: "r-main/C:x"}), "r"); err == nil {
			t.Error("a drive letter was accepted")
		}
	}
	block := filepath.Join(t.TempDir(), "page.zip")
	os.WriteFile(block, []byte("<html>blocked</html>"), 0o644)
	if _, err := openZip(block, "r"); err == nil || !strings.Contains(err.Error(), "block page") {
		t.Error(err)
	}

	for name, files := range map[string][]zipFile{
		"device name":    {{name: "r/s/con.txt"}},
		"trailing dot":   {{name: "r/s/a./b"}},
		"case collision": {{name: "r/s/A"}, {name: "r/s/a"}},
		"case of folder": {{name: "r/s/D/x"}, {name: "r/s/d/y"}},
	} {
		repo, err := openZip(writeZip(t, zipSHA, files...), "r")
		if err != nil {
			t.Fatal(name, err)
		}
		if err := repo.checkNames(func(string) bool { return true }); err == nil {
			t.Error(name, "was accepted")
		}
		repo.reader.Close()
	}
}

func TestZipModes(t *testing.T) {
	repo, err := openZip(writeZip(t, zipSHA,
		zipFile{name: "R-v1/plain", content: "x", mode: 0o644},
		zipFile{name: "R-v1/run", content: "x", mode: 0o755},
		zipFile{name: "R-v1/link", content: "plain", mode: fs.ModeSymlink | 0o777},
	), "r")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.reader.Close()
	got := map[string]StagedEntryMode{}
	for _, e := range repo.tree.Entries {
		got[e.Path] = e.Mode
	}
	if got["plain"] != Regular || got["run"] != Executable || got["link"] != Symlink {
		t.Error(got)
	}
}

func TestAttributeRules(t *testing.T) {
	rules, macro := parseAttributes("skills", []byte("# c\n*.md text\n/a/*.sh eol=crlf\n**/docs export-ignore\n"+
		"\"sp ace\" ident\nb.txt eol=lf filter=other\n"))
	if macro != "" || len(rules) != 3 {
		t.Fatal(rules, macro)
	}
	for path, want := range map[string][]bool{
		"skills/a/x.sh":      {true, false, false},
		"skills/b/a/x.sh":    {false, false, false},
		"a/x.sh":             {false, false, false},
		"skills/sp ace":      {false, false, true},
		"skills/deep/sp ace": {false, false, true},
	} {
		for i, rule := range rules {
			if got := rule.covers(path); got != want[i] {
				t.Errorf("%s under %q: %v", path, rule.line, got)
			}
		}
	}
	if _, macro := parseAttributes("", []byte("[attr]skip export-ignore\n")); macro == "" {
		t.Error("a risky macro was accepted")
	}
}
