package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"
)

// github answers for api.github.com: repositories o/r0, o/r1, … at one commit.
type github struct {
	proxy string // HTTPS_PROXY for the CLI; it connects every host to this server
	ca    []byte // PEM
	blobs atomic.Int64
	zips  atomic.Int64
	// The ZIP of o/big, see zip.go.
	archive string
	trees   map[string][]byte // tree oid -> response
	files   map[string][]byte // blob oid -> content
}

func oid(kind string, data []byte) string {
	return fmt.Sprintf("%x", sha1.Sum(append([]byte(fmt.Sprintf("%s %d\x00", kind, len(data))), data...)))
}

// add serves files as repository o/r<n>.
func (g *github) add(n int, files map[string][]byte) {
	type entry struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Type string `json:"type"`
		SHA  string `json:"sha"`
		Size int    `json:"size"`
	}
	var tree []entry
	for path, data := range files {
		sha := oid("blob", data)
		g.files[sha] = data
		tree = append(tree, entry{path, "100644", "blob", sha, len(data)})
	}
	body, err := json.Marshal(map[string]any{"tree": tree, "truncated": false})
	check(err)
	g.trees[treeOID(n)] = body
}

func treeOID(n int) string { return fmt.Sprintf("%040x", n+1) }

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	last := parts[len(parts)-1]
	switch {
	case r.Host == "github.com" || r.Host == "codeload.github.com":
		g.web(w, r)
		return
	case strings.HasPrefix(r.URL.Path, "/repos/o/big/"):
		http.Error(w, "blocked", http.StatusForbidden)
		return
	case r.Host != "api.github.com":
	case len(parts) == 5 && parts[3] == "commits":
		var n int
		fmt.Sscanf(parts[2], "r%d", &n)
		fmt.Fprintf(w, `{"sha":"%040x","commit":{"tree":{"sha":%q},"committer":{"date":"2026-01-01T00:00:00Z"}}}`, n+1001, treeOID(n))
		return
	case strings.Contains(r.URL.Path, "/git/trees/") && g.trees[last] != nil:
		w.Write(g.trees[last])
		return
	case strings.Contains(r.URL.Path, "/git/blobs/") && g.files[last] != nil:
		g.blobs.Add(1)
		w.Write(g.files[last])
		return
	}
	http.NotFound(w, r)
}

func newGithub() *github {
	g := &github{trees: map[string][]byte{}, files: map[string][]byte{}}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "aghub memory test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	check(err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"api.github.com", "github.com", "codeload.github.com"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	check(err)
	g.ca = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	api := httptest.NewUnstartedServer(g)
	api.EnableHTTP2 = true
	// git asks github.com for a new source's default branch and does not trust
	// the certificate, which the server would log.
	api.Config.ErrorLog = log.New(io.Discard, "", 0)
	api.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: key}}}
	api.StartTLS()
	g.proxy = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.NotFound(w, r)
			return
		}
		up, err := net.Dial("tcp", api.Listener.Addr().String())
		check(err)
		down, _, err := w.(http.Hijacker).Hijack()
		check(err)
		io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { io.Copy(up, down); up.Close() }()
		io.Copy(down, up)
		down.Close()
	})).URL
	return g
}
