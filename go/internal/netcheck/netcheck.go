// Package netcheck is what "doctor --network" reports: which of the ways to
// fetch skills this network allows. The command and the app share it.
package netcheck

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/audichuang/aghub/go/internal/git"
	"github.com/audichuang/aghub/go/internal/output"
)

// probeRepository is a public repository with releases.
const probeRepository = "https://github.com/audichuang/aghub"

type Proxy struct {
	Source      string   `json:"source"` // "environment", "system" or "none"
	URL         string   `json:"url,omitempty"`
	PACURL      string   `json:"pacUrl,omitempty"`
	AuthSchemes []string `json:"authSchemes,omitempty"` // what a refusing proxy asked for
}

type Route struct {
	Route  string `json:"route"` // github-api, git-https, zip-download, release-download
	OK     bool   `json:"ok"`
	URL    string `json:"url"`
	Detail string `json:"detail"`

	interceptor string
}

type Report struct {
	Proxy Proxy `json:"proxy"`
	// Interceptor is the company authority that signs what comes from the web.
	Interceptor string   `json:"interceptor,omitempty"`
	Routes      []Route  `json:"routes"`
	Advice      []string `json:"advice"`
}

func httpRoute(route, method, address, token string, detail func(git.Answer) string) Route {
	row := Route{Route: route, URL: address}
	answer, err := git.Probe(method, address, token)
	row.interceptor = answer.Interceptor
	switch {
	case err != nil:
		row.Detail = err.Error()
	case answer.Status < 200 || answer.Status >= 300:
		row.Detail = fmt.Sprintf("HTTP %d from %s", answer.Status, answer.Host)
	default:
		row.OK, row.Detail = true, detail(answer)
	}
	return row
}

// proxyInUse is the proxy the downloads go through, also unmasked for probing.
func proxyInUse() (Proxy, *url.URL) {
	req, _ := http.NewRequest(http.MethodGet, probeRepository, nil)
	address, err := git.Proxy(req)
	system := git.ReadSystemProxy()
	out := Proxy{Source: "none", PACURL: system.PAC}
	switch {
	case git.EnvProxy() != "":
		out.Source, out.URL = "environment", git.MaskProxy(git.EnvProxy())
	case err == nil && address != nil:
		out.Source, out.URL = "system", git.MaskProxy(address.String())
	}
	return out, address
}

// Diagnose tries every route and reads the proxy settings.
func Diagnose() Report {
	proxy, address := proxyInUse()
	routes := make([]Route, 4)
	probes := []func() Route{
		func() Route {
			return httpRoute("github-api", http.MethodGet, "https://api.github.com/rate_limit", os.Getenv("GITHUB_TOKEN"),
				func(a git.Answer) string {
					if left := a.Headers.Get("x-ratelimit-remaining"); left != "" {
						return left + " requests left this hour"
					}
					return "reachable"
				})
		},
		func() Route {
			row := Route{Route: "git-https", URL: probeRepository + ".git", OK: true, Detail: "git ls-remote works"}
			if err := git.Reach(context.Background(), true, row.URL); err != nil {
				row.OK, row.Detail = false, git.RedactURLUserinfo(err.Error())
			}
			return row
		},
		func() Route {
			return httpRoute("zip-download", http.MethodHead, probeRepository+"/archive/HEAD.zip", "",
				func(a git.Answer) string { return "served by " + a.Host })
		},
		func() Route {
			return httpRoute("release-download", http.MethodHead, probeRepository+"/releases/latest/download/latest.json", "",
				func(a git.Answer) string { return "served by " + a.Host })
		},
	}
	var wg sync.WaitGroup
	for i, probe := range probes {
		wg.Go(func() { routes[i] = probe() })
	}
	wg.Wait()

	// Git's own refusal does not count: it cannot sign in where aghub can.
	refused := slices.ContainsFunc(routes, func(r Route) bool {
		return !r.OK && r.Route != "git-https" && (strings.Contains(r.Detail, "407") || strings.Contains(r.Detail, "Proxy Authentication"))
	})
	if address != nil {
		proxy.AuthSchemes = git.ProxyAuthSchemes(address, "github.com:443")
	}
	report := Report{Proxy: proxy, Routes: routes, Advice: networkAdvice(proxy, routes, refused)}
	for _, r := range routes {
		report.Interceptor = cmp.Or(report.Interceptor, r.interceptor)
	}
	if report.Interceptor != "" {
		report.Advice = append(report.Advice, "Secure connections are opened on the way and signed again by '"+report.Interceptor+
			"', which this computer trusts.")
	}
	return report
}

// networkAdvice ends the report: the route aghub will take, or what to run.
func networkAdvice(proxy Proxy, routes []Route, refused bool) []string {
	api, gitOK, zip := routes[0].OK, routes[1].OK, routes[2].OK
	var out []string
	switch {
	case api && gitOK:
		out = append(out, "aghub will use the GitHub API, then git.")
	case gitOK:
		out = append(out, "aghub will use git.")
	case zip && api:
		out = append(out, "aghub will use the GitHub API, and the ZIP download where it would have used git. Nothing to do.")
	case zip:
		out = append(out, "aghub will use the ZIP download automatically. Nothing to do.")
	default:
		if api {
			out = append(out, "Only the GitHub API answers, which serves small downloads within its hourly quota.")
		}
		out = append(out, "Download the repository ZIP in a browser (https://github.com/<owner>/<repo>/archive/HEAD.zip), then run:\n"+
			"  aghub-cli <-g|-p> source sync <owner>/<repo> --archive <file.zip> --install-missing --yes")
	}
	asks := func(scheme string) bool {
		return slices.ContainsFunc(proxy.AuthSchemes, func(s string) bool { return strings.EqualFold(s, scheme) })
	}
	signIn, windows := asks("NTLM") || asks("Negotiate"), runtime.GOOS == "windows"
	switch {
	case signIn && !refused && windows:
		out = append(out, "The proxy asks for a sign-in ("+strings.Join(proxy.AuthSchemes, ", ")+"): aghub signs in as the logged-in Windows user.")
	case signIn && !asks("Basic") && windows:
		out = append(out, "The proxy asks for NTLM or Kerberos sign-in and did not accept the logged-in Windows user"+
			": point HTTPS_PROXY at a local helper that signs in (px, cntlm), or import ZIPs by hand.")
	case signIn && !asks("Basic"):
		out = append(out, "The proxy asks for NTLM or Kerberos sign-in, which aghub does not support: "+
			"point HTTPS_PROXY at a local helper that does (px, cntlm), or import ZIPs by hand.")
	case refused:
		out = append(out, "The proxy asks for a password: set HTTPS_PROXY=http://<user>:<password>@<host>:<port>.")
	}
	if proxy.PACURL != "" && proxy.Source != "environment" {
		target, _ := url.Parse(probeRepository)
		switch err := git.PACFailure(target); {
		case err == nil:
			out = append(out, "The system uses an automatic configuration script (PAC), which aghub follows.")
		case errors.Is(err, git.ErrPACUnsupported):
			out = append(out, "The system uses an automatic configuration script (PAC), which aghub does not read: "+
				"set HTTPS_PROXY to the proxy it picks.")
		default:
			out = append(out, "The system uses an automatic configuration script (PAC), which could not be used ("+err.Error()+"): "+
				"set HTTPS_PROXY to the proxy it picks.")
		}
	}
	return out
}

// Text is the report as the command prints it.
func (r Report) Text() string {
	line := "Proxy: none"
	if r.Proxy.URL != "" {
		line = "Proxy: " + r.Proxy.URL + " (" + r.Proxy.Source + " settings)"
	}
	if r.Proxy.PACURL != "" {
		line += "; PAC script configured: " + git.MaskProxy(r.Proxy.PACURL)
	}
	table := [][]string{{"ROUTE", "STATUS", "DETAIL"}}
	for _, route := range r.Routes {
		status := "failed"
		if route.OK {
			status = "ok"
		}
		table = append(table, []string{route.Route, status, strings.Join(strings.Fields(route.Detail), " ")})
	}
	return line + "\n" + output.Table(table) + "\n" + strings.Join(r.Advice, "\n")
}

var urlQuery = regexp.MustCompile(`(://[^\s?"']*)\?[^\s"']*`)

// Shareable is the report fit to paste into a ticket: no credentials, and
// neither the user's name nor home directory.
func (r Report) Shareable() Report {
	var names []string
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		names = append(names, home, "~")
	}
	if u, err := user.Current(); err == nil {
		// Windows gives DOMAIN\name.
		name := u.Username[strings.LastIndexByte(u.Username, '\\')+1:]
		// shortcut: a name under three letters would blank ordinary words.
		if len(name) >= 3 {
			names = append(names, u.Username, "<user>", name, "<user>")
		}
	}
	scrub := strings.NewReplacer(names...).Replace
	anonymous := func(address string) string {
		address, _, _ = strings.Cut(address, "?") // a query may hold a token
		scheme, rest, ok := strings.Cut(address, "://")
		if !ok {
			scheme, rest = "", address
		}
		authority, path := rest, ""
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			authority, path = rest[:i], rest[i:]
		}
		if ok {
			scheme += "://"
		}
		return scrub(scheme + authority[strings.LastIndexByte(authority, '@')+1:] + path)
	}
	free := func(text string) string { return scrub(urlQuery.ReplaceAllString(git.RedactURLUserinfo(text), "$1")) }
	out := r
	out.Proxy.URL, out.Proxy.PACURL = anonymous(r.Proxy.URL), anonymous(r.Proxy.PACURL)
	out.Interceptor = scrub(r.Interceptor)
	out.Routes = slices.Clone(r.Routes)
	for i := range out.Routes {
		out.Routes[i].Detail = free(out.Routes[i].Detail)
	}
	out.Advice = make([]string, len(r.Advice))
	for i, line := range r.Advice {
		out.Advice[i] = free(line)
	}
	return out
}
