// Command blockproxy is the proxy of a company network, for the checks in ci/. It
// prints its URL and serves until killed.
//
// Without flags it refuses api.github.com and tunnels everything else. -policy
// names a JSON file that is read again for every request (see policy), -ca makes
// it intercept TLS to the GitHub hosts and writes its root certificate there.
package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/audichuang/aghub/go/ci/fakegithub"
)

type policy struct {
	Block []string // hosts refused with 403
	Git   string   // git's own requests: "allow", "refuse" (403) or "drop"
	Auth  string   // "", "Basic" (user bob, password s3cret), "NTLM" or "Negotiate"
	Flaky bool     // a request is answered 407 every half second
	Slow  int      // milliseconds before an answer, and a tenth of it per 32 KB
	Real  bool     // the real github.com, not the repositories of -fake
}

// hosts are what the policy applies to: whatever else this machine runs, such as
// the CI runner's own agent, passes untouched.
var hosts = append([]string{"objects.githubusercontent.com", "release-assets.githubusercontent.com"}, fakegithub.Hosts...)

type proxy struct {
	file  string
	inner string // the address of the intercepting server, "" without -ca

	mu      sync.Mutex
	log     io.Writer
	refused time.Time
}

func (p *proxy) dueToRefuse() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.refused) < time.Second/2 {
		return false
	}
	p.refused = time.Now()
	return true
}

func (p *proxy) policy() policy {
	if p.file == "" {
		return policy{Block: []string{"api.github.com"}}
	}
	var out policy
	data, err := os.ReadFile(p.file)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		log.Fatal("policy: ", err) // never a laxer network than asked for
	}
	return out
}

func (p *proxy) note(words ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.log, strings.Join(words, " "))
}

// connection carries what an NTLM sign-in has reached on one connection.
type connection struct{}

func (p *proxy) refuse(w http.ResponseWriter, challenges ...string) {
	for _, c := range challenges {
		w.Header().Add("Proxy-Authenticate", c)
	}
	p.note("407", strings.Join(challenges, ","))
	http.Error(w, "sign in", http.StatusProxyAuthRequired)
}

// signedIn answers the request itself unless the user may pass.
func (p *proxy) signedIn(w http.ResponseWriter, r *http.Request, scheme string) bool {
	given, value, _ := strings.Cut(r.Header.Get("Proxy-Authorization"), " ")
	switch {
	case scheme == "":
		return true
	case scheme == "Basic":
		if given == scheme && value == base64.StdEncoding.EncodeToString([]byte("bob:s3cret")) {
			return true
		}
		p.refuse(w, `Basic realm="proxy"`)
		return false
	case given != scheme:
		p.refuse(w, scheme)
		return false
	}
	token, _ := base64.StdEncoding.DecodeString(value)
	reply, user, err := r.Context().Value(connection{}).(*signIn).accept(scheme, token)
	switch {
	case err != nil:
		p.note("refused", err.Error())
		p.refuse(w, scheme)
	case user != "":
		p.note("user", user)
		return true
	default:
		p.refuse(w, scheme+" "+base64.StdEncoding.EncodeToString(reply))
	}
	return false
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/proxy.pac" {
		p.note("PAC")
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		fmt.Fprintf(w, "function FindProxyForURL(url, host) {\n  if (isPlainHostName(host)) return \"DIRECT\";\n  return \"PROXY %s\";\n}\n", r.Host)
		return
	}
	if r.Method != http.MethodConnect {
		http.Error(w, "only https", http.StatusForbidden)
		return
	}
	host, _, _ := net.SplitHostPort(r.Host)
	to := r.Host
	if slices.Contains(hosts, host) {
		now := p.policy()
		p.note("CONNECT", host)
		if now.Flaky && p.dueToRefuse() {
			p.refuse(w, `Basic realm="proxy"`)
			return
		}
		if !p.signedIn(w, r, now.Auth) {
			return
		}
		if slices.Contains(now.Block, host) {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		if p.inner != "" {
			to = p.inner
		}
	}
	up, err := net.Dial("tcp", to)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	down, buffered, err := w.(http.Hijacker).Hijack()
	if err != nil {
		up.Close()
		return
	}
	io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")
	go func() { io.Copy(up, buffered); up.Close() }()
	io.Copy(down, up)
	down.Close()
}

// slowWriter sends at most 32 KB per pause.
type slowWriter struct {
	http.ResponseWriter
	pause time.Duration
}

func (s slowWriter) Write(b []byte) (n int, err error) {
	for part := range slices.Chunk(b, 32<<10) {
		time.Sleep(s.pause)
		m, err := s.ResponseWriter.Write(part)
		if n += m; err != nil {
			return n, err
		}
		s.ResponseWriter.(http.Flusher).Flush()
	}
	return n, nil
}

// intercepted answers what was sent inside a tunnel to one of hosts.
func (p *proxy) intercepted(fake http.Handler) http.Handler {
	upstream := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: "https", Host: r.In.Host})
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{}, // no proxy: this is the proxy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := p.policy()
		scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		p.note(r.Method, "https://"+r.Host+r.URL.Path, "auth="+scheme)
		if strings.HasPrefix(r.UserAgent(), "git/") || strings.HasSuffix(r.URL.Path, "/info/refs") || strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			switch now.Git {
			case "refuse":
				http.Error(w, "the git protocol is not allowed", http.StatusForbidden)
				return
			case "drop":
				<-r.Context().Done()
				return
			}
		}
		// A web server that would like the user's Windows sign-in too.
		if strings.HasPrefix(r.URL.Path, "/o/sign-in/") {
			w.Header()["Www-Authenticate"] = []string{"Negotiate", "NTLM"}
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		if now.Slow > 0 {
			pause := time.Duration(now.Slow) * time.Millisecond
			time.Sleep(pause)
			w = slowWriter{w, pause / 10}
		}
		if now.Real {
			upstream.ServeHTTP(w, r)
		} else {
			fake.ServeHTTP(w, r)
		}
	})
}

func main() {
	var p proxy
	flag.StringVar(&p.file, "policy", "", "JSON file with the policy")
	ca := flag.String("ca", "", "intercept TLS and write the root certificate to this file")
	fake := flag.String("fake", "", "serve <dir>/o/<name>.git as github.com")
	logFile := flag.String("log", "", "append one line per request to this file")
	flag.Parse()
	p.log = io.Discard
	if *logFile != "" {
		file, err := os.OpenFile(*logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			log.Fatal(err)
		}
		p.log = file
	}
	listen := func() net.Listener {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			log.Fatal(err)
		}
		return listener
	}
	if *ca != "" {
		root, leaf, err := fakegithub.Certificate("Example Company Root CA", hosts)
		if err == nil {
			err = os.WriteFile(*ca, root, 0o644)
		}
		if err != nil {
			log.Fatal(err)
		}
		inner := listen()
		p.inner = inner.Addr().String()
		server := &http.Server{Handler: p.intercepted(&fakegithub.Server{Root: *fake}), ErrorLog: log.New(io.Discard, "", 0)}
		go func() {
			log.Fatal(server.Serve(tls.NewListener(inner, &tls.Config{Certificates: []tls.Certificate{leaf}, NextProtos: []string{"http/1.1"}})))
		}()
	}
	outer := listen()
	fmt.Println("http://" + outer.Addr().String())
	server := &http.Server{Handler: &p, ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, connection{}, new(signIn))
	}}
	log.Fatal(server.Serve(outer))
}
