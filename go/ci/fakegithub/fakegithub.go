// Package fakegithub answers as github.com and its download hosts do, out of real
// git repositories: for the parity tests and for the proxy of ci/windows-network.ps1.
package fakegithub

import (
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Hosts are the names Server answers for.
var Hosts = []string{"github.com", "api.github.com", "codeload.github.com", "raw.githubusercontent.com"}

// Server serves the repositories at <Root>/o/<name>.git.
type Server struct {
	Root    string
	Quota   func() int  // x-ratelimit-remaining of tree answers, 0 = plenty
	DeadGit func() bool // git's own requests are never answered
}

// renamedBranches are old names github.com still serves archives under.
var renamedBranches = map[string]map[string]string{"renamed": {"master": "v3"}}

// Git runs git on a repository.
func (g *Server) Git(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"--git-dir=" + filepath.Join(g.Root, "o", repo+".git")}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	return cmd.Output()
}

// Rev is the object name stands for.
func (g *Server) Rev(repo, name string) (string, bool) {
	out, err := g.Git(repo, "rev-parse", "--verify", "--quiet", name)
	return strings.TrimSpace(string(out)), err == nil
}

// Zip is the archive of rev, with top as its folder.
func (g *Server) Zip(repo, rev, top string) ([]byte, error) {
	return g.Git(repo, "archive", "--format=zip", "--prefix="+top+"/", rev)
}

func (g *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch r.Host {
	case "api.github.com":
		g.api(w, r, parts)
		return
	case "codeload.github.com": // /o/<repo>/zip/<sha or refs/heads/name>
		if len(parts) < 4 || parts[2] != "zip" {
			break
		}
		repo, ref := parts[1], strings.Join(parts[3:], "/")
		commit, ok := g.Rev(repo, ref+"^{commit}")
		if !ok {
			break
		}
		tag := `"zip-` + commit + `"`
		w.Header().Set("Etag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		if r.Method != http.MethodHead {
			zip, _ := g.Zip(repo, commit, repo+"-"+ref[strings.LastIndex(ref, "/")+1:])
			w.Write(zip)
		}
		return
	case "raw.githubusercontent.com": // /o/<repo>/<sha>/<path>
		if len(parts) < 4 {
			break
		}
		if content, err := g.Git(parts[1], "cat-file", "blob", parts[2]+":"+strings.Join(parts[3:], "/")); err == nil {
			w.Write(content)
			return
		}
	case "github.com":
		if r.URL.Path == "/audichuang/aghub/archive/HEAD.zip" { // doctor's probe
			return
		}
		if len(parts) > 2 && (parts[2] == "info" || strings.HasPrefix(parts[2], "git-")) { // smart HTTP, for a git that works
			if !strings.HasSuffix(parts[1], ".git") { // served all the same
				r.URL.Path = strings.Replace(r.URL.Path, "/"+parts[1]+"/", "/"+parts[1]+".git/", 1)
			}
			if g.DeadGit != nil && g.DeadGit() {
				<-r.Context().Done()
				return
			}
			gitPath, err := exec.LookPath("git")
			if err != nil {
				break
			}
			backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"},
				Env:        []string{"GIT_PROJECT_ROOT=" + g.Root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
				InheritEnv: []string{"PATH", "SystemRoot", "HOME", "TEMP", "TMP"}}
			backend.ServeHTTP(w, r)
			return
		}
		if len(parts) >= 5 && parts[2] == "raw" {
			if _, ok := g.Rev(parts[1], parts[3]+":"+strings.Join(parts[4:], "/")); !ok {
				break // github.com answers this itself
			}
			http.Redirect(w, r, "https://raw.githubusercontent.com/o/"+parts[1]+"/"+strings.Join(parts[3:], "/"), http.StatusFound)
			return
		}
		if len(parts) == 3 && parts[2] == "commits.atom" {
			out, err := g.Git(parts[1], "symbolic-ref", "--short", "HEAD")
			if err != nil {
				break
			}
			fmt.Fprintf(w, `<feed xmlns="http://www.w3.org/2005/Atom"><link type="application/atom+xml" rel="self" `+
				`href="https://github.com/o/%s/commits/%s.atom"/><entry><link rel="self" href="x"/></entry></feed>`,
				parts[1], strings.TrimSpace(string(out)))
			return
		}
		if len(parts) >= 4 && parts[2] == "archive" {
			repo, ref := parts[1], strings.TrimSuffix(strings.Join(parts[3:], "/"), ".zip")
			to := ""
			if name := renamedBranches[repo][ref]; name != "" {
				to = name // as github.com does: no "refs/heads/"
			} else if _, ok := g.Rev(repo, "refs/heads/"+ref); ok {
				to = "refs/heads/" + ref
			} else if _, ok := g.Rev(repo, "refs/tags/"+ref); ok {
				to = "refs/tags/" + ref
			} else if commit, ok := g.Rev(repo, ref+"^{commit}"); ok {
				to = commit
			} else {
				break
			}
			http.Redirect(w, r, "https://codeload.github.com/o/"+repo+"/zip/"+to, http.StatusFound)
			return
		}
		if len(parts) >= 6 && parts[2] == "releases" {
			return
		}
	}
	http.NotFound(w, r)
}

// api is as much of the REST API as aghub asks: commits, trees and blobs.
func (g *Server) api(w http.ResponseWriter, r *http.Request, parts []string) {
	if r.URL.Path == "/rate_limit" {
		return
	}
	if len(parts) < 5 || parts[0] != "repos" {
		http.NotFound(w, r)
		return
	}
	repo, last := parts[2], parts[len(parts)-1]
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch {
	case parts[3] == "commits":
		commit, ok := g.Rev(repo, strings.Join(parts[4:], "/")+"^{commit}")
		tree, _ := g.Rev(repo, commit+"^{tree}")
		if ok {
			reply(map[string]any{"sha": commit, "commit": map[string]any{"tree": map[string]any{"sha": tree},
				"committer": map[string]any{"date": "2026-03-03T21:06:07Z"}}})
			return
		}
	case parts[3] == "git" && parts[4] == "trees":
		out, err := g.Git(repo, "ls-tree", "-r", "-t", "-l", "--full-tree", last)
		if err != nil {
			break
		}
		var entries []map[string]any
		for line := range strings.Lines(string(out)) {
			meta, path, _ := strings.Cut(strings.TrimRight(line, "\n"), "\t")
			f := strings.Fields(meta) // mode type oid size
			e := map[string]any{"path": path, "mode": f[0], "type": f[1], "sha": f[2]}
			if size, err := strconv.Atoi(f[3]); err == nil {
				e["size"] = size
			}
			entries = append(entries, e)
		}
		if g.Quota != nil && g.Quota() > 0 {
			w.Header().Set("x-ratelimit-remaining", strconv.Itoa(g.Quota()))
			w.Header().Set("x-ratelimit-reset", "4000000000")
		}
		reply(map[string]any{"tree": entries, "truncated": false})
		return
	case parts[3] == "git" && parts[4] == "blobs":
		if content, err := g.Git(repo, "cat-file", "blob", last); err == nil {
			w.Write(content)
			return
		}
	}
	http.NotFound(w, r)
}

// Break fails git's download of a pack, and nothing else, so that listing the
// refs keeps working. mode is "nofetch" (403), "cut" (the connection ends in the
// pack), "cutheader" (it ends after the 200), "stall" (nothing more arrives, the
// connection stays), "trickle" (all of it, very slowly), "throttle" (all of it at
// 2000 bytes a second, which is no stall) or "503". It reports
// whether r was dealt with.
func Break(w http.ResponseWriter, r *http.Request, mode string, next http.Handler) bool {
	if mode == "" || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
		return false
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if r.Header.Get("Content-Encoding") == "gzip" {
		if z, err := gzip.NewReader(bytes.NewReader(body)); err == nil {
			body, _ = io.ReadAll(z)
		}
	}
	// Protocol 2 lists refs by the same request.
	if bytes.Contains(body, []byte("command=ls-refs")) {
		return false
	}
	switch mode {
	case "503":
		http.Error(w, "unicorn", http.StatusServiceUnavailable)
		return true
	case "stall", "trickle", "throttle":
		all := httptest.NewRecorder()
		next.ServeHTTP(all, r)
		maps.Copy(w.Header(), all.Header())
		w.Header().Del("Content-Length")
		data := all.Body.Bytes()
		if mode == "stall" {
			w.Write(data[:len(data)/2])
			http.NewResponseController(w).Flush()
			<-r.Context().Done()
			return true
		}
		size := 5
		if mode == "throttle" {
			size = 200
		}
		for part := range slices.Chunk(data, size) {
			if _, err := w.Write(part); err != nil {
				break
			}
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return true
			case <-time.After(100 * time.Millisecond):
			}
		}
		return true
	case "nofetch":
		http.Error(w, "git downloads are not allowed", http.StatusForbidden)
		return true
	case "cut":
		all := httptest.NewRecorder()
		next.ServeHTTP(all, r)
		maps.Copy(w.Header(), all.Header())
		w.Header().Del("Content-Length")
		w.Write(all.Body.Bytes()[:all.Body.Len()/2])
	case "cutheader":
		w.WriteHeader(http.StatusOK)
	}
	http.NewResponseController(w).Flush()
	panic(http.ErrAbortHandler)
}

// Certificate makes a certificate authority named name and a certificate of it
// for hosts, both valid for a day.
func Certificate(name string, hosts []string) (caPEM []byte, leaf tls.Certificate, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, leaf, err
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return nil, leaf, err
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: hosts,
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, key)
	if err != nil {
		return nil, leaf, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}, nil
}
