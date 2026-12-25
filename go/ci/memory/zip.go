package main

// The third route (#120): one source whose repository ZIP is 100 MB, on a
// network with no git and no API.

import (
	"archive/zip"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	zipSkills = 4
	zipAsset  = 25 << 19 // two per skill, incompressible: a 100 MB archive
	zipCommit = "1111111111111111111111111111111111111111"
)

// addZip writes repository o/big's archive to file and serves it.
func (g *github) addZip(file string) (names []string) {
	out, err := os.Create(file)
	check(err)
	w := zip.NewWriter(out)
	check(w.SetComment(zipCommit))
	entry := func(name string, data []byte) {
		f, err := w.CreateHeader(&zip.FileHeader{Name: "big-" + zipCommit + "/" + name, Method: zip.Deflate})
		check(err)
		_, err = f.Write(data)
		check(err)
	}
	for k := range zipSkills {
		name := fmt.Sprintf("big-%d", k)
		names = append(names, name)
		entry("skills/"+name+"/SKILL.md", []byte(skillMD(name, "upstream")))
		for _, asset := range []string{"a.bin", "b.bin"} {
			data := make([]byte, zipAsset)
			rand.Read(data)
			entry("skills/"+name+"/"+asset, data)
		}
	}
	check(w.Close())
	check(out.Close())
	g.archive = filepath.Clean(file)
	return names
}

// web answers for github.com and codeload.github.com.
func (g *github) web(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Host == "github.com" && r.URL.Path == "/o/big/archive/HEAD.zip":
		http.Redirect(w, r, "https://codeload.github.com/o/big/zip/"+zipCommit, http.StatusFound)
	case r.Host == "github.com" && r.URL.Path == "/o/big/archive/main.zip":
		http.Redirect(w, r, "https://codeload.github.com/o/big/zip/refs/heads/main", http.StatusFound)
	case r.Host == "codeload.github.com" && strings.HasPrefix(r.URL.Path, "/o/big/zip/"):
		w.Header().Set("Etag", `"big"`)
		if r.Method == http.MethodGet {
			g.zips.Add(1)
			http.ServeFile(w, r, g.archive)
		}
	default:
		http.NotFound(w, r)
	}
}
