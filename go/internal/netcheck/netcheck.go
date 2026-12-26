// Package netcheck is what "doctor --network" reports: which of the ways to
// fetch skills this network allows. The command and the app share it.
package netcheck

import (
	"cmp"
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
	slow        bool // git's test download was only too slow
}

type Report struct {
	Proxy Proxy `json:"proxy"`
	// Interceptor is the company authority that signs what comes from the web.
	Interceptor string   `json:"interceptor,omitempty"`
	Routes      []Route  `json:"routes"`
	Advice      []string `json:"advice"`
	// Notes are Advice by code, line for line, for a window that words them
	// itself. Not in the command's JSON.
	Notes []Note `json:"-"`
}

// Note names one line of advice and what it speaks of.
type Note struct {
	Code   string            `json:"code"`
	Values map[string]string `json:"values,omitempty"`
}

func (r *Report) advise(text, code string, values ...string) {
	note := Note{Code: code}
	for i := 0; i+1 < len(values); i += 2 {
		if note.Values == nil {
			note.Values = map[string]string{}
		}
		note.Values[values[i]] = values[i+1]
	}
	r.Advice, r.Notes = append(r.Advice, text), append(r.Notes, note)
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

// downloadFailed words why git's test download ended, and reports a network
// that is only slow.
func downloadFailed(err error) (detail string, slow bool) {
	var local *git.Error
	switch {
	case errors.Is(err, git.ErrTooSlow):
		return fmt.Sprintf("git is too slow for the test download: not done in %.0f s", git.DownloadTimeout.Seconds()), true
	case git.DiskFull(err):
		return "the disk is full, so no download could be tested", false
	case errors.As(err, &local) && local.Kind == git.KindTempDirFailed:
		return "no download could be tested: " + git.Reason(err), false
	}
	return "git lists the branches, but its downloads break: " + git.Reason(err), false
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
			row := Route{Route: "git-https", URL: probeRepository + ".git", OK: true, Detail: "git downloads work"}
			// Reach ends a git that hangs soon; only a download shows that packs arrive.
			if err := git.Reach(git.Life(), true, row.URL); err != nil {
				row.OK, row.Detail = false, git.HideHome(git.RedactURLUserinfo(err.Error()))
			} else if err := git.Download(git.Life(), nil, row.URL); err != nil {
				row.OK = false
				row.Detail, row.slow = downloadFailed(err)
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
	report := Report{Proxy: proxy, Routes: routes}
	report.networkAdvice(refused)
	for _, r := range routes {
		report.Interceptor = cmp.Or(report.Interceptor, r.interceptor)
	}
	if report.Interceptor != "" {
		report.advise("Secure connections are opened on the way and signed again by '"+report.Interceptor+
			"', which this computer trusts.", "interceptor", "name", report.Interceptor)
	}
	return report
}

// networkAdvice ends the report: the route aghub will take, or what to run.
func (r *Report) networkAdvice(refused bool) {
	proxy, routes := r.Proxy, r.Routes
	api, gitOK, zip := routes[0].OK, routes[1].OK, routes[2].OK
	switch {
	case routes[1].slow:
		r.advise(fmt.Sprintf("git is slow here: aghub keeps using it, which works for small repositories, and takes "+
			"the ZIP download for a fetch that is not done in %.0f s.", git.DownloadTimeout.Seconds()), "gitSlow")
	case api && gitOK:
		r.advise("aghub will use the GitHub API, then git.", "useApiThenGit")
	case gitOK:
		r.advise("aghub will use git.", "useGit")
	case zip && api:
		r.advise("aghub will use the GitHub API, and the ZIP download where it would have used git. Nothing to do.", "useApiAndZip")
	case zip:
		r.advise("aghub will use the ZIP download automatically. Nothing to do.", "useZip")
	default:
		if api {
			r.advise("Only the GitHub API answers, which serves small downloads within its hourly quota.", "apiOnly")
		}
		r.advise("Download the repository ZIP in a browser (https://github.com/<owner>/<repo>/archive/HEAD.zip), then run:\n"+
			"  aghub-cli <-g|-p> source sync <owner>/<repo> --archive <file.zip> --update --yes\n"+
			"to update the installed skills, or to install one:\n"+
			"  aghub-cli <-g|-p> source sync <owner>/<repo> --archive <file.zip> --install-missing --skill <name> --yes", "importByHand")
	}
	asks := func(scheme string) bool {
		return slices.ContainsFunc(proxy.AuthSchemes, func(s string) bool { return strings.EqualFold(s, scheme) })
	}
	signIn, windows := asks("NTLM") || asks("Negotiate"), runtime.GOOS == "windows"
	schemes := strings.Join(proxy.AuthSchemes, ", ")
	switch {
	case signIn && !refused && windows:
		r.advise("The proxy asks for a sign-in ("+schemes+"): aghub signs in as the logged-in Windows user.",
			"proxySignedIn", "schemes", schemes)
	case signIn && !asks("Basic") && windows:
		r.advise("The proxy asks for NTLM or Kerberos sign-in and did not accept the logged-in Windows user"+
			": point HTTPS_PROXY at a local helper that signs in (px, cntlm), or import ZIPs by hand.", "proxySignInRefused")
	case signIn && !asks("Basic"):
		r.advise("The proxy asks for NTLM or Kerberos sign-in, which aghub does not support: "+
			"point HTTPS_PROXY at a local helper that does (px, cntlm), or import ZIPs by hand.", "proxySignInUnsupported")
	case refused:
		r.advise("The proxy asks for a password: set HTTPS_PROXY=http://<user>:<password>@<host>:<port>.", "proxyPassword")
	}
	if proxy.PACURL != "" && proxy.Source != "environment" {
		target, _ := url.Parse(probeRepository)
		switch err := git.PACFailure(target); {
		case err == nil:
			r.advise("The system uses an automatic configuration script (PAC), which aghub follows.", "pacFollowed")
		case errors.Is(err, git.ErrPACUnsupported):
			r.advise("The system uses an automatic configuration script (PAC), which aghub does not read: "+
				"set HTTPS_PROXY to the proxy it picks.", "pacUnread")
		default:
			r.advise("The system uses an automatic configuration script (PAC), which could not be used ("+err.Error()+"): "+
				"set HTTPS_PROXY to the proxy it picks.", "pacFailed", "error", err.Error())
		}
	}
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
